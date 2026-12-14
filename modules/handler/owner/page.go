// Package owner serves the Storage page to the owner of the computer.
package owner

import (
	"errors"
	"html/template"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/interlinked-project/storage/modules/service/owner"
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
<code>{{or .Folder "a Docker volume (move it to choose a folder)"}}</code></p>
<p>Used: {{size .Used}} of {{size .CapBytes}}</p>
{{if .Total}}<p>Drive: {{size .Free}} free of {{size .Total}}</p>{{end}}
<form method="post" action="/set">
<p><label>Folder
<input name="folder" size="50" value="{{.Folder}}"></label><br>
A new folder, on this disk or another, gets a copy of the files; the copy
stops for a moment.</p>
<p><label>Most it may keep, MB
<input name="cap" inputmode="numeric" value="{{mb .CapBytes}}"></label></p>
<p><label>Leave free on the drive, %
<input name="margin" inputmode="numeric" value="{{.MinFreePercent}}">
</label></p>
<p><button>Save</button></p>
</form>
<p>Changing these never deletes files.</p>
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
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "open http://"+host, http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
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
