package owner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/interlinked-project/storage/modules/internal/fakes3"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// answering is a copy that answers its status with what it keeps in the
// bucket, so that switching to the bucket can be confirmed.
func answering(t *testing.T, c *Copy, used int64) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(storage.Status{Used: used})
		}))
	t.Cleanup(server.Close)
	c.Status = server.URL
}

func settings(endpoint string) storage.S3Settings {
	return storage.S3Settings{
		Endpoint: endpoint, Region: "us-east-1", Bucket: "bucket",
		AccessKey: "AKIAEXAMPLE", SecretKey: "secret-example",
	}
}

func folderWithAFile(t *testing.T, c *Copy) (name string, data string) {
	t.Helper()
	data = strings.Repeat("x", 1000)
	name = storage.HashHex([]byte(data))
	files := c.path("files")
	write(t, filepath.Join(files, "blobs", name), data)
	write(t, filepath.Join(files, "progress", strings.Repeat("b", 64)), "{}")
	if err := c.setFolder(files); err != nil {
		t.Fatal(err)
	}
	return name, data
}

func TestUseS3CopiesChecksAndSwitches(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	name, data := folderWithAFile(t, c)
	bucket := fakes3.New(t)
	answering(t, c, int64(len(data))+2)

	if err := c.UseS3(context.Background(), settings(bucket.URL)); err != nil {
		t.Fatal(err)
	}
	if got := bucket.Files()["blobs/"+name]; string(got) != data {
		t.Fatalf("the bucket holds %d bytes of the blob", len(got))
	}
	set, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil || set.S3 == nil || set.S3.Bucket != "bucket" {
		t.Fatalf("the settings: %+v, %v", set, err)
	}
	if !slices.Contains(ran, "restart store") {
		t.Fatalf("the copy was not restarted: %v", ran)
	}
	shown, err := c.Show()
	if err != nil || !strings.Contains(shown.Bucket, "bucket") {
		t.Fatalf("show: %+v, %v", shown, err)
	}
	// the old files stay
	if _, err := os.Stat(c.path("files/blobs/" + name)); err != nil {
		t.Fatal("the old file was removed:", err)
	}
	if err := c.Move(t.TempDir()); err == nil {
		t.Fatal("a folder move while the files are in a bucket")
	}
}

func TestABucketThatDoesNotWorkChangesNothing(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	folderWithAFile(t, c)
	bad := settings("http://127.0.0.1:1")
	if err := c.UseS3(context.Background(), bad); err == nil {
		t.Fatal("a bucket that does not answer was accepted")
	}
	if set, _ := storage.LoadSettings(c.path(c.Settings)); set.S3 != nil {
		t.Fatal("the settings were changed")
	}
	if slices.Contains(ran, "restart store") {
		t.Fatal("the copy was restarted")
	}
}

func TestACopyThatDoesNotComeBackIsPutBack(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	_, data := folderWithAFile(t, c)
	// answers, but sees fewer files than were copied
	answering(t, c, int64(len(data))-1)
	bucket := fakes3.New(t)

	if err := c.UseS3(context.Background(), settings(bucket.URL)); err == nil {
		t.Fatal("a copy that does not see the files was accepted")
	}
	if set, _ := storage.LoadSettings(c.path(c.Settings)); set.S3 != nil {
		t.Fatal("the bucket stayed in the settings")
	}
}

func TestUseDiskLeavesTheBucket(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	answering(t, c, 0)
	cfg := settings("https://s3.example.org")
	if err := storage.SaveSettings(
		c.path(c.Settings), storage.Settings{CapBytes: 5, S3: &cfg},
	); err != nil {
		t.Fatal(err)
	}
	if err := c.UseDisk(); err != nil {
		t.Fatal(err)
	}
	set, _ := storage.LoadSettings(c.path(c.Settings))
	if set.S3 != nil || set.CapBytes != 5 {
		t.Fatalf("%+v", set)
	}
	if err := c.UseDisk(); err == nil {
		t.Fatal("switching a disk copy to a disk")
	}
}
