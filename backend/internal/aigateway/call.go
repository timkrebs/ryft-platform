package aigateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/timkrebs/ryft/internal/mealphoto"
)

const (
	anthropicHost   = "api.anthropic.com:443"
	vertexHost      = "aiplatform.eu.rep.googleapis.com:443"
	writeTimeout    = 2 * time.Second // D368 bounds the write under the consent lock.
	maxResponseBody = 256 << 10
	maxResponseWire = maxResponseBody + (64 << 10)
)

const (
	// FailureTimeout is the draft failure reason for a timed-out model exchange.
	FailureTimeout mealphoto.FailureReason = "timeout"
	// FailureProviderError is the draft failure reason for a failed model exchange.
	FailureProviderError mealphoto.FailureReason = "provider_error"
)

var (
	// ErrAlreadyWritten means the call's one write attempt has already started.
	ErrAlreadyWritten = errors.New("meal photo request was already written")
	// ErrProvider means the provider exchange failed.
	ErrProvider = errors.New("meal photo provider error")
	// ErrInvalidAnswer means the provider returned an unusable Messages response.
	ErrInvalidAnswer = fmt.Errorf("%w: invalid answer envelope", ErrProvider)
	// ErrTimeout means a deadline expired during the exchange.
	ErrTimeout = errors.New("meal photo provider timeout")
)

// Result carries the first structured-output text block and its provider usage.
type Result struct {
	Answer                    []byte
	InputTokens, OutputTokens int
	HasUsage                  bool
	CostMicroUSD              int64
	StopReason                string
	HTTPStatus                int
	Latency                   time.Duration
}

// Gateway prepares independent, single-use connections for model calls.
type Gateway struct {
	cfg     *Config
	host    string
	dial    func(context.Context, string, string) (net.Conn, error)
	tls     *tls.Config
	token   func(context.Context) (string, error)
	now     func() time.Time
	timeout time.Duration
}

// Call owns a prepared request and its connection until the exchange or Close.
type Call struct {
	conn    net.Conn
	cost    func(int, int) (int64, error)
	now     func() time.Time
	timeout time.Duration

	mu                                sync.Mutex
	request                           *http.Request
	started, written, awaited, closed bool
	deadline, startClock              time.Time
}

// New configures a gateway without dialing. Config.Open reports the route gates.
func New(cfg Config, opts ...Option) (*Gateway, error) {
	host := anthropicHost
	if cfg.Provider == vertex {
		host = vertexHost
	}
	g := &Gateway{cfg: &cfg, host: host, now: time.Now, timeout: ModelTimeout, token: metadataToken}
	for _, opt := range opts {
		opt(g)
	}
	serverName, _, err := net.SplitHostPort(g.host)
	if err != nil || (g.host != host && serverName != "localhost" && !net.ParseIP(serverName).IsLoopback()) {
		return nil, errors.New("invalid model gateway test host")
	}
	if g.timeout <= 0 {
		return nil, errors.New("invalid model gateway timeout")
	}
	if g.dial == nil {
		tlsConfig := &tls.Config{}
		if g.tls != nil {
			tlsConfig = g.tls.Clone()
		}
		tlsConfig.ServerName = serverName
		tlsConfig.MinVersion = max(tlsConfig.MinVersion, tls.VersionTLS12)
		tlsConfig.InsecureSkipVerify = false
		tlsConfig.NextProtos = []string{"http/1.1"}
		dialer := &tls.Dialer{Config: tlsConfig}
		g.dial = dialer.DialContext
	}
	return g, nil
}

