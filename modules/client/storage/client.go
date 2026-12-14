// Package storage is the client: it keeps a file on every copy and reads
// it back from whichever answers.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/httpx"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// Replicas is every copy of the storage. One of them being down must not stop
// reading or writing.
type Replicas struct {
	URLs []string       // copies this one is set up with
	Who  storage.Signer // signs what needs signing
	// storage.Directory, if set, adds the copies the app lists, so a new copy
	// is found without changing anyone's settings
	Directory storage.Directory
}

// copies are the settings' copies and the directory's, each once. A directory
// that cannot be read leaves the settings' copies, which is enough to carry on.
func (r Replicas) copies(ctx context.Context) []string {
	all := slices.Clone(r.URLs)
	if r.Directory != nil {
		if view, err := r.Directory.View(ctx); err == nil {
			all = append(all, view.Copies...)
		}
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// signed does one signed request on one copy.
func (r Replicas) signed(
	ctx context.Context, method, base, path string, body []byte, out any,
) error {
	req := httpx.Request{Method: method, URL: base + path, Out: out,
		Headers: internal.SignedHeaders(r.Who, method, path, body, time.Now())}
	if body != nil {
		req.Body = body
	}
	return httpx.Do(ctx, req)
}

// anyCopy does something on every copy at the same time, so a slow or dead copy
// does not hold up the others, and fails only when no copy did it. do runs in
// several goroutines at once.
func (r Replicas) anyCopy(
	ctx context.Context, do func(base string) error,
) error {
	bases := r.copies(ctx)
	errs := make([]error, len(bases))
	var wg sync.WaitGroup
	for i, base := range bases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = do(base)
		}()
	}
	wg.Wait()
	failed := slices.DeleteFunc(errs, func(
		err error,
	) bool {
		return err == nil
	})
	if len(failed) == len(bases) {
		return fmt.Errorf(
			"no storage copy answered: %w", errors.Join(failed...),
		)
	}
	return nil
}

func (r Replicas) put(ctx context.Context, path string, data []byte) error {
	return r.anyCopy(ctx, func(base string) error {
		return r.signed(ctx, http.MethodPut, base, path, data, nil)
	})
}

// PutBlob stores a file and returns the fingerprint that names it.
func (r Replicas) PutBlob(ctx context.Context, data []byte) (string, error) {
	name := storage.HashHex(data)
	return name, r.put(ctx, "/"+internal.Blobs+"/"+name, data)
}

// Blob returns a file from the first copy whose answer matches its fingerprint.
func (r Replicas) Blob(ctx context.Context, name string) ([]byte, error) {
	last := httpx.ErrNotFound
	for _, base := range r.copies(ctx) {
		var data []byte
		err := httpx.Do(ctx, httpx.Request{
			Method: http.MethodGet,
			URL:    base + "/" + internal.Blobs + "/" + name,
			Out:    &data,
		})
		switch {
		case err != nil:
			last = err
		case storage.HashHex(data) != name:
			last = errors.New("a copy answered with a changed file")
		default:
			return data, nil
		}
	}
	return nil, last
}

// Records returns what each copy holds under name, newest revision first. It
// is empty, with no error, when the copies that answered hold nothing.
func (r Replicas) Records(
	ctx context.Context, name string,
) ([]storage.Record, error) {
	var (
		mu    sync.Mutex
		found []storage.Record
	)
	err := r.anyCopy(ctx, func(base string) error {
		var file storage.Record
		err := r.signed(
			ctx,
			http.MethodGet,
			base,
			"/"+internal.Records+"/"+name,
			nil,
			&file,
		)
		if errors.Is(err, httpx.ErrNotFound) {
			return nil
		}
		if err == nil {
			mu.Lock()
			found = append(found, file)
			mu.Unlock()
		}
		return err
	})
	slices.SortStableFunc(found, func(
		a, b storage.Record,
	) int {
		return b.Rev - a.Rev
	})
	return found, err
}

// PutRecord writes a newer revision of a record.
func (r Replicas) PutRecord(
	ctx context.Context, name string, file storage.Record,
) error {
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	return r.put(ctx, "/"+internal.Records+"/"+name, data)
}

// DeleteRecord replaces a record with a marker, and fails unless every
// copy took it: until then a copy still holds the data.
func (r Replicas) DeleteRecord(
	ctx context.Context, name string, rev int,
) error {
	data, err := json.Marshal(storage.Record{Rev: rev, Deleted: true})
	if err != nil {
		return err
	}
	var failed []error
	for _, base := range r.copies(ctx) {
		if err := r.signed(
			ctx, http.MethodPut, base, "/"+internal.Records+"/"+name, data, nil,
		); err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf(
			"not deleted from every copy: %w", errors.Join(failed...),
		)
	}
	return nil
}

// RecordNames lists the records any copy holds.
func (r Replicas) RecordNames(ctx context.Context) ([]string, error) {
	var (
		mu    sync.Mutex
		names []string
	)
	err := r.anyCopy(ctx, func(base string) error {
		var found []string
		err := r.signed(
			ctx, http.MethodGet, base, "/"+internal.Records, nil, &found,
		)
		mu.Lock()
		names = append(names, found...)
		mu.Unlock()
		return err
	})
	slices.Sort(names)
	return slices.Compact(names), err
}
