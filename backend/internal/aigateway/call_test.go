package aigateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/aigateway/aigatewaytest"
	"github.com/timkrebs/ryft/internal/mealphoto"
)

const syntheticAnswer = `{"result":"no_food","items":[],"clarifications":[]}`

func TestProviderRequests(t *testing.T) {
	key := syntheticKey()
	token := "mock-token-" + strings.Repeat("t", 8)
	photo := testJPEG(t)
	for _, provider := range []string{"anthropic", "vertex"} {
		t.Run(provider, func(t *testing.T) {
			r := testRecorder(t, textResponse(t, syntheticAnswer, "end_turn"))
			g := testGateway(t, testGatewayParams{
				env: map[string]string{
					"MEAL_PHOTO_PROVIDER": provider, "MEAL_PHOTO_MODEL_CALLS": "on",
					"ANTHROPIC_API_KEY": key, "MEAL_PHOTO_VERTEX_PROJECT": "test-project",
					"MEAL_PHOTO_MODEL": "claude-haiku-5-5",
				},
				opts: append(recorderOptions(r), WithTokenSource(func(context.Context) (string, error) { return token, nil })),
			})
			call := prepareTestCall(t, g, photo)
			if r.Count() != 0 {
				t.Fatal("Prepare sent a request")
			}
			if err := call.Write(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := call.Write(t.Context()); !errors.Is(err, ErrAlreadyWritten) {
				t.Errorf("second Write = %v", err)
			}
			out, err := call.Await(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if string(out.Answer) != syntheticAnswer || out.StopReason != "end_turn" ||
				out.InputTokens != 3100 || out.OutputTokens != 300 || out.CostMicroUSD != 460 || out.Latency <= 0 {
				t.Errorf("Result = %#v", out)
			}
			requests := r.Requests()
			if len(requests) != 1 {
				t.Fatalf("got %d requests, want one", len(requests))
			}
			req := requests[0]
			wantPath := "/v1/messages"
			wantHeaders := http.Header{
				"Content-Type":   {"application/json"},
				"Connection":     {"close"},
				"Content-Length": {strconv.Itoa(len(req.Body))},
			}
			var wantSchema any
			if err := json.Unmarshal([]byte(mealphoto.Schema), &wantSchema); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"max_tokens": float64(2048),
				"system":     mealphoto.SystemPrompt,
				"messages": []any{map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "image", "source": map[string]any{
						"type": "base64", "media_type": "image/jpeg", "data": base64.StdEncoding.EncodeToString(photo),
					}},
					map[string]any{"type": "text", "text": "Language: de-DE. Market: DE. Name the foods in this photo."},
				}}},
				"output_config": map[string]any{"format": map[string]any{"type": "json_schema", "schema": wantSchema}},
			}
			if provider == "vertex" {
				wantPath = "/v1/projects/test-project/locations/eu/publishers/anthropic/models/claude-haiku-5-5:rawPredict"
				wantHeaders.Set("Authorization", "Bearer "+token)
				want["anthropic_version"] = "vertex-2023-10-16"
			} else {
				wantHeaders.Set("X-Api-Key", key)
				wantHeaders.Set("Anthropic-Version", "2026-10-21")
				want["model"] = "claude-haiku-5-5"
			}
			if req.Method != http.MethodPost || req.Path != wantPath {
				t.Errorf("request = %s %s, want POST %s", req.Method, req.Path, wantPath)
			}
			if !reflect.DeepEqual(req.Header, wantHeaders) {
				t.Error("request has unexpected headers")
			}
			var got map[string]any
			if err := json.Unmarshal(req.Body, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("request JSON = %v, want %v", got, want)
			}
		})
	}
}

