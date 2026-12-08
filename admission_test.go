package httpchain_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/gokern/httpchain"
)

func newRequest(t *testing.T, method string) *http.Request {
	t.Helper()

	return httptest.NewRequestWithContext(t.Context(), method, "/", nil)
}

func refusal() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Refused", "yes")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
}

func TestAdmission_RejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()

	meter := noop.NewMeterProvider().Meter("test")

	tests := []struct {
		name   string
		limit  int
		meter  metric.Meter
		refuse http.Handler
	}{
		{name: "zero limit", limit: 0, meter: meter, refuse: refusal()},
		{name: "negative limit", limit: -1, meter: meter, refuse: refusal()},
		{name: "nil meter", limit: 1, meter: nil, refuse: refusal()},
		{name: "nil refusal", limit: 1, meter: meter, refuse: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mw, err := httpchain.Admission(tt.limit, tt.meter, tt.refuse)

			require.ErrorIs(t, err, httpchain.ErrInvalidConfig)
			assert.Nil(t, mw)
		})
	}
}

// collect returns the sum of a metric's data points whose attributes include want.
func collect(t *testing.T, reader *sdkmetric.ManualReader, name string, want attribute.Set) int64 {
	t.Helper()

	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))

	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}

			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok, "%s is a sum", name)

			for _, point := range sum.DataPoints {
				if point.Attributes.Equals(&want) {
					return point.Value
				}
			}
		}
	}

	return 0
}

func labelSet(method, scheme string) attribute.Set {
	return attribute.NewSet(
		attribute.String("http.request.method", method),
		attribute.String("url.scheme", scheme),
	)
}

func TestAdmission_RefusesWhatDoesNotFitAndCounts(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")

	mw, err := httpchain.Admission(1, meter, refusal())
	require.NoError(t, err)

	entered := make(chan struct{})
	release := make(chan struct{})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}

		<-release

		w.WriteHeader(http.StatusNoContent)
	}))

	done := make(chan *httptest.ResponseRecorder)

	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, newRequest(t, http.MethodGet))

		done <- rec
	}()

	<-entered

	assert.EqualValues(
		t,
		1,
		collect(t, reader, "http.server.active_requests", labelSet("GET", "http")),
	)

	// The slot is taken: the second request is refused, and never reaches the handler.
	refused := httptest.NewRecorder()
	handler.ServeHTTP(refused, newRequest(t, "BREW"))

	assert.Equal(t, http.StatusServiceUnavailable, refused.Code)
	assert.Equal(t, "yes", refused.Header().Get("X-Refused"))
	assert.EqualValues(
		t,
		1,
		collect(t, reader, "http.server.shed_requests", labelSet("_OTHER", "http")),
		"a method outside the standard set is _OTHER",
	)

	close(release)

	admitted := <-done

	assert.Equal(t, http.StatusNoContent, admitted.Code)
	assert.Zero(t, collect(t, reader, "http.server.active_requests", labelSet("GET", "http")))

	// The slot is free again.
	go func() { <-entered }()

	handler.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet))
}

func TestAdmission_SchemeFollowsTLS(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")

	mw, err := httpchain.Admission(1, meter, refusal())
	require.NoError(t, err)

	block := make(chan struct{})
	entered := make(chan struct{})
	handler := mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		entered <- struct{}{}

		<-block
	}))

	go handler.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet))

	<-entered

	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"https://example.com/",
		nil,
	)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	assert.EqualValues(
		t,
		1,
		collect(t, reader, "http.server.shed_requests", labelSet("POST", "https")),
	)

	close(block)
}
