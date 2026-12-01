package pairing

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// answerRequests answers every incoming pairing request with the given function
func answerRequests(incoming <-chan IncomingPairingRequest, answer func(IncomingPairingRequest)) {
	go func() {
		for req := range incoming {
			answer(req)
		}
	}()
}

func postPairing(t *testing.T, url string, body []byte) (int, string) {
	resp, err := http.Post(url+"/pairing", "application/octet-stream", bytes.NewReader(body))
	assert.NoError(t, err)
	defer resp.Body.Close()
	respBody, readErr := io.ReadAll(resp.Body)
	assert.NoError(t, readErr)
	return resp.StatusCode, string(respBody)
}

func TestPairingHandlerRespondsConflictOnKeyMismatch(t *testing.T) {
	// given
	incoming := make(chan IncomingPairingRequest)
	server := httptest.NewServer(newPairingHandler(incoming))
	defer server.Close()
	answerRequests(incoming, func(req IncomingPairingRequest) {
		req.Err <- PeerKeyMismatchError{PeerName: testPeerName}
	})

	// when
	status, body := postPairing(t, server.URL, []byte("request"))

	// then
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, body, testPeerName)
	assert.Contains(t, body, "wormhole peers delete "+testPeerName)
}

func TestPairingHandlerRespondsInternalServerErrorOnOtherErrors(t *testing.T) {
	for _, err := range []error{
		NewServerError(errors.New("no more IPs")),
		NewClientError(errors.New("cannot decode")),
		errors.New("failed to decrypt request"),
	} {
		// given
		incoming := make(chan IncomingPairingRequest)
		server := httptest.NewServer(newPairingHandler(incoming))
		theErr := err
		answerRequests(incoming, func(req IncomingPairingRequest) {
			req.Err <- theErr
		})

		// when
		status, body := postPairing(t, server.URL, []byte("request"))
		server.Close()

		// then
		assert.Equal(t, http.StatusInternalServerError, status)
		assert.Equal(t, "internal server error\n", body)
		assert.NotContains(t, body, theErr.Error())
	}
}

func TestPairingHandlerPassesRequestAndResponseUnchanged(t *testing.T) {
	// given
	incoming := make(chan IncomingPairingRequest)
	server := httptest.NewServer(newPairingHandler(incoming))
	defer server.Close()
	var received []byte
	answerRequests(incoming, func(req IncomingPairingRequest) {
		received = req.Request
		req.Response <- []byte("response")
	})

	// when
	status, body := postPairing(t, server.URL, []byte("request"))

	// then
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "response", body)
	assert.Equal(t, []byte("request"), received)
}

const testPeerName = "client-a"

type stubServerTransport struct {
	requests chan IncomingPairingRequest
}

func (t *stubServerTransport) Requests() <-chan IncomingPairingRequest {
	return t.requests
}

func TestPSKPairingHandlerRespondsConflictOnKeyMismatch(t *testing.T) {
	// given
	psk := "1337huehuehue"
	incoming := make(chan IncomingPairingRequest)
	server := httptest.NewServer(newPairingHandler(incoming))
	defer server.Close()
	pskTransport := NewPSKPairingServerTransport(psk, &stubServerTransport{requests: incoming})
	answerRequests(pskTransport.Requests(), func(req IncomingPairingRequest) {
		req.Err <- PeerKeyMismatchError{PeerName: testPeerName}
	})
	client := NewPSKClientPairingTransport(psk, NewHTTPClientPairingTransport(server.URL))

	// when
	_, err := client.Send([]byte("request"))

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "already has a peer with this name and a different public key")
	assert.Contains(t, err.Error(), "wormhole peers delete "+testPeerName)
}

func TestHTTPClientTransportReturnsReadableErrorOnConflict(t *testing.T) {
	// given
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, PeerKeyMismatchError{PeerName: testPeerName}.Error(), http.StatusConflict)
	}))
	defer server.Close()
	client := NewHTTPClientPairingTransport(server.URL)

	// when
	_, err := client.Send([]byte("request"))

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "the server already has a peer with this name and a different public key")
	assert.Contains(t, err.Error(), "wormhole peers delete "+testPeerName)
}

func TestHTTPClientTransportKeepsGenericErrorForOtherStatusCodes(t *testing.T) {
	// given
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
	defer server.Close()
	client := NewHTTPClientPairingTransport(server.URL)

	// when
	_, err := client.Send([]byte("request"))

	// then
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "server returned status code 500")
	assert.Contains(t, err.Error(), "internal server error")
	assert.NotContains(t, err.Error(), "different public key")
}
