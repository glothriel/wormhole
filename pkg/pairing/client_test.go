package pairing

import (
	"errors"
	"testing"

	"github.com/glothriel/wormhole/pkg/wg"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type clientFakeChildClient struct {
	response Response
	err      error
	calls    int
}

func (c *clientFakeChildClient) Pair() (Response, error) {
	c.calls++
	return c.response, c.err
}

type clientFakePinger struct {
	err   error
	calls int
}

func (p *clientFakePinger) Ping(_ string) error {
	p.calls++
	return p.err
}

type clientNoopReloader struct{}

func (r *clientNoopReloader) Update(_ wg.Config) error {
	return nil
}

func clientCachedResponse() Response {
	return Response{
		Name:             "server",
		AssignedIP:       "192.168.11.6",
		InternalServerIP: "192.168.11.1",
		Wireguard:        ResponseWireguardConfig{PublicKey: "old-key", Endpoint: "old.example.com:51820"},
		Metadata:         map[string]string{},
	}
}

func clientNewResponse() Response {
	return Response{
		Name:             "server",
		AssignedIP:       "192.168.11.7",
		InternalServerIP: "192.168.11.1",
		Wireguard:        ResponseWireguardConfig{PublicKey: "new-key", Endpoint: "new.example.com:51820"},
		Metadata:         map[string]string{},
	}
}

func newTestKeyCachingPairingClient(
	storage KeyCachingPairingClientStorage, child Client, p pinger,
) *keyCachingPairingClient {
	return &keyCachingPairingClient{
		client:     child,
		storage:    storage,
		wgConfig:   &wg.Config{},
		wgReloader: &clientNoopReloader{},
		pinger:     p,
	}
}

func clientWarnings(hook *test.Hook) []string {
	messages := []string{}
	for _, entry := range hook.AllEntries() {
		if entry.Level == logrus.WarnLevel {
			messages = append(messages, entry.Message)
		}
	}
	return messages
}

func TestKeyCachingPairingClientUsesCacheWhenPingSucceeds(t *testing.T) {
	// given
	storage := NewInMemoryKeyCachingPairingClientStorage()
	require.NoError(t, storage.Set(clientCachedResponse()))
	child := &clientFakeChildClient{response: clientNewResponse()}
	p := &clientFakePinger{}
	client := newTestKeyCachingPairingClient(storage, child, p)

	// when
	response, err := client.Pair()

	// then
	assert.NoError(t, err)
	assert.Equal(t, clientCachedResponse(), response)
	assert.Equal(t, 0, child.calls)
	assert.Equal(t, 1, p.calls)
	assert.Equal(t, "192.168.11.6", client.wgConfig.Address)
}

func TestKeyCachingPairingClientKeepsCacheWhenChildPairFails(t *testing.T) {
	// given
	hook := test.NewGlobal()
	defer hook.Reset()
	storage := NewInMemoryKeyCachingPairingClientStorage()
	require.NoError(t, storage.Set(clientCachedResponse()))
	pairErr := errors.New("psk rejected")
	child := &clientFakeChildClient{err: pairErr}
	client := newTestKeyCachingPairingClient(storage, child, &clientFakePinger{err: errors.New("no pong")})

	// when
	response, err := client.Pair()

	// then
	assert.ErrorIs(t, err, pairErr)
	assert.Equal(t, Response{}, response)
	assert.Equal(t, 1, child.calls)
	stored, getErr := storage.Get()
	assert.NoError(t, getErr)
	assert.Equal(t, clientCachedResponse(), stored)
	warnings := clientWarnings(hook)
	require.NotEmpty(t, warnings)
	last := warnings[len(warnings)-1]
	assert.Contains(t, last, "psk rejected")
	assert.Contains(t, last, "keeping the cached pairing")
	assert.Contains(t, last, "tunnel will be retried")
}

func TestKeyCachingPairingClientStoresNewResponseWhenChildPairSucceeds(t *testing.T) {
	// given
	storage := NewInMemoryKeyCachingPairingClientStorage()
	require.NoError(t, storage.Set(clientCachedResponse()))
	child := &clientFakeChildClient{response: clientNewResponse()}
	client := newTestKeyCachingPairingClient(storage, child, &clientFakePinger{err: errors.New("no pong")})

	// when
	response, err := client.Pair()

	// then
	assert.NoError(t, err)
	assert.Equal(t, clientNewResponse(), response)
	assert.Equal(t, 1, child.calls)
	stored, getErr := storage.Get()
	assert.NoError(t, getErr)
	assert.Equal(t, clientNewResponse(), stored)
}

func TestKeyCachingPairingClientWithoutCacheReturnsChildError(t *testing.T) {
	// given
	hook := test.NewGlobal()
	defer hook.Reset()
	storage := NewInMemoryKeyCachingPairingClientStorage()
	pairErr := errors.New("psk rejected")
	child := &clientFakeChildClient{err: pairErr}
	p := &clientFakePinger{}
	client := newTestKeyCachingPairingClient(storage, child, p)

	// when
	_, err := client.Pair()

	// then
	assert.ErrorIs(t, err, pairErr)
	assert.Equal(t, 0, p.calls)
	_, getErr := storage.Get()
	assert.Error(t, getErr)
	for _, warning := range clientWarnings(hook) {
		assert.NotContains(t, warning, "keeping the cached pairing")
	}
}
