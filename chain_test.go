package httpchain_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gokern/httpchain"
)

func TestWrap_FirstMiddlewareRunsOutermost(t *testing.T) {
	t.Parallel()

	var trail []string

	mark := func(name string) httpchain.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trail = append(trail, name+" in")

				next.ServeHTTP(w, r)

				trail = append(trail, name+" out")
			})
		}
	}

	handler := httpchain.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		trail = append(trail, "handler")
	}), mark("first"), mark("second"))

	handler.ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil),
	)

	assert.Equal(t, []string{"first in", "second in", "handler", "second out", "first out"}, trail)
}

func TestWrap_NoMiddlewareReturnsTheHandler(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	httpchain.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, "ok", strings.TrimSpace(rec.Body.String()))
}
