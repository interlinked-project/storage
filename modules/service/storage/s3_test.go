package storage

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/interlinked-project/storage/modules/internal/fakes3"
	"time"
)

// The example "GET Object" of Amazon's documentation of Signature Version 4.
func TestSignMatchesAmazonsExample(t *testing.T) {
	r, err := http.NewRequest(
		"GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Range", "bytes=0-9")
	sign(r, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/" +
		"us-east-1/s3/aws4_request,SignedHeaders=host;range;" +
		"x-amz-content-sha256;x-amz-date,Signature=f0e8bdb87c964420e857bd35b5d6" +
		"ed310bd44f0170aba48dd91039c6036bdb41"
	got := strings.ReplaceAll(r.Header.Get("Authorization"), ", ", ",")
	if got != want {
		t.Fatalf("authorization\n got %s\nwant %s", got, want)
	}
}

var fileName = strings.Repeat("a", 64)

func TestS3KeepsAndReturnsFiles(t *testing.T) {
	ctx := context.Background()
	s3, fake := newBucket(t, "copy/one")
	if _, err := s3.Get(ctx, "blobs", fileName); !errors.Is(err, ErrNotFound) {
		t.Fatal("a missing file:", err)
	}
	if _, err := s3.Size(ctx, "blobs", fileName); !errors.Is(err, ErrNotFound) {
		t.Fatal("the size of a missing file:", err)
	}
	if err := s3.Put(ctx, "blobs", fileName, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.Files()["copy/one/blobs/"+fileName]; !ok {
		t.Fatalf("kept under the wrong key: %v", fake.Files())
	}
	data, err := s3.Get(ctx, "blobs", fileName)
	if err != nil || string(data) != "hello" {
		t.Fatalf("got %q, %v", data, err)
	}
	if n, err := s3.Size(ctx, "blobs", fileName); err != nil || n != 5 {
		t.Fatalf("size %d, %v", n, err)
	}
}

func TestS3ListsAllPagesAndOnlyOwnFiles(t *testing.T) {
	ctx := context.Background()
	s3, fake := newBucket(t, "")
	fake.Page = 2
	for _, c := range "bcdef" {
		name := strings.Repeat(string(c), 64)
		if err := s3.Put(ctx, "blobs", name, []byte("12")); err != nil {
			t.Fatal(err)
		}
	}
	// not a copy's file: skipped
	if err := s3.Put(ctx, "blobs", "notes.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := s3.Put(ctx, "progress", fileName, []byte("123")); err != nil {
		t.Fatal(err)
	}
	entries, err := s3.List(ctx, "blobs")
	if err != nil || len(entries) != 5 {
		t.Fatalf("listed %d, %v", len(entries), err)
	}
	if used, err := UsedOn(ctx, s3); err != nil || used != 5*2+3 {
		t.Fatalf("used %d, %v", used, err)
	}
	if _, _, ok, _ := s3.Drive(); ok {
		t.Fatal("a bucket is not a drive")
	}
}

func TestS3SaysWhatTheServiceSaid(t *testing.T) {
	s3, _ := newBucket(t, "")
	s3.cfg.AccessKey = "AKIAEXAMPLE"
	s3.client = &http.Client{Transport: stripAuth{}}
	err := s3.Put(context.Background(), "blobs", fileName, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "no signature") ||
		strings.Contains(err.Error(), "secret-example") {
		t.Fatal(err)
	}
}

type stripAuth struct{}

func (stripAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Del("Authorization")
	return http.DefaultTransport.RoundTrip(r)
}

func TestS3SettingsAreChecked(t *testing.T) {
	good := S3Settings{
		Endpoint: "https://s3.eu-west-1.amazonaws.com", Region: "eu-west-1",
		Bucket: "my-bucket", Prefix: "a/b", AccessKey: "AKIAEXAMPLE",
		SecretKey: "secret-example",
	}
	if err := good.Valid(); err != nil {
		t.Fatal(err)
	}
	local := good
	local.Endpoint = "http://127.0.0.1:9000"
	if err := local.Valid(); err != nil {
		t.Fatal("http on this computer:", err)
	}
	for name, change := range map[string]func(*S3Settings){
		"http elsewhere": func(s *S3Settings) { s.Endpoint = "http://example.org" },
		"a path":         func(s *S3Settings) { s.Endpoint += "/bucket" },
		"no region":      func(s *S3Settings) { s.Region = "" },
		"capitals":       func(s *S3Settings) { s.Bucket = "My_Bucket" },
		"a way up":       func(s *S3Settings) { s.Prefix = "../x" },
		"no secret":      func(s *S3Settings) { s.SecretKey = "" },
		"a login in url": func(s *S3Settings) { s.Endpoint = "https://a:b@host" },
	} {
		bad := good
		change(&bad)
		if bad.Valid() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCheckWritesReadsAndLists(t *testing.T) {
	s3, fake := newBucket(t, "")
	if err := s3.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.Files()) != 1 {
		t.Fatalf("left %d files", len(fake.Files()))
	}
}

func newBucket(t *testing.T, prefix string) (*S3, *fakes3.Bucket) {
	t.Helper()
	fake := fakes3.New(t)
	s3, err := NewS3(S3Settings{
		Endpoint: fake.URL, Region: "us-east-1", Bucket: "bucket",
		Prefix: prefix, AccessKey: "AKIAEXAMPLE", SecretKey: "secret-example",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s3, fake
}
