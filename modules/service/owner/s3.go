package owner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// current is where the copy keeps its files now: its bucket, its folder, or
// a copy of its Docker volume in a temporary folder. cleanup removes that.
func (c *Copy) current(
	ctx context.Context, set storage.Settings,
) (from storage.Backend, cleanup func(), err error) {
	cleanup = func() {}
	if set.S3 != nil {
		from, err = storage.NewS3(*set.S3)
		return from, cleanup, err
	}
	folder, err := c.Folder()
	if err != nil {
		return nil, cleanup, err
	}
	if folder != "" {
		return storage.Disk{Dir: folder}, cleanup, nil
	}
	tmp, err := os.MkdirTemp("", "storage-copy-")
	if err != nil {
		return nil, cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(tmp) }
	if _, err := c.compose("cp", c.Service+":/data/.", tmp); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return storage.Disk{Dir: tmp}, cleanup, nil
}

// Transfer puts into to every file that from holds and to lacks or holds
// differently, then reads each back and checks it. It returns how many files
// and bytes to holds in the end. Nothing is deleted anywhere.
func Transfer(
	ctx context.Context, from, to storage.Backend,
) (files int, size int64, err error) {
	for _, kind := range storage.Kinds {
		entries, err := from.List(ctx, kind)
		if err != nil {
			return 0, 0, err
		}
		for _, e := range entries {
			data, err := from.Get(ctx, kind, e.Name)
			if err != nil {
				return 0, 0, err
			}
			if kind == internal.Blobs && storage.HashHex(data) != e.Name {
				return 0, 0, fmt.Errorf(
					"%s/%s does not match its fingerprint", kind, e.Name[:8],
				)
			}
			held, err := to.Get(ctx, kind, e.Name)
			if errors.Is(err, storage.ErrNotFound) || err == nil &&
				!bytes.Equal(held, data) {
				if err = to.Put(ctx, kind, e.Name, data); err != nil {
					return 0, 0, err
				}
				if held, err = to.Get(ctx, kind, e.Name); err == nil &&
					!bytes.Equal(held, data) {
					err = fmt.Errorf("%s/%s differs after writing", kind, e.Name[:8])
				}
			}
			if err != nil {
				return 0, 0, err
			}
			files++
			size += int64(len(data))
		}
	}
	return files, size, nil
}

// UseS3 checks the bucket, copies what the copy keeps into it, points the copy
// at it and restarts it. The old files stay where they are. If anything fails
// the copy is left as it was.
func (c *Copy) UseS3(ctx context.Context, cfg storage.S3Settings) (err error) {
	bucket, err := storage.NewS3(cfg)
	if err != nil {
		return err
	}
	if err := bucket.Check(ctx); err != nil {
		return fmt.Errorf("the bucket does not work: %w", err)
	}
	set, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		return err
	}
	from, cleanup, err := c.current(ctx, set)
	if err != nil {
		return err
	}
	defer cleanup()
	c.Log("copying the files to the bucket")
	files, size, err := Transfer(ctx, from, bucket)
	if err != nil {
		return fmt.Errorf("nothing is switched: %w", err)
	}
	c.Log(fmt.Sprintf("%d files copied and checked", files))
	return c.switchTo(set, &cfg, size)
}

// UseDisk points the copy back at its folder or Docker volume. What the bucket
// holds stays there. The copy then fills what it lacks from the other copies.
func (c *Copy) UseDisk() error {
	set, err := storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		return err
	}
	if set.S3 == nil {
		return errors.New("the copy already keeps its files on a disk")
	}
	return c.switchTo(set, nil, 0)
}

// switchTo saves the settings with the bucket (nil for a disk), restarts the
// copy and waits for it to answer with at least size bytes. If it does not,
// the old settings come back.
func (c *Copy) switchTo(
	before storage.Settings, bucket *storage.S3Settings, size int64,
) (err error) {
	next := before
	next.S3 = bucket
	if err = storage.SaveSettings(c.path(c.Settings), next); err != nil {
		return err
	}
	defer func() {
		if err == nil {
			return
		}
		_ = storage.SaveSettings(c.path(c.Settings), before)
		if _, back := c.compose("restart", c.Service); back != nil {
			err = errors.Join(
				err, fmt.Errorf("and the copy did not start again: %w", back),
			)
		}
	}()
	c.Log("restarting the copy; the other copies serve meanwhile")
	if _, err = c.compose("restart", c.Service); err != nil {
		return err
	}
	for range 30 {
		var status storage.Status
		if status, err = c.status(); err == nil {
			if status.Used < size {
				return errors.New("the copy does not see the files in the bucket")
			}
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}
