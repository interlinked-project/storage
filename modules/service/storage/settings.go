package storage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/atomicfile"
)

// DefaultCap is what a copy keeps when its owner has set nothing, so a store on
// a small machine can't be filled up.
const DefaultCap = 300 << 20

// Settings are the limits its owner gives a copy. The file is read at every
// write, so a change needs no restart. Changing them never deletes a file.
type Settings struct {
	// CapBytes is the most the copy keeps: past it no new blob is taken
	CapBytes int64 `json:"cap_bytes"`
	// MinFreePercent of the drive is left free: below it nothing is written
	MinFreePercent int `json:"min_free_percent"`
	// S3, when set, is where the copy keeps its files instead of a folder. The
	// copy reads it when it starts, so a change needs a restart.
	S3 *S3Settings `json:"s3,omitempty"`
}

// LoadSettings reads the settings file. No path or no file means the defaults.
func LoadSettings(path string) (Settings, error) {
	s := Settings{CapBytes: DefaultCap}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil || s.CapBytes < 0 || s.MinFreePercent < 0 ||
		s.MinFreePercent > 99 || (s.S3 != nil && s.S3.Valid() != nil) {
		return Settings{
			CapBytes: DefaultCap,
		}, errors.New("the storage settings file is not valid: " + path)
	}
	return s, nil
}

// SaveSettings writes the settings file.
func SaveSettings(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, data)
}

// Used adds up what a copy kept in dir holds. The copy does it once, at start,
// and keeps a running total from then on.
func Used(dir string) (int64, error) {
	var total int64
	for _, kind := range []string{internal.Blobs, internal.Records} {
		entries, err := os.ReadDir(filepath.Join(dir, kind))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		for _, e := range entries {
			if info, err := e.Info(); err == nil && !e.IsDir() &&
				internal.ValidName.MatchString(e.Name()) {
				total += info.Size()
			}
		}
	}
	return total, nil
}
