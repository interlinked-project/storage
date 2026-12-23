package owner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/interlinked-project/storage/modules/service/storage"
)

// storageWatch is how often a copy looks at its settings; see handler.
var storageWatch = 5 * time.Second

// MoveWait is how long the owner's tool waits for a copy to move its files.
var MoveWait = 30 * time.Minute

// EnableS3 switches the S3 feature on for the copy: it needs one restart,
// because the feature is read when the copy starts. After that the copy changes
// between a disk and a bucket without restarting.
func (c *Copy) EnableS3() error {
	if c.S3On() {
		return errors.New("S3 is already switched on")
	}
	if err := c.setEnv("STORE_S3", "on"); err != nil {
		return err
	}
	c.Log("restarting the copy once; the other copies serve meanwhile")
	return c.up()
}

// UseS3 checks the bucket and writes it into the settings. The running copy
// sees the change, copies to the bucket what the bucket lacks, checks each
// file, and swaps, with no restart; reads go on from the old place meanwhile.
// If the copy cannot do it, the old settings come back and the reason is
// returned. Nothing is deleted anywhere.
func (c *Copy) UseS3(ctx context.Context, cfg storage.S3Settings) error {
	if !c.S3On() {
		return storage.ErrS3Off
	}
	bucket, err := storage.NewS3(cfg)
	if err != nil {
		return err
	}
	if err := bucket.Check(ctx); err != nil {
		return fmt.Errorf("the bucket does not work: %w", err)
	}
	before, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		return err
	}
	return c.changeBackend(ctx, before, &cfg, func(s storage.Status) bool {
		return s.Backend == bucket.Describe()
	})
}

// UseDisk points the copy back at its folder or Docker volume. What the bucket
// holds stays there, and the disk gets what it lacks from it.
func (c *Copy) UseDisk(ctx context.Context) error {
	before, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		return err
	}
	if before.S3 == nil {
		return errors.New("the copy already keeps its files on a disk")
	}
	bucket, err := storage.NewS3(*before.S3)
	if err != nil {
		return err
	}
	return c.changeBackend(ctx, before, nil, func(s storage.Status) bool {
		return s.Backend != bucket.Describe()
	})
}

// changeBackend saves the settings and waits for the running copy to be where
// they say. It puts the old settings back if the copy says it could not.
func (c *Copy) changeBackend(
	ctx context.Context, before storage.Settings, next *storage.S3Settings,
	arrived func(storage.Status) bool,
) error {
	stale := ""
	if old, err := c.status(); err == nil {
		stale = old.BackendError
	}
	saved := time.Now()
	after := before
	after.S3 = next
	if err := storage.SaveSettings(c.path(c.Settings), after); err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, MoveWait)
	defer stop()
	// an error from an earlier try may still be shown until the copy looks at the
	// settings again
	c.Log("the copy moves its files; it keeps answering meanwhile")
	var last error
	for {
		status, err := c.status()
		switch {
		case err != nil:
			last = err
		case status.BackendError != "" &&
			(status.BackendError != stale || time.Since(saved) > 3*storageWatch):
			_ = storage.SaveSettings(c.path(c.Settings), before)
			return errors.New("nothing is changed: " + status.BackendError)
		case arrived(status) && !status.Moving:
			return nil
		}
		select {
		case <-ctx.Done():
			// the copy may still be moving: leave the settings, say so
			return errors.Join(
				errors.New("the copy has not finished moving; it goes on, look "+
					"at the status again later"), last,
			)
		case <-time.After(time.Second):
		}
	}
}
