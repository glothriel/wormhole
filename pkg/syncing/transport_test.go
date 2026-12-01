package syncing

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSyncTestServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if r.URL.Path != "/sync" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestHTTPClientTransportSyncReturnsBodyOn2xx(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusAccepted} {
		// given
		server := newSyncTestServer(t, status, `{"peer":"server"}`)
		transport := NewHTTPClientTransport(server.URL, time.Second)

		// when
		resp, err := transport.Sync([]byte("request"))

		// then
		require.NoError(t, err)
		assert.Equal(t, `{"peer":"server"}`, string(resp))
	}
}

func TestHTTPClientTransportSyncFailsOnNon2xx(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusNotFound, http.StatusBadRequest} {
		// given
		server := newSyncTestServer(t, status, "peer not found\n")
		transport := NewHTTPClientTransport(server.URL, time.Second)

		// when
		resp, err := transport.Sync([]byte("request"))

		// then
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.Contains(t, err.Error(), strconv.Itoa(status))
		assert.Contains(t, err.Error(), "peer not found")
	}
}

func TestClientStartFailsAfterXNon2xxResponses(t *testing.T) {
	// given
	server := newSyncTestServer(t, http.StatusInternalServerError, "unknown peer")
	client := NewClient(
		"client",
		NewAppStateChangeGenerator(),
		NewJSONSyncingEncoder(),
		1,
		NewInMemoryAppStorage(),
		NewHTTPClientTransport(server.URL, time.Second),
		NewStaticMetadataFactory(Metadata{}),
	)

	// when
	startErr := client.Start()

	// then
	require.Error(t, startErr)
	assert.Contains(t, startErr.Error(), "failed to sync 3 times in a row")
	assert.Contains(t, startErr.Error(), "500")
	assert.Contains(t, startErr.Error(), "unknown peer")
}
