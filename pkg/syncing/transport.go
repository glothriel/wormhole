package syncing

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

type httpServerTransport struct {
	syncs  chan IncomingSyncRequest
	server *http.Server
}

func (t *httpServerTransport) Syncs() <-chan IncomingSyncRequest {
	return t.syncs
}

func (t *httpServerTransport) Metadata() map[string]string {
	return map[string]string{
		"sync_server_address": fmt.Sprintf("http://%s", t.server.Addr),
	}
}

// NewHTTPServerSyncingTransport creates a new SyncServerTransport instance
func NewHTTPServerSyncingTransport(server *http.Server) ServerTransport {
	syncs := make(chan IncomingSyncRequest)
	router := http.NewServeMux()
	router.HandleFunc("/sync", func(w http.ResponseWriter, r *http.Request) { // nolint: dupl
		var req IncomingSyncRequest
		req.Request = make([]byte, r.ContentLength)
		_, readErr := r.Body.Read(req.Request)
		if readErr != nil && readErr != io.EOF {
			http.Error(w, readErr.Error(), http.StatusInternalServerError)
			return
		}
		req.Response = make(chan []byte)
		req.Err = make(chan error)
		syncs <- req
		select {
		case resp := <-req.Response:
			_, writeErr := w.Write(resp)
			if writeErr != nil {
				http.Error(w, writeErr.Error(), http.StatusInternalServerError)
			}
		case err := <-req.Err:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	server.Handler = router

	go func() {
		for {
			logrus.Infof("Starting HTTP syncing transport server on %s", server.Addr)
			if err := server.ListenAndServe(); err != nil {
				logrus.Errorf("Failed to start HTTP syncing transport server: %v", err)
				time.Sleep(time.Second * 5)
			}
		}
	}()
	return &httpServerTransport{
		syncs:  syncs,
		server: server,
	}
}

type httpClientTransport struct {
	serverURL string
	client    *http.Client
}

// maxErrorBodyLength limits how much of a non-2xx response body is quoted in the returned error
const maxErrorBodyLength = 1024

func (t *httpClientTransport) Sync(req []byte) ([]byte, error) {
	resp, err := t.client.Post(t.serverURL+"/sync", "application/octet-stream", bytes.NewReader(req))
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			logrus.Debugf("failed to close sync response body: %v", closeErr)
		}
	}()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyLength))
		return nil, fmt.Errorf(
			"sync server responded with status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)),
		)
	}
	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, readErr
	}
	return respBody, nil
}

// NewHTTPClientTransport creates a new SyncClientTransport instance
func NewHTTPClientTransport(serverURL string, timeout time.Duration) ClientTransport {
	return &httpClientTransport{
		serverURL: serverURL,
		client: &http.Client{
			Timeout: timeout,
		},
	}
}
