package owner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/interlinked-project/storage/modules/internal/fakes3"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// running is a copy that answers its status as the test sets it.
func running(t *testing.T, c *Copy, answer func() storage.Status) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(answer())
		}))
	t.Cleanup(server.Close)
	c.Status = server.URL
}

func cfg(url string) storage.S3Settings {
	return storage.S3Settings{
		Endpoint: url, Region: "us-east-1", Bucket: "bucket",
		AccessKey: "AKIAEXAMPLE", SecretKey: "secret-example",
	}
}

func saved(t *testing.T, c *Copy) storage.Settings {
	t.Helper()
	set, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestWithTheFlagOffNothingChanges(t *testing.T) {
	c := test(t)
	bucket := fakes3.New(t)
	if err := c.UseS3(context.Background(), cfg(bucket.URL)); !errors.Is(err, storage.ErrS3Off) {
		t.Fatal(err)
	}
	if saved(t, c).S3 != nil || len(bucket.Files()) != 0 {
		t.Fatal("the bucket was used with the flag off")
	}
}

func TestTheFlagIsOneLineInTheEnvironmentFile(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	if c.S3On() {
		t.Fatal("on by default")
	}
	if err := c.EnableS3(); err != nil {
		t.Fatal(err)
	}
	if !c.S3On() || !slices.Contains(ran, "--no-deps store") {
		t.Fatal(c.S3On(), ran)
	}
	if data, _ := os.ReadFile(c.path(".env")); string(data) != "KEY=secret\nSTORE_S3=on\n" {
		t.Fatalf("%q", data)
	}
	if err := c.EnableS3(); err == nil {
		t.Fatal("switched on twice")
	}
}

func TestUseS3SavesTheBucketAndWaitsForTheCopy(t *testing.T) {
	c := test(t)
	c.setEnv("STORE_S3", "on")
	bucket := fakes3.New(t)
	want, _ := storage.NewS3(cfg(bucket.URL))
	asked := 0
	running(t, c, func() storage.Status {
		asked++
		if asked < 3 { // still moving
			return storage.Status{Backend: "a folder", Moving: asked > 1}
		}
		return storage.Status{Backend: want.Describe()}
	})
	if err := c.UseS3(context.Background(), cfg(bucket.URL)); err != nil {
		t.Fatal(err)
	}
	if got := saved(t, c).S3; got == nil || got.Bucket != "bucket" {
		t.Fatalf("%+v", got)
	}
	shown, err := c.Show()
	if err != nil || shown.Bucket != want.Describe() || !shown.S3Enabled {
		t.Fatalf("%+v %v", shown, err)
	}
	if err := c.Move(t.TempDir()); err == nil {
		t.Fatal("a folder move while the files are in a bucket")
	}
}

func TestACopyThatCannotMoveGetsItsOldSettingsBack(t *testing.T) {
	defer func(old time.Duration) { storageWatch = old }(storageWatch)
	storageWatch = 50 * time.Millisecond
	c := test(t)
	c.setEnv("STORE_S3", "on")
	bucket := fakes3.New(t)
	running(t, c, func() storage.Status {
		return storage.Status{Backend: "a folder", BackendError: "no room"}
	})
	// the error is the same as before the request, so only a later one counts
	start := time.Now()
	err := c.UseS3(context.Background(), cfg(bucket.URL))
	if err == nil || !strings.Contains(err.Error(), "no room") {
		t.Fatal(err)
	}
	if saved(t, c).S3 != nil {
		t.Fatal("the bucket stayed in the settings")
	}
	if time.Since(start) < storageWatch {
		t.Fatal("an old error was taken for the answer to the new request")
	}
}

func TestABucketThatDoesNotWorkChangesNothing(t *testing.T) {
	c := test(t)
	c.setEnv("STORE_S3", "on")
	if err := c.UseS3(context.Background(), cfg("http://127.0.0.1:1")); err == nil {
		t.Fatal("a bucket that does not answer was accepted")
	}
	if saved(t, c).S3 != nil {
		t.Fatal("the settings were changed")
	}
}

func TestUseDiskLeavesTheBucket(t *testing.T) {
	c := test(t)
	b := cfg("https://s3.example.org")
	if err := storage.SaveSettings(
		c.path(c.Settings), storage.Settings{CapBytes: 5, S3: &b},
	); err != nil {
		t.Fatal(err)
	}
	running(t, c, func() storage.Status { return storage.Status{Backend: "a folder"} })
	if err := c.UseDisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	if set := saved(t, c); set.S3 != nil || set.CapBytes != 5 {
		t.Fatalf("%+v", set)
	}
	if err := c.UseDisk(context.Background()); err == nil {
		t.Fatal("switching a disk copy to a disk")
	}
}
