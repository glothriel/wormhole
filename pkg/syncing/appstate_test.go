package syncing

import (
	"testing"
	"time"

	"github.com/glothriel/wormhole/pkg/apps"
	"github.com/glothriel/wormhole/pkg/k8s/svcdetector"
	"github.com/stretchr/testify/assert"
)

const testAppAddress = "x:1"

// collectChanges runs fn and collects the changes it emits on the generator's unbuffered channel
func collectChanges(g *AppStateChangeGenerator, fn func()) []svcdetector.AppStateChange {
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	changes := []svcdetector.AppStateChange{}
	for {
		select {
		case change := <-g.Changes():
			changes = append(changes, change)
		case <-done:
			return changes
		case <-time.After(5 * time.Second):
			panic("timed out waiting for changes")
		}
	}
}

func TestAppStateChangeGeneratorRemovePeer(t *testing.T) {
	tests := []struct {
		name           string
		synced         map[string][]apps.App
		removedPeer    string
		expectedNames  []string
		remainingPeers []string
	}{
		{
			name: "withdraws all apps of the peer",
			synced: map[string][]apps.App{
				"p1": {{Name: "a1", Address: testAppAddress}, {Name: "a2", Address: "x:2"}},
				"p2": {{Name: "b1", Address: "y:1"}},
			},
			removedPeer:    "p1",
			expectedNames:  []string{"a1", "a2"},
			remainingPeers: []string{"p2"},
		},
		{
			name: "unknown peer emits nothing",
			synced: map[string][]apps.App{
				"p2": {{Name: "b1", Address: "y:1"}},
			},
			removedPeer:    "unknown",
			expectedNames:  []string{},
			remainingPeers: []string{"p2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			g := NewAppStateChangeGenerator()
			for peer, peerApps := range tt.synced {
				collectChanges(g, func() { g.UpdateForPeer(peer, peerApps) })
			}

			// when
			changes := collectChanges(g, func() { g.RemovePeer(tt.removedPeer) })

			// then
			names := []string{}
			for _, change := range changes {
				assert.Equal(t, svcdetector.AppStateChangeWithdrawn, change.State)
				assert.Equal(t, tt.removedPeer, change.App.Peer)
				names = append(names, change.App.Name)
			}
			assert.ElementsMatch(t, tt.expectedNames, names)
			_, stillKnown := g.peerApps[tt.removedPeer]
			assert.False(t, stillKnown)
			for _, peer := range tt.remainingPeers {
				assert.Contains(t, g.peerApps, peer)
			}
			assert.Empty(t, collectChanges(g, func() { g.RemovePeer(tt.removedPeer) }))
		})
	}
}

func TestAppStateChangeGeneratorReAddsAppsAfterRemovePeer(t *testing.T) {
	// given
	g := NewAppStateChangeGenerator()
	collectChanges(g, func() { g.UpdateForPeer("p1", []apps.App{{Name: "a1", Address: testAppAddress}}) })
	collectChanges(g, func() { g.RemovePeer("p1") })

	// when
	changes := collectChanges(g, func() { g.UpdateForPeer("p1", []apps.App{{Name: "a1", Address: testAppAddress}}) })

	// then
	assert.Len(t, changes, 1)
	assert.Equal(t, svcdetector.AppStateChangeAdded, changes[0].State)
}