// Prepare checks the route, builds the request and opens its TLS connection.
// Pass the output of mealphoto.Intake and validated language and market hints.
// Call Close if any later check refuses the write.
func (g *Gateway) Prepare(ctx context.Context, jpeg []byte, language, market string) (*Call, error) {
	if err := g.cfg.Open(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	if err := exchangeError(ctx, nil); err != nil {
		return nil, err
	}
	prices := Config{inputPrice: g.cfg.inputPrice, outputPrice: g.cfg.outputPrice}
	c := &Call{cost: prices.cost, now: g.now, timeout: g.timeout}
	if g.cfg.Calls == callsRecorded {
		return c, nil
	}
	req, err := g.request(ctx, jpeg, language, market)
	if err != nil {
		return nil, exchangeError(ctx, err)
	}
	conn, err := g.dial(ctx, "tcp", g.host)
	if err == nil && conn == nil {
		err = ErrProvider
	}
	if err = exchangeError(ctx, err); err != nil {
		if conn != nil {
			_ = closeConnection(conn)
		}
		return nil, err
	}
	c.conn, c.request = conn, req
	return c, nil
}

// Write sends the entire request once on the prepared connection.
func (c *Call) Write(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return ErrAlreadyWritten
	}
	if c.closed {
		c.mu.Unlock()
		return ErrProvider
	}
	c.started = true
	start := time.Now()
	c.startClock = c.now()
	c.deadline = start.Add(c.timeout)
	req := c.request
	c.request = nil
	c.mu.Unlock()

	ctx, cancel := context.WithDeadline(ctx, start.Add(min(c.timeout, writeTimeout)))
	defer cancel()
	if err := c.writeRequest(ctx, req); err != nil {
		_ = c.Close()
		return err
	}
	c.mu.Lock()
	c.written = true
	c.mu.Unlock()
	return nil
}

func (c *Call) writeRequest(ctx context.Context, req *http.Request) error {
	if err := exchangeError(ctx, nil); err != nil || c.conn == nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return exchangeError(ctx, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	return exchangeError(ctx, req.Write(c.conn))
}

// Await reads the result once, using the deadline established by Write, and
// closes the connection.
func (c *Call) Await(ctx context.Context) (Result, error) {
	c.mu.Lock()
	if !c.written || c.awaited || c.closed {
		c.mu.Unlock()
		return Result{}, ErrProvider
	}
	c.awaited = true
	deadline, start := c.deadline, c.startClock
	c.mu.Unlock()
	defer func() { _ = c.Close() }()

	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := exchangeError(ctx, nil); err != nil {
		return Result{}, err
	}
	result := Result{Answer: []byte(recordedAnswer), InputTokens: 3100, OutputTokens: 300, HasUsage: true, StopReason: "end_turn"}
	var responseErr error
	if c.conn != nil {
		result, responseErr = c.readResponse(ctx)
		if responseErr != nil && !errors.Is(responseErr, ErrInvalidAnswer) {
			return result, responseErr
		}
	}
	if result.HasUsage {
		cost, err := c.cost(result.InputTokens, result.OutputTokens)
		if err != nil {
			return Result{}, err
		}
		result.CostMicroUSD = cost
	}
	result.Latency = c.now().Sub(start)
	return result, responseErr
}

func (c *Call) readResponse(ctx context.Context) (Result, error) {
	deadline, _ := ctx.Deadline()
	if err := c.conn.SetReadDeadline(deadline); err != nil {
		return Result{}, exchangeError(ctx, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	reader := bufio.NewReader(io.LimitReader(c.conn, maxResponseWire))
	// ReadResponse only needs the original method. The request body and
	// credentials were released as soon as the write finished.
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodPost})
	if err != nil {
		return Result{}, exchangeError(ctx, err)
	}
	defer func() {
		_ = c.Close()
		_ = resp.Body.Close()
	}()

	body := io.LimitReader(resp.Body, maxResponseBody+1)
	if resp.StatusCode != http.StatusOK {
		_, err := io.Copy(io.Discard, body)
		if err := exchangeError(ctx, err); errors.Is(err, ErrTimeout) || errors.Is(err, context.Canceled) {
			return Result{}, err
		}
		return Result{HTTPStatus: resp.StatusCode}, fmt.Errorf("%w: HTTP %d", ErrProvider, resp.StatusCode)
	}
	raw, err := io.ReadAll(body)
	if err := exchangeError(ctx, err); err != nil {
		return Result{}, err
	}
	if len(raw) > maxResponseBody {
		return Result{HTTPStatus: resp.StatusCode}, ErrInvalidAnswer
	}
	result, err := parseResponse(raw)
	result.HTTPStatus = resp.StatusCode
	return result, err
}

// Close releases any pending request and closes the connection. It is idempotent.
func (c *Call) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.request = nil
	c.mu.Unlock()
	if c.conn != nil && closeConnection(c.conn) != nil {
		return ErrProvider
	}
	return nil
}

func closeConnection(conn net.Conn) error {
	if secure, ok := conn.(*tls.Conn); ok {
		// TLS Close can block while writing a close alert. The connection is
		// single-use and must close promptly even after a stalled write.
		conn = secure.NetConn()
	}
	return conn.Close()
}

