package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/interlinked-project/storage/modules/service/owner"
	"github.com/interlinked-project/storage/modules/service/storage"
)

// s3Flags are the flags that name a bucket.
type s3Flags struct {
	endpoint, region, bucket, prefix, access *string
	secretStdin, off, check                  *bool
}

func addS3Flags(f *flag.FlagSet) s3Flags {
	return s3Flags{
		endpoint: f.String("s3-endpoint", "", "https://host of the S3 service"),
		region:   f.String("s3-region", "", "region, such as eu-west-1"),
		bucket:   f.String("s3-bucket", "", "bucket name"),
		prefix:   f.String("s3-prefix", "", "a folder in the bucket"),
		access:   f.String("s3-access-key", "", "access key"),
		secretStdin: f.Bool("s3-secret-stdin", false,
			"read the secret key from the first line of input"),
		off:   f.Bool("s3-off", false, "keep the files on a disk again"),
		check: f.Bool("s3-check", false, "try the bucket and say if it works"),
	}
}

// given says whether any flag that names the bucket was used.
func (s s3Flags) given() bool {
	return *s.endpoint != "" || *s.region != "" || *s.bucket != "" ||
		*s.prefix != "" || *s.access != "" || *s.secretStdin
}

// secret is the secret key: from the environment, or the first line of input.
// It is never a flag, which would show in the list of processes.
func (s s3Flags) secret() (string, error) {
	if *s.secretStdin {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no secret key on the input")
		}
		return strings.TrimSpace(line), nil
	}
	return os.Getenv("STORE_S3_SECRET"), nil
}

// settings is the bucket the flags name, with what they leave out taken from
// the one already set.
func (s s3Flags) settings(old *storage.S3Settings) (storage.S3Settings, error) {
	var out storage.S3Settings
	if old != nil {
		out = *old
	}
	for dst, v := range map[*string]string{
		&out.Endpoint: *s.endpoint, &out.Region: *s.region,
		&out.Bucket: *s.bucket, &out.Prefix: *s.prefix,
		&out.AccessKey: *s.access,
	} {
		if v != "" {
			*dst = v
		}
	}
	secret, err := s.secret()
	if err != nil {
		return out, err
	}
	if secret != "" {
		out.SecretKey = secret
	}
	return out, out.Valid()
}

// masked is the settings for showing: the secret key is never printed.
func masked(set storage.Settings) storage.Settings {
	if set.S3 != nil {
		s3 := *set.S3
		s3.SecretKey = "(set)"
		set.S3 = &s3
	}
	return set
}

func checkBucket(ctx context.Context, cfg storage.S3Settings) error {
	bucket, err := storage.NewS3(cfg)
	if err != nil {
		return err
	}
	if err := bucket.Check(ctx); err != nil {
		return fmt.Errorf("the bucket does not work: %w", err)
	}
	fmt.Println("the bucket works:", bucket.Describe())
	return nil
}

// copyS3 is: storage copy s3 set|off|check
func copyS3(ctx context.Context, c *owner.Copy, args []string) error {
	if len(args) == 0 {
		return errors.New("copy s3 enable | set | off | check")
	}
	flags := flag.NewFlagSet("s3", flag.ContinueOnError)
	named := addS3Flags(flags)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	set, err := storage.LoadSettings(filepath.Join(c.Dir, c.Settings))
	if err != nil {
		return err
	}
	switch args[0] {
	case "enable":
		return c.EnableS3()
	case "off":
		return c.UseDisk(ctx)
	case "set", "check":
		cfg, err := named.settings(set.S3)
		if err != nil {
			return err
		}
		if args[0] == "check" {
			return checkBucket(ctx, cfg)
		}
		return c.UseS3(ctx, cfg)
	}
	return errors.New("copy s3 enable | set | off | check")
}
