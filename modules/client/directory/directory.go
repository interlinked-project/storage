// Package directory is a storage Directory that asks the app over HTTP, so the
// storage can run as its own program and the app keeps the rules about who may
// write and which files there are.
//
// The app answers GET <url> with a storage.View as JSON. The answer is cached
// for a few seconds, and if the app does not answer, the last good answer holds
// for a while longer; after that the Directory fails, so that a storage copy
// stops accepting writes rather than trusting a list that may be out of date.
package directory

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/interlinked-project/storage/modules/service/storage"
)

const (
	// FreshFor is how long an answer is used without asking again.
	FreshFor = 5 * time.Second
	// StaleFor is how long after that it is still used when the app is down.
	StaleFor = 5 * time.Minute
	// maxView bounds the answer: a course lists thousands of files, not millions.
	maxView = 8 << 20
)

// HTTP asks the app at URL. Token, when set, is sent as a bearer token, and the
// app should refuse a request without it.
type HTTP struct {
	URL    string
	Token  string
	Client *http.Client
	// Now is for tests
	Now func() time.Time

	mu   sync.Mutex
	view storage.View
	at   time.Time
}

// New checks the address and returns the Directory.
func New(address, token string) (*HTTP, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("DIRECTORY_URL must be an http or https address")
	}
	if u.User != nil {
		return nil, errors.New("DIRECTORY_URL must not carry a name or password; use DIRECTORY_TOKEN")
	}
	return &HTTP{URL: address, Token: token, Client: &http.Client{
		Timeout: 10 * time.Second,
		// the token must not follow a redirect to another place
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func (d *HTTP) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// View is the app's answer, from the cache while it is fresh.
func (d *HTTP) View(ctx context.Context) (storage.View, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	age := d.now().Sub(d.at)
	if !d.at.IsZero() && age < FreshFor {
		return d.view, nil
	}
	view, err := d.ask(ctx)
	if err == nil {
		d.view, d.at = view, d.now()
		return view, nil
	}
	if !d.at.IsZero() && age < FreshFor+StaleFor {
		return d.view, nil
	}
	return storage.View{}, fmt.Errorf("the app does not answer: %w", err)
}

func (d *HTTP) ask(ctx context.Context) (storage.View, error) {
	var view storage.View
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return view, err
	}
	if d.Token != "" {
		req.Header.Set("Authorization", "Bearer "+d.Token)
	}
	res, err := d.Client.Do(req)
	if err != nil {
		return view, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return view, fmt.Errorf("answered %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxView+1))
	if err != nil || len(data) > maxView {
		return view, errors.New("the answer is unreadable or too big")
	}
	return view, json.Unmarshal(data, &view)
}

// Serve answers a Directory over HTTP, for an app to expose its own. It
// refuses a request without the token when one is set. The address should be
// reachable only by the storage copies, not by the public.
func Serve(d storage.Directory, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET only", http.StatusMethodNotAllowed)
			return
		}
		if token != "" && subtle.ConstantTimeCompare(
			[]byte(r.Header.Get("Authorization")), []byte("Bearer "+token),
		) != 1 {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		view, err := d.View(r.Context())
		if err != nil {
			http.Error(w, "cannot read the directory", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(view)
	})
}
