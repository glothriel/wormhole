package cmd

import (
	"flag"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/urfave/cli/v2"
)

func peerTTLContext(t *testing.T, args ...string) *cli.Context {
	t.Helper()
	set := flag.NewFlagSet("server", flag.ContinueOnError)
	assert.NoError(t, peerTTLFlag.Apply(set))
	assert.NoError(t, set.Parse(args))
	return cli.NewContext(cli.NewApp(), set, nil)
}

func TestGetPeerTTL(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want time.Duration
	}{
		{name: "default is 24h", args: nil, want: 24 * time.Hour},
		{name: "zero disables", args: []string{"--peer-ttl=0"}, want: 0},
		{name: "custom value", args: []string{"--peer-ttl=90m"}, want: 90 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ttl, err := getPeerTTL(peerTTLContext(t, tt.args...))

			assert.NoError(t, err)
			assert.Equal(t, tt.want, ttl)
		})
	}
}

func TestGetPeerTTLRejectsNegative(t *testing.T) {
	_, err := getPeerTTL(peerTTLContext(t, "--peer-ttl=-1h"))

	assert.ErrorContains(t, err, "--peer-ttl")
}
