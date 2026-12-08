package httpchain_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/gokern/httpchain"
)

func get(target string) (*httptest.ResponseRecorder, *http.Request) {
	return httptest.NewRecorder(), httptest.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		target,
		nil,
	)
}

func ExampleWrap() {
	mark := func(name string) httpchain.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Println(name, "in")
				next.ServeHTTP(w, r)
				fmt.Println(name, "out")
			})
		}
	}

	handler := httpchain.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		fmt.Println("handler")
	}), mark("first"), mark("second"))

	handler.ServeHTTP(get("/"))
	// Output:
	// first in
	// second in
	// handler
	// second out
	// first out
}

func ExampleIdentityHeaders() {
	mw := httpchain.IdentityHeaders("Shop", map[string]string{"Version": "1.4.0", "Module": "api"})

	rec, req := get("/")
	mw(http.NotFoundHandler()).ServeHTTP(rec, req)

	fmt.Println(rec.Header().Get("Shop-Version"), rec.Header().Get("Shop-Module"))
	// Output: 1.4.0 api
}

func ExampleBodyLimit() {
	mw, err := httpchain.BodyLimit(8)
	if err != nil {
		panic(err)
	}

	handler := mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		fmt.Println(err)
	}))

	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/",
		strings.NewReader("0123456789"),
	)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	// Output: http: request body too large
}

func ExampleBudget() {
	mw, err := httpchain.Budget(30 * time.Second)
	if err != nil {
		panic(err)
	}

	handler := mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, hasDeadline := r.Context().Deadline()
		fmt.Println("deadline set:", hasDeadline)
	}))

	handler.ServeHTTP(get("/"))
	// Output: deadline set: true
}

func ExampleAdmission() {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	mw, err := httpchain.Admission(64, noop.NewMeterProvider().Meter("shop"), refuse)
	if err != nil {
		panic(err)
	}

	rec, req := get("/")
	mw(http.NotFoundHandler()).ServeHTTP(rec, req)

	fmt.Println(rec.Code)
	// Output: 404
}

func ExampleRecovery() {
	report := func(_ context.Context, r *http.Request, err error) {
		fmt.Println("reported:", r.Method, err != nil)
	}
	respond := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "internal error")
	})

	mw, err := httpchain.Recovery(report, respond)
	if err != nil {
		panic(err)
	}

	rec, req := get("/")
	mw(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }),
	).ServeHTTP(rec, req)

	fmt.Println(rec.Code, rec.Body.String())
	// Output:
	// reported: GET true
	// 500 internal error
}

func ExampleRequestLogger() {
	var out bytes.Buffer

	handler := httpchain.RequestLogger(zerolog.New(&out))(http.NotFoundHandler())
	handler.ServeHTTP(get("/missing"))

	var line struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Status int    `json:"status"`
	}

	err := json.Unmarshal(out.Bytes(), &line)
	if err != nil {
		panic(err)
	}

	fmt.Println(line.Method, line.Path, line.Status)
	// Output: GET /missing 404
}

// The documented chain, outermost first.
func Example() {
	logger := zerolog.New(io.Discard)

	limit, _ := httpchain.BodyLimit(1 << 20)
	admission, _ := httpchain.Admission(
		128,
		noop.NewMeterProvider().Meter("shop"),
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		),
	)
	budget, _ := httpchain.Budget(10 * time.Second)
	recovery, _ := httpchain.Recovery(
		func(context.Context, *http.Request, error) {},
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		),
	)

	mux := http.NewServeMux()
	mux.HandleFunc(
		"/orders",
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "[]") },
	)

	handler := httpchain.Wrap(mux,
		httpchain.TraceContext,
		httpchain.IdentityHeaders("Shop", map[string]string{"Version": "1.4.0"}),
		limit,
		httpchain.RequestLogger(logger),
		admission,
		budget,
		recovery,
	)

	rec, req := get("/orders")
	handler.ServeHTTP(rec, req)

	fmt.Println(rec.Code, rec.Header().Get("Shop-Version"))
	// Output: 200 1.4.0
}
