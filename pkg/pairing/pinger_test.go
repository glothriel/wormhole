package pairing

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakePinger struct {
	failures int
	calls    int
}

func (p *fakePinger) Ping(_ string) error {
	p.calls++
	if p.calls <= p.failures {
		return fmt.Errorf("ping failure %d", p.calls)
	}
	return nil
}

func TestRetryingPingerSucceedsAfterFailures(t *testing.T) {
	// given
	inner := &fakePinger{failures: 4}
	p := &retryingPinger{pinger: inner, attempts: 30, delay: 0}

	// when
	err := p.Ping("10.0.0.1")

	// then
	assert.NoError(t, err)
	assert.Equal(t, 5, inner.calls)
}

func TestRetryingPingerDoesNotRetryAfterFirstSuccess(t *testing.T) {
	// given
	inner := &fakePinger{failures: 0}
	p := &retryingPinger{pinger: inner, attempts: 30, delay: 0}

	// when
	err := p.Ping("10.0.0.1")

	// then
	assert.NoError(t, err)
	assert.Equal(t, 1, inner.calls)
}

func TestRetryingPingerFailsAfterAllAttempts(t *testing.T) {
	// given
	inner := &fakePinger{failures: 100}
	p := &retryingPinger{pinger: inner, attempts: 7, delay: 0}

	// when
	err := p.Ping("10.0.0.1")

	// then
	require.Error(t, err)
	assert.Equal(t, 7, inner.calls)
	assert.ErrorContains(t, err, "ping failure 7")
	assert.NotContains(t, err.Error(), "ping failure 6")
}

func TestRetryingPingerWrapsLastError(t *testing.T) {
	// given
	lastErr := errors.New("tunnel down")
	p := &retryingPinger{pinger: &errPinger{err: lastErr}, attempts: 3, delay: 0}

	// when
	err := p.Ping("10.0.0.1")

	// then
	assert.ErrorIs(t, err, lastErr)
}

func TestRetryingPingerZeroAttemptsMakesOneAttempt(t *testing.T) {
	// given
	inner := &fakePinger{failures: 100}
	p := &retryingPinger{pinger: inner}

	// when
	err := p.Ping("10.0.0.1")

	// then
	assert.Error(t, err)
	assert.Equal(t, 1, inner.calls)
}

func TestNewKeyCachingPairingClientUsesThirtyAttemptsWithFixedOneSecondDelay(t *testing.T) {
	// when
	c := NewKeyCachingPairingClient(NewInMemoryKeyCachingPairingClientStorage(), nil, nil, nil)

	// then
	kc, ok := c.(*keyCachingPairingClient)
	require.True(t, ok)
	rp, ok := kc.pinger.(*retryingPinger)
	require.True(t, ok)
	assert.Equal(t, uint(30), rp.attempts)
	assert.Equal(t, time.Second, rp.delay)
	assert.IsType(t, &defaultPinger{}, rp.pinger)
}

type errPinger struct {
	err error
}

func (p *errPinger) Ping(_ string) error {
	return p.err
}
