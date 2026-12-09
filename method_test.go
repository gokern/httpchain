package httpchain_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gokern/httpchain"
)

func TestKnownMethod(t *testing.T) {
	t.Parallel()

	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace,
	} {
		assert.Equal(t, method, httpchain.KnownMethod(method), method)
	}

	for _, method := range []string{"", "BREW", "get", "PROPFIND", "GET ", "G\nET"} {
		assert.Equal(t, "_OTHER", httpchain.KnownMethod(method), "%q", method)
	}
}

func ExampleKnownMethod() {
	fmt.Println(httpchain.KnownMethod("POST"), httpchain.KnownMethod("BREW"))
	// Output: POST _OTHER
}
