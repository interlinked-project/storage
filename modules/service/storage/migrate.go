package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Migrate adds to "to" what "from" holds and "to" lacks: a blob it does not
// have, a record it does not have or holds at a lower revision. It never
// replaces a file that is there, and never deletes anything. Every file it
// writes is read back and compared. It returns how many files and bytes it
// wrote.
func Migrate(
	ctx context.Context, from, to Backend,
) (files int, size int64, err error) {
	for _, kind := range Kinds {
		entries, err := from.List(ctx, kind)
		if err != nil {
			return files, size, err
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return files, size, err
			}
			wrote, err := migrateOne(ctx, from, to, kind, e.Name)
			if err != nil {
				return files, size, fmt.Errorf("%s/%.8s: %w", kind, e.Name, err)
			}
			if wrote > 0 {
				files++
				size += wrote
			}
		}
	}
	return files, size, nil
}

func migrateOne(
	ctx context.Context, from, to Backend, kind, name string,
) (int64, error) {
	data, err := from.Get(ctx, kind, name)
	if err != nil {
		return 0, err
	}
	held, err := to.Get(ctx, kind, name)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return 0, err
	case kind == "blobs":
		return 0, nil // a blob is named by its content: it is the same
	default:
		var mine, theirs Record
		if json.Unmarshal(data, &mine) != nil || json.Unmarshal(held, &theirs) != nil {
			return 0, errors.New("a record that cannot be read")
		}
		if mine.Rev <= theirs.Rev {
			return 0, nil
		}
	}
	if kind == "blobs" && HashHex(data) != name {
		return 0, errors.New("does not match its fingerprint")
	}
	if err := to.Put(ctx, kind, name, data); err != nil {
		return 0, err
	}
	back, err := to.Get(ctx, kind, name)
	if err != nil {
		return 0, err
	}
	if !bytes.Equal(back, data) {
		return 0, errors.New("differs after it was written")
	}
	return int64(len(data)), nil
}
