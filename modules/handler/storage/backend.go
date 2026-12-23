package storage

import (
	"context"
	"log/slog"
	"time"

	"github.com/interlinked-project/storage/modules/service/storage"
)

// WatchEvery is how often a copy looks at its settings file for another
// backend.
const WatchEvery = 5 * time.Second

func openBucket(
	ctx context.Context, cfg storage.S3Settings,
) (storage.Backend, error) {
	bucket, err := storage.NewS3(cfg)
	if err != nil {
		return nil, err
	}
	if err := bucket.Check(ctx); err != nil {
		return nil, err
	}
	return bucket, nil
}

// be is the backend in use now.
func (s *server) be() storage.Backend {
	s.swap.RLock()
	defer s.swap.RUnlock()
	return s.store
}

func (s *server) setBackendError(err error) {
	s.info.Lock()
	defer s.info.Unlock()
	s.backendError = ""
	if err != nil {
		s.backendError = err.Error()
	}
}

// wanted is the bucket the settings ask for, nil for the disk.
func (s *server) wanted() (*storage.S3Settings, error) {
	set, err := storage.LoadSettings(s.settings)
	if err != nil {
		return nil, err
	}
	return set.S3, nil
}

// Watch makes the copy keep its files where its settings file says, without a
// restart. A copy starts on its disk; when the file names another place, the
// copy tries it, copies there what it lacks and swaps. Reads go on from the old
// place until the swap; writes wait for the short last pass. Whatever goes
// wrong, the copy stays where it was and says so in its status.
func (s *server) Watch(ctx context.Context, every time.Duration) {
	var tried *storage.S3Settings // what was last tried, so a failure is not retried at once
	var failed bool
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		want, err := s.wanted()
		switch {
		case err != nil:
			s.setBackendError(err)
		case sameBucket(want, s.current):
			failed = false
			s.setBackendError(nil)
		case failed && sameBucket(want, tried):
			// the owner has not changed anything since the last failure
		default:
			tried, failed = want, false
			if err := s.switchTo(ctx, want); err != nil {
				failed = true
				slog.Error("keeping files where the settings say", "error", err)
				s.setBackendError(err)
			} else {
				s.setBackendError(nil)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func sameBucket(a, b *storage.S3Settings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// switchTo moves the copy to the bucket, or to the disk when want is nil.
func (s *server) switchTo(ctx context.Context, want *storage.S3Settings) error {
	var to storage.Backend = s.disk
	if want != nil {
		if !s.s3 {
			return storage.ErrS3Off
		}
		bucket, err := s.open(ctx, *want)
		if err != nil {
			return err
		}
		to = bucket
	}
	s.moving.Store(true)
	defer s.moving.Store(false)
	from := s.be()
	// the long pass: nothing waits
	if _, _, err := storage.Migrate(ctx, from, to); err != nil {
		return err
	}
	// the short pass: writers wait, so that nothing lands only in the old place
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, err := storage.Migrate(ctx, from, to); err != nil {
		return err
	}
	used, err := storage.UsedOn(ctx, to)
	if err != nil {
		return err
	}
	s.swap.Lock()
	s.store = to
	s.swap.Unlock()
	s.used.Store(used)
	s.current = want
	slog.Info("keeping files in", "where", to.Describe())
	return nil
}
