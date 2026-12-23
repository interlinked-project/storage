package storage

import (
	"context"
	"errors"
)

// ErrNotFound is what a Backend answers for a file it does not hold.
var ErrNotFound = errors.New("not found")

// Entry is one file a Backend holds.
type Entry struct {
	Name string
	Size int64
}

// Backend is where a copy keeps its files. A file is named by its kind (blobs
// or records) and its name. A copy is the only writer of its backend.
type Backend interface {
	// Get returns the file, or ErrNotFound.
	Get(ctx context.Context, kind, name string) ([]byte, error)
	// Put replaces the file in one step: a reader never sees half of it.
	Put(ctx context.Context, kind, name string, data []byte) error
	// Size is the size of the file, or ErrNotFound.
	Size(ctx context.Context, kind, name string) (int64, error)
	// List returns the files of one kind.
	List(ctx context.Context, kind string) ([]Entry, error)
	// Drive is the free and total bytes of the drive that holds the files.
	// ok is false for a backend that is not a drive, such as a bucket.
	Drive() (free, total int64, ok bool, err error)
	// Describe says where the files are, for the owner.
	Describe() string
}

// Kinds are the two sorts of file a backend holds.
var Kinds = []string{"blobs", "progress"}

// UsedOn adds up what a backend holds.
func UsedOn(ctx context.Context, b Backend) (int64, error) {
	var total int64
	for _, kind := range Kinds {
		entries, err := b.List(ctx, kind)
		if err != nil {
			return 0, err
		}
		for _, e := range entries {
			total += e.Size
		}
	}
	return total, nil
}
