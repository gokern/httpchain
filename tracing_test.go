package httpchain_test

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/gokern/httpchain"
)

const sentinel = "SECRETPASS-4711"

func recordingProvider() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	recorder := tracetest.NewSpanRecorder()

	return sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)), recorder
}

func exceptionEvent(t *testing.T, recorder *tracetest.SpanRecorder) map[string]string {
	t.Helper()

	spans := recorder.Ended()
	require.Len(t, spans, 1)
	require.Len(t, spans[0].Events(), 1)

	event := spans[0].Events()[0]
	require.Equal(t, "exception", event.Name)

	got := map[string]string{}
	for _, attr := range event.Attributes {
		got[string(attr.Key)] = attr.Value.String()
	}

	return got
}

func TestTypeOnlyErrors_RecordsTheTypeAndWithholdsTheText(t *testing.T) {
	t.Parallel()

	urlErr := &url.Error{
		Op:  "parse",
		URL: "https://user:" + sentinel + "@h/",
		Err: errors.New("bad"),
	}

	bareProvider, bare := recordingProvider()
	_, bareSpan := bareProvider.Tracer("t").Start(t.Context(), "op")
	bareSpan.RecordError(urlErr)
	bareSpan.End()

	provider, recorder := recordingProvider()
	_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")
	span.RecordError(urlErr)
	span.End()

	plain, wrapped := exceptionEvent(t, bare), exceptionEvent(t, recorder)

	assert.Contains(
		t,
		plain["exception.message"],
		sentinel,
		"the unwrapped provider records the text",
	)
	assert.Equal(
		t,
		plain["exception.type"],
		wrapped["exception.type"],
		"the collector keys on exception.type",
	)
	assert.Equal(t, "*url.Error", wrapped["exception.type"])
	assert.Equal(t, "error text withheld", wrapped["exception.message"])

	for key, value := range wrapped {
		assert.NotContains(t, value, sentinel, key)
	}
}

func TestTypeOnlyErrors_TypeNamesMatchTheSDK(t *testing.T) {
	t.Parallel()

	for _, err := range []error{
		io.EOF,
		fmt.Errorf("wrapped: %w", io.EOF),
		namedError("x"),
	} {
		plainProvider, plainRecorder := recordingProvider()
		_, plainSpan := plainProvider.Tracer("t").Start(t.Context(), "op")
		plainSpan.RecordError(err)
		plainSpan.End()

		provider, recorder := recordingProvider()
		_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")
		span.RecordError(err)
		span.End()

		assert.Equal(
			t,
			exceptionEvent(t, plainRecorder)["exception.type"],
			exceptionEvent(t, recorder)["exception.type"],
			"%T",
			err,
		)
	}
}

type namedError string

func (e namedError) Error() string { return string(e) }

func TestTypeOnlyErrors_PassesTheRestThrough(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	ctx, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

	span.SetAttributes(attribute.String("k", "v"))
	span.SetStatus(codes.Error, "DecodeRequest")
	span.RecordError(nil)
	span.RecordError(errors.New(sentinel), trace.WithAttributes(attribute.String("extra", "1")))

	// The span in the context is covered as well as the one Start returned.
	trace.SpanFromContext(ctx).RecordError(errors.New(sentinel))
	span.End()

	spans := recorder.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, codes.Error, spans[0].Status().Code)
	assert.Equal(t, "DecodeRequest", spans[0].Status().Description)
	assert.Contains(t, spans[0].Attributes(), attribute.String("k", "v"))
	require.Len(t, spans[0].Events(), 2, "a nil error records nothing")
	assert.Contains(t, spans[0].Events()[0].Attributes, attribute.String("extra", "1"))

	for _, event := range spans[0].Events() {
		for _, attr := range event.Attributes {
			assert.NotContains(t, attr.Value.String(), sentinel)
		}
	}

	assert.True(t, strings.HasPrefix(spans[0].Name(), "op"))
}

func TestTypeOnlyErrors_ChildSpansKeepTheirParent(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	tracer := httpchain.TypeOnlyErrors(provider).Tracer("t")

	ctx, parent := tracer.Start(t.Context(), "parent")
	_, child := tracer.Start(ctx, "child")
	child.End()
	parent.End()

	spans := recorder.Ended()
	require.Len(t, spans, 2)

	assert.Equal(t, spans[1].SpanContext().SpanID(), spans[0].Parent().SpanID())
}

func TestTypeOnlyErrors_SpanProviderIsTheWrappedOne(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

	_, other := span.TracerProvider().Tracer("t2").Start(t.Context(), "other")
	other.RecordError(errors.New(sentinel))
	other.End()
	span.End()

	for _, ended := range recorder.Ended() {
		for _, event := range ended.Events() {
			for _, attr := range event.Attributes {
				assert.NotContains(t, attr.Value.String(), sentinel)
			}
		}
	}

	require.Len(t, recorder.Ended(), 2)
}

func TestTypeOnlyErrors_ClientErrorsRecordNoException(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name   string
		status int
		kept   bool
	}{
		{"bad request", 400, false},
		{"unauthorized", 401, false},
		{"not found", 404, false},
		{"unprocessable", 422, false},
		{"last client status", 499, false},
		{"server error", 500, true},
		{"service unavailable", 503, true},
		{"success", 200, true},
		{"no status written", 0, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			provider, recorder := recordingProvider()
			_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

			span.RecordError(errors.New(sentinel))

			if scenario.status != 0 {
				span.SetAttributes(attribute.Int("http.response.status_code", scenario.status))
			}

			span.End()

			spans := recorder.Ended()
			require.Len(t, spans, 1)

			if scenario.kept {
				assert.Len(t, spans[0].Events(), 1)
			} else {
				assert.Empty(t, spans[0].Events(), "a client error is not an exception")
			}

			assert.Equal(t, codes.Unset, spans[0].Status().Code)
		})
	}
}

func TestTypeOnlyErrors_ClientErrorKeepsOtherEventsAndStatus(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

	span.AddEvent("custom")
	span.RecordError(errors.New(sentinel))
	span.SetStatus(codes.Error, "kept")
	span.SetAttributes(attribute.Int("http.response.status_code", 400))
	span.End()

	spans := recorder.Ended()
	require.Len(t, spans, 1)
	require.Len(t, spans[0].Events(), 1)
	assert.Equal(t, "custom", spans[0].Events()[0].Name)
	assert.Equal(
		t,
		codes.Error,
		spans[0].Status().Code,
		"the span's own status is the caller's to set",
	)
}

func TestTypeOnlyErrors_LastStatedStatusDecides(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

	span.RecordError(errors.New(sentinel))
	span.SetAttributes(attribute.Int("http.response.status_code", 404))
	span.SetAttributes(attribute.Int("http.response.status_code", 500))
	span.End()

	require.Len(t, recorder.Ended()[0].Events(), 1)
}

func TestTypeOnlyErrors_HeldExceptionKeepsItsTime(t *testing.T) {
	t.Parallel()

	provider, recorder := recordingProvider()
	_, span := httpchain.TypeOnlyErrors(provider).Tracer("t").Start(t.Context(), "op")

	before := time.Now()

	span.RecordError(errors.New(sentinel))

	recorded := time.Now()

	time.Sleep(5 * time.Millisecond)
	span.End()

	events := recorder.Ended()[0].Events()
	require.Len(t, events, 1)
	assert.False(t, events[0].Time.Before(before))
	assert.False(
		t,
		events[0].Time.After(recorded),
		"the event carries the time of the failure, not of the span's end",
	)
}
