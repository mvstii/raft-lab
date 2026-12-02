package sim

import (
	"testing"

	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/storage/storagetest"
)

func TestMemDiskConformance(t *testing.T) {
	storagetest.Run(t, func(t *testing.T) func() storage.Store {
		d := &memDisk{}
		return func() storage.Store { return d }
	})
}

func TestMemDiskSnapshotConformance(t *testing.T) {
	storagetest.RunSnapshot(t, func(t *testing.T) func() storage.Store {
		d := &memDisk{}
		return func() storage.Store { return d }
	})
}
