package httpchain_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gokern/httpchain"
)

const (
	keyVersion = "Version"
	svcVersion = "Svc-Version"
)

func serve(t *testing.T, mw httpchain.Middleware) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	return rec
}

func TestIdentityHeaders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prefix  string
		headers map[string]string
		want    map[string]string
	}{
		{
			name:    "prefix is joined with a dash",
			prefix:  "Svc",
			headers: map[string]string{keyVersion: "1.2.3", "Module": "worker"},
			want:    map[string]string{svcVersion: "1.2.3", "Svc-Module": "worker"},
		},
		{
			name:    "a trailing dash on the prefix is ignored",
			prefix:  "Svc-",
			headers: map[string]string{keyVersion: "1"},
			want:    map[string]string{svcVersion: "1"},
		},
		{
			name:    "a key that already carries the prefix passes through",
			prefix:  "shop-admin",
			headers: map[string]string{"shop-admin-Version": "2"},
			want:    map[string]string{"Shop-Admin-Version": "2"},
		},
		{
			name:    "prefix match ignores case",
			prefix:  "Svc",
			headers: map[string]string{"SVC-Version": "3"},
			want:    map[string]string{svcVersion: "3"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := serve(t, httpchain.IdentityHeaders(tt.prefix, tt.headers))

			for name, value := range tt.want {
				assert.Equal(t, value, rec.Header().Get(name), name)
			}

			assert.Len(t, rec.Header(), len(tt.want))
		})
	}
}

func TestIdentityHeaders_CopiesTheMap(t *testing.T) {
	t.Parallel()

	headers := map[string]string{keyVersion: "1"}
	mw := httpchain.IdentityHeaders("Svc", headers)
	headers[keyVersion] = "2"
	headers["Extra"] = "x"

	rec := serve(t, mw)

	assert.Equal(t, "1", rec.Header().Get(svcVersion))
	assert.Empty(t, rec.Header().Get("Svc-Extra"))
}
