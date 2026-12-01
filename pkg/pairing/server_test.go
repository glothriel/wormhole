package pairing

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/glothriel/wormhole/pkg/wg"
	"github.com/stretchr/testify/assert"
)

const (
	testPeer    = "client1"
	testPeerKey = "client1-pub"
)

type fakeServerTransport struct {
	requests chan IncomingPairingRequest
}

func (t *fakeServerTransport) Requests() <-chan IncomingPairingRequest {
	return t.requests
}

type fakeReloader struct {
	mtx     sync.Mutex
	updates []wg.Config
	err     error
	// if set, Update signals entered and waits on release before returning
	entered chan struct{}
	release chan struct{}
}

func (r *fakeReloader) Update(c wg.Config) error {
	if r.entered != nil {
		r.entered <- struct{}{}
		<-r.release
	}
	r.mtx.Lock()
	defer r.mtx.Unlock()
	peers := append([]wg.Peer{}, c.Peers...)
	c.Peers = peers
	r.updates = append(r.updates, c)
	return r.err
}

func (r *fakeReloader) last() wg.Config {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	return r.updates[len(r.updates)-1]
}

type fakeRecorder struct {
	mtx     sync.Mutex
	touched []string
}

func (r *fakeRecorder) Touch(name string) {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	r.touched = append(r.touched, name)
}

func (r *fakeRecorder) names() []string {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	return append([]string(nil), r.touched...)
}

type failingIPPool struct{}

func (failingIPPool) Next() (string, error) {
	return "", errors.New("no more IPs")
}

type serverFixture struct {
	server    *Server
	transport *fakeServerTransport
	reloader  *fakeReloader
	storage   PeerStorage
	wgConfig  *wg.Config
}

func newServerFixture(activity ActivityRecorder) *serverFixture {
	f := &serverFixture{
		transport: &fakeServerTransport{requests: make(chan IncomingPairingRequest)},
		reloader:  &fakeReloader{},
		storage:   NewInMemoryPeerStorage(),
		wgConfig:  &wg.Config{Address: "10.0.0.1", Subnet: "24"},
	}
	f.server = NewServer(
		"server",
		"wormhole.example.com:51820",
		f.wgConfig,
		KeyPair{PublicKey: "server-pub", PrivateKey: "server-priv"},
		f.reloader,
		NewJSONPairingEncoder(),
		f.transport,
		NewIPPool("10.0.0.1", NewReservedAddressLister(f.storage)),
		f.storage,
		nil,
		activity,
	)
	return f
}

func encodeRequest(t *testing.T, name, publicKey string) []byte {
	t.Helper()
	encoded, err := NewJSONPairingEncoder().EncodeRequest(Request{
		Name:      name,
		Wireguard: RequestWireguardConfig{PublicKey: publicKey},
	})
	assert.NoError(t, err)
	return encoded
}

// pair sends a request through the transport and waits for the response or error
func (f *serverFixture) pair(raw []byte) (Response, error) {
	req := IncomingPairingRequest{
		Request:  raw,
		Response: make(chan []byte, 1),
		Err:      make(chan error, 1),
	}
	f.transport.requests <- req
	select {
	case encoded := <-req.Response:
		return NewJSONPairingEncoder().DecodeResponse(encoded)
	case err := <-req.Err:
		return Response{}, err
	}
}

func TestServerPairingTouchesActivityRecorder(t *testing.T) {
	tests := []struct {
		name          string
		existing      *PeerInfo
		request       func(t *testing.T) []byte
		expectErr     bool
		expectTouched []string
	}{
		{
			name:          "new peer",
			request:       func(t *testing.T) []byte { return encodeRequest(t, testPeer, testPeerKey) },
			expectTouched: []string{testPeer},
		},
		{
			name:          "existing peer",
			existing:      &PeerInfo{Name: testPeer, IP: "10.0.0.5", PublicKey: testPeerKey},
			request:       func(t *testing.T) []byte { return encodeRequest(t, testPeer, testPeerKey) },
			expectTouched: []string{testPeer},
		},
		{
			name:      "existing peer with mismatched public key",
			existing:  &PeerInfo{Name: testPeer, IP: "10.0.0.5", PublicKey: testPeerKey},
			request:   func(t *testing.T) []byte { return encodeRequest(t, testPeer, "other-pub") },
			expectErr: true,
		},
		{
			name:      "undecodable request",
			request:   func(_ *testing.T) []byte { return []byte("not json") },
			expectErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			recorder := &fakeRecorder{}
			f := newServerFixture(recorder)
			if tt.existing != nil {
				assert.NoError(t, f.storage.Store(*tt.existing))
			}
			go f.server.Start()
			defer close(f.transport.requests)

			// when
			response, err := f.pair(tt.request(t))

			// then
			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, "server", response.Name)
				assert.Equal(t, "server-pub", response.Wireguard.PublicKey)
				assert.NotEmpty(t, response.AssignedIP)
			}
			assert.Equal(t, tt.expectTouched, recorder.names())
		})
	}
}

