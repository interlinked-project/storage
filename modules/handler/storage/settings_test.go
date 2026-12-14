package storage

import (
	"errors"
	"github.com/interlinked-project/storage/modules/internal"
	storage "github.com/interlinked-project/storage/modules/service/storage"
	"path/filepath"
	"testing"
)

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	s := newServer(dir, fixed{}, nil, "")
	s.settings = filepath.Join(dir, "settings.json")
	if err := storage.SaveSettings(
		s.settings, storage.Settings{CapBytes: 10},
	); err != nil {
		t.Fatal(err)
	}
	blob, record := filepath.Join(
		dir, internal.Blobs, "a",
	), filepath.Join(dir, internal.Records, "b")
	if err := s.write(blob, []byte("12345678"), true); err != nil {
		t.Fatal(err)
	}
	if err := s.write(
		filepath.Join(dir, internal.Blobs, "c"), []byte("123"), true,
	); !errors.Is(err, errFull) {
		t.Fatal("a lesson file past the cap:", err)
	}
	// a full copy still records purchases, and a rewrite counts its difference
	for _, data := range []string{"12345", "1234567", "12"} {
		if err := s.write(record, []byte(data), false); err != nil {
			t.Fatal(err)
		}
	}
	if s.used != 10 {
		t.Fatal("running total", s.used)
	}
	if err := storage.SaveSettings(
		s.settings, storage.Settings{CapBytes: 100, MinFreePercent: 99},
	); err != nil {
		t.Fatal(err)
	}
	if err := s.write(record, []byte("123"), false); !errors.Is(err, errFull) {
		t.Fatal("below the free-space margin:", err)
	}
}
