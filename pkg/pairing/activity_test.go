package pairing

import (
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
)

type fakeClock struct {
	current time.Time
}

func (c *fakeClock) now() time.Time {
	return c.current
}

func (c *fakeClock) advance(d time.Duration) {
	c.current = c.current.Add(d)
}

type recordingPeerRemover struct {
	mtx     sync.Mutex
	removed []string
	failFor map[string]error
	storage PeerStorage
}

func (r *recordingPeerRemover) RemovePeer(name string) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	r.removed = append(r.removed, name)
	if err, ok := r.failFor[name]; ok {
		return err
	}
	if r.storage != nil {
		return r.storage.DeleteByName(name)
	}
	return nil
}

func (r *recordingPeerRemover) calls() []string {
	r.mtx.Lock()
	defer r.mtx.Unlock()
	calls := append([]string{}, r.removed...)
	sort.Strings(calls)
	return calls
}

var trackerStart = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestActivityTrackerLastSeen(t *testing.T) {
	tests := []struct {
		name     string
		actions  func(tracker *ActivityTracker, clock *fakeClock)
		expected time.Time
	}{
		{
			name:     "never touched peer is seen at creation",
			actions:  func(_ *ActivityTracker, clock *fakeClock) { clock.advance(time.Hour) },
			expected: trackerStart,
		},
		{
			name: "touched peer is seen at touch time",
			actions: func(tracker *ActivityTracker, clock *fakeClock) {
				clock.advance(time.Minute)
				tracker.Touch("peer")
				clock.advance(time.Hour)
			},
			expected: trackerStart.Add(time.Minute),
		},
		{
			name: "latest touch wins",
			actions: func(tracker *ActivityTracker, clock *fakeClock) {
				clock.advance(time.Minute)
				tracker.Touch("peer")
				clock.advance(time.Minute)
				tracker.Touch("peer")
			},
			expected: trackerStart.Add(2 * time.Minute),
		},
		{
			name: "forgotten peer is seen at creation",
			actions: func(tracker *ActivityTracker, clock *fakeClock) {
				clock.advance(time.Minute)
				tracker.Touch("peer")
				tracker.Forget("peer")
			},
			expected: trackerStart,
		},
		{
			name: "touching another peer does not count",
			actions: func(tracker *ActivityTracker, clock *fakeClock) {
				clock.advance(time.Minute)
				tracker.Touch("other")
			},
			expected: trackerStart,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			clock := &fakeClock{current: trackerStart}
			tracker := NewActivityTracker(clock.now)

			// when
			tt.actions(tracker, clock)

			// then
			assert.Equal(t, tt.expected, tracker.LastSeen("peer"))
		})
	}
}