func TestServerPairingFailureDoesNotTouch(t *testing.T) {
	// given
	recorder := &fakeRecorder{}
	f := newServerFixture(recorder)
	f.server.ips = failingIPPool{}
	go f.server.Start()
	defer close(f.transport.requests)

	// when
	_, err := f.pair(encodeRequest(t, testPeer, testPeerKey))

	// then
	assert.Error(t, err)
	assert.Empty(t, recorder.names())
}

func TestServerPairingWithNilRecorder(t *testing.T) {
	// given
	f := newServerFixture(nil)
	go f.server.Start()
	defer close(f.transport.requests)

	// when
	response, err := f.pair(encodeRequest(t, testPeer, testPeerKey))

	// then
	assert.NoError(t, err)
	assert.NotEmpty(t, response.AssignedIP)
}

func TestServerDeletePeer(t *testing.T) {
	// given
	f := newServerFixture(nil)
	go f.server.Start()
	defer close(f.transport.requests)
	_, err := f.pair(encodeRequest(t, testPeer, testPeerKey))
	assert.NoError(t, err)
	_, err = f.pair(encodeRequest(t, "client2", "client2-pub"))
	assert.NoError(t, err)
	assert.Len(t, f.reloader.last().Peers, 2)

	// when
	deleteErr := f.server.DeletePeer(testPeer)

	// then
	assert.NoError(t, deleteErr)
	applied := f.reloader.last().Peers
	assert.Len(t, applied, 1)
	assert.Equal(t, "client2", applied[0].Name)
	_, getErr := f.storage.GetByName(testPeer)
	assert.ErrorIs(t, getErr, ErrPeerDoesNotExist)
	_, getErr = f.storage.GetByName("client2")
	assert.NoError(t, getErr)
}

func TestServerDeleteUnknownPeer(t *testing.T) {
	// given
	f := newServerFixture(nil)

	// when
	err := f.server.DeletePeer("unknown")

	// then
	assert.ErrorIs(t, err, ErrPeerDoesNotExist)
	assert.Empty(t, f.reloader.updates)
}

func TestServerDeletePeerReloadFailureKeepsStorage(t *testing.T) {
	// given
	f := newServerFixture(nil)
	assert.NoError(t, f.storage.Store(PeerInfo{Name: testPeer, IP: "10.0.0.2", PublicKey: testPeerKey}))
	f.reloader.err = errors.New("reload failed")

	// when
	err := f.server.DeletePeer(testPeer)

	// then
	assert.Error(t, err)
	_, getErr := f.storage.GetByName(testPeer)
	assert.NoError(t, getErr)
}

func TestServerDeletePeerWaitsForInFlightPairing(t *testing.T) {
	// given
	f := newServerFixture(nil)
	f.reloader.entered = make(chan struct{})
	f.reloader.release = make(chan struct{})
	go f.server.Start()
	defer close(f.transport.requests)

	pairDone := make(chan error, 1)
	go func() {
		_, err := f.pair(encodeRequest(t, testPeer, testPeerKey))
		pairDone <- err
	}()
	<-f.reloader.entered // pairing is in the middle of applying the wg config

	deleteDone := make(chan error, 1)
	go func() {
		deleteDone <- f.server.DeletePeer(testPeer)
	}()

	// when
	select {
	case <-deleteDone:
		t.Fatal("DeletePeer finished while a pairing request was in flight")
	case <-time.After(50 * time.Millisecond):
	}
	f.reloader.release <- struct{}{} // finish pairing
	assert.NoError(t, <-pairDone)
	<-f.reloader.entered // DeletePeer applies the wg config
	f.reloader.release <- struct{}{}

	// then
	assert.NoError(t, <-deleteDone)
	_, getErr := f.storage.GetByName(testPeer)
	assert.ErrorIs(t, getErr, ErrPeerDoesNotExist)
	assert.Empty(t, f.reloader.last().Peers)
}

func TestServerRejectsKnownPeerWithDifferentPublicKey(t *testing.T) {
	// given
	f := newServerFixture(nil)
	assert.NoError(t, f.storage.Store(PeerInfo{Name: testPeer, IP: "10.0.0.2", PublicKey: testPeerKey}))
	go f.server.Start()
	defer close(f.transport.requests)

	// when
	_, mismatchErr := f.pair(encodeRequest(t, testPeer, "other-pub"))
	response, sameKeyErr := f.pair(encodeRequest(t, testPeer, testPeerKey))

	// then
	var typedErr PeerKeyMismatchError
	assert.True(t, errors.As(mismatchErr, &typedErr))
	assert.Equal(t, testPeer, typedErr.PeerName)
	assert.Contains(t, mismatchErr.Error(), "wormhole peers delete "+testPeer)
	assert.NoError(t, sameKeyErr)
	assert.Equal(t, "10.0.0.2", response.AssignedIP)
}
