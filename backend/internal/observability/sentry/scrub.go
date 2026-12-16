package sentryx

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/getsentry/sentry-go"
)

const maxText = 512

// Match structured values before their shorter components. A final fallback
// redacts arbitrary text, including names and health descriptions with no digits.
var textPatterns = regexp.MustCompile(
	`(?P<marker>\[(?:quoted|email|uuid|ip|query|token|number|redacted)\])` +
		`|(?P<quoted>"(?:[^"\\]|\\(?s:.))*"|'(?:[^'\\]|\\(?s:.)|'')*')` +
		`|(?P<email>[\pL\pN.!#$%&'*+/=?^_\x60{|}~-]+@[\pL\pN.-]+\.[\pL]{2,})` +
		`|(?P<uuid>(?i:[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}))` +
		`|(?P<ip>(?i:(?:[0-9a-f]{0,4}:){2,}[0-9a-f:.]*(?:%[a-z0-9_.-]+)?|(?:[0-9]{1,3}\.){3}[0-9]{1,3}))` +
		`|(?P<query>\?[^\s<>"']+)` +
		`|(?P<token>(?i:bearer\s+[^\s,;"']+)|eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|[A-Za-z0-9+/_-]{20,}={0,2})` +
		`|(?P<number>[+-]?(?:\p{Nd}+(?:[.,]\p{Nd}+)?|[.,]\p{Nd}+)(?:[eE][+-]?\p{Nd}+)?)`,
)

func maskText(value string) string {
	switch value {
	case "", "context deadline exceeded", "Internal Server Error", "Service Unavailable", "Bad Gateway", "Gateway Timeout",
		unexpectedUnavailableMessage:
		return value
	}
	// Bound the scan and emit only fixed markers. No part of an unrecognized
	// fragment is written even when the input ends in the middle of a value.
	value = value[:min(len(value), 4096)]
	var result strings.Builder
	end := 0
	appendMarker := func(name string) {
		if result.Len()+len(name)+3 <= maxText {
			if result.Len() > 0 {
				result.WriteByte(' ')
			}
			result.WriteByte('[')
			result.WriteString(name)
			result.WriteByte(']')
		}
	}
	names := textPatterns.SubexpNames()
	for _, match := range textPatterns.FindAllStringSubmatchIndex(value, maxText) {
		if strings.TrimSpace(value[end:match[0]]) != "" {
			appendMarker("redacted")
		}
		if match[2] >= 0 {
			appendMarker(value[match[2]+1 : match[3]-1])
		} else {
			for group := 2; group < len(names); group++ {
				if match[group*2] >= 0 {
					appendMarker(names[group])
					break
				}
			}
		}
		end = match[1]
	}
	if strings.TrimSpace(value[end:]) != "" {
		appendMarker("redacted")
	}
	return result.String()
}

// Rebuild the payload from the allowed fields. This also discards any raw
// values already serialized inside the SDK and its optional envelope metadata.
func scrubEvent(event *sentry.Event) *sentry.Event {
	tags := scrubTags(event.Tags)
	message := maskText(event.Message)
	// Only the fixed startup diagnostic may carry an operator's deploy label.
	if label := event.Tags["test_label"]; event.Type == "" && event.Message == testEventMessage && releaseName.MatchString(label) {
		message = testEventMessage
		tags["test_label"] = label
	}
	route := routeTag(tags["route"])
	clean := &sentry.Event{
		Environment: event.Environment, EventID: event.EventID, Level: event.Level,
		Message: message, Platform: event.Platform, Release: event.Release,
		Sdk: event.Sdk, ServerName: event.ServerName, Timestamp: event.Timestamp,
		Tags: tags, Contexts: scrubContexts(event.Contexts), Transaction: route,
		Type: event.Type, StartTime: event.StartTime,
	}
	if event.Type == "transaction" {
		clean.TransactionInfo = &sentry.TransactionInfo{Source: sentry.SourceRoute}
		if code, err := strconv.Atoi(tags["status"]); err == nil {
			if trace := clean.Contexts["trace"]; trace != nil {
				trace["status"] = sentry.HTTPtoSpanStatus(code).String()
			}
		}
	}
	for _, ex := range event.Exception {
		clean.Exception = append(clean.Exception, sentry.Exception{
			Type: ex.Type, Value: maskText(ex.Value), Stacktrace: scrubStack(ex.Stacktrace),
		})
	}
	for _, thread := range event.Threads {
		clean.Threads = append(clean.Threads, sentry.Thread{
			Stacktrace: scrubStack(thread.Stacktrace), Crashed: thread.Crashed, Current: thread.Current,
		})
	}
	for _, crumb := range event.Breadcrumbs {
		if crumb != nil {
			clean.Breadcrumbs = append(clean.Breadcrumbs, scrubBreadcrumb(crumb, nil))
		}
	}
	for _, span := range event.Spans {
		if span != nil {
			tags := scrubTags(span.Tags)
			if tags["route"] != route {
				delete(tags, "route")
			}
			clean.Spans = append(clean.Spans, &sentry.Span{
				TraceID: span.TraceID, SpanID: span.SpanID, ParentSpanID: span.ParentSpanID,
				Op: traceOp(span.Op), Status: span.Status, Description: maskText(span.Description),
				StartTime: span.StartTime, EndTime: span.EndTime, Tags: tags,
			})
		}
	}
	return clean
}

