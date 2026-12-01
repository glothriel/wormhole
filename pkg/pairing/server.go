package pairing

import (
	"errors"
	"fmt"
	"sync"

	"github.com/glothriel/wormhole/pkg/wg"
	"github.com/sirupsen/logrus"
)

// ActivityRecorder records that a peer was seen
type ActivityRecorder interface {
	Touch(name string)
}

// Server is a server that can pair with multiple clients
type Server struct {
	serverName       string     // Name of the server peer
	publicWgHostPort string     // Public Wireguard host:port
	wgConfig         *wg.Config // Local Wireguard config
	keyPair          KeyPair    // Local Wireguard key pair

	wgReloader wg.WireguardConfigReloader
	marshaler  Encoder
	transport  ServerTransport
	ips        IPPool
	storage    PeerStorage
	enrichers  []MetadataEnricher
	activity   ActivityRecorder

	// mtx serializes handling of pairing requests and peer deletions
	mtx sync.Mutex
}

// Start starts the pairing server
func (s *Server) Start() {
	for incomingRequest := range s.transport.Requests() {
		response, err := s.handle(incomingRequest.Request)
		if err != nil {
			incomingRequest.Err <- err
			continue
		}
		incomingRequest.Response <- response
	}
}

// handle processes a single pairing request and returns the encoded response or
// a ClientError/ServerError
func (s *Server) handle(rawRequest []byte) ([]byte, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()

	request, requestErr := s.marshaler.DecodeRequest(rawRequest)
	if requestErr != nil {
		return nil, NewClientError(requestErr)
	}

	peer, peerErr := s.resolvePeer(request)
	if peerErr != nil {
		return nil, peerErr
	}

	// Update local wireguard config
	s.wgConfig.Upsert(wg.Peer{
		Name:       request.Name,
		PublicKey:  peer.PublicKey,
		AllowedIPs: fmt.Sprintf("%s/32,%s/32", peer.IP, s.wgConfig.Address),
	})
	if wgUpdateErr := s.wgReloader.Update(*s.wgConfig); wgUpdateErr != nil {
		return nil, NewServerError(wgUpdateErr)
	}

	// Enrich metadata
	metadata := map[string]string{}
	for _, enricher := range s.enrichers {
		for k, v := range enricher.Metadata() {
			metadata[k] = v
		}
	}

	// Respond to the client
	response := Response{
		Name:             s.serverName,
		AssignedIP:       peer.IP,
		InternalServerIP: s.wgConfig.Address,
		Wireguard: ResponseWireguardConfig{
			PublicKey: s.keyPair.PublicKey,
			Endpoint:  s.publicWgHostPort,
		},
		Metadata: metadata,
	}
	encoded, encodeErr := s.marshaler.EncodeResponse(response)
	if encodeErr != nil {
		return nil, NewServerError(encodeErr)
	}
	logrus.Infof("Pairing request from %s, assigned IP %s", request.Name, response.AssignedIP)
	if s.activity != nil {
		s.activity.Touch(request.Name)
	}
	return encoded, nil
}

// resolvePeer returns the stored peer for the request, storing a new one with a fresh IP if
// the peer is not known yet
func (s *Server) resolvePeer(request Request) (PeerInfo, error) {
	existingPeer, peerErr := s.storage.GetByName(request.Name)
	if peerErr == nil {
		if existingPeer.PublicKey != request.Wireguard.PublicKey {
			logrus.Errorf(
				"attempted peering from peer `%s`: error, public key mismatch. "+
					"There's existing peer `%s` with a different public key.",
				request.Name, existingPeer.Name,
			)
			return PeerInfo{}, NewServerError(
				errors.New("please see the server log for error details"),
			)
		}
		return existingPeer, nil
	}
	if !errors.Is(peerErr, ErrPeerDoesNotExist) {
		return PeerInfo{}, NewServerError(peerErr)
	}
	ip, ipErr := s.ips.Next()
	if ipErr != nil {
		return PeerInfo{}, NewServerError(ipErr)
	}
	newPeer := PeerInfo{
		Name:      request.Name,
		IP:        ip,
		PublicKey: request.Wireguard.PublicKey,
	}
	if storeErr := s.storage.Store(newPeer); storeErr != nil {
		return PeerInfo{}, NewServerError(storeErr)
	}
	return newPeer, nil
}

// DeletePeer removes the peer from the Wireguard config, applies the config and deletes
// the peer from storage. Returns ErrPeerDoesNotExist if the peer is not known.
func (s *Server) DeletePeer(name string) error {
	s.mtx.Lock()
	defer s.mtx.Unlock()

	peerInfo, err := s.storage.GetByName(name)
	if err != nil {
		return err
	}
	s.wgConfig.DeleteByPublicKey(peerInfo.PublicKey)
	if err := s.wgReloader.Update(*s.wgConfig); err != nil {
		return err
	}
	return s.storage.DeleteByName(name)
}

// NewServer creates a new PairingServer instance
func NewServer(
	serverName string,
	publicWgHostPort string,
	wgConfig *wg.Config,
	keyPair KeyPair,
	wgReloader wg.WireguardConfigReloader,
	encoder Encoder,
	transport ServerTransport,
	ips IPPool,
	storage PeerStorage,
	enrichers []MetadataEnricher,
	activity ActivityRecorder,
) *Server {
	return &Server{
		serverName:       serverName,
		publicWgHostPort: publicWgHostPort,
		wgConfig:         wgConfig,
		keyPair:          keyPair,
		wgReloader:       wgReloader,
		marshaler:        encoder,
		transport:        transport,
		ips:              ips,
		storage:          storage,
		enrichers:        enrichers,
		activity:         activity,
	}
}

// MetadataEnricher is an interface that allows transports exchanging information between
// their client/server implementations
type MetadataEnricher interface {
	Metadata() map[string]string
}
