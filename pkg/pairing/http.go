package pairing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

type httpServerPairingTransport struct {
	requests chan IncomingPairingRequest
	server   *http.Server
}

func (t *httpServerPairingTransport) Requests() <-chan IncomingPairingRequest {
	return t.requests
}

// NewHTTPServerPairingTransport creates a new PairingServerTransport instance
func NewHTTPServerPairingTransport(server *http.Server) ServerTransport {
	incoming := make(chan IncomingPairingRequest)
	server.Handler = newPairingHandler(incoming)
	go func() {
		logrus.Infof("Starting HTTP pairing transport server on %s", server.Addr)
		if err := server.ListenAndServe(); err != nil {
			logrus.Fatalf("Failed to start HTTP pairing transport server: %v", err)
		}
	}()
	return &httpServerPairingTransport{
		requests: incoming,
		server:   server,
	}
}

func newPairingHandler(incoming chan IncomingPairingRequest) http.Handler {
	router := mux.NewRouter()
	router.HandleFunc("/pairing", func(w http.ResponseWriter, r *http.Request) { // nolint: dupl
		var req IncomingPairingRequest
		req.Request = make([]byte, r.ContentLength)
		_, readErr := r.Body.Read(req.Request)
		if readErr != nil && readErr != io.EOF {
			logrus.Errorf("Failed to read request body: %v", readErr)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		req.Response = make(chan []byte)
		req.Err = make(chan error)
		incoming <- req
		select {
		case resp := <-req.Response:
			_, writeErr := w.Write(resp)
			if writeErr != nil {
				logrus.Errorf("Failed to write response body: %v", writeErr)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		case err := <-req.Err:
			writePairingError(w, err)
		}
	})
	return router
}

func writePairingError(w http.ResponseWriter, err error) {
	var mismatchErr PeerKeyMismatchError
	if errors.As(err, &mismatchErr) {
		// The server already logged the mismatch with the fix, the body tells the client the same
		http.Error(w, mismatchErr.Error(), http.StatusConflict)
		return
	}
	logrus.Errorf("Failed to process request: %v", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

type httpClientPairingTransport struct {
	serverURL string
	client    *http.Client
}

func (t *httpClientPairingTransport) Send(req []byte) ([]byte, error) {
	postURL := t.serverURL + "/pairing"
	resp, postErr := t.client.Post(postURL, "application/octet-stream", bytes.NewReader(req))
	if postErr != nil {
		return nil, postErr
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		respBody, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			logrus.Errorf("Failed to read response body: %v", readErr)
		}
		if resp.StatusCode == http.StatusConflict {
			return nil, fmt.Errorf(
				"pairing rejected: the server already has a peer with this name and a different public key "+
					"(fix: run `wormhole peers delete <name>` on the server): %s",
				strings.TrimSpace(string(respBody)),
			)
		}
		return nil, fmt.Errorf(
			"server returned status code %d when called %s: %s",
			resp.StatusCode,
			postURL,
			string(respBody),
		)
	}
	respBody, readAllErr := io.ReadAll(resp.Body)
	if readAllErr != nil {
		return nil, readAllErr
	}
	return respBody, nil
}

// NewHTTPClientPairingTransport creates a new PairingClientTransport instance
func NewHTTPClientPairingTransport(serverURL string) ClientTransport {
	return &httpClientPairingTransport{
		serverURL: serverURL,
		client:    &http.Client{},
	}
}
