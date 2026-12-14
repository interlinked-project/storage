package storage

import (
	"bytes"
	"context"
	storageclient "github.com/interlinked-project/storage/modules/client/storage"
	"github.com/interlinked-project/storage/modules/internal"
	storage "github.com/interlinked-project/storage/modules/service/storage"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fixed storage.View

func (f fixed) View(context.Context) (storage.View, error) {
	return storage.View(f), nil
}

func identity(t *testing.T, b byte) storage.Key {
	t.Helper()
	id, err := storage.NewKey(bytes.Repeat([]byte{b}, storage.SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

var name = strings.Repeat("a", 64)

func copyOf(t *testing.T, teacher storage.Key) string {
	t.Helper()
	s := httptest.NewServer(
		Handler(t.TempDir(), fixed{Writers: []string{teacher.Signer()}}),
	)
	t.Cleanup(s.Close)
	return s.URL
}

func TestAnOlderRevisionCannotReplaceANewerOne(t *testing.T) {
	teacher := identity(t, 1)
	files := storageclient.Replicas{
		URLs: []string{copyOf(t, teacher)}, Who: teacher,
	}
	put := func(rev int, data string) error {
		return files.PutRecord(
			t.Context(),
			name,
			storage.Record{Rev: rev, Data: []byte(data)},
		)
	}
	if err := put(2, "newer"); err != nil {
		t.Fatal(err)
	}
	if err := put(2, "newer"); err != nil {
		t.Error("the same write again:", err)
	}
	if put(1, "older") == nil || put(2, "other") == nil {
		t.Error("an older or equal revision replaced the file")
	}
}

func TestACopyThatMissedADeletionDoesNotBringItBack(t *testing.T) {
	teacher := identity(t, 1)
	first, second := copyOf(t, teacher), copyOf(t, teacher)
	both := storageclient.Replicas{URLs: []string{first, second}, Who: teacher}
	if err := both.PutRecord(
		t.Context(), name, storage.Record{Rev: 1, Data: []byte("x")},
	); err != nil {
		t.Fatal(err)
	}
	only := storageclient.Replicas{URLs: []string{first}, Who: teacher}
	if err := only.DeleteRecord(t.Context(), name, 2); err != nil {
		t.Fatal(err)
	}
	got, err := both.Records(t.Context(), name)
	if err != nil || len(got) != 2 || !got[0].Deleted {
		t.Fatalf("the marker must come first: %+v %v", got, err)
	}
}

func TestOnlyMembersGetPastTheDoor(t *testing.T) {
	teacher, stranger := identity(t, 1), identity(t, 2)
	url := copyOf(t, teacher)
	status := func(headers map[string]string) int {
		req, err := http.NewRequestWithContext(
			t.Context(), http.MethodGet, url+"/progress", nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	now := time.Now()
	tests := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{
			"the teacher",
			internal.SignedHeaders(teacher, "GET", "/progress", nil, now),
			200,
		},
		{"no signature", nil, 403},
		{
			"a stranger",
			internal.SignedHeaders(stranger, "GET", "/progress", nil, now),
			403,
		},
		{"an old signature", internal.SignedHeaders(
			teacher, "GET", "/progress", nil, now.Add(-time.Hour),
		), 403},
		{
			"signed for another request",
			internal.SignedHeaders(teacher, "PUT", "/progress", nil, now),
			403,
		},
	}
	for _, tt := range tests {
		if got := status(tt.headers); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestANewCopyFillsItselfFromTheListedCopies(t *testing.T) {
	teacher := identity(t, 1)
	old := httptest.NewServer(
		Handler(t.TempDir(), fixed{Writers: []string{teacher.Signer()}}),
	)
	t.Cleanup(old.Close)
	held := storageclient.Replicas{URLs: []string{old.URL}, Who: teacher}
	lesson, err := held.PutBlob(t.Context(), []byte("a lesson"))
	if err != nil {
		t.Fatal(err)
	}
	if err := held.PutRecord(
		t.Context(), name, storage.Record{Rev: 3, Data: []byte("score")},
	); err != nil {
		t.Fatal(err)
	}

	// the app lists the old copy and a file; the new copy knows nothing else
	state := fixed{
		Writers: []string{teacher.Signer()},
		Copies:  []string{old.URL, "http://127.0.0.1:1"},
		Files:   []string{lesson, strings.Repeat("b", 64)},
	}
	fresh := newServer(t.TempDir(), state, teacher, "")
	// one listed copy is down and one answer is missing: the rest still gets
	// copied
	if err := fresh.repair(t.Context()); err == nil {
		t.Error("a missing lesson file and a dead copy went unnoticed")
	}
	mine := httptest.NewServer(fresh.handler())
	t.Cleanup(mine.Close)
	got := storageclient.Replicas{URLs: []string{mine.URL}, Who: teacher}
	if data, err := got.Blob(t.Context(), lesson); err != nil ||
		string(data) != "a lesson" {
		t.Errorf("lesson file: %q %v", data, err)
	}
	files, err := got.Records(t.Context(), name)
	if err != nil || len(files) != 1 || files[0].Rev != 3 {
		t.Errorf("progress: %+v %v", files, err)
	}
}

func TestCopiesOnTheLedgerAreFoundWithoutSettings(t *testing.T) {
	teacher := identity(t, 1)
	listed := copyOf(t, teacher)
	state := fixed{
		Writers: []string{teacher.Signer()}, Copies: []string{listed},
	}
	files := storageclient.Replicas{Who: teacher, Directory: state}
	lesson, err := files.PutBlob(t.Context(), []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := (storageclient.Replicas{
		URLs: []string{listed},
	}).Blob(t.Context(), lesson); err != nil || string(data) != "hello" {
		t.Errorf("%q %v", data, err)
	}
}
