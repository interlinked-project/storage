package storage

import (
	"context"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"

	storageclient "github.com/interlinked-project/storage/modules/client/storage"
	storage "github.com/interlinked-project/storage/modules/service/storage"
)

// bucket is a Backend that is not a drive, kept in memory.
type bucket struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (b *bucket) Get(_ context.Context, kind, n string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.files[kind+"/"+n]
	if !ok {
		return nil, storage.ErrNotFound
	}
	return data, nil
}

func (b *bucket) Put(_ context.Context, kind, n string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[kind+"/"+n] = append([]byte(nil), data...)
	return nil
}

func (b *bucket) Size(ctx context.Context, kind, n string) (int64, error) {
	data, err := b.Get(ctx, kind, n)
	return int64(len(data)), err
}

func (b *bucket) List(_ context.Context, kind string) ([]storage.Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []storage.Entry
	for k, v := range b.files {
		if len(k) > len(kind) && k[:len(kind)+1] == kind+"/" {
			out = append(out, storage.Entry{Name: k[len(kind)+1:], Size: int64(len(v))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (b *bucket) Drive() (int64, int64, bool, error) { return 0, 0, false, nil }
func (b *bucket) Describe() string                   { return "memory" }

func TestACopyWorksOnAnyBackend(t *testing.T) {
	teacher := identity(t, 1)
	store := &bucket{files: map[string][]byte{}}
	s := newServerOn(store, fixed{Writers: []string{teacher.Signer()}}, nil, "")
	// a margin of free drive space means nothing for a bucket
	server := httptest.NewServer(s.handler())
	t.Cleanup(server.Close)
	files := storageclient.Replicas{URLs: []string{server.URL}, Who: teacher}

	blob, err := files.PutBlob(t.Context(), []byte("a lesson"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := files.Blob(t.Context(), blob)
	if err != nil || string(got) != "a lesson" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := files.PutRecord(
		t.Context(), name, storage.Record{Rev: 1, Data: []byte("x")},
	); err != nil {
		t.Fatal(err)
	}
	if files.PutRecord(
		t.Context(), name, storage.Record{Rev: 1, Data: []byte("y")},
	) == nil {
		t.Error("an equal revision replaced the record")
	}
	if len(store.files) != 2 {
		t.Fatalf("the backend holds %d files: %v", len(store.files), store.files)
	}
	if s.used.Load() != int64(len("a lesson"))+int64(len(store.files["progress/"+name])) {
		t.Errorf("running total %d", s.used.Load())
	}
}
