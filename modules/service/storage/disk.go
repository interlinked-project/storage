package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/atomicfile"
	"github.com/interlinked-project/storage/modules/internal/disk"
)

// Disk keeps the files in a folder: blobs/NAME and progress/NAME.
type Disk struct{ Dir string }

func (d Disk) path(kind, name string) string {
	return filepath.Join(d.Dir, kind, name)
}

func (d Disk) Get(_ context.Context, kind, name string) ([]byte, error) {
	data, err := os.ReadFile(d.path(kind, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

func (d Disk) Put(_ context.Context, kind, name string, data []byte) error {
	return atomicfile.Write(d.path(kind, name), data)
}

func (d Disk) Size(_ context.Context, kind, name string) (int64, error) {
	info, err := os.Stat(d.path(kind, name))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (d Disk) List(_ context.Context, kind string) ([]Entry, error) {
	entries, err := os.ReadDir(filepath.Join(d.Dir, kind))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range entries {
		if e.IsDir() || !internal.ValidName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, Entry{Name: e.Name(), Size: info.Size()})
		}
	}
	return out, nil
}

func (d Disk) Drive() (free, total int64, ok bool, err error) {
	free, total, err = disk.Usage(d.Dir)
	return free, total, err == nil, err
}

func (d Disk) Describe() string { return "the folder " + d.Dir }
