package storage

import (
	"errors"
	"log/slog"
	"os"

	"github.com/interlinked-project/storage/modules/internal/atomicfile"
	"github.com/interlinked-project/storage/modules/internal/disk"
	"github.com/interlinked-project/storage/modules/service/storage"
)

var errFull = errors.New("this copy is full")

// write keeps a file within the owner's limits; the caller holds s.mu. A full
// copy still takes internal.Records, which
// are small: they stop only when the drive reaches its free-space margin.
func (s *server) write(path string, data []byte, capped bool) error {
	set, err := storage.LoadSettings(s.settings)
	if err != nil {
		slog.Error("using the default limits", "error", err)
	}
	var old int64
	if info, err := os.Stat(path); err == nil {
		old = info.Size()
	}
	grows := int64(len(data)) - old
	if capped && s.used+grows > set.CapBytes {
		return errFull
	}
	if set.MinFreePercent > 0 {
		free, total, err := disk.Usage(s.dir)
		if err != nil {
			return err
		}
		if free-int64(len(data)) < total/100*int64(set.MinFreePercent) {
			return errFull
		}
	}
	if err := atomicfile.Write(path, data); err != nil {
		return err
	}
	s.used += grows
	return nil
}
