package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glothriel/wormhole/pkg/pairing"
	"github.com/glothriel/wormhole/pkg/syncing"
	"github.com/stretchr/testify/assert"
)

type recordingRemovalStep struct {
	calls *[]string
	err   error
}

func (s recordingRemovalStep) DeletePeer(name string) error {
	*s.calls = append(*s.calls, "pairing.DeletePeer:"+name)
	return s.err
}

func (s recordingRemovalStep) ForgetPeer(name string) error {
	*s.calls = append(*s.calls, "syncing.ForgetPeer:"+name)
	return s.err
}

func (s recordingRemovalStep) Forget(name string) {
	*s.calls = append(*s.calls, "activity.Forget:"+name)
}

func TestPeerRemoverCallsStepsInOrder(t *testing.T) {
	var calls []string
	step := recordingRemovalStep{calls: &calls}

	err := NewPeerRemover(step, step, step).RemovePeer("peer1")

	assert.NoError(t, err)
	assert.Equal(t, []string{
		"pairing.DeletePeer:peer1",
		"syncing.ForgetPeer:peer1",
		"activity.Forget:peer1",
	}, calls)
}

func TestPeerRemoverStopsWhenPairingDeleteFails(t *testing.T) {
	var calls []string
	deleteErr := errors.New("reload failed")

	err := NewPeerRemover(
		recordingRemovalStep{calls: &calls, err: deleteErr},
		recordingRemovalStep{calls: &calls},
		recordingRemovalStep{calls: &calls},
	).RemovePeer("peer1")

	assert.ErrorIs(t, err, deleteErr)
	assert.Equal(t, []string{"pairing.DeletePeer:peer1"}, calls)
}

func TestPeerRemoverForgetsActivityAndReturnsErrorWhenSyncingForgetFails(t *testing.T) {
	var calls []string
	forgetErr := errors.New("bolt failed")

	err := NewPeerRemover(
		recordingRemovalStep{calls: &calls},
		recordingRemovalStep{calls: &calls, err: forgetErr},
		recordingRemovalStep{calls: &calls},
	).RemovePeer("peer1")

	assert.ErrorIs(t, err, forgetErr)
	assert.Equal(t, []string{
		"pairing.DeletePeer:peer1",
		"syncing.ForgetPeer:peer1",
		"activity.Forget:peer1",
	}, calls)
}

type fakePeerRemover struct {
	removed []string
	err     error
}

func (f *fakePeerRemover) RemovePeer(name string) error {
	f.removed = append(f.removed, name)
	return f.err
}

func deletePeerRequest(t *testing.T, remover pairing.PeerRemover, name string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	settings := NewServerSettings().WithBasicAuth("user", "pass")
	engine := NewAdminAPI([]Controller{
		NewPeersController(pairing.NewInMemoryPeerStorage(), syncing.NewInMemoryMetadataStorage(), remover),
	}, settings)

	req := httptest.NewRequest(http.MethodDelete, "/api/peers/v1/"+name, nil)
	req.SetBasicAuth("user", "pass")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestDeletePeerEndpointReturns204OnSuccess(t *testing.T) {
	remover := &fakePeerRemover{}

	rec := deletePeerRequest(t, remover, "peer1")

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, []string{"peer1"}, remover.removed)
}

func TestDeletePeerEndpointReturns500OnError(t *testing.T) {
	remover := &fakePeerRemover{err: pairing.ErrPeerDoesNotExist}

	rec := deletePeerRequest(t, remover, "peer1")

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "failed to delete peer peer1")
	assert.Equal(t, []string{"peer1"}, remover.removed)
}
