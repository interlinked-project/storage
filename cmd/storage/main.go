// Command storage runs one copy of the storage, shows its state and sets the
// limits its owner gives it. It is also a small client.
//
//	storage serve      settings come from the environment, see below
//	storage status URL
//	storage settings [-file F] [-cap-mb N] [-min-free N] [S3 flags]
//	storage copy [-dir D] [-config F] show|page
//	storage copy [-dir D] [-config F] set [-cap MB] [-min-free %]
//	storage copy [-dir D] [-config F] move <folder>
//	storage copy [-dir D] [-config F] s3 enable|set|off|check [S3 flags]
//	storage put URL... <file        prints the blob's name
//	storage get URL NAME >file
//
// serve reads ADDR, DATA and ACCESS (a JSON file with "writers", "copies" and
// "files", read at every question), and, if set, STORE_SEED (64 hex, this
// copy's key, to repair records), SELF_URL and SETTINGS. put signs with
// STORE_SEED, whose key must be among the writers.
//
// S3 flags: -s3-endpoint URL -s3-region R -s3-bucket B [-s3-prefix P]
// -s3-access-key K, and the secret key in STORE_S3_SECRET (or -s3-secret-stdin),
// never on the command line. -s3-off goes back to a folder, -s3-check tries the
// bucket. The copy reads the bucket when it starts: settings only saves it,
// copy s3 set waits until the copy has moved its files. The feature is off
// until copy s3 enable (STORE_S3=on), which restarts the copy once.
//
// copy is for the owner of a computer that runs a copy with Docker Compose. It
// runs there, not in the container, which cannot change its own disk.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/interlinked-project/storage/modules/client/directory"
	storageclient "github.com/interlinked-project/storage/modules/client/storage"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	ownerpage "github.com/interlinked-project/storage/modules/handler/owner"
	handler "github.com/interlinked-project/storage/modules/handler/storage"
	"github.com/interlinked-project/storage/modules/service/owner"
	"github.com/interlinked-project/storage/modules/service/storage"
)

const usage = "usage: storage serve|status|settings|copy|put|get"

// file is a Directory kept in a file the app or its owner writes.
type file string

func (f file) View(context.Context) (storage.View, error) {
	var view storage.View
	data, err := os.ReadFile(string(f))
	if err != nil {
		return view, err
	}
	return view, json.Unmarshal(data, &view)
}

// key is the key in STORE_SEED, or nil when it is not set.
func key() (storage.Signer, error) {
	text := os.Getenv("STORE_SEED")
	if text == "" {
		return nil, nil
	}
	seed, err := hex.DecodeString(text)
	if err != nil {
		return nil, errors.New("STORE_SEED must be 64 hex characters")
	}
	return storage.NewKey(seed)
}

func serve(ctx context.Context) error {
	addr, data := os.Getenv("ADDR"), os.Getenv("DATA")
	access := os.Getenv("ACCESS")
	if addr == "" || data == "" || (access == "" && os.Getenv("DIRECTORY_URL") == "") {
		return errors.New("set ADDR, DATA and ACCESS (a file) or DIRECTORY_URL (the app)")
	}
	who, err := key()
	if err != nil {
		return err
	}
	app, err := directoryOf(access)
	if err != nil {
		return err
	}
	return handler.Serve(ctx, addr, data, app, who,
		os.Getenv("SELF_URL"), os.Getenv("SETTINGS"))
}

func status(url string) error {
	resp, err := http.Get(url + "/status")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the copy answered %s", resp.Status)
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}

// settings shows the limits, after changing those given.
func settings(args []string) error {
	flags := flag.NewFlagSet("settings", flag.ContinueOnError)
	path := flags.String("file", os.Getenv("SETTINGS"), "the settings file")
	capMB := flags.Int64("cap-mb", -1, "most to keep, in MB")
	free := flags.Int("min-free", -1, "percent of the drive to leave free")
	s3 := addS3Flags(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("give -file or set SETTINGS")
	}
	s, err := storage.LoadSettings(*path)
	if err != nil {
		return err
	}
	changed := *capMB >= 0 || *free >= 0 || s3.given() || *s3.off
	if *s3.check {
		cfg, err := s3.settings(s.S3)
		if err != nil {
			return err
		}
		return checkBucket(context.Background(), cfg)
	}
	if changed {
		if *s3.off {
			s.S3 = nil
		} else if s3.given() {
			cfg, err := s3.settings(s.S3)
			if err != nil {
				return err
			}
			s.S3 = &cfg
		}
		if *capMB >= 0 {
			s.CapBytes = *capMB << 20
		}
		if *free >= 0 {
			s.MinFreePercent = min(*free, 99)
		}
		if err := storage.SaveSettings(*path, s); err != nil {
			return err
		}
	}
	if changed && (s3.given() || *s3.off) {
		fmt.Fprintln(os.Stderr, "saved; a copy with STORE_S3=on moves its files by itself within seconds, no restart")
	}
	return json.NewEncoder(os.Stdout).Encode(masked(s))
}

