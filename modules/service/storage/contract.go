// Package storage keeps an app's files on several copies: the types both sides
// share. A blob is named by its
// fingerprint and never changes. A record is replaced only by a higher
// revision, and deleting it leaves a marker, so an older copy cannot bring it
// back. The app encrypts what is private, and says through a Directory who may
// write, which copies there are and which blobs every copy should hold.
package storage

import (
	"context"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
)

// View is what an app says about its storage.
type View struct {
	// Writers are the public signing keys, in hex, that may write and read
	// records
	Writers []string `json:"writers"`
	// Copies are the public addresses of the storage copies
	Copies []string `json:"copies"`
	// Files are the fingerprints of the blobs every copy should hold
	Files []string `json:"files"`
}

// Directory tells the storage what the app knows: a file, a database, anything.
type Directory interface {
	View(ctx context.Context) (View, error)
}

// Record is a small file that is rewritten. The storage reads only Rev and
// Deleted; Data is the app's, encrypted by it.
type Record struct {
	Rev     int    `json:"rev"`
	Key     int    `json:"key,omitempty"` // which of the app's keys sealed Data
	Deleted bool   `json:"deleted,omitempty"`
	Data    []byte `json:"data,omitempty"`
}

// Signer signs requests to a copy.
type Signer = internal.Signer

// Status is what a copy says about itself, for an editor that lets the owner
// choose copies. It names no person and no record.
type Status struct {
	// blobs the app lists, and how many of them this copy holds
	FilesExpected int `json:"files_expected"`
	FilesHeld     int `json:"files_held"`
	// first 8 characters of each
	Missing []string `json:"missing,omitempty"`
	// when this copy last looked for what it lacks, and what went wrong
	RepairedAt  time.Time `json:"repaired_at,omitzero"`
	RepairError string    `json:"repair_error,omitempty"`
	// the running total of what is kept, in bytes
	Used int64 `json:"used"`
	// where the files are kept now, for the owner; no keys
	Backend string `json:"backend,omitempty"`
	// set while the files are being moved to another backend
	Moving bool `json:"moving,omitempty"`
	// what went wrong the last time the owner asked for another backend
	BackendError string `json:"backend_error,omitempty"`
}