func exchangeError(ctx context.Context, err error) error {
	ctxErr := ctx.Err()
	deadline, hasDeadline := ctx.Deadline()
	var netErr net.Error
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		return ErrTimeout
	case ctxErr == context.Canceled, errors.Is(err, context.Canceled):
		return context.Canceled
	case hasDeadline && !time.Now().Before(deadline):
		// The socket deadline may fire before the context timer, and
		// Request.Write can hide an underlying write error.
		return ErrTimeout
	case err != nil:
		return ErrProvider
	default:
		return nil
	}
}

type requestBody struct {
	Model            string       `json:"model,omitempty"`
	AnthropicVersion string       `json:"anthropic_version,omitempty"`
	MaxTokens        int          `json:"max_tokens"`
	System           string       `json:"system"`
	Messages         []message    `json:"messages"`
	OutputConfig     outputConfig `json:"output_config"`
}

type message struct {
	Role    string         `json:"role"`
	Content []messageBlock `json:"content"`
}

type messageBlock struct {
	Type   string       `json:"type"`
	Source *imageSource `json:"source,omitempty"`
	Text   string       `json:"text,omitempty"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      []byte `json:"data"`
}

type outputConfig struct {
	Format schemaFormat `json:"format"`
}

type schemaFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

func (g *Gateway) request(ctx context.Context, jpeg []byte, language, market string) (*http.Request, error) {
	path := "/v1/messages"
	body := requestBody{
		Model: g.cfg.Model, MaxTokens: MaxTokens, System: mealphoto.SystemPrompt,
		Messages: []message{{Role: "user", Content: []messageBlock{
			{Type: "image", Source: &imageSource{Type: "base64", MediaType: "image/jpeg", Data: jpeg}},
			{Type: "text", Text: mealphoto.UserHint(language, market)},
		}}},
		OutputConfig: outputConfig{Format: schemaFormat{Type: "json_schema", Schema: json.RawMessage(mealphoto.Schema)}},
	}
	var token string
	if g.cfg.Provider == vertex {
		path = "/v1/projects/" + url.PathEscape(g.cfg.VertexProject) + "/locations/eu/publishers/anthropic/models/" +
			url.PathEscape(g.cfg.Model) + ":rawPredict"
		body.Model, body.AnthropicVersion = "", VertexAnthropicVersion
		var err error
		token, err = g.token(ctx)
		if err != nil {
			return nil, err
		}
		if !validCredential(token) {
			return nil, ErrProvider
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, ErrProvider
	}
	// The exchange uses independent contexts for preparation, writing and reading.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://"+g.host+path, bytes.NewReader(raw))
	if err != nil {
		return nil, ErrProvider
	}
	req.GetBody = nil
	req.Close = true
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "") // Request.Write otherwise adds a default.
	if g.cfg.Provider == vertex {
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		req.Header.Set("X-Api-Key", g.cfg.apiKey.value())
		req.Header.Set("Anthropic-Version", AnthropicVersion)
	}
	return req, nil
}

func parseResponse(raw []byte) (Result, error) {
	var reply struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			Input  *int `json:"input_tokens"`
			Output *int `json:"output_tokens"`
		} `json:"usage"`
		StopReason string `json:"stop_reason"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return Result{}, ErrInvalidAnswer
	}
	result := Result{StopReason: reply.StopReason}
	if reply.Usage.Input != nil && reply.Usage.Output != nil && *reply.Usage.Input >= 0 && *reply.Usage.Output >= 0 {
		result.InputTokens, result.OutputTokens = *reply.Usage.Input, *reply.Usage.Output
		result.HasUsage = true
	} else {
		// Treat an invalid envelope as an invalid answer, without trusting any of its text.
		return result, ErrInvalidAnswer
	}
	for _, block := range reply.Content {
		if block.Type == "text" {
			result.Answer = []byte(block.Text)
			return result, nil
		}
	}
	return result, nil
}

const recordedAnswer = `{
  "result": "food",
  "items": [
    {"label":"Apple", "kind":"food", "quantity":150, "unit":"g", "assumptions":[], "alternatives":[], "recognition_confidence":"high", "portion_confidence":"medium"},
    {"label":"Water", "kind":"drink", "quantity":250, "unit":"ml", "assumptions":[], "alternatives":[], "recognition_confidence":"high", "portion_confidence":"medium"}
  ],
  "clarifications":[]
}`
