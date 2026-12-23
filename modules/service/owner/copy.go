// Package owner is what the owner of a computer does with the copy running on
// it: see what it holds, limit it, and move its files to another folder.
package owner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/interlinked-project/storage/modules/internal"
	"github.com/interlinked-project/storage/modules/internal/atomicfile"
	"github.com/interlinked-project/storage/modules/internal/disk"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// Config says how the copy runs on this computer: a Docker Compose service
// whose folder is named by one line of an environment file.
type Config struct {
	EnvFile      string   `json:"env_file"`
	FolderKey    string   `json:"folder_key"`
	Project      string   `json:"project"`
	Service      string   `json:"service"`
	ComposeFiles []string `json:"compose_files"`
	Status       string   `json:"status"` // where the copy answers
	Settings     string   `json:"settings"`
}

// Copy is the copy in the folder Dir, which holds its Compose files.
type Copy struct {
	Dir string
	Config
	// Run runs a command in Dir with more environment; tests replace it
	Run func(dir string, env []string, name string, args ...string) (
		[]byte, error)
	// Log tells the owner what is being done
	Log func(string)
}

// Load reads the configuration, a file inside dir.
func Load(dir, config string) (*Copy, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, config))
	if err != nil {
		return nil, fmt.Errorf("how the copy runs here: %w", err)
	}
	c := &Copy{Dir: dir, Run: run, Log: func(s string) { fmt.Println(s) }}
	if err := json.Unmarshal(data, &c.Config); err != nil {
		return nil, fmt.Errorf("%s: %w", config, err)
	}
	if c.EnvFile == "" || c.FolderKey == "" || c.Service == "" ||
		c.Project == "" || len(c.ComposeFiles) == 0 || c.Status == "" ||
		c.Settings == "" {
		return nil, fmt.Errorf("%s: every field is needed", config)
	}
	return c, nil
}

func (c *Copy) path(name string) string { return filepath.Join(c.Dir, name) }

// Folder is where the copy keeps its files, "" while it is a Docker volume.
func (c *Copy) Folder() (string, error) {
	data, err := os.ReadFile(c.path(c.EnvFile))
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(
			strings.TrimSpace(line), c.FolderKey+"=",
		); ok {
			return filepath.FromSlash(v), nil
		}
	}
	return "", nil
}

// setFolder changes the one line of the environment file that names the folder;
// the rest, which may hold keys, is kept byte for byte.
func (c *Copy) setFolder(folder string) error {
	return c.setEnv(c.FolderKey, filepath.ToSlash(folder))
}

// setEnv sets one line of the environment file, or removes it for "".
func (c *Copy) setEnv(key, value string) error {
	path := c.path(c.EnvFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	for line := range strings.Lines(string(data)) {
		if !strings.HasPrefix(line, key+"=") {
			out.WriteString(line)
		}
	}
	if value != "" {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "%s=%s\n", key, value)
	}
	return atomicfile.Write(path, out.Bytes())
}

// status is what the running copy says it holds.
func (c *Copy) status() (storage.Status, error) {
	var s storage.Status
	client := &http.Client{Timeout: 20 * time.Second}
	res, err := client.Get(c.Status + "/status")
	if err != nil {
		return s, errors.New("the storage copy does not answer: is it started?")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return s, fmt.Errorf("the storage copy answers %s", res.Status)
	}
	return s, json.NewDecoder(res.Body).Decode(&s)
}

// S3On says whether the S3 feature is switched on for the copy: STORE_S3=on in
// its environment file.
func (c *Copy) S3On() bool {
	data, err := os.ReadFile(c.path(c.EnvFile))
	if err != nil {
		return false
	}
	on := false
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "STORE_S3="); ok {
			on = v == "on"
		}
	}
	return on
}

// State is what the owner sees.
type State struct {
	S3Enabled    bool   // the feature is switched on
	Moving       bool   // the copy is moving its files to another place
	BackendError string // why the last request for another place failed
	storage.Settings
	Folder      string // "" while it is a Docker volume
	Bucket      string // where the files are, "" while they are not in a bucket
	Used        int64
	Free, Total int64 // of the drive, 0 while it is a Docker volume
}

// Show reads the limits and what the copy holds.
func (c *Copy) Show() (State, error) {
	var s State
	var err error
	s.S3Enabled = c.S3On()
	s.Settings, err = storage.LoadSettings(c.path(c.Settings))
	if err != nil {
		return s, err
	}
	if s.S3 != nil {
		status, err := c.status()
		s.Used, s.Moving, s.BackendError = status.Used, status.Moving, status.BackendError
		if bucket, berr := storage.NewS3(*s.S3); berr == nil &&
			status.Backend == bucket.Describe() {
			s.Bucket = status.Backend
		}
		return s, err
	}
	if s.Folder, err = c.Folder(); err != nil {
		return s, err
	}
	if s.Folder == "" {
		status, err := c.status()
		s.Used = status.Used
		return s, err
	}
	if s.Used, err = storage.Used(s.Folder); err != nil {
		return s, err
	}
	s.Free, s.Total, err = disk.Usage(s.Folder)
	return s, err
}

