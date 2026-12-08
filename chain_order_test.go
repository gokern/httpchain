package httpchain_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/gokern/httpchain"
)

// The documented chain, assembled in its documented order. A panic below it is
// answered by the barrier, logged once with the final status, and reported
// once; an over-limit request is refused by admission and still logged.
func TestChain_DocumentedOrder(t *testing.T) { //nolint:funlen // one assembled scenario
	t.Parallel()

	var (
		logs     bytes.Buffer
		reported report
	)

	body, err := httpchain.BodyLimit(1 << 10)
	require.NoError(t, err)

	admission, err := httpchain.Admission(
		1,
		noop.NewMeterProvider().Meter("test"),
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		),
	)
	require.NoError(t, err)

	budget, err := httpchain.Budget(1000000000)
	require.NoError(t, err)

	recovery, err := httpchain.Recovery(reported.fn, respondProblem)
	require.NoError(t, err)

	release := make(chan struct{})
	entered := make(chan struct{})

	handler := httpchain.Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			entered <- struct{}{}

			<-release

			return
		}

		panic("boom")
	}),
		httpchain.TraceContext,
		httpchain.IdentityHeaders("Svc", map[string]string{keyVersion: "1"}),
		body,
		httpchain.RequestLogger(zerolog.New(&logs)),
		admission,
		budget,
		recovery,
	)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(
		rec,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/panic", nil),
	)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "1", rec.Header().Get(svcVersion))
	assert.Len(t, reported.errs, 1)
	assert.Equal(t, http.StatusInternalServerError, lastStatus(t, &logs))

	go handler.ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hold", nil),
	)

	<-entered

	logs.Reset()

	refused := httptest.NewRecorder()
	handler.ServeHTTP(
		refused,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/panic", nil),
	)

	assert.Equal(t, http.StatusServiceUnavailable, refused.Code)
	assert.Len(t, reported.errs, 1, "the refused request never reached the barrier")
	assert.Equal(
		t,
		http.StatusServiceUnavailable,
		lastStatus(t, &logs),
		"admission answers through the logger",
	)

	close(release)
}

func lastStatus(t *testing.T, logs *bytes.Buffer) int {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.Len(t, lines, 1, "one access line per request")

	var line struct {
		Status int `json:"status"`
	}

	require.NoError(t, json.Unmarshal([]byte(lines[0]), &line))

	return line.Status
}
