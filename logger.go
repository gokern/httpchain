package httpchain

import (
	"net/http"
	"time"

	"github.com/rs/zerolog"
)

// RequestLogger writes one access line per request after the rest of the chain
// has returned: method, path, the first final status, the bytes written and
// the duration. A handler that wrote nothing is logged as 200, which is what
// net/http sends for it.
//
// Every line is Info, whatever the status. The access line is a record, not an
// alert: a failure is reported once, where it stops, not again here.
//
// The event carries the request context ([zerolog.Event.Ctx]), so a hook
// installed on logger can add the trace identifiers. The field names are not
// stable before v1.
//
// A request that ends by aborting the connection (a panic with
// [http.ErrAbortHandler]) writes no line.
func RequestLogger(logger zerolog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			recorder := NewResponseRecorder(w)

			next.ServeHTTP(recorder, r)

			status := recorder.Status()
			if status == 0 {
				status = http.StatusOK
			}

			logger.Info().
				Ctx(r.Context()).
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Int("status", status).
				Int64("bytes", recorder.Bytes()).
				Dur("duration", time.Since(start)).
				Send()
		})
	}
}