func scrubStack(stack *sentry.Stacktrace) *sentry.Stacktrace {
	if stack == nil {
		return nil
	}
	clean := &sentry.Stacktrace{Frames: make([]sentry.Frame, 0, len(stack.Frames))}
	for _, frame := range stack.Frames {
		file := frame.Filename
		if file != "" {
			file = filepath.Base(file)
		}
		clean.Frames = append(clean.Frames, sentry.Frame{
			Function: frame.Function, Module: frame.Module, Filename: file, Lineno: frame.Lineno, InApp: frame.InApp,
		})
	}
	return clean
}

func scrubBreadcrumb(crumb *sentry.Breadcrumb, _ *sentry.BreadcrumbHint) *sentry.Breadcrumb {
	return &sentry.Breadcrumb{
		Type: crumb.Type, Category: crumb.Category, Level: crumb.Level,
		Timestamp: crumb.Timestamp, Message: maskText(crumb.Message),
	}
}

// These are code-owned ServeMux patterns, including the dot in Pub/Sub routes.
// Methodless fallbacks and redirects are grouped as unmatched.
var routePattern = regexp.MustCompile(`^/(?:[A-Za-z0-9_.-]+|\{[a-zA-Z_][a-zA-Z0-9_]*\}|/)+$`)

func routeTag(route string) string {
	method, path, ok := strings.Cut(route, " ")
	if ok && methodTag(method) != "" && routePattern.MatchString(path) {
		return route
	}
	return "unmatched"
}

func methodTag(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	}
	return ""
}

func scrubTags(tags map[string]string) map[string]string {
	clean := make(map[string]string, 4)
	switch service := tags["service"]; service {
	case "api", "ingest", "scoring", "notify":
		clean["service"] = service
	}
	if route, ok := tags["route"]; ok {
		clean["route"] = routeTag(route)
	}
	if method := methodTag(tags["method"]); method != "" {
		clean["method"] = method
	}
	if status, err := strconv.Atoi(tags["status"]); err == nil && status >= 100 && status < 600 {
		clean["status"] = strconv.Itoa(status)
	}
	return clean
}

var (
	goVersion = regexp.MustCompile(`^go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:(?:beta|rc)[0-9]+)?$`)
	traceID   = regexp.MustCompile(`^[a-f0-9]{32}$`)
	spanID    = regexp.MustCompile(`^[a-f0-9]{16}$`)
)

func scrubContexts(contexts map[string]sentry.Context) map[string]sentry.Context {
	clean := make(map[string]sentry.Context, 3)
	if runtime := contexts["runtime"]; runtime["name"] == "go" {
		c := sentry.Context{"name": "go"}
		if version, ok := runtime["version"].(string); ok && goVersion.MatchString(version) {
			c["version"] = version
		}
		clean["runtime"] = c
	}
	if name, ok := contexts["os"]["name"].(string); ok {
		switch strings.ToLower(name) {
		case "linux", "darwin", "windows", "freebsd":
			clean["os"] = sentry.Context{"name": name}
		}
	}
	if trace := contexts["trace"]; trace != nil {
		c := make(sentry.Context, 5)
		for key, shape := range map[string]*regexp.Regexp{"trace_id": traceID, "span_id": spanID, "parent_span_id": spanID} {
			if id := traceIdentity(trace[key]); shape.MatchString(id) {
				c[key] = id
			}
		}
		if op, ok := trace["op"].(string); ok && traceOp(op) != "" {
			c["op"] = op
		}
		switch status := trace["status"].(type) {
		case sentry.SpanStatus:
			c["status"] = status.String()
		case string:
			switch status {
			case "ok", "cancelled", "unknown", "invalid_argument", "deadline_exceeded", "not_found",
				"already_exists", "permission_denied", "resource_exhausted", "failed_precondition",
				"aborted", "out_of_range", "unimplemented", "internal_error", "unavailable",
				"data_loss", "unauthenticated":
				c["status"] = status
			}
		}
		clean["trace"] = c
	}
	return clean
}

func traceIdentity(value any) string {
	switch id := value.(type) {
	case sentry.TraceID:
		return id.String()
	case sentry.SpanID:
		return id.String()
	case string:
		return id
	}
	return ""
}

func traceOp(op string) string {
	switch op {
	case "http.server", "http.client", "db", "db.query":
		return op
	}
	return ""
}
