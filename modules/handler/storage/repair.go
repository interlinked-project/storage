package storage

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/httpx"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// Run repairs this copy every so often until ctx ends: it fetches what it lacks
// from the other copies the app lists. A copy that was down,
// or is new, fills itself; nobody has to push to it.
func (s *server) Run(ctx context.Context, every time.Duration) {
	for {
		err := s.repair(ctx)
		s.noteRepair(err)
		if err != nil {
			slog.Warn("repair", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// repair makes one pass. It carries on past a copy that does not answer.
func (s *server) repair(ctx context.Context) error {
	view, err := s.app.View(ctx)
	if err != nil {
		return err
	}
	peers := slices.DeleteFunc(slices.Clone(view.Copies), func(a string) bool {
		return a == s.self
	})
	var failed []error
	for _, name := range view.Files {
		if err := s.fetchBlob(ctx, peers, name); err != nil {
			failed = append(failed, err)
		}
	}
	if s.who != nil {
		for _, peer := range peers {
			if err := s.fetchRecord(ctx, peer); err != nil {
				failed = append(failed, err)
			}
		}
	}
	return errors.Join(failed...)
}

// fetchBlob gets a blob from the first peer that has it, if this copy
// does not. A file is kept only if it matches its fingerprint.
func (s *server) fetchBlob(
	ctx context.Context, peers []string, name string,
) error {
	if !internal.ValidName.MatchString(name) {
		return nil
	}
	if _, err := s.store.Size(ctx, internal.Blobs, name); err == nil {
		return nil
	}
	for _, peer := range peers {
		var data []byte
		err := httpx.Do(ctx, httpx.Request{
			Method: http.MethodGet,
			URL:    peer + "/" + internal.Blobs + "/" + name,
			Out:    &data,
		})
		if err == nil && storage.HashHex(data) == name {
			return s.keepBlob(ctx, name, data)
		}
	}
	return errors.New("no copy holds blob " + name[:8])
}

// fetchRecord takes from one peer every record newer than this copy's.
func (s *server) fetchRecord(ctx context.Context, peer string) error {
	get := func(path string, out any) error {
		return httpx.Do(
			ctx,
			httpx.Request{Method: http.MethodGet, URL: peer + path, Out: out,
				Headers: internal.SignedHeaders(
					s.who, http.MethodGet, path, nil, time.Now(),
				)})
	}
	var names []string
	if err := get("/"+internal.Records, &names); err != nil {
		return err
	}
	var failed []error
	for _, name := range names {
		if !internal.ValidName.MatchString(name) {
			continue
		}
		var body []byte
		if err := get("/"+internal.Records+"/"+name, &body); err != nil {
			failed = append(failed, err)
			continue
		}
		var file storage.Record
		if json.Unmarshal(body, &file) != nil || file.Rev < 1 ||
			(file.Deleted && len(file.Data) > 0) {
			continue
		}
		if err := s.keepRecord(
			ctx, name, body, file,
		); err != nil && !errors.Is(err, errNewerHeld) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// RepairEvery is how often a copy looks for what it lacks.
const RepairEvery = time.Minute

// Serve runs one copy: it answers requests and repairs itself until ctx ends.
// who may be nil, and self and settings empty.
func Serve(
	ctx context.Context,
	addr, dir string,
	app storage.Directory,
	who storage.Signer,
	self, settings string,
) error {
	set, err := storage.LoadSettings(settings)
	if err != nil {
		return err // a bucket that is mistyped must not become a folder
	}
	var store storage.Backend = storage.Disk{Dir: dir}
	if set.S3 != nil {
		if store, err = storage.NewS3(*set.S3); err != nil {
			return err
		}
	}
	s := newServerOn(store, app, who, self)
	s.settings = settings
	slog.Info("keeping files in", "where", store.Describe())
	go s.Run(ctx, RepairEvery)
	return httpx.Serve(ctx, addr, s.handler())
}
