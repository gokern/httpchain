package httpchain

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gokern/panics"
)

// AbortConnection is a respond function for [Recovery] that answers a panic by
// aborting the connection instead of writing a body: the client sees a reset
// connection, as net/http itself would give it, after the panic was reported.
func AbortConnection(context.Context, http.ResponseWriter) {
	panic(http.ErrAbortHandler)
}

// Recovery is the panic barrier. A panic in the handler below it is reported
// once through report, as an error carrying the panic value and its stack
// (read it back with [panics.As]), and then answered through respond.
//
// The report context is the request's, minus its cancellation, so a client
// that already left does not stop the report. A report function that panics
// does not replace the answer.
//
// If the response is already committed (a final status or a body byte has
// gone out), a second body cannot be written: respond is not called and the
// connection is aborted instead. A panic with [http.ErrAbortHandler] is
// net/http's own way to abort and passes through unreported. A panic in a
// goroutine the handler started is out of reach of any middleware.
//
// A nil report or respond is [ErrInvalidConfig].
func Recovery(
	report func(ctx context.Context, err error),
	respond func(ctx context.Context, w http.ResponseWriter),
) (Middleware, error) {
	if report == nil || respond == nil {
		return nil, fmt.Errorf(
			"%w: recovery needs a reporter and a respond function",
			ErrInvalidConfig,
		)
	}

	barrier := func(recorder *ResponseRecorder, r *http.Request) {
		recovered := recover()
		if recovered == nil {
			return
		}

		//nolint:errorlint,err113 // net/http's contract is identity comparison on this panic value
		if recovered == http.ErrAbortHandler {
			panic(recovered)
		}

		// Captured here, while the panic is still unwinding.
		failure := panics.Recover(recovered)
		reportSafely(
			context.WithoutCancel(r.Context()),
			report,
			fmt.Errorf("HTTP %s: %w", r.Method, failure),
		)

		if recorder.Committed() {
			panic(http.ErrAbortHandler)
		}

		respond(r.Context(), recorder)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			recorder := NewResponseRecorder(w)

			// recover only works when the deferred call is the function that
			// calls it, so the barrier is deferred directly.
			defer barrier(recorder, r)

			next.ServeHTTP(recorder, r)
		})
	}, nil
}

// reportSafely keeps a failing reporter from replacing the response.
func reportSafely(ctx context.Context, report func(context.Context, error), err error) {
	defer func() { _ = recover() }()

	report(ctx, err)
}
