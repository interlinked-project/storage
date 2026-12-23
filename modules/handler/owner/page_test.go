package owner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/interlinked-project/storage/modules/internal/fakes3"
	"github.com/interlinked-project/storage/modules/service/owner"
	"github.com/interlinked-project/storage/modules/service/storage"
)

func TestThePageAnswersThisComputerOnly(t *testing.T) {
	h := Handler(&owner.Copy{Dir: t.TempDir()}, "127.0.0.1:1")
	ask := func(method, host, site string) int {
		r := httptest.NewRequest(method, "/set", strings.NewReader(""))
		r.Host = host
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if got := ask("POST", "evil.example", ""); got != http.StatusForbidden {
		t.Fatal(got)
	}
	got := ask("POST", "127.0.0.1:1", "cross-site")
	if got != http.StatusForbidden {
		t.Fatal(got)
	}
}

func bucketPage(t *testing.T) (http.Handler, *owner.Copy, *fakes3.Bucket) {
	t.Helper()
	bucket := fakes3.New(t)
	status := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(storage.Status{})
		}))
	t.Cleanup(status.Close)
	c := &owner.Copy{Dir: t.TempDir(), Config: owner.Config{
		Settings: "s.json", Status: status.URL, EnvFile: ".env",
	}}
	if err := os.WriteFile(
		filepath.Join(c.Dir, ".env"), []byte("STORE_S3=on\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	secret := storage.S3Settings{
		Endpoint: bucket.URL, Region: "us-east-1", Bucket: "bucket",
		AccessKey: "AKIAEXAMPLE", SecretKey: "very-secret-value",
	}
	if err := storage.SaveSettings(
		filepath.Join(c.Dir, "s.json"), storage.Settings{S3: &secret},
	); err != nil {
		t.Fatal(err)
	}
	return Handler(c, "127.0.0.1:1"), c, bucket
}

func TestThePageNeverShowsTheSecretKey(t *testing.T) {
	h, _, _ := bucketPage(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "127.0.0.1:1"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "AKIAEXAMPLE") {
		t.Fatalf("%d: %s", w.Code, body)
	}
	if strings.Contains(body, "very-secret-value") {
		t.Fatal("the page shows the secret key")
	}
}

func TestTheBucketFormChecksWithTheKeptSecret(t *testing.T) {
	h, _, bucket := bucketPage(t)
	// the secret field is left empty: the kept one is used
	form := url.Values{
		"action": {"check"}, "endpoint": {bucket.URL}, "region": {"us-east-1"},
		"bucket": {"bucket"}, "access_key": {"AKIAEXAMPLE"},
	}
	r := httptest.NewRequest("POST", "/s3", strings.NewReader(form.Encode()))
	r.Host = "127.0.0.1:1"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "The bucket works.") {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	if len(bucket.Files()) != 1 {
		t.Fatal("the check left", bucket.Files())
	}
	form.Set("endpoint", "http://example.org")
	r = httptest.NewRequest("POST", "/s3", strings.NewReader(form.Encode()))
	r.Host = "127.0.0.1:1"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "must be https") {
		t.Fatal("an unsafe endpoint was taken:", w.Body.String())
	}
}

func TestWithTheFlagOffThePageOffersOnlyToSwitchItOn(t *testing.T) {
	h, c, _ := bucketPage(t)
	if err := os.WriteFile(filepath.Join(c.Dir, ".env"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "127.0.0.1:1"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if !strings.Contains(body, "Switch S3 on") || strings.Contains(body, `name="secret_key"`) {
		t.Fatal(body)
	}
}
