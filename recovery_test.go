package httpchain_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gokern/panics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gokern/httpchain"
)

type report struct {
	errs []error
	reqs []*http.Request
	ctxs []context.Context
}

func (r *report) fn(ctx context.Context, req *http.Request, err error) {
	r.reqs = append(r.reqs, req)
	r.ctxs = append(r.ctxs, ctx)
	r.errs = append(r.errs, err)
}

func problem(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte("problem"))
}

var respondProblem = http.HandlerFunc(problem) //nolint:gochecknoglobals // a stateless test handler

func TestRecovery_ReportsOnceAndAnswers(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(got.fn, respondProblem)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "problem", rec.Body.String())
	require.Len(t, got.errs, 1)

	caught, ok := panics.As(got.errs[0])
	require.True(t, ok, "the report carries the panic and its stack")
	assert.Equal(t, "boom", caught.Value)
	require.Len(t, got.reqs, 1)
	assert.Equal(t, http.MethodGet, got.reqs[0].Method, "the report gets the request")
}

func TestRecovery_RespondSeesTheRequest(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(
		got.fn,
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Instance", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}),
	)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/things", nil))

	assert.Equal(
		t,
		"/v1/things",
		rec.Header().Get("X-Instance"),
		"the answer can name the request path",
	)
}

func TestRecovery_ReportContextSurvivesCancellation(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(got.fn, respondProblem)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "kept"))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil).WithContext(ctx)

	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		cancel()
		panic("boom")
	})).ServeHTTP(httptest.NewRecorder(), req)

	require.Len(t, got.ctxs, 1)
	require.NoError(t, got.ctxs[0].Err())
	assert.Equal(t, "kept", got.ctxs[0].Value(ctxKey{}))
}

func TestRecovery_AbortHandlerPassesThroughUnreported(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(got.fn, respondProblem)
	require.NoError(t, err)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	})
	assert.Empty(t, got.errs)
}

func TestRecovery_CommittedResponseIsAbortedNotAnswered(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		act  func(w http.ResponseWriter)
	}{
		{name: "status written", act: func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }},
		{
			name: "body written",
			act:  func(w http.ResponseWriter) { _, _ = w.Write([]byte("partial")) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got report

			responded := false
			mw, err := httpchain.Recovery(
				got.fn,
				http.HandlerFunc(func(http.ResponseWriter, *http.Request) { responded = true }),
			)
			require.NoError(t, err)

			assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
				mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					tt.act(w)
					panic("late")
				})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
			})
			assert.False(t, responded, "no second body after the first went out")
			assert.Len(t, got.errs, 1, "the panic is still reported once")
		})
	}
}

func TestRecovery_InformationalStatusDoesNotCommit(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(got.fn, respondProblem)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		panic("boom")
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, "problem", rec.Body.String(), "the early hint did not commit the response")
}

func TestRecovery_ReporterFailureDoesNotReplaceTheAnswer(t *testing.T) {
	t.Parallel()

	mw, err := httpchain.Recovery(
		func(context.Context, *http.Request, error) { panic("reporter down") },
		respondProblem,
	)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, "problem", rec.Body.String())
}

func TestAbortConnection_AnswersAPanicByAborting(t *testing.T) {
	t.Parallel()

	var got report

	mw, err := httpchain.Recovery(got.fn, http.HandlerFunc(httpchain.AbortConnection))
	require.NoError(t, err)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	})
	assert.Len(t, got.errs, 1)
}

func TestRecovery_RejectsMissingParts(t *testing.T) {
	t.Parallel()

	_, err := httpchain.Recovery(nil, respondProblem)
	require.ErrorIs(t, err, httpchain.ErrInvalidConfig)

	_, err = httpchain.Recovery(func(context.Context, *http.Request, error) {}, nil)
	require.ErrorIs(t, err, httpchain.ErrInvalidConfig)

	assert.NotErrorIs(t, err, http.ErrAbortHandler)
}
