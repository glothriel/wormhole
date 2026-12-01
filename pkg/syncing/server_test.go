package syncing

import (
	"sync"
	"testing"
	"time"

	"github.com/glothriel/wormhole/pkg/apps"
	"github.com/glothriel/wormhole/pkg/k8s/svcdetector"
	"github.com/glothriel/wormhole/pkg/pairing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const knownPeer = "known"

type fakeServerTransport struct {
	syncs chan IncomingSyncRequest
}

func (f *fakeServerTransport) Syncs() <-chan IncomingSyncRequest {
	return f.syncs
}

func (f *fakeServerTransport) Metadata() map[string]string {
	return map[string]string{}
}

type recordingActivity struct {
	mtx     sync.Mutex
	touched []string
}

func (r *recordingActivity) Touch(name string) {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	r.touched = append(r.touched, name)
}

func (r *recordingActivity) names() []string {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	return append([]string{}, r.touched...)
}

type serverFixture struct {
	server    *Server
	transport *fakeServerTransport
	generator *AppStateChangeGenerator
	metadata  MetadataStorage
}

func newServerFixture(t *testing.T, activity ActivityRecorder) *serverFixture {
	peers := pairing.NewInMemoryPeerStorage()
	require.NoError(t, peers.Store(pairing.PeerInfo{Name: knownPeer}))
	f := &serverFixture{
		transport: &fakeServerTransport{syncs: make(chan IncomingSyncRequest)},
		generator: NewAppStateChangeGenerator(),
		metadata:  NewInMemoryMetadataStorage(),
	}
	f.server = NewServer(
		"server", f.generator, NewInMemoryAppStorage(), NewJSONSyncingEncoder(),
		f.transport, peers, f.metadata, activity,
	)
	go f.server.Start()
	t.Cleanup(func() { close(f.transport.syncs) })
	return f
}

// sync sends a sync request and returns the response and error, draining the changes it emits
func (f *serverFixture) sync(t *testing.T, msg Message) ([]byte, []svcdetector.AppStateChange, error) {
	encoded, encodeErr := NewJSONSyncingEncoder().Encode(msg)
	require.NoError(t, encodeErr)
	req := IncomingSyncRequest{Request: encoded, Response: make(chan []byte, 1), Err: make(chan error, 1)}
	var response []byte
	var err error
	changes := collectChanges(f.generator, func() {
		f.transport.syncs <- req
		select {
		case response = <-req.Response:
		case err = <-req.Err:
		}
	})
	return response, changes, err
}

func TestServerTouchesActivityOnSync(t *testing.T) {
	tests := []struct {
		name            string
		peer            string
		expectErr       bool
		expectedTouched []string
	}{
		{name: "stored peer is touched", peer: knownPeer, expectedTouched: []string{knownPeer}},
		{name: "unknown peer is not touched", peer: "unknown", expectErr: true, expectedTouched: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			activity := &recordingActivity{}
			f := newServerFixture(t, activity)

			// when
			response, _, err := f.sync(t, Message{Peer: tt.peer, Metadata: Metadata{}})

			// then
			if tt.expectErr {
				assert.Error(t, err)
				assert.Nil(t, response)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, response)
			}
			assert.Equal(t, tt.expectedTouched, activity.names())
		})
	}
}

func TestServerSyncWithNilActivityRecorder(t *testing.T) {
	// given
	f := newServerFixture(t, nil)

	// when
	response, _, err := f.sync(t, Message{Peer: knownPeer, Metadata: Metadata{}})

	// then
	assert.NoError(t, err)
	assert.NotNil(t, response)
}

func TestServerForgetPeer(t *testing.T) {
	// given
	f := newServerFixture(t, nil)
	_, added, syncErr := f.sync(t, Message{
		Peer:     knownPeer,
		Metadata: Metadata{"k": "v"},
		Apps:     []apps.App{{Name: "a1", Address: testAppAddress}},
	})
	require.NoError(t, syncErr)
	require.Len(t, added, 1)

	// when
	var forgetErr error
	changes := collectChanges(f.generator, func() { forgetErr = f.server.ForgetPeer(knownPeer) })

	// then
	assert.NoError(t, forgetErr)
	require.Len(t, changes, 1)
	assert.Equal(t, svcdetector.AppStateChangeWithdrawn, changes[0].State)
	assert.Equal(t, "a1", changes[0].App.Name)
	_, getErr := f.metadata.Get(knownPeer)
	assert.ErrorIs(t, getErr, ErrPeerNotFound)
}

func TestServerForgetPeerWaitsForSyncInFlight(t *testing.T) {
	// given a sync blocked on emitting its app change while holding the server's mutex
	f := newServerFixture(t, nil)
	encoded, encodeErr := NewJSONSyncingEncoder().Encode(Message{
		Peer: knownPeer, Metadata: Metadata{}, Apps: []apps.App{{Name: "a1", Address: testAppAddress}},
	})
	require.NoError(t, encodeErr)
	req := IncomingSyncRequest{Request: encoded, Response: make(chan []byte, 1), Err: make(chan error, 1)}
	f.transport.syncs <- req
	time.Sleep(50 * time.Millisecond)

	// when
	forgotten := make(chan error, 1)
	go func() { forgotten <- f.server.ForgetPeer(knownPeer) }()

	// then ForgetPeer does not run until the sync is done
	select {
	case <-forgotten:
		t.Fatal("ForgetPeer ran while a sync was in flight")
	case <-time.After(100 * time.Millisecond):
	}
	added := <-f.generator.Changes()
	assert.Equal(t, svcdetector.AppStateChangeAdded, added.State)
	<-req.Response
	withdrawn := <-f.generator.Changes()
	assert.Equal(t, svcdetector.AppStateChangeWithdrawn, withdrawn.State)
	assert.NoError(t, <-forgotten)
}
