package storage

import (
	"net/http"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/httpx"
	"github.com/interlinked-project/storage/modules/service/storage"
)

func (s *server) noteRepair(err error) {
	s.info.Lock()
	defer s.info.Unlock()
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
		if _, err := s.be().Size(
			r.Context(), internal.Blobs, name,
		); err == nil {
			out.FilesHeld++
		} else {
			out.Missing = append(out.Missing, name[:8])
		}
	}
	s.info.Lock()
	out.RepairedAt, out.RepairError = s.repairedAt, s.repairError
	out.BackendError = s.backendError
	s.info.Unlock()
	out.Used = s.used.Load()
	out.Backend = s.be().Describe()
	out.Moving = s.moving.Load()
	httpx.WriteJSON(w, out)
}
