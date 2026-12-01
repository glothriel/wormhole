package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/urfave/cli/v2"
)

type recordedRequest struct {
	method   string
	path     string
	rawPath  string
	username string
	password string
	hasAuth  bool
}

func newPeersTestServer(t *testing.T, status int, body string) (*httptest.Server, *recordedRequest) {
	t.Helper()
	recorded := &recordedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorded.method = r.Method
		recorded.path = r.URL.Path
		recorded.rawPath = r.URL.EscapedPath()
		recorded.username, recorded.password, recorded.hasAuth = r.BasicAuth()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, recorded
}

func TestDeletePeerSendsAuthenticatedDelete(t *testing.T) {
	// given
	server, recorded := newPeersTestServer(t, http.StatusNoContent, "")

	// when
	err := deletePeer(server.Client(), server.URL+"/", "admin", "secret", "client-1")

	// then
	assert.NoError(t, err)
	assert.Equal(t, http.MethodDelete, recorded.method)
	assert.Equal(t, "/api/peers/v1/client-1", recorded.path)
	assert.True(t, recorded.hasAuth)
	assert.Equal(t, "admin", recorded.username)
	assert.Equal(t, "secret", recorded.password)
}

func TestDeletePeerEscapesName(t *testing.T) {
	// given
	server, recorded := newPeersTestServer(t, http.StatusNoContent, "")

	// when
	err := deletePeer(server.Client(), server.URL, "admin", "secret", "a/b c")

	// then
	assert.NoError(t, err)
	assert.Equal(t, "/api/peers/v1/a%2Fb%20c", recorded.rawPath)
}

func TestDeletePeerWithoutCredentialsSendsNoAuthHeader(t *testing.T) {
	// given
	server, recorded := newPeersTestServer(t, http.StatusNoContent, "")

	// when
	err := deletePeer(server.Client(), server.URL, "", "", "client-1")

	// then
	assert.NoError(t, err)
	assert.False(t, recorded.hasAuth)
}

func TestDeletePeerErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		contains    []string
		notContains []string
	}{
		{
			name:        "unauthorized",
			status:      http.StatusUnauthorized,
			body:        `{"error":"Unauthorized: Invalid credentials"}`,
			contains:    []string{"401 Unauthorized", "Unauthorized: Invalid credentials", "--basic-auth-username"},
			notContains: []string{"Helm values"},
		},
		{
			name:        "delete failure",
			status:      http.StatusInternalServerError,
			body:        `{"error":"failed to delete peer client-1: peer not found"}`,
			contains:    []string{"500 Internal Server Error", "peer not found"},
			notContains: []string{"Helm values"},
		},
		{
			name:   "basic auth not enabled",
			status: http.StatusInternalServerError,
			body:   `{"error":"Server misconfiguration: Basic authentication is required but not enabled"}`,
			contains: []string{
				"500 Internal Server Error",
				"Basic authentication is required but not enabled",
				"server.basicAuth.username",
				"server.basicAuth.password",
				"Helm values",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			server, _ := newPeersTestServer(t, tt.status, tt.body)

			// when
			err := deletePeer(server.Client(), server.URL, "admin", "secret", "client-1")

			// then
			assert.Error(t, err)
			for _, s := range tt.contains {
				assert.Contains(t, err.Error(), s)
			}
			for _, s := range tt.notContains {
				assert.NotContains(t, err.Error(), s)
			}
		})
	}
}

func TestDeletePeerConnectionError(t *testing.T) {
	// given
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	// when
	err := deletePeer(http.DefaultClient, url, "admin", "secret", "client-1")

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to delete peer client-1")
}

func runPeersApp(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out := &bytes.Buffer{}
	app := &cli.App{
		Name:      "wormhole",
		Commands:  []*cli.Command{peersCommand},
		Writer:    out,
		ErrWriter: out,
	}
	err := app.Run(append([]string{"wormhole"}, args...))
	return out.String(), err
}

func TestPeersDeleteCommand(t *testing.T) {
	// given
	server, recorded := newPeersTestServer(t, http.StatusNoContent, "")

	// when
	out, err := runPeersApp(t, "peers", "delete",
		"--server-api-url", server.URL, "--basic-auth-username", "admin", "--basic-auth-password", "secret",
		"client-1")

	// then
	assert.NoError(t, err)
	assert.Contains(t, out, "Peer client-1 deleted")
	assert.Equal(t, "/api/peers/v1/client-1", recorded.path)
	assert.Equal(t, "admin", recorded.username)
}

func TestPeersDeleteCommandReadsAPIURLFromEnv(t *testing.T) {
	// given
	server, recorded := newPeersTestServer(t, http.StatusNoContent, "")
	t.Setenv("WORMHOLE_API_URL", server.URL)
	t.Setenv("BASIC_AUTH_USERNAME", "envuser")
	t.Setenv("BASIC_AUTH_PASSWORD", "envpass")

	// when
	_, err := runPeersApp(t, "peers", "delete", "client-1")

	// then
	assert.NoError(t, err)
	assert.Equal(t, "envuser", recorded.username)
	assert.Equal(t, "envpass", recorded.password)
}

func TestPeersDeleteCommandRequiresName(t *testing.T) {
	// when
	out, err := runPeersApp(t, "peers", "delete")

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "peer name")
	assert.Contains(t, out, "<name>")
}

func TestPeersDeleteCommandFailsOnErrorResponse(t *testing.T) {
	// given
	server, _ := newPeersTestServer(t, http.StatusInternalServerError, `{"error":"boom"}`)

	// when
	_, err := runPeersApp(t, "peers", "delete", "--server-api-url", server.URL, "client-1")

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
}

func TestServerAPIURLFlagDefault(t *testing.T) {
	assert.Equal(t, "http://localhost:8082", defaultServerAPIURL)
}
