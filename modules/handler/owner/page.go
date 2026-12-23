// Package owner serves the Storage page to the owner of the computer.
package owner

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/interlinked-project/storage/modules/service/owner"
	"github.com/interlinked-project/storage/modules/service/storage"
)

var page = template.Must(template.New("storage").Funcs(template.FuncMap{
	"size": owner.Size, "mb": func(n int64) int64 { return n >> 20 },
}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Storage</title></head><body>
<h1>Storage</h1>
{{with .Problem}}<p role="alert"><strong>{{.}}</strong></p>{{end}}
{{with .Saved}}<p role="status">Saved.</p>{{end}}
<p>Now keeps its files in:
<code>{{or .Bucket (or .Folder "a Docker volume (move it to choose a folder)")}}</code></p>
<p>Used: {{size .Used}} of {{size .CapBytes}}</p>
{{if .Total}}<p>Drive: {{size .Free}} free of {{size .Total}}</p>{{end}}
<form method="post" action="/set">
{{if not .Bucket}}<p><label>Folder
<input name="folder" size="50" value="{{.Folder}}"></label><br>
A new folder, on this disk or another, gets a copy of the files; the copy
stops for a moment.</p>{{end}}
<p><label>Most it may keep, MB
<input name="cap" inputmode="numeric" value="{{mb .CapBytes}}"></label></p>
<p><label>Leave free on the drive, %
<input name="margin" inputmode="numeric" value="{{.MinFreePercent}}">
</label></p>
<p><button>Save</button></p>
</form>
<p>Changing these never deletes files.</p>
<h2>S3 bucket</h2>
{{if not .S3Enabled}}<p>Not switched on. Switching it on restarts the copy once; after that the
copy changes between a disk and a bucket without restarting.</p>
<form method="post" action="/s3"><p><button name="action" value="enable">Switch S3 on</button></p></form>
{{else}}
{{if .Moving}}<p><strong>The copy is moving its files; it keeps answering.</strong> Reload to see.</p>{{end}}
{{if .BackendError}}<p><strong>Could not move: {{.BackendError}}</strong></p>{{end}}
<p>Keep the files in a bucket of any S3 service (Amazon, MinIO, Cloudflare R2,
Backblaze B2) instead of on a disk. The storage encrypts nothing: whoever runs
the bucket can read and delete the files.</p>
<form method="post" action="/s3" autocomplete="off">
<p><label>Endpoint
<input name="endpoint" size="50" placeholder="https://s3.eu-west-1.amazonaws.com"
value="{{with .S3}}{{.Endpoint}}{{end}}"></label></p>
<p><label>Region <input name="region" value="{{with .S3}}{{.Region}}{{end}}"></label>
<label>Bucket <input name="bucket" value="{{with .S3}}{{.Bucket}}{{end}}"></label>
<label>Folder in it <input name="prefix" value="{{with .S3}}{{.Prefix}}{{end}}"></label></p>
<p><label>Access key
<input name="access_key" value="{{with .S3}}{{.AccessKey}}{{end}}"></label><br>
<label>Secret key
<input name="secret_key" type="password" autocomplete="new-password"
placeholder="{{if .S3}}unchanged{{end}}"></label></p>
<p><button name="action" value="check">Try the bucket</button>
<button name="action" value="use">Use this bucket</button>
{{if .S3}}<button name="action" value="disk">Back to a disk</button>{{end}}</p>
<p>Using a bucket copies the files there first and checks them while the copy
keeps answering; writes wait for the last short step. No restart. The old files
stay where they were.</p>
</form>
{{end}}
</body></html>`))

// Handler serves the page at host only. It refuses a request that names another
// host, or that another site's page made the browser send.
func Handler(c *owner.Copy, host string) http.Handler {
	mux := http.NewServeMux()
	var changing sync.Mutex
	render := func(w http.ResponseWriter, problem string, saved bool) {
		s, err := c.Show()
		if err != nil && problem == "" {
			problem = err.Error()
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set(
			"Content-Security-Policy",
			"default-src 'none'; form-action 'self'; frame-ancestors 'none'",
		)
		h.Set("Cache-Control", "no-store")
		_ = page.Execute(w, struct {
			owner.State
			Problem string
			Saved   bool
		}{s, problem, saved})
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, "", r.URL.Query().Has("saved"))
	})
	mux.HandleFunc("POST /set", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
		// one change at a time: a move stops the copy
		changing.Lock()
		defer changing.Unlock()
		err := c.Set(r.PostFormValue("cap"), r.PostFormValue("margin"))
		to := strings.TrimSpace(r.PostFormValue("folder"))
		if err == nil && to != "" {
			err = move(c, to)
		}
		if err != nil {
			render(w, err.Error(), false)
			return
		}
		http.Redirect(w, r, "/?saved", http.StatusSeeOther)
	})
	mux.HandleFunc("POST /s3", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<12)
		changing.Lock()
		defer changing.Unlock()
		err := s3Action(r.Context(), c, r)
		if errors.Is(err, errChecked) {
			render(w, "The bucket works.", false)
			return
		}
		if err != nil {
			render(w, err.Error(), false)
			return
		}
		http.Redirect(w, r, "/?saved", http.StatusSeeOther)
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "open http://"+host, http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

var errChecked = errors.New("the bucket works")

// s3Action does what the bucket form asked. The secret key is taken from the
// form, or left as it is when the field is empty.
func s3Action(ctx context.Context, c *owner.Copy, r *http.Request) error {
	if r.PostFormValue("action") == "enable" {
		return c.EnableS3()
	}
	if r.PostFormValue("action") == "disk" {
		return c.UseDisk(ctx)
	}
	set, err := storage.LoadSettings(filepath.Join(c.Dir, c.Settings))
	if err != nil {
		return err
	}
	cfg := storage.S3Settings{}
	if set.S3 != nil {
		cfg.SecretKey = set.S3.SecretKey
	}
	for dst, field := range map[*string]string{
		&cfg.Endpoint: "endpoint", &cfg.Region: "region", &cfg.Bucket: "bucket",
		&cfg.Prefix: "prefix", &cfg.AccessKey: "access_key",
	} {
		*dst = strings.TrimSpace(r.PostFormValue(field))
	}
	if secret := r.PostFormValue("secret_key"); secret != "" {
		cfg.SecretKey = strings.TrimSpace(secret)
	}
	if err := cfg.Valid(); err != nil {
		return err
	}
	if r.PostFormValue("action") == "check" {
		bucket, err := storage.NewS3(cfg)
		if err != nil {
			return err
		}
		if err := bucket.Check(ctx); err != nil {
			return fmt.Errorf("the bucket does not work: %w", err)
		}
		return errChecked
	}
	return c.UseS3(ctx, cfg)
}

func move(c *owner.Copy, to string) error {
	current, err := c.Folder()
	if err != nil {
		return err
	}
	if current != "" && filepath.Clean(to) == filepath.Clean(current) {
		return nil
	}
	if !filepath.IsAbs(to) {
		return errors.New("give the folder in full")
	}
	return c.Move(to)
}

// Serve runs the page on this computer only.
func Serve(c *owner.Copy, addr string) error {
	return (&http.Server{
		Addr: addr, Handler: Handler(c, addr),
		ReadHeaderTimeout: 10 * time.Second,
	}).ListenAndServe()
}
