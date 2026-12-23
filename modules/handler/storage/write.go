package storage

import (
	"context"
	"errors"
	"log/slog"

	"github.com/interlinked-project/storage/modules/service/storage"
)

var errFull = errors.New("this copy is full")

// write keeps a file within the owner's limits; the caller holds s.mu. A full
// copy still takes internal.Records, which
// are small: they stop only when the drive reaches its free-space margin.
func (s *server) write(
	ctx context.Context, kind, name string, data []byte, capped bool,
) error {
	set, err := storage.LoadSettings(s.settings)
	if err != nil {
		slog.Error("using the default limits", "error", err)
	}
	old, err := s.be().Size(ctx, kind, name)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	grows := int64(len(data)) - old
	if capped && s.used.Load()+grows > set.CapBytes {
		return errFull
	}
	if set.MinFreePercent > 0 {
		// a bucket is not a drive: it has no margin to keep
		free, total, ok, err := s.be().Drive()
		if err != nil {
			return err
		}
		if ok && free-int64(len(data)) < total/100*int64(set.MinFreePercent) {
			return errFull
		}
	}
	if err := s.be().Put(ctx, kind, name, data); err != nil {
		return err
	}
	s.used.Add(grows)
	return nil
}
