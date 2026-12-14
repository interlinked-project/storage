package owner

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/interlinked-project/storage/modules/service/owner"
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