// Set changes the limits; "" leaves one as it is. A cap below what is kept is
// refused: settings never delete a file.
func (c *Copy) Set(capMB, margin string) error {
	s, err := c.Show()
	if err != nil {
		return err
	}
	next := s.Settings
	if capMB != "" {
		mb, err := strconv.ParseInt(capMB, 10, 64)
		if err != nil || mb < 1 || mb > 1<<30 {
			return errors.New("the cap is a whole number of MB")
		}
		next.CapBytes = mb << 20
		if next.CapBytes < s.Used {
			return fmt.Errorf(
				"the copy already holds %s: a smaller cap is refused",
				Size(s.Used),
			)
		}
	}
	if margin != "" {
		next.MinFreePercent, err = strconv.Atoi(margin)
		if err != nil || next.MinFreePercent < 0 || next.MinFreePercent > 99 {
			return errors.New("the margin is a percent from 0 to 99")
		}
	}
	return storage.SaveSettings(c.path(c.Settings), next)
}

// Move copies the files to another folder, checks every one, then points the
// copy there. The other copies serve meanwhile. The old files stay.
func (c *Copy) Move(to string) (err error) {
	if set, err := storage.LoadSettings(c.path(c.Settings)); err == nil &&
		set.S3 != nil {
		return errors.New("the files are in a bucket: switch back to a disk first")
	}
	if to, err = filepath.Abs(to); err != nil {
		return err
	}
	from, err := c.Folder()
	if err != nil {
		return err
	}
	if from != "" {
		if rel, err := filepath.Rel(from, to); err == nil &&
			!strings.HasPrefix(rel, "..") {
			return errors.New("the new folder is the current one or inside it")
		}
	}
	if entries, err := os.ReadDir(to); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", to)
	}
	s, err := c.Show()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	free, total, err := disk.Usage(to)
	if err != nil {
		return err
	}
	keep := total / 100 * int64(s.MinFreePercent)
	if free-s.Used < keep {
		return fmt.Errorf(
			"that drive has %s free; the files need %s and keeping %d%% "+
				"of it free needs %s",
			Size(free), Size(s.Used), s.MinFreePercent, Size(keep),
		)
	}

	c.Log("stopping the copy; the other copies serve meanwhile")
	if _, err := c.compose("stop", c.Service); err != nil {
		return err
	}
	// whatever fails from here, the copy comes back where it was
	defer func() {
		if err == nil {
			return
		}
		_ = c.setFolder(from)
		if back := c.up(); back != nil {
			err = errors.Join(
				err, fmt.Errorf("and the copy did not start again: %w", back),
			)
		}
	}()
	if err = c.copyFiles(from, to, s.Used); err != nil {
		return err
	}
	if err = c.setFolder(to); err != nil {
		return err
	}
	if err = c.up(); err != nil {
		return err
	}
	return c.confirm(from, to, s.Used)
}

func (c *Copy) up() error {
	_, err := c.compose("up", "-d", "--no-deps", c.Service)
	return err
}

func (c *Copy) copyFiles(from, to string, used int64) (err error) {
	if from == "" {
		_, err = c.compose("cp", c.Service+":/data/.", to)
	} else {
		err = os.CopyFS(to, os.DirFS(from))
	}
	if err != nil {
		return err
	}
	n, err := verify(from, to)
	if err != nil {
		return fmt.Errorf(
			"the copied files are not right, nothing is switched: %w", err,
		)
	}
	if from == "" {
		copied, err := storage.Used(to)
		if err != nil {
			return err
		}
		if copied != used {
			return fmt.Errorf(
				"copied %d bytes of %d, nothing is switched", copied, used,
			)
		}
	}
	c.Log(fmt.Sprintf("%d files copied and checked", n))
	return nil
}

// confirm waits for the copy to answer from its new folder.
func (c *Copy) confirm(from, to string, used int64) (err error) {
	for range 30 {
		var status storage.Status
		if status, err = c.status(); err == nil {
			if status.Used < used {
				return errors.New("the copy does not see the moved files")
			}
			if from == "" {
				from = "the Docker volume"
			}
			c.Log(fmt.Sprintf(
				"the copy now keeps its files in %s\nthe old ones are still "+
					"in %s; delete them when you are sure", to, from))
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}

// verify checks what was copied: a blob against the fingerprint that is its
// name, and, when the source folder can be read, every file byte for byte.
func verify(from, to string) (int, error) {
	n := 0
	err := filepath.WalkDir(to, func(
		path string, d fs.DirEntry, err error,
	) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(to, path)
		if err != nil {
			return err
		}
		if filepath.Dir(rel) == internal.Blobs &&
			!strings.HasPrefix(d.Name(), ".") &&
			storage.HashHex(data) != d.Name() {
			return fmt.Errorf("%s does not match its fingerprint", rel)
		}
		if from != "" {
			old, err := os.ReadFile(filepath.Join(from, rel))
			if err != nil || !bytes.Equal(old, data) {
				return fmt.Errorf("%s differs from the original", rel)
			}
		}
		n++
		return nil
	})
	if err != nil || from == "" {
		return n, err
	}
	// nothing left behind
	return n, filepath.WalkDir(from, func(
		path string, d fs.DirEntry, err error,
	) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		_, err = os.Stat(filepath.Join(to, rel))
		return err
	})
}

// Size writes a number of bytes for a person.
func Size(n int64) string {
	if n >= 1<<30 {
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
	}
	return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
}
