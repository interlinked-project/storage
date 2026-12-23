// Package fakes3 is a bucket in memory that answers as much of the S3 protocol
// as a copy uses, for tests. It checks that a request is signed, not how.
package fakes3

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Bucket is the bucket named "bucket".
type Bucket struct {
	mu    sync.Mutex
	files map[string][]byte
	// Page is how many keys a list answers at once, 0 for all
	Page int
	// URL is where it listens
	URL string
}

// New starts a bucket that stops with the test.
func New(t testing.TB) *Bucket {
	b := &Bucket{files: map[string][]byte{}}
	server := httptest.NewServer(b)
	t.Cleanup(server.Close)
	b.URL = server.URL
	return b
}

// Files returns a copy of what the bucket holds, by key.
func (b *Bucket) Files() map[string][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string][]byte, len(b.files))
	for k, v := range b.files {
		out[k] = v
	}
	return out
}

// Set puts a file in the bucket.
func (b *Bucket) Set(key string, data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[key] = data
}

func (b *Bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code>`+
			`<Message>no signature</Message></Error>`)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	switch {
	case r.Method == http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		b.files[key] = data
	case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
		b.list(w, r)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		data, ok := b.files[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	}
}

func (b *Bucket) list(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	after := r.URL.Query().Get("continuation-token")
	var keys []string
	for k := range b.files {
		if strings.HasPrefix(k, prefix) && k > after {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	type content struct {
		Key  string
		Size int
	}
	var out struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []content
		IsTruncated           bool
		NextContinuationToken string
	}
	for i, k := range keys {
		if b.Page > 0 && i == b.Page {
			out.IsTruncated, out.NextContinuationToken = true, keys[i-1]
			break
		}
		out.Contents = append(out.Contents, content{k, len(b.files[k])})
	}
	_ = xml.NewEncoder(w).Encode(out)
}