func TestPrepareGatesDoNotDial(t *testing.T) {
	for _, mode := range []string{"off", "missing credentials", "recorded"} {
		t.Run(mode, func(t *testing.T) {
			r := testRecorder(t)
			env := map[string]string{}
			if mode == "recorded" {
				env["MEAL_PHOTO_MODEL_CALLS"] = mode
			}
			cfg := loadConfig(t, env)
			if mode == "missing credentials" {
				cfg.Calls = "on"
			}
			dials := 0
			g, err := New(cfg, append(recorderOptions(r), WithDialer(func(context.Context) (net.Conn, error) {
				dials++
				return nil, errors.New("unexpected dial")
			}))...)
			if err != nil {
				t.Fatal(err)
			}
			call, err := g.Prepare(t.Context(), nil, "en", "")
			switch mode {
			case "off":
				if !errors.Is(err, ErrCallsOff) || call != nil {
					t.Errorf("off Prepare returned call=%t, err=%v", call != nil, err)
				}
			case "missing credentials":
				if !errors.Is(err, ErrRouteClosed) || call != nil {
					t.Errorf("closed Prepare returned call=%t, err=%v", call != nil, err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = call.Close() })
				if err := call.Write(t.Context()); err != nil {
					t.Fatal(err)
				}
				got, err := call.Await(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				answer, reason := mealphoto.ParseAnswer(got.Answer)
				if reason != "" || answer.Result != "food" || len(answer.Items) != 2 || answer.Items[1].Kind != "drink" ||
					got.InputTokens != 3100 || got.OutputTokens != 300 {
					t.Errorf("recorded answer = %#v, %q, usage %d/%d", answer, reason, got.InputTokens, got.OutputTokens)
				}
			}
			if dials != 0 || r.Count() != 0 {
				t.Errorf("%d dials and %d requests, want none", dials, r.Count())
			}
		})
	}
}

func TestProviderErrorDoesNotExposePayload(t *testing.T) {
	const payload = "private provider error payload"
	for _, status := range []int{302, 500, 529} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			r := testRecorder(t, aigatewaytest.RecordedResponse{Status: status, Body: []byte(payload + syntheticKey())})
			g := testGateway(t, testGatewayParams{opts: recorderOptions(r)})
			_, err := exchange(t, g)
			if !errors.Is(err, ErrProvider) || !strings.Contains(err.Error(), strconv.Itoa(status)) ||
				strings.Contains(err.Error(), payload) || strings.Contains(err.Error(), syntheticKey()) {
				t.Error("provider error missed the status or exposed the payload")
			}
			if r.Count() != 1 {
				t.Errorf("%d requests, want one", r.Count())
			}
		})
	}
}

