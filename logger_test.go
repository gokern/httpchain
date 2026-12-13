package httpchain_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gokern/httpchain"
)

const (
	levelInfo = "info"
	levelWarn = "warn"
)

type ctxKey struct{}

// ctxHook copies a context value into the event, as a trace hook does.
type ctxHook struct{}

func (ctxHook) Run(e *zerolog.Event, _ zerolog.Level, _ string) {
	if value, ok := e.GetCtx().Value(ctxKey{}).(string); ok {
		e.Str("trace_id", value)
	}
}

func accessLine(t *testing.T, handler http.HandlerFunc, req *http.Request) map[string]any {
	t.Helper()

	var out bytes.Buffer

	logger := zerolog.New(&out).Hook(ctxHook{})
	httpchain.RequestLogger(logger)(handler).ServeHTTP(httptest.NewRecorder(), req)

	require.Equal(
		t,
		1,
		strings.Count(out.String(), "\n"),
		"exactly one access line: %s",
		out.String(),
	)

	var line map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &line))

	return line
}

func TestRequestLogger_RecordsTheFinalOutcome(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/things?secret=1", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, "trace-1"))

	line := accessLine(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("short"))
	}, req)

	assert.Equal(t, "info", line["level"])
	assert.Equal(t, http.MethodPost, line["method"])
	assert.Equal(t, "/things", line["path"], "the query string is not logged")
	assert.InDelta(t, float64(http.StatusTeapot), line["status"], 0)
	assert.EqualValues(t, 5, line["bytes"])
	assert.Contains(t, line, "duration")
	assert.Equal(t, httpchain.AccessLineMessage, line["message"], "constant text groups the lines")
	assert.Equal(t, "trace-1", line["trace_id"], "the hook sees the request context")
}

func TestRequestLogger_DefaultLevelPolicy(t *testing.T) {
	t.Parallel()

	for status, want := range map[int]string{
		http.StatusOK:                  levelInfo,
		http.StatusNotFound:            levelInfo,
		http.StatusTooManyRequests:     levelInfo,
		499:                            levelInfo,
		http.StatusInternalServerError: levelWarn,
		http.StatusServiceUnavailable:  levelWarn,
		599:                            levelWarn,
	} {
		line := accessLine(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

		assert.Equal(t, want, line["level"], "status %d", status)
		assert.InDelta(t, float64(status), line["status"], 0)
	}
}

func TestRequestLogger_DurationIsMilliseconds(t *testing.T) {
	t.Parallel()

	line := accessLine(t, func(http.ResponseWriter, *http.Request) {
		time.Sleep(25 * time.Millisecond)
	}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	duration, ok := line["duration"].(float64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, duration, 25.0, "milliseconds: seconds would read 0.025")
	assert.Less(t, duration, 5000.0)
}

func TestRequestLogger_MethodIsFromTheKnownSet(t *testing.T) {
	t.Parallel()

	line := accessLine(
		t,
		func(http.ResponseWriter, *http.Request) {},
		httptest.NewRequestWithContext(t.Context(), "PWN-"+strings.Repeat("x", 40), "/", nil),
	)

	assert.Equal(t, "_OTHER", line["method"])
}

func TestRequestLogger_WithLevelChoosesPerStatus(t *testing.T) {
	t.Parallel()

	level := httpchain.WithLevel(func(status int) zerolog.Level {
		if status >= http.StatusInternalServerError {
			return zerolog.ErrorLevel
		}

		return zerolog.InfoLevel
	})

	for status, want := range map[int]string{http.StatusNoContent: "info", http.StatusBadGateway: "error"} {
		var out bytes.Buffer

		handler := httpchain.RequestLogger(zerolog.New(&out), level)(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		handler.ServeHTTP(
			httptest.NewRecorder(),
			httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil),
		)

		var line map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &line))
		assert.Equal(t, want, line["level"], "status %d", status)
	}
}

func TestRequestLogger_WithLevelSeesTheImplicit200AndNilKeepsTheDefault(t *testing.T) {
	t.Parallel()

	var seen int

	var out bytes.Buffer

	handler := httpchain.RequestLogger(
		zerolog.New(&out),
		httpchain.WithLevel(nil),
		httpchain.WithLevel(
			func(status int) zerolog.Level {
				seen = status

				return zerolog.WarnLevel
			}),
		httpchain.WithLevel(nil),
	)(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	)
	handler.ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil),
	)

	assert.Equal(t, http.StatusOK, seen)
	assert.Contains(t, out.String(), `"level":"warn"`)
}

func TestRequestLogger_RecordsWhatArrivedNotWhatTheHandlerRewrote(t *testing.T) {
	t.Parallel()

	line := accessLine(t, func(_ http.ResponseWriter, r *http.Request) {
		r.Method = http.MethodDelete
		r.URL.Path = "/rewritten"
	}, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/original", nil))

	assert.Equal(t, http.MethodPost, line["method"])
	assert.Equal(t, "/original", line["path"])
}

func TestRequestLogger_SilentHandlerIsLoggedAs200(t *testing.T) {
	t.Parallel()

	line := accessLine(
		t,
		func(http.ResponseWriter, *http.Request) {},
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil),
	)

	assert.InDelta(t, float64(http.StatusOK), line["status"], 0)
	assert.Zero(t, line["bytes"])
}
