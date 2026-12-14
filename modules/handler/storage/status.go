package storage

import (
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/httpx"
	"github.com/interlinked-project/storage/modules/service/storage"
)

func (s *server) noteRepair(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repairedAt, s.repairError = time.Now().UTC(), ""
	if err != nil {
		s.repairError = err.Error()
	}
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	view, err := s.app.View(r.Context())
	if err != nil {
		fail(w, "cannot read the directory", err)
		return
	}
	var out storage.Status
	for _, name := range view.Files {
		if !internal.ValidName.MatchString(name) {
			continue
		}
		out.FilesExpected++
		if _, err := os.Stat(
			filepath.Join(s.dir, internal.Blobs, name),
		); err == nil {
			out.FilesHeld++
		} else {
			out.Missing = append(out.Missing, name[:8])
		}
	}
	s.mu.Lock()
	out.RepairedAt, out.RepairError, out.Used =
		s.repairedAt, s.repairError, s.used
	s.mu.Unlock()
	httpx.WriteJSON(w, out)
}
