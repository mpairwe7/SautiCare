package logging

import (
	"context"
	"log/slog"
)

type ctxKey int

const (
	traceIDKey ctxKey = iota
	spanIDKey
	requestIDKey
)

// WithIDs stores W3C trace identifiers and a request correlation ID on ctx.
// Values must be opaque hex; callers must not put phone numbers or names here.
func WithIDs(ctx context.Context, traceID, spanID, requestID string) context.Context {
	ctx = context.WithValue(ctx, traceIDKey, traceID)
	ctx = context.WithValue(ctx, spanIDKey, spanID)
	return context.WithValue(ctx, requestIDKey, requestID)
}

// TraceID returns the W3C trace identifier, or "".
func TraceID(ctx context.Context) string { return stringFrom(ctx, traceIDKey) }

// SpanID returns the W3C span identifier, or "".
func SpanID(ctx context.Context) string { return stringFrom(ctx, spanIDKey) }

// RequestID returns the request correlation identifier, or "".
func RequestID(ctx context.Context) string { return stringFrom(ctx, requestIDKey) }

func stringFrom(ctx context.Context, k ctxKey) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(k).(string)
	return s
}

// contextHandler copies correlation IDs from context onto every record.
type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := TraceID(ctx); id != "" {
		r.AddAttrs(slog.String("trace_id", id))
	}
	if id := SpanID(ctx); id != "" {
		r.AddAttrs(slog.String("span_id", id))
	}
	if id := RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
