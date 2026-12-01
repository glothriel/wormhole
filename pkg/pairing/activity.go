package pairing

import (
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// maxExpiryCheckInterval caps how long PeerExpirer waits between two sweeps
const maxExpiryCheckInterval = time.Minute

// ActivityTracker keeps the last time each peer was seen, in memory only. A peer that was never
// seen (or was forgotten) counts as seen when the tracker was created, so a server restart never
// expires peers at once.
type ActivityTracker struct {
	mtx       sync.Mutex
	lastSeen  map[string]time.Time
	createdAt time.Time
	now       func() time.Time
}

// Touch marks the peer as seen now
func (t *ActivityTracker) Touch(name string) {
	seenAt := t.now()
	t.mtx.Lock()
	defer t.mtx.Unlock()
	t.lastSeen[name] = seenAt
}

// Forget drops the recorded activity of the peer
func (t *ActivityTracker) Forget(name string) {
	t.mtx.Lock()
	defer t.mtx.Unlock()
	delete(t.lastSeen, name)
}

// LastSeen returns the last time the peer was touched, or the tracker's creation time if it never was
func (t *ActivityTracker) LastSeen(name string) time.Time {
	t.mtx.Lock()
	defer t.mtx.Unlock()
	if seenAt, ok := t.lastSeen[name]; ok {
		return seenAt
	}
	return t.createdAt
}

// NewActivityTracker creates a new ActivityTracker, using now as its clock
func NewActivityTracker(now func() time.Time) *ActivityTracker {
	return &ActivityTracker{
		lastSeen:  make(map[string]time.Time),
		createdAt: now(),
		now:       now,
	}
}

// PeerRemover removes a peer together with everything the server keeps about it
type PeerRemover interface {
	RemovePeer(name string) error
}

// PeerExpirer removes stored peers that have not been seen for longer than a TTL
type PeerExpirer struct {
	storage  PeerStorage
	activity *ActivityTracker
	remover  PeerRemover
	ttl      time.Duration
}

// Sweep removes every stored peer whose last-seen time is older than now - ttl. A failed removal is
// logged and does not stop the sweep; the peer is retried on the next sweep.
func (e *PeerExpirer) Sweep(now time.Time) {
	peers, listErr := e.storage.List()
	if listErr != nil {
		logrus.Errorf("Failed to list peers for expiry: %v", listErr)
		return
	}
	deadline := now.Add(-e.ttl)
	for _, peer := range peers {
		lastSeen := e.activity.LastSeen(peer.Name)
		if !lastSeen.Before(deadline) {
			continue
		}
		if removeErr := e.remover.RemovePeer(peer.Name); removeErr != nil {
			logrus.Errorf("Failed to remove inactive peer %s: %v", peer.Name, removeErr)
			continue
		}
		logrus.Infof(
			"Removed peer %s: inactive since %s, longer than the TTL of %s",
			peer.Name, lastSeen.Format(time.RFC3339), e.ttl,
		)
	}
}

// Interval returns how often Run sweeps: min(1m, ttl/10)
func (e *PeerExpirer) Interval() time.Duration {
	interval := min(maxExpiryCheckInterval, e.ttl/10)
	if interval <= 0 {
		// time.Ticker panics on non-positive intervals, which ttl/10 gives for a ttl under 10ns
		return time.Nanosecond
	}
	return interval
}

// Run sweeps every Interval until stop is closed
func (e *PeerExpirer) Run(stop <-chan struct{}) {
	ticker := time.NewTicker(e.Interval())
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			e.Sweep(e.activity.now())
		}
	}
}

// NewPeerExpirer creates a new PeerExpirer
func NewPeerExpirer(
	storage PeerStorage, activity *ActivityTracker, remover PeerRemover, ttl time.Duration,
) *PeerExpirer {
	return &PeerExpirer{
		storage:  storage,
		activity: activity,
		remover:  remover,
		ttl:      ttl,
	}
}
