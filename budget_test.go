package httpchain_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gokern/httpchain"
)

func TestBudget_SetsTheDeadline(t *testing.T) {
	t.Parallel()

	mw, err := httpchain.Budget(time.Minute)
	require.NoError(t, err)

	var deadline time.Time

	before := time.Now()

	mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		deadline, _ = r.Context().Deadline()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.WithinDuration(t, before.Add(time.Minute), deadline, 5*time.Second)
}

func TestBudget_NeverExtendsAnEarlierDeadline(t *testing.T) {
	t.Parallel()

	mw, err := httpchain.Budget(time.Hour)
	require.NoError(t, err)

	parent, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	want, _ := parent.Deadline()

	var got time.Time

	req := httptest.NewRequestWithContext(parent, http.MethodGet, "/", nil)

	mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = r.Context().Deadline()
	})).ServeHTTP(httptest.NewRecorder(), req)

	assert.Equal(t, want, got)
}

func TestBudget_ExpiryIsVisibleToTheHandler(t *testing.T) {
	t.Parallel()

	mw, err := httpchain.Budget(10 * time.Millisecond)
	require.NoError(t, err)

	var cause error

	mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()

		cause = r.Context().Err()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	require.ErrorIs(t, cause, context.DeadlineExceeded)
}

func TestBudget_RejectsANonPositiveDuration(t *testing.T) {
	t.Parallel()

	for _, d := range []time.Duration{0, -time.Second} {
		mw, err := httpchain.Budget(d)

		require.ErrorIs(t, err, httpchain.ErrInvalidConfig)
		assert.Nil(t, mw)
	}
}
