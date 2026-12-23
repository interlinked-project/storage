// Package storage is one copy's server: it answers requests and repairs
// itself from the other copies.
package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/httpx"
	storage "github.com/interlinked-project/storage/modules/service/storage"
)

const maxFile = 6 << 20 // a sealed file of up to 5 MB, with room

type server struct {
	store storage.Backend
	app   storage.Directory
	// who signs requests to the other copies when repairing; none means only
	// blobs are repaired, which anyone may read
	who storage.Signer
	// self is this copy's own public address, so it does not repair from itself
	self string
	// how the last repair went, for the status page
	repairedAt  time.Time
	repairError string
	// the owner's settings file, "" for the defaults
	settings string
	// one writer at a time: used is the running total of what is kept, and a
	// record compares revisions first
	mu   sync.Mutex
	used int64
}

// Handler serves one copy kept in dir. Anyone reads blobs; everything else is
// for those the app lets write.
func Handler(
	dir string, app storage.Directory,
) http.Handler {
	return newServer(dir, app, nil, "").handler()
}

func newServer(
	dir string, app storage.Directory, who storage.Signer, self string,
) *server {
	return newServerOn(storage.Disk{Dir: dir}, app, who, self)
}

// newServerOn is a copy that keeps its files in store.
func newServerOn(
	store storage.Backend, app storage.Directory, who storage.Signer, self string,
) *server {
	used, err := storage.UsedOn(context.Background(), store)
	if err != nil {
		slog.Error("cannot add up what is kept", "error", err)
	}
	return &server{store: store, app: app, who: who, self: self, used: used}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /blobs/{name}", s.getBlob)
	mux.HandleFunc("PUT /blobs/{name}", s.members(s.putBlob))
	mux.HandleFunc("GET /progress/{name}", s.members(s.getRecord))
	mux.HandleFunc("PUT /progress/{name}", s.members(s.putRecord))
	mux.HandleFunc("GET /progress", s.members(s.list))
	return mux
}

type memberHandler func(w http.ResponseWriter, r *http.Request, body []byte)

// members lets through requests signed by one the app lets write.
func (s *server) members(next memberHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFile))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		signer, ok := internal.SignedBy(r, body, time.Now())
		if !ok {
			http.Error(w, "not signed", http.StatusForbidden)
			return
		}
		view, err := s.app.View(r.Context())
		if err != nil {
			fail(w, "cannot check who signed", err)
			return
		}
		if !slices.Contains(view.Writers, signer) {
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
		next(w, r, body)
	}
}

func fail(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "error", err)
	http.Error(w, what, http.StatusInternalServerError)
}

// requestName is the name in the request, or false after refusing it.
func requestName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	if !internal.ValidName.MatchString(name) {
		http.Error(w, "bad name", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

func (s *server) send(
	w http.ResponseWriter, r *http.Request, kind, name string,
) {
	data, err := s.store.Get(r.Context(), kind, name)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		fail(w, "cannot read", err)
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	}
}

func (s *server) getBlob(w http.ResponseWriter, r *http.Request) {
	if name, ok := requestName(w, r); ok {
		s.send(w, r, internal.Blobs, name)
	}
}

func (s *server) putBlob(w http.ResponseWriter, r *http.Request, body []byte) {
	name, ok := requestName(w, r)
	if !ok {
		return
	}
	if storage.HashHex(body) != name {
		http.Error(w, "bad file", http.StatusBadRequest)
		return
	}
	switch err := s.keepBlob(r.Context(), name, body); {
	case errors.Is(err, errFull):
		http.Error(w, errFull.Error(), http.StatusInsufficientStorage)
	case err != nil:
		fail(w, "cannot write", err)
	}
}

// keepBlob writes a blob, unless it is already kept.
func (s *server) keepBlob(
	ctx context.Context, name string, body []byte,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch _, err := s.store.Size(ctx, internal.Blobs, name); {
	case err == nil:
		return nil
	case !errors.Is(err, storage.ErrNotFound):
		return err
	}
	return s.write(ctx, internal.Blobs, name, body, true)
}

func (s *server) getRecord(w http.ResponseWriter, r *http.Request, _ []byte) {
	if name, ok := requestName(w, r); ok {
		s.send(w, r, internal.Records, name)
	}
}

func (s *server) putRecord(
	w http.ResponseWriter, r *http.Request, body []byte,
) {
	name, ok := requestName(w, r)
	if !ok {
		return
	}
	var next storage.Record
	if err := json.Unmarshal(body, &next); err != nil || next.Rev < 1 ||
		(next.Deleted && len(next.Data) > 0) {
		http.Error(w, "bad record", http.StatusBadRequest)
		return
	}
	switch err := s.keepRecord(r.Context(), name, body, next); {
	case errors.Is(err, errNewerHeld):
		http.Error(w, "a newer revision is held", http.StatusConflict)
	case errors.Is(err, errFull):
		http.Error(w, errFull.Error(), http.StatusInsufficientStorage)
	case err != nil:
		fail(w, "cannot write", err)
	}
}

var errNewerHeld = errors.New("a newer revision is held")

// keepRecord writes a record unless one of the same or a later
// revision is already held.
func (s *server) keepRecord(
	ctx context.Context, name string, body []byte, next storage.Record,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.store.Get(ctx, internal.Records, name)
	switch {
	case errors.Is(err, storage.ErrNotFound):
	case err != nil:
		return err
	case bytes.Equal(old, body):
		return nil // the same write again
	default:
		var held storage.Record
		if err := json.Unmarshal(old, &held); err != nil {
			return err
		}
		if next.Rev <= held.Rev {
			return errNewerHeld
		}
	}
	return s.write(ctx, internal.Records, name, body, false)
}

func (s *server) list(w http.ResponseWriter, r *http.Request, _ []byte) {
	entries, err := s.store.List(r.Context(), internal.Records)
	if err != nil {
		fail(w, "cannot list", err)
		return
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name)
	}
	httpx.WriteJSON(w, names)
}
