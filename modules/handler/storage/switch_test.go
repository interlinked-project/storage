package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	storageclient "github.com/interlinked-project/storage/modules/client/storage"
	"github.com/interlinked-project/storage/modules/internal/fakes3"
	storage "github.com/interlinked-project/storage/modules/service/storage"
)

func bucketSettings(url string) *storage.S3Settings {
	return &storage.S3Settings{
		Endpoint: url, Region: "us-east-1", Bucket: "bucket",
		AccessKey: "AKIAEXAMPLE", SecretKey: "secret-example",
	}
}

// liveCopy is a copy on a disk with a settings file, watching it fast.
func liveCopy(t *testing.T, on bool) (*server, *storageclient.Replicas, string) {
	t.Helper()
	teacher := identity(t, 1)
	s := newServer(t.TempDir(), fixed{Writers: []string{teacher.Signer()}}, nil, "")
	s.settings = filepath.Join(t.TempDir(), "s.json")
	s.s3 = on
	s.open = openBucket
	server := httptest.NewServer(s.handler())
	t.Cleanup(server.Close)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go s.Watch(ctx, 10*time.Millisecond)
	return s, &storageclient.Replicas{URLs: []string{server.URL}, Who: teacher},
		s.settings
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("did not happen: ", what)
}

func TestTheCopyMovesToABucketWithoutARestart(t *testing.T) {
	s, files, path := liveCopy(t, true)
	blob, err := files.PutBlob(t.Context(), []byte("a lesson"))
	if err != nil {
		t.Fatal(err)
	}
	if err := files.PutRecord(
		t.Context(), name, storage.Record{Rev: 3, Data: []byte("x")},
	); err != nil {
		t.Fatal(err)
	}
	bucket := fakes3.New(t)
	if err := storage.SaveSettings(path, storage.Settings{
		CapBytes: 300 << 20, S3: bucketSettings(bucket.URL),
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the bucket holds the files", func() bool {
		return kept(bucket) == 2 && strings.Contains(s.be().Describe(), "bucket")
	})
	// it keeps answering, now from the bucket, and takes new files there
	got, err := files.Blob(t.Context(), blob)
	if err != nil || string(got) != "a lesson" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := files.PutBlob(t.Context(), []byte("another")); err != nil {
		t.Fatal(err)
	}
	if kept(bucket) != 3 {
		t.Fatalf("the new file did not go to the bucket: %v", bucket.Files())
	}
	if s.used.Load() == 0 {
		t.Fatal("the total was not recomputed")
	}

	// and back: the disk gets what it lacks, nothing is deleted
	if err := storage.SaveSettings(path, storage.Settings{CapBytes: 300 << 20}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "back on the disk", func() bool {
		return !strings.Contains(s.be().Describe(), "bucket")
	})
	if kept(bucket) != 3 {
		t.Fatal("something was deleted from the bucket")
	}
	if _, err := files.Blob(t.Context(), blob); err != nil {
		t.Fatal(err)
	}
}

func TestAMoveNeverReplacesANewerRecord(t *testing.T) {
	ctx := context.Background()
	bucket := fakes3.New(t)
	to, err := storage.NewS3(*bucketSettings(bucket.URL))
	if err != nil {
		t.Fatal(err)
	}
	from := storage.Disk{Dir: t.TempDir()}
	put := func(b storage.Backend, rev int, data string) {
		raw, _ := json.Marshal(storage.Record{Rev: rev, Data: []byte(data)})
		if err := b.Put(ctx, "progress", name, raw); err != nil {
			t.Fatal(err)
		}
	}
	put(from, 1, "old")
	put(to, 2, "newer")
	if _, _, err := storage.Migrate(ctx, from, to); err != nil {
		t.Fatal(err)
	}
	raw, _ := to.Get(ctx, "progress", name)
	var rec storage.Record
	_ = json.Unmarshal(raw, &rec)
	if rec.Rev != 2 || string(rec.Data) != "newer" {
		t.Fatalf("%+v", rec)
	}
}

func TestWithTheFlagOffTheCopyStaysOnItsDiskAndSaysWhy(t *testing.T) {
	s, files, path := liveCopy(t, false)
	blob, err := files.PutBlob(t.Context(), []byte("a lesson"))
	if err != nil {
		t.Fatal(err)
	}
	bucket := fakes3.New(t)
	if err := storage.SaveSettings(path, storage.Settings{
		CapBytes: 300 << 20, S3: bucketSettings(bucket.URL),
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the reason is shown", func() bool {
		s.info.Lock()
		defer s.info.Unlock()
		return errors.Is(errors.New(s.backendError), storage.ErrS3Off) ||
			s.backendError == storage.ErrS3Off.Error()
	})
	if kept(bucket) != 0 || strings.Contains(s.be().Describe(), "bucket") {
		t.Fatal("the copy used the bucket with the flag off")
	}
	if _, err := files.Blob(t.Context(), blob); err != nil {
		t.Fatal(err)
	}
}

func TestABucketThatFailsLeavesTheCopyWhereItWas(t *testing.T) {
	s, files, path := liveCopy(t, true)
	if _, err := files.PutBlob(t.Context(), []byte("a lesson")); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveSettings(path, storage.Settings{
		CapBytes: 300 << 20, S3: bucketSettings("http://127.0.0.1:1"),
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failure is shown", func() bool {
		s.info.Lock()
		defer s.info.Unlock()
		return s.backendError != ""
	})
	if strings.Contains(s.be().Describe(), "127.0.0.1") || s.moving.Load() {
		t.Fatal("the copy moved or is stuck moving")
	}
	if strings.Contains(s.backendError, "secret-example") {
		t.Fatal("the error shows the secret key")
	}
}

// kept counts the files of the copy in the bucket, not the one the check leaves.
func kept(b *fakes3.Bucket) int {
	n := 0
	for k := range b.Files() {
		if strings.HasPrefix(k, "blobs/") || strings.HasPrefix(k, "progress/") {
			n++
		}
	}
	return n
}

func TestFilesWrittenDuringAMoveAreNotLost(t *testing.T) {
	s, files, path := liveCopy(t, true)
	bucket := fakes3.New(t)
	stop := make(chan struct{})
	done := make(chan []string)
	go func() {
		var written []string
		for i := 0; ; i++ {
			select {
			case <-stop:
				done <- written
				return
			default:
			}
			n, err := files.PutBlob(t.Context(), []byte(strings.Repeat("x", i+1)))
			if err == nil {
				written = append(written, n)
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	if err := storage.SaveSettings(path, storage.Settings{
		CapBytes: 300 << 20, S3: bucketSettings(bucket.URL),
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "moved", func() bool {
		return strings.Contains(s.be().Describe(), "bucket")
	})
	time.Sleep(50 * time.Millisecond)
	close(stop)
	written := <-done
	if len(written) == 0 {
		t.Fatal("nothing was written")
	}
	for _, name := range written {
		if _, err := files.Blob(t.Context(), name); err != nil {
			t.Fatalf("%.8s lost: %v", name, err)
		}
		if _, ok := bucket.Files()["blobs/"+name]; !ok {
			t.Fatalf("%.8s is not in the bucket", name)
		}
	}
}