func put(ctx context.Context, urls []string) error {
	who, err := key()
	if err != nil {
		return err
	}
	if who == nil {
		return errors.New("set STORE_SEED")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	name, err := storageclient.Replicas{URLs: urls, Who: who}.PutBlob(ctx, data)
	if err == nil {
		fmt.Println(name)
	}
	return err
}

func get(ctx context.Context, url, name string) error {
	data, err := storageclient.Replicas{URLs: []string{url}}.Blob(ctx, name)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(data)
	return err
}

const pageAddr = "127.0.0.1:8211"

// copyOnThisComputer is what the owner does with the copy running here.
func copyOnThisComputer(args []string) error {
	flags := flag.NewFlagSet("copy", flag.ContinueOnError)
	dir := flags.String("dir", ".", "the folder with the Compose files")
	config := flags.String(
		"config", "storage-settings/copy.json", "how the copy runs",
	)
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := owner.Load(*dir, *config)
	if err != nil {
		return err
	}
	switch args = flags.Args(); {
	case len(args) == 1 && args[0] == "show":
		return show(c)
	case len(args) == 1 && args[0] == "page":
		fmt.Println("Storage page: http://" + pageAddr)
		return ownerpage.Serve(c, pageAddr)
	case len(args) > 0 && args[0] == "s3":
		return copyS3(context.Background(), c, args[1:])
	case len(args) == 2 && args[0] == "move":
		return c.Move(args[1])
	case len(args) > 0 && args[0] == "set":
		set := flag.NewFlagSet("set", flag.ContinueOnError)
		capMB := set.String("cap", "", "most the copy keeps, in MB")
		margin := set.String(
			"min-free", "", "percent of the drive to leave free",
		)
		if err := set.Parse(args[1:]); err != nil {
			return err
		}
		return c.Set(*capMB, *margin)
	}
	return errors.New("copy show | page | set | move <folder> | s3 enable|set|off|check")
}

func show(c *owner.Copy) error {
	s, err := c.Show()
	if err != nil {
		return err
	}
	if s.Bucket != "" {
		s.Folder = s.Bucket
	} else if s.Folder == "" {
		s.Folder = "a Docker volume (move it to choose a folder)"
	}
	fmt.Printf(
		"keeps in  %s\nused      %s of %s\nkept free %d%% of the drive\n",
		s.Folder, owner.Size(s.Used), owner.Size(s.CapBytes),
		s.MinFreePercent,
	)
	if s.Total > 0 {
		fmt.Printf(
			"drive     %s free of %s\n",
			owner.Size(s.Free), owner.Size(s.Total),
		)
	}
	return nil
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch command, rest := args[0], args[1:]; {
	case command == "serve" && len(rest) == 0:
		return serve(ctx)
	case command == "status" && len(rest) == 1:
		return status(rest[0])
	case command == "settings":
		return settings(rest)
	case command == "copy":
		return copyOnThisComputer(rest)
	case command == "put" && len(rest) > 0:
		return put(ctx, rest)
	case command == "get" && len(rest) == 2:
		return get(ctx, rest[0], rest[1])
	}
	return errors.New(usage)
}

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(), os.Interrupt, syscall.SIGTERM,
	)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// directoryOf is the app: asked over HTTP when DIRECTORY_URL is set (with
// DIRECTORY_TOKEN), else read from the ACCESS file.
func directoryOf(access string) (storage.Directory, error) {
	if address := os.Getenv("DIRECTORY_URL"); address != "" {
		if access != "" {
			return nil, errors.New("set ACCESS or DIRECTORY_URL, not both")
		}
		return directory.New(address, os.Getenv("DIRECTORY_TOKEN"))
	}
	return file(access), nil
}
