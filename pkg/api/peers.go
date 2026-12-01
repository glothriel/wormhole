package api

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/glothriel/wormhole/pkg/pairing"
	"github.com/glothriel/wormhole/pkg/syncing"
)

// PeerController is a controller for managing peers
type PeerController struct {
	peers    pairing.PeerStorage
	metadata syncing.MetadataStorage
	remover  pairing.PeerRemover
}

type pairingPeerDeleter interface {
	DeletePeer(name string) error
}

type syncingPeerForgetter interface {
	ForgetPeer(name string) error
}

type activityForgetter interface {
	Forget(name string)
}

type peerRemover struct {
	pairing  pairingPeerDeleter
	syncing  syncingPeerForgetter
	activity activityForgetter
}

// RemovePeer deletes the peer from the pairing server (storage and WireGuard config), then
// withdraws its apps and metadata from the syncing server and finally forgets its activity.
// If the pairing server fails to delete the peer, nothing else is done.
func (r *peerRemover) RemovePeer(name string) error {
	if err := r.pairing.DeletePeer(name); err != nil {
		return err
	}
	forgetErr := r.syncing.ForgetPeer(name)
	r.activity.Forget(name)
	if forgetErr != nil {
		return fmt.Errorf("failed to remove apps and metadata: %w", forgetErr)
	}
	return nil
}

// NewPeerRemover creates a PeerRemover shared by the API and the peer expiry
func NewPeerRemover(
	pairingServer pairingPeerDeleter,
	syncingServer syncingPeerForgetter,
	activity activityForgetter,
) pairing.PeerRemover {
	return &peerRemover{
		pairing:  pairingServer,
		syncing:  syncingServer,
		activity: activity,
	}
}

// PeersV2ListItem is a struct for the v2 peers list
type PeersV2ListItem struct {
	Name     string           `json:"name"`
	Metadata syncing.Metadata `json:"metadata"`
}

func (p *PeerController) registerRoutes(r *gin.Engine, s ServerSettings) {
	r.GET("/api/peers/v1", func(c *gin.Context) {
		peerList, err := p.peers.List()
		if err != nil {
			c.JSON(500, gin.H{
				"error": err.Error(),
			})
			return
		}
		if len(peerList) > 0 {
			c.JSON(200, peerList)
			return
		}
		c.JSON(200, []string{})
	})

	r.GET("/api/peers/v2", func(c *gin.Context) {
		peerList, err := p.peers.List()
		if err != nil {
			c.JSON(500, gin.H{
				"error": fmt.Sprintf("failed to get peer list: %v", err),
			})
			return
		}
		var peerListItems []PeersV2ListItem
		for _, peer := range peerList {
			metadata, err := p.metadata.Get(peer.Name)
			if err != nil {
				if err != syncing.ErrPeerNotFound {
					c.JSON(500, gin.H{
						"error": fmt.Sprintf("failed to get metadata for peer %s: %v", peer.Name, err),
					})
					return
				}
				metadata = syncing.Metadata{}
			}
			peerListItems = append(peerListItems, PeersV2ListItem{
				Name:     peer.Name,
				Metadata: metadata,
			})
		}
		c.JSON(200, peerListItems)
	})
	protected := r.Group("/api/peers")
	protected.Use(RequireBasicAuth(s))

	protected.DELETE("v1/:name", func(c *gin.Context) {
		name := c.Param("name")
		err := p.remover.RemovePeer(name)
		if err != nil {
			c.JSON(500, gin.H{
				"error": fmt.Sprintf("failed to delete peer %s: %v", name, err),
			})
			return
		}
		c.JSON(204, nil)
	})
}

// PeerControllerSettings is a type for setting up the PeerController
type PeerControllerSettings func(*PeerController)

// NewPeersController allows querying and manipulation of the connected peers
func NewPeersController(
	peers pairing.PeerStorage,
	metadata syncing.MetadataStorage,
	remover pairing.PeerRemover,
) Controller {
	return &PeerController{
		peers:    peers,
		metadata: metadata,
		remover:  remover,
	}
}
