package storage

import (
	"encoding/json"
	storageclient "github.com/interlinked-project/storage/modules/client/storage"
	storage "github.com/interlinked-project/storage/modules/service/storage"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatusSaysWhatACopyLacks(t *testing.T) {
	teacher := identity(t, 1)
	state := fixed{
		Writers: []string{teacher.Signer()},
		Files: []string{
			strings.Repeat("a", 64), strings.Repeat("b", 64),
		},
	}
	s := newServer(t.TempDir(), state, nil, "")
	server := httptest.NewServer(s.handler())
	t.Cleanup(server.Close)
	if _, err := (storageclient.Replicas{
		URLs: []string{server.URL}, Who: teacher,
	}).PutBlob(t.Context(), []byte("x")); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(
		server.URL + "/status",
	) // open to anyone, so no signature
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got storage.Status
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.FilesExpected != 2 || got.FilesHeld != 0 || len(got.Missing) != 2 {
		t.Errorf("%+v", got)
	}
}
