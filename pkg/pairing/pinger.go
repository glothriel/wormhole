package pairing

import (
	"fmt"
	"time"

	"github.com/avast/retry-go/v4"
	"github.com/go-ping/ping" //nolint:staticcheck // deprecated package, but still functional
)

type pinger interface {
	Ping(address string) error
}

type defaultPinger struct{}

func (p *defaultPinger) Ping(address string) error {
	pinger, pingerErr := ping.NewPinger(address)
	if pingerErr != nil {
		return fmt.Errorf("failed to create pinger: %v", pingerErr)
	}
	pinger.Count = 3
	pinger.Timeout = 3 * time.Second
	runErr := pinger.Run()
	if runErr != nil {
		return fmt.Errorf("failed to run pinger: %v", runErr)
	}
	if pinger.Statistics().PacketsRecv == 0 {
		return fmt.Errorf("failed to ping server %s over the tunnel", address)
	}
	return nil
}

// retryingPinger retries the inner pinger up to attempts times with a fixed delay between attempts.
type retryingPinger struct {
	pinger   pinger
	attempts uint
	delay    time.Duration
}

// Ping returns nil on the first successful attempt of the inner pinger, or an error wrapping
// its last error after all attempts failed. Zero attempts are treated as a single attempt
// (retry-go would otherwise retry forever).
func (p *retryingPinger) Ping(address string) error {
	attempts := max(p.attempts, 1)
	err := retry.Do(func() error {
		return p.pinger.Ping(address)
	},
		retry.Attempts(attempts),
		retry.Delay(p.delay),
		retry.DelayType(retry.FixedDelay),
		retry.LastErrorOnly(true),
	)
	if err != nil {
		return fmt.Errorf("server %s not reachable over the tunnel after %d attempts: %w", address, attempts, err)
	}
	return nil
}