func TestPeerExpirerSweep(t *testing.T) {
	ttl := time.Hour
	tests := []struct {
		name     string
		touched  map[string]time.Duration // offset from trackerStart of the last touch
		sweepAt  time.Duration            // offset from trackerStart of the sweep
		expected []string
	}{
		{
			name:     "nothing expires before the ttl",
			touched:  map[string]time.Duration{"a": 0, "b": 30 * time.Minute, "c": time.Minute},
			sweepAt:  time.Hour,
			expected: nil,
		},
		{
			name:     "peer exactly at the ttl is kept",
			touched:  map[string]time.Duration{"a": time.Minute, "b": time.Minute, "c": 2 * time.Minute},
			sweepAt:  time.Hour + time.Minute,
			expected: nil,
		},
		{
			name:     "only peers older than the ttl are removed",
			touched:  map[string]time.Duration{"a": time.Minute, "b": 50 * time.Minute, "c": 50 * time.Minute},
			sweepAt:  time.Hour + 2*time.Minute,
			expected: []string{"a"},
		},
		{
			name:     "never seen peers count as seen at tracker creation",
			touched:  map[string]time.Duration{"b": 50 * time.Minute},
			sweepAt:  time.Hour + time.Second,
			expected: []string{"a", "c"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			clock := &fakeClock{current: trackerStart}
			tracker := NewActivityTracker(clock.now)
			storage := NewInMemoryPeerStorage()
			for _, name := range []string{"a", "b", "c"} {
				assert.NoError(t, storage.Store(PeerInfo{Name: name}))
			}
			for name, offset := range tt.touched {
				clock.current = trackerStart.Add(offset)
				tracker.Touch(name)
			}
			remover := &recordingPeerRemover{}
			expirer := NewPeerExpirer(storage, tracker, remover, ttl)

			// when
			expirer.Sweep(trackerStart.Add(tt.sweepAt))

			// then
			assert.Equal(t, tt.expected, nilIfEmpty(remover.calls()))
		})
	}
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func TestPeerExpirerSweepLogsRemovalAtInfo(t *testing.T) {
	// given
	hook := test.NewGlobal()
	defer hook.Reset()
	tracker := NewActivityTracker(func() time.Time { return trackerStart })
	storage := NewInMemoryPeerStorage()
	assert.NoError(t, storage.Store(PeerInfo{Name: "stale"}))
	expirer := NewPeerExpirer(storage, tracker, &recordingPeerRemover{}, time.Hour)

	// when
	expirer.Sweep(trackerStart.Add(2 * time.Hour))

	// then
	var infos []string
	for _, entry := range hook.AllEntries() {
		if entry.Level == logrus.InfoLevel {
			infos = append(infos, entry.Message)
		}
	}
	assert.Len(t, infos, 1)
	assert.Contains(t, infos[0], "stale")
}

func TestPeerExpirerSweepContinuesAfterFailureAndRetries(t *testing.T) {
	// given
	hook := test.NewGlobal()
	defer hook.Reset()
	tracker := NewActivityTracker(func() time.Time { return trackerStart })
	storage := NewInMemoryPeerStorage()
	for _, name := range []string{"a", "b", "c"} {
		assert.NoError(t, storage.Store(PeerInfo{Name: name}))
	}
	remover := &recordingPeerRemover{
		failFor: map[string]error{"b": errors.New("wireguard failed")},
		storage: storage,
	}
	expirer := NewPeerExpirer(storage, tracker, remover, time.Hour)

	// when
	expirer.Sweep(trackerStart.Add(2 * time.Hour))

	// then
	assert.Equal(t, []string{"a", "b", "c"}, remover.calls())
	var errorLogged bool
	for _, entry := range hook.AllEntries() {
		if entry.Level == logrus.ErrorLevel {
			assert.Contains(t, entry.Message, "b")
			assert.Contains(t, entry.Message, "wireguard failed")
			errorLogged = true
		}
	}
	assert.True(t, errorLogged)

	// when the removal works again
	delete(remover.failFor, "b")
	expirer.Sweep(trackerStart.Add(3 * time.Hour))

	// then only the failed peer is retried
	assert.Equal(t, []string{"a", "b", "b", "c"}, remover.calls())
	remaining, listErr := storage.List()
	assert.NoError(t, listErr)
	assert.Empty(t, remaining)
}

func TestPeerExpirerInterval(t *testing.T) {
	tests := []struct {
		ttl      time.Duration
		expected time.Duration
	}{
		{ttl: 24 * time.Hour, expected: time.Minute},
		{ttl: 10 * time.Minute, expected: time.Minute},
		{ttl: 5 * time.Minute, expected: 30 * time.Second},
		{ttl: time.Second, expected: 100 * time.Millisecond},
		{ttl: 5 * time.Nanosecond, expected: time.Nanosecond},
	}
	for _, tt := range tests {
		t.Run(tt.ttl.String(), func(t *testing.T) {
			expirer := NewPeerExpirer(NewInMemoryPeerStorage(), NewActivityTracker(time.Now), nil, tt.ttl)
			assert.Equal(t, tt.expected, expirer.Interval())
		})
	}
}

func TestPeerExpirerRunSweepsUntilStopped(t *testing.T) {
	// given
	tracker := NewActivityTracker(time.Now)
	storage := NewInMemoryPeerStorage()
	assert.NoError(t, storage.Store(PeerInfo{Name: "stale"}))
	remover := &recordingPeerRemover{storage: storage}
	expirer := NewPeerExpirer(storage, tracker, remover, 10*time.Millisecond)
	stop := make(chan struct{})
	done := make(chan struct{})

	// when
	go func() {
		expirer.Run(stop)
		close(done)
	}()

	// then
	assert.Eventually(t, func() bool {
		return len(remover.calls()) == 1
	}, time.Second, 5*time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after stop was closed")
	}
}
