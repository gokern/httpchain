package httpchain_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gokern/httpchain"
)

func TestResponseRecorder_StatusRules(t *testing.T) { //nolint:funlen // one table of cases
	t.Parallel()

	tests := []struct {
		name          string
		act           func(w http.ResponseWriter)
		wantStatus    int
		wantBytes     int64
		wantCommitted bool
	}{
		{name: "nothing written", act: func(http.ResponseWriter) {}},
		{
			name:          "explicit status",
			act:           func(w http.ResponseWriter) { w.WriteHeader(http.StatusTeapot) },
			wantStatus:    http.StatusTeapot,
			wantCommitted: true,
		},
		{
			name:          "implicit 200 on first write",
			act:           func(w http.ResponseWriter) { _, _ = w.Write([]byte("abc")) },
			wantStatus:    http.StatusOK,
			wantBytes:     3,
			wantCommitted: true,
		},
		{
			name: "informational status is not the status",
			act: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusEarlyHints)
				w.WriteHeader(http.StatusCreated)
			},
			wantStatus:    http.StatusCreated,
			wantCommitted: true,
		},
		{
			name:          "an informational status alone does not commit",
			act:           func(w http.ResponseWriter) { w.WriteHeader(http.StatusEarlyHints) },
			wantStatus:    0,
			wantCommitted: false,
		},
		{
			name: "the first final status wins",
			act: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusAccepted)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus:    http.StatusAccepted,
			wantCommitted: true,
		},
		{
			name: "status then body",
			act: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte("ab"))
				_, _ = w.Write([]byte("cd"))
			},
			wantStatus:    http.StatusBadRequest,
			wantBytes:     4,
			wantCommitted: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := httpchain.NewResponseRecorder(httptest.NewRecorder())
			tt.act(recorder)

			assert.Equal(t, tt.wantStatus, recorder.Status())
			assert.Equal(t, tt.wantBytes, recorder.Bytes())
			assert.Equal(t, tt.wantCommitted, recorder.Committed())
		})
	}
}

func TestResponseRecorder_SwitchingProtocolsIsFinal(t *testing.T) {
	t.Parallel()

	recorder := httpchain.NewResponseRecorder(httptest.NewRecorder())
	recorder.WriteHeader(http.StatusSwitchingProtocols)

	assert.Equal(t, http.StatusSwitchingProtocols, recorder.Status())
	assert.True(t, recorder.Committed())
}

func TestResponseRecorder_ControllerFlushCommits(t *testing.T) {
	t.Parallel()

	inner := httptest.NewRecorder()
	recorder := httpchain.NewResponseRecorder(inner)

	require.NoError(t, http.NewResponseController(recorder).Flush())

	assert.True(t, inner.Flushed, "the flush reaches the underlying writer")
	assert.True(t, recorder.Committed(), "a flush sends the header, so the response is committed")
	assert.Equal(t, http.StatusOK, recorder.Status())
}

func TestResponseRecorder_UnwrapReachesTheWriter(t *testing.T) {
	t.Parallel()

	inner := httptest.NewRecorder()

	assert.Same(t, inner, httpchain.NewResponseRecorder(inner).Unwrap())
}
