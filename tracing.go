package httpchain

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
)

// withheldErrorText is the exception message [TypeOnlyErrors] records in place
// of an error's text.
const withheldErrorText = "error text withheld"

// statusCodeKey is the span attribute that carries the HTTP response status.
const statusCodeKey = attribute.Key("http.response.status_code")

// TypeOnlyErrors wraps a tracer provider so that the spans of its tracers record
// the type of an error and never its text.
//
// A generated server (ogen, for one) calls Span.RecordError for every request
// it fails to decode, and the text of such an error quotes what the client sent:
// a byte of a secret field, a whole malformed URL with its credentials, an
// unbounded discriminator. The error handler answers the client with fixed text,
// but the span event is written separately and keeps the original. A trace
// backend, and any collector between the process and it, then holds client input.
//
// RecordError on a span from the returned provider writes the standard
// "exception" event with exception.type, derived from the error exactly as the
// OpenTelemetry SDK derives it, and the fixed exception.message
// "error text withheld". Event attributes and the timestamp given as options are
// kept; a stack trace is not recorded. Everything else is passed through
// unchanged: the span status and its description (a caller must keep it fixed),
// attributes, events and links. A nil error records nothing, as in the SDK.
//
// A span whose response was a client error records no exception at all. A
// generated server calls RecordError for every request it refuses, a malformed
// body or an unknown credential among them, and a trace backend turns each
// exception event into an error log record, so a caller's mistake would page
// the service that answered it correctly. The wrapper holds the events until the
// span ends and drops them when the span's http.response.status_code attribute
// is a 4xx; any other status, and a span that never states one, keeps them. The
// status is the one the server already writes, so no middleware has to feed it.
// The span's own status is not touched: a generated server leaves it unset for
// a 4xx and sets Error from 500.
//
// The wrapper also replaces the span stored in the context returned by Start, so
// code that reaches the span through [trace.SpanFromContext] is covered too.
// Pass the wrapped provider wherever the provider is handed to a server, a
// client or a hand-made tracer.
//
//nolint:ireturn // the OpenTelemetry API type is the contract.
func TypeOnlyErrors(
	provider trace.TracerProvider,
) trace.TracerProvider {
	return &typeOnlyProvider{TracerProvider: nil, inner: provider}
}

// The embedded marker interfaces carry no state; they only seal the types
// against the OpenTelemetry API's forward-compatibility rule, so they stay nil.
type typeOnlyProvider struct {
	embedded.TracerProvider

	inner trace.TracerProvider
}

//nolint:ireturn // implements trace.TracerProvider.
func (p *typeOnlyProvider) Tracer(
	name string,
	opts ...trace.TracerOption,
) trace.Tracer {
	return &typeOnlyTracer{Tracer: nil, provider: p, inner: p.inner.Tracer(name, opts...)}
}

type typeOnlyTracer struct {
	embedded.Tracer

	provider *typeOnlyProvider
	inner    trace.Tracer
}

//nolint:ireturn,spancheck // interface method; the caller ends the span it receives.
func (t *typeOnlyTracer) Start(
	ctx context.Context,
	name string,
	opts ...trace.SpanStartOption,
) (context.Context, trace.Span) {
	ctx, span := t.inner.Start(ctx, name, opts...)
	wrapped := &typeOnlySpan{
		Span:     span,
		provider: t.provider,
		mu:       sync.Mutex{},
		status:   0,
		pending:  nil,
	}

	return trace.ContextWithSpan(ctx, wrapped), wrapped
}

type typeOnlySpan struct {
	trace.Span

	provider trace.TracerProvider

	mu      sync.Mutex
	status  int
	pending []pendingException
}

// pendingException is an exception event held until the span ends.
type pendingException struct {
	at    time.Time
	attrs []attribute.KeyValue
}

// TracerProvider returns the wrapping provider, not the wrapped one, so a
// caller that reaches the provider through a span and starts another tracer
// from it stays covered.
//
//nolint:ireturn // implements trace.Span.
func (s *typeOnlySpan) TracerProvider() trace.TracerProvider {
	return s.provider
}

func (s *typeOnlySpan) RecordError(err error, opts ...trace.EventOption) {
	if err == nil || !s.IsRecording() {
		return
	}

	config := trace.NewEventConfig(opts...)
	attrs := append([]attribute.KeyValue{
		attribute.String("exception.type", errorType(err)),
		attribute.String("exception.message", withheldErrorText),
	}, config.Attributes()...)

	stamp := config.Timestamp()
	if stamp.IsZero() {
		stamp = time.Now()
	}

	s.mu.Lock()
	s.pending = append(s.pending, pendingException{at: stamp, attrs: attrs})
	s.mu.Unlock()
}

// SetAttributes passes the attributes on and remembers the response status
// among them, the last one stated.
func (s *typeOnlySpan) SetAttributes(attrs ...attribute.KeyValue) {
	for _, attr := range attrs {
		if attr.Key == statusCodeKey && attr.Value.Type() == attribute.INT64 {
			s.mu.Lock()
			s.status = int(attr.Value.AsInt64())
			s.mu.Unlock()
		}
	}

	s.Span.SetAttributes(attrs...)
}

// End writes the held exceptions unless the span answered a client error, then
// ends the span.
func (s *typeOnlySpan) End(opts ...trace.SpanEndOption) {
	s.mu.Lock()
	pending, status := s.pending, s.status
	s.pending = nil
	s.mu.Unlock()

	if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		for _, event := range pending {
			s.AddEvent(
				"exception",
				trace.WithAttributes(event.attrs...),
				trace.WithTimestamp(event.at),
			)
		}
	}

	s.Span.End(opts...)
}

// errorType names the type of err the way the OpenTelemetry SDK does for
// exception.type: package path and name for a defined type, the type's string
// form otherwise (a pointer, for instance, reads "*pkg.Name").
func errorType(err error) string {
	typ := reflect.TypeOf(err)
	if pkg, name := typ.PkgPath(), typ.Name(); pkg != "" && name != "" {
		return pkg + "." + name
	}

	return typ.String()
}
