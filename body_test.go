package httpchain_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gokern/httpchain"
)

func TestBodyLimit(t *testing.T) {
	t.Parallel()

	mw, err := httpchain.BodyLimit(4)
	require.NoError(t, err)

	read := func(body string) error {
		var got error

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/",
			strings.NewReader(body),
		)

		mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, err := io.ReadAll(r.Body)
			if err != nil {
				got = fmt.Errorf("read body: %w", err)
			}
		})).ServeHTTP(httptest.NewRecorder(), req)

		return got
	}

	require.NoError(t, read("1234"), "a body at the limit is read whole")

	var tooLarge *http.MaxBytesError

	require.ErrorAs(t, read("12345"), &tooLarge)
	assert.Equal(t, int64(4), tooLarge.Limit)
}

func TestBodyLimit_RejectsALimitBelowOne(t *testing.T) {
	t.Parallel()

	for _, limit := range []int64{0, -1} {
		mw, err := httpchain.BodyLimit(limit)

		require.ErrorIs(t, err, httpchain.ErrInvalidConfig)
		assert.Nil(t, mw)
	}
}

func TestErrInvalidConfig_IsSentinel(t *testing.T) {
	t.Parallel()

	_, err := httpchain.Budget(0)

	require.ErrorIs(t, err, httpchain.ErrInvalidConfig)
}
