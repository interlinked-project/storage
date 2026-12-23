package directory

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/interlinked-project/storage/modules/service/storage"
)

type fixed struct {
	view storage.View
	err  error
}

func (f *fixed) View(context.Context) (storage.View, error) { return f.view, f.err }

func clock() (func() time.Time, func(time.Duration)) {
	now := time.Unix(1000, 0)
	return func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
}

func TestTheAppsAnswerTravelsAndIsCached(t *testing.T) {
	app := &fixed{view: storage.View{Writers: []string{"aa"}, Files: []string{"f1"}}}
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			asked++
			Serve(app, "tok").ServeHTTP(w, r)
		}))
	t.Cleanup(server.Close)
	d, err := New(server.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	now, advance := clock()
	d.Now = now
	got, err := d.View(t.Context())
	if err != nil || len(got.Writers) != 1 || got.Files[0] != "f1" {
		t.Fatalf("%+v %v", got, err)
	}
	app.view.Writers = []string{"bb"}
	if got, _ = d.View(t.Context()); got.Writers[0] != "aa" || asked != 1 {
		t.Fatal("asked again while fresh", asked, got)
	}
	advance(FreshFor + time.Second)
	if got, _ = d.View(t.Context()); got.Writers[0] != "bb" {
		t.Fatal("kept an old answer", got)
	}
}

func TestWhenTheAppIsDownTheLastAnswerHoldsForAWhileThenItFails(t *testing.T) {
	app := &fixed{view: storage.View{Writers: []string{"aa"}}}
	server := httptest.NewServer(Serve(app, ""))
	t.Cleanup(server.Close)
	d, _ := New(server.URL, "")
	now, advance := clock()
	d.Now = now
	if _, err := d.View(t.Context()); err != nil {
		t.Fatal(err)
	}
	app.err = errors.New("down")
	advance(FreshFor + time.Minute)
	if got, err := d.View(t.Context()); err != nil || got.Writers[0] != "aa" {
		t.Fatal("the last answer was not kept", got, err)
	}
	advance(StaleFor)
	if _, err := d.View(t.Context()); err == nil {
		t.Fatal("an answer that is too old was still trusted")
	}
}

func TestNoAnswerYetIsAFailure(t *testing.T) {
	d, _ := New("http://127.0.0.1:1/directory", "")
	if _, err := d.View(t.Context()); err == nil {
		t.Fatal("a directory nobody answered was accepted")
	}
}

func TestTheAppRefusesWithoutTheToken(t *testing.T) {
	server := httptest.NewServer(Serve(&fixed{}, "tok"))
	t.Cleanup(server.Close)
	for _, token := range []string{"", "other"} {
		d, _ := New(server.URL, token)
		if _, err := d.View(t.Context()); err == nil {
			t.Fatalf("token %q was let in", token)
		}
	}
}

func TestAddressesAreChecked(t *testing.T) {
	for _, bad := range []string{"", "ftp://x/y", "http://user:pw@x/y", "x/y"} {
		if _, err := New(bad, ""); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestTheTokenDoesNotFollowARedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Error("the token was sent to another place")
			}
		}))
	t.Cleanup(other.Close)
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusFound)
		}))
	t.Cleanup(server.Close)
	d, _ := New(server.URL, "tok")
	if _, err := d.View(t.Context()); err == nil {
		t.Fatal("a redirect was taken as an answer")
	}
}
