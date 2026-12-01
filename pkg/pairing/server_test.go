package pairing

import (
	"errors"
	"testing"
	"time"

	"github.com/glothriel/wormhole/pkg/wg"
	"github.com/stretchr/testify/assert"
)

type noopReloader struct{}

func (r *noopReloader) Update(wg.Config) error {
	return nil
}

func sendPairingRequest(t *testing.T, requests chan IncomingPairingRequest, name, publicKey string) ([]byte, error) {
	encoded, encodeErr := NewJSONPairingEncoder().EncodeRequest(Request{
		Name:      name,
		Wireguard: RequestWireguardConfig{PublicKey: publicKey},
	})
	assert.NoError(t, encodeErr)
	req := IncomingPairingRequest{
		Request:  encoded,
		Response: make(chan []byte, 1),
		Err:      make(chan error, 1),
	}
	requests <- req
	select {
	case resp := <-req.Response:
		return resp, nil
	case err := <-req.Err:
		return nil, err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the pairing server")
		return nil, nil
	}
}

func TestServerRejectsKnownPeerWithDifferentPublicKey(t *testing.T) {
	// given
	requests := make(chan IncomingPairingRequest)
	defer close(requests)
	storage := NewInMemoryPeerStorage()
	assert.NoError(t, storage.Store(PeerInfo{Name: testPeerName, IP: "10.0.0.2", PublicKey: "old-key"}))
	server := NewServer(
		"server",
		"server:51820",
		&wg.Config{Address: "10.0.0.1"},
		KeyPair{PublicKey: "server-key"},
		&noopReloader{},
		NewJSONPairingEncoder(),
		&stubServerTransport{requests: requests},
		NewIPPool("10.0.0.1", NewReservedAddressLister(storage)),
		storage,
		[]MetadataEnricher{},
	)
	go server.Start()

	// when
	_, mismatchErr := sendPairingRequest(t, requests, testPeerName, "new-key")
	resp, sameKeyErr := sendPairingRequest(t, requests, testPeerName, "old-key")

	// then
	var typedErr PeerKeyMismatchError
	assert.True(t, errors.As(mismatchErr, &typedErr))
	assert.Equal(t, testPeerName, typedErr.PeerName)
	assert.Contains(t, mismatchErr.Error(), "wormhole peers delete "+testPeerName)
	assert.NoError(t, sameKeyErr)
	decoded, decodeErr := NewJSONPairingEncoder().DecodeResponse(resp)
	assert.NoError(t, decodeErr)
	assert.Equal(t, "10.0.0.2", decoded.AssignedIP)
}
