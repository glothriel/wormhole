package syncing

import (
	"fmt"
	"sync"

	"github.com/glothriel/wormhole/pkg/pairing"
)

// IncomingSyncRequest is a struct that represents raw incoming sync requests
type IncomingSyncRequest struct {
	Request  []byte
	Response chan []byte
	Err      chan error
}

// ClientTransport is an interface for syncing clients transport. Example implementations
// can be http, grpc, etc.
type ClientTransport interface {
	Sync([]byte) ([]byte, error)
}

// ServerTransport is an interface for syncing servers transport, similar to SyncClientTransport
type ServerTransport interface {
	Syncs() <-chan IncomingSyncRequest
	Metadata() map[string]string
}

// ActivityRecorder records that a peer was seen
type ActivityRecorder interface {
	Touch(name string)
}

// Server orchestrates all the operations that are performed server-side
// when executing app list synchronizations
type Server struct {
	myName         string
	stateGenerator *AppStateChangeGenerator

	apps AppSource

	encoder   Encoder
	transport ServerTransport
	peers     pairing.PeerStorage
	metadata  MetadataStorage
	activity  ActivityRecorder

	mtx sync.Mutex
}

// Start starts the syncing server
func (s *Server) Start() {
	for incomingSync := range s.transport.Syncs() {
		response, err := s.handle(incomingSync.Request)
		if err != nil {
			incomingSync.Err <- err
			continue
		}
		incomingSync.Response <- response
	}
}

func (s *Server) handle(request []byte) ([]byte, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	msg, decodeErr := s.encoder.Decode(request)
	if decodeErr != nil {
		return nil, decodeErr
	}

	peer, peerErr := s.peers.GetByName(msg.Peer)
	if peerErr != nil {
		return nil, peerErr
	}
	if metadataSetErr := s.metadata.Set(peer.Name, msg.Metadata); metadataSetErr != nil {
		return nil, metadataSetErr
	}
	s.stateGenerator.UpdateForPeer(
		peer.Name,
		msg.Apps,
	)
	apps, listErr := s.apps.List()
	if listErr != nil {
		return nil, listErr
	}

	encoded, encodeErr := s.encoder.Encode(
		Message{
			Peer: s.myName,
			Apps: apps,
		},
	)
	if encodeErr != nil {
		return nil, encodeErr
	}
	if s.activity != nil {
		s.activity.Touch(peer.Name)
	}
	return encoded, nil
}

// ForgetPeer withdraws all the apps exposed by the peer and deletes its metadata. It never
// runs at the same time as the handling of a sync request.
func (s *Server) ForgetPeer(name string) error {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	s.stateGenerator.RemovePeer(name)
	if err := s.metadata.Delete(name); err != nil {
		return fmt.Errorf("failed to delete metadata of peer %s: %w", name, err)
	}
	return nil
}

// NewServer creates a new SyncingServer instance. activity may be nil.
func NewServer(
	myName string,
	stateGenerator *AppStateChangeGenerator,
	apps AppSource,
	encoder Encoder,
	transport ServerTransport,
	peers pairing.PeerStorage,
	metadata MetadataStorage,
	activity ActivityRecorder,
) *Server {
	return &Server{
		myName:         myName,
		stateGenerator: stateGenerator,
		apps:           apps,
		encoder:        encoder,
		transport:      transport,
		peers:          peers,
		metadata:       metadata,
		activity:       activity,
	}
}
