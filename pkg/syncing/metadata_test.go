package syncing

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetadataStorageDelete(t *testing.T) {
	storages := map[string]func(t *testing.T) MetadataStorage{
		"in-memory": func(_ *testing.T) MetadataStorage {
			return NewInMemoryMetadataStorage()
		},
		"bolt": func(t *testing.T) MetadataStorage {
			s, err := NewBoltMetadataStorage(filepath.Join(t.TempDir(), "metadata.db"))
			require.NoError(t, err)
			return s
		},
		"caching": func(t *testing.T) MetadataStorage {
			s, err := NewBoltMetadataStorage(filepath.Join(t.TempDir(), "metadata.db"))
			require.NoError(t, err)
			return NewCachingMetadataStorage(s)
		},
	}
	for name, factory := range storages {
		t.Run(name, func(t *testing.T) {
			// given
			storage := factory(t)
			require.NoError(t, storage.Set("p1", Metadata{"k": "v1"}))
			require.NoError(t, storage.Set("p2", Metadata{"k": "v2"}))

			// when
			deleteErr := storage.Delete("p1")

			// then
			assert.NoError(t, deleteErr)
			_, getErr := storage.Get("p1")
			assert.ErrorIs(t, getErr, ErrPeerNotFound)
			p2, p2Err := storage.Get("p2")
			assert.NoError(t, p2Err)
			assert.Equal(t, Metadata{"k": "v2"}, p2)
			items, listErr := storage.List()
			assert.NoError(t, listErr)
			assert.Len(t, items, 1)
			assert.NoError(t, storage.Delete("missing"))
		})
	}
}

func TestCachingMetadataStorageDeleteRemovesFromChild(t *testing.T) {
	// given
	child := NewInMemoryMetadataStorage()
	storage := NewCachingMetadataStorage(child)
	require.NoError(t, storage.Set("p1", Metadata{"k": "v"}))

	// when
	require.NoError(t, storage.Delete("p1"))

	// then
	_, childErr := child.Get("p1")
	assert.ErrorIs(t, childErr, ErrPeerNotFound)
	_, getErr := storage.Get("p1")
	assert.ErrorIs(t, getErr, ErrPeerNotFound)
}
