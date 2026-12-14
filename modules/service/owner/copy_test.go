package owner

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/interlinked-project/storage/modules/service/storage"
)

func test(t *testing.T) *Copy {
	dir := t.TempDir()
	c := &Copy{Dir: dir, Log: func(string) {}, Config: Config{
		EnvFile: ".env", FolderKey: "DIR", Project: "p", Service: "store",
		ComposeFiles: []string{"compose.yaml"}, Settings: "s.json",
	}}
	write(t, c.path(".env"), "KEY=secret\n")
	return c
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheFolderLineChanges(t *testing.T) {
	c := test(t)
	if err := c.setFolder(c.Dir); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Folder(); err != nil || got != c.Dir {
		t.Fatal(got, err)
	}
	if err := c.setFolder(""); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(c.path(".env")); string(data) != "KEY=secret\n" {
		t.Fatalf("%q", data)
	}
}

func TestACapBelowWhatIsKeptIsRefused(t *testing.T) {
	c := test(t)
	files := c.path("files")
	big := strings.Repeat("x", 2<<20)
	write(t, filepath.Join(files, "blobs", storage.HashHex([]byte(big))), big)
	if err := c.setFolder(files); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("1", ""); err == nil {
		t.Fatal("a cap below the files was taken")
	}
	if err := c.Set("100", "3"); err != nil {
		t.Fatal(err)
	}
	s, err := c.Show()
	if err != nil || s.CapBytes != 100<<20 || s.MinFreePercent != 3 {
		t.Fatal(s, err)
	}
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(files)); err != nil {
		t.Fatal(err)
	}
	if n, err := verify(files, to); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	write(t, filepath.Join(to, "blobs", "wrong"), "x")
	if _, err := verify(files, to); err == nil {
		t.Fatal("a wrong blob passed")
	}
}

// compose stands for Docker Compose with a file that requires OTHER, and, when
// mine is set, uses it for the copy.
func compose(c *Copy, mine bool, ran *[]string) {
	c.Run = func(_ string, env []string, _ string, args ...string) (
		[]byte, error) {
		if !slices.ContainsFunc(env, func(v string) bool {
			return strings.HasPrefix(v, "OTHER=")
		}) {
			return []byte("required variable OTHER is missing a value"),
				errors.New("exit 1")
		}
		if slices.Contains(args, "config") {
			if mine {
				return []byte("image: " + standIn), nil
			}
			return []byte("image: store"), nil
		}
		*ran = append(*ran, strings.Join(args[len(args)-2:], " "))
		return nil, nil
	}
}

func TestVariablesOfOtherServicesGetAStandIn(t *testing.T) {
	c := test(t)
	var ran []string
	compose(c, false, &ran)
	if _, err := c.compose("stop", "store"); err != nil || len(ran) != 1 {
		t.Fatal(ran, err)
	}
	compose(c, true, &ran)
	if _, err := c.compose("stop", "store"); err == nil || len(ran) != 1 {
		t.Fatal("a stand-in reached the copy", ran, err)
	}
}