func TestProviderDeadlineStartsAtWrite(t *testing.T) {
	r := testRecorder(t, aigatewaytest.RecordedResponse{Status: 200, Delay: time.Second})
	const timeout = 250 * time.Millisecond
	g := testGateway(t, testGatewayParams{opts: append(recorderOptions(r), WithTimeout(timeout))})
	call := prepareTestCall(t, g, testJPEG(t))
	if err := call.Write(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(timeout)
	start := time.Now()
	_, err := call.Await(t.Context())
	if !errors.Is(err, ErrTimeout) || time.Since(start) >= timeout {
		t.Errorf("Await = %v after %v, want expired model deadline", err, time.Since(start))
	}
	if r.Count() != 1 {
		t.Errorf("%d requests, want one", r.Count())
	}
}

func TestProviderReadTimeout(t *testing.T) {
	r := testRecorder(t, aigatewaytest.RecordedResponse{Status: 200, Delay: time.Second})
	g := testGateway(t, testGatewayParams{opts: append(recorderOptions(r), WithTimeout(250*time.Millisecond))})
	start := time.Now()
	_, err := exchange(t, g)
	if !errors.Is(err, ErrTimeout) || time.Since(start) >= time.Second {
		t.Errorf("exchange = %v after %v, want a read timeout", err, time.Since(start))
	}
}

func TestProviderWriteTimeoutAndSingleAttempt(t *testing.T) {
	conn, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	g := testGateway(t, testGatewayParams{opts: []Option{
		WithTimeout(40 * time.Millisecond), WithDialer(func(context.Context) (net.Conn, error) { return conn, nil }),
	}})
	call := prepareTestCall(t, g, testJPEG(t))
	if err := call.Write(t.Context()); !errors.Is(err, ErrTimeout) {
		t.Errorf("Write = %v, want ErrTimeout", err)
	}
	if err := call.Write(t.Context()); !errors.Is(err, ErrAlreadyWritten) {
		t.Errorf("second Write = %v, want ErrAlreadyWritten", err)
	}
}

func TestProviderBoundsResponse(t *testing.T) {
	r := testRecorder(t, textResponse(t, strings.Repeat(" ", 256<<10)+"{}", "end_turn"))
	g := testGateway(t, testGatewayParams{opts: recorderOptions(r)})
	if _, err := exchange(t, g); !errors.Is(err, ErrProvider) {
		t.Errorf("oversized response = %v, want ErrProvider", err)
	}
}

func TestProviderDoesNotRetryDroppedConnection(t *testing.T) {
	r := testRecorder(t, aigatewaytest.RecordedResponse{Drop: true}, textResponse(t, syntheticAnswer, "end_turn"))
	g := testGateway(t, testGatewayParams{opts: recorderOptions(r)})
	if _, err := exchange(t, g); !errors.Is(err, ErrProvider) {
		t.Errorf("dropped connection = %v, want ErrProvider", err)
	}
	if r.Count() != 1 {
		t.Errorf("%d requests, want one", r.Count())
	}
}

func TestProviderReturnsPartialAndRefusedAnswers(t *testing.T) {
	for _, reason := range []string{"max_tokens", "refusal"} {
		t.Run(reason, func(t *testing.T) {
			r := testRecorder(t, textResponse(t, "{", reason))
			g := testGateway(t, testGatewayParams{opts: recorderOptions(r)})
			got, err := exchange(t, g)
			if err != nil || got.StopReason != reason || string(got.Answer) != "{" {
				t.Errorf("partial response = %#v, %v", got, err)
			}
		})
	}
}

func TestProviderDialFailureIsRedacted(t *testing.T) {
	g := testGateway(t, testGatewayParams{opts: []Option{WithDialer(func(context.Context) (net.Conn, error) {
		return nil, fmt.Errorf("private dial failure: %s", syntheticKey())
	})}})
	if _, err := g.Prepare(t.Context(), testJPEG(t), "en", ""); !errors.Is(err, ErrProvider) || strings.Contains(err.Error(), syntheticKey()) {
		t.Error("dial failure lost the provider sentinel or exposed the key")
	}
}

func TestGatewayFormattingRedactsKey(t *testing.T) {
	g := testGateway(t, testGatewayParams{})
	if strings.Contains(fmt.Sprintf("%+v %#v", g, g), syntheticKey()) {
		t.Error("formatted gateway exposed the key")
	}
}

func TestGatewayFailureReasons(t *testing.T) {
	if FailureTimeout != "timeout" || FailureProviderError != "provider_error" {
		t.Errorf("gateway failure reasons = %q, %q", FailureTimeout, FailureProviderError)
	}
}

func testRecorder(t *testing.T, responses ...aigatewaytest.RecordedResponse) *aigatewaytest.Recorder {
	t.Helper()
	r := aigatewaytest.NewRecorder(responses...)
	t.Cleanup(r.Close)
	return r
}

type testGatewayParams struct {
	env  map[string]string
	opts []Option
}

func testGateway(t *testing.T, params testGatewayParams) *Gateway {
	t.Helper()
	if params.env == nil {
		params.env = map[string]string{"MEAL_PHOTO_MODEL_CALLS": "on", "ANTHROPIC_API_KEY": syntheticKey()}
	}
	g, err := New(loadConfig(t, params.env), params.opts...)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func prepareTestCall(t *testing.T, g *Gateway, photo []byte) *Call {
	t.Helper()
	c, err := g.Prepare(t.Context(), photo, "de-DE", "DE")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func exchange(t *testing.T, g *Gateway) (Result, error) {
	t.Helper()
	c := prepareTestCall(t, g, testJPEG(t))
	if err := c.Write(t.Context()); err != nil {
		return Result{}, err
	}
	return c.Await(t.Context())
}

func textResponse(t *testing.T, text, stop string) aigatewaytest.RecordedResponse {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"content": []map[string]string{
			{"type": "thinking", "thinking": "test"},
			{"type": "text", "text": text},
			{"type": "text", "text": "ignore later text"},
		},
		"usage":       map[string]int{"input_tokens": 3100, "output_tokens": 300},
		"stop_reason": stop,
	})
	if err != nil {
		t.Fatal(err)
	}
	return aigatewaytest.RecordedResponse{Status: http.StatusOK, Body: raw}
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var dst bytes.Buffer
	if err := jpeg.Encode(&dst, image.NewRGBA(image.Rect(0, 0, 256, 256)), nil); err != nil {
		t.Fatal(err)
	}
	return dst.Bytes()
}

func TestSuccessfulHTTPWithoutTextKeepsUsageForValidation(t *testing.T) {
	got, err := parseResponse([]byte(`{"content":[],"stop_reason":"end_turn","usage":{"input_tokens":3100,"output_tokens":300}}`))
	if err != nil || len(got.Answer) != 0 || !got.HasUsage || got.InputTokens != 3100 || got.OutputTokens != 300 {
		t.Fatalf("HTTP success without structured text lost usage or skipped validation: %v", err)
	}
}

func TestMalformedProviderEnvelopeIsAnInvalidAnswer(t *testing.T) {
	if _, err := parseResponse([]byte(`{"content":`)); !errors.Is(err, ErrInvalidAnswer) || !errors.Is(err, ErrProvider) {
		t.Fatalf("malformed response was not classified as an invalid provider answer: %v", err)
	}
}

func TestProviderUsageDistinguishesZeroFromMissing(t *testing.T) {
	got, err := parseResponse([]byte(`{"usage":{"input_tokens":0,"output_tokens":0}}`))
	if err != nil || !got.HasUsage || got.InputTokens != 0 || got.OutputTokens != 0 {
		t.Fatal("reported zero tokens were lost")
	}
	got, err = parseResponse([]byte(`{"usage":{"input_tokens":0}}`))
	if !errors.Is(err, ErrInvalidAnswer) || got.HasUsage {
		t.Fatal("incomplete usage was accepted")
	}
}

func recorderOptions(r *aigatewaytest.Recorder) []Option {
	host, tlsConfig := r.Endpoint()
	return []Option{WithHost(host), WithTLSConfig(tlsConfig)}
}
