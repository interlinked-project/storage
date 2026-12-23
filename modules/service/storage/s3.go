package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// S3Settings say where an S3 bucket is, and how to get in. Any service that
// speaks the S3 protocol will do: Amazon, MinIO, Cloudflare R2, Backblaze B2.
// The bucket is addressed by path (endpoint/bucket/key).
type S3Settings struct {
	Endpoint  string `json:"endpoint"` // https://host, without a path
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix,omitempty"` // a folder in the bucket
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
}

var (
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	prefixText = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
	keyText    = regexp.MustCompile(`^[\x21-\x7e]{3,128}$`)
)

// Valid says what is wrong with the settings, or nil.
func (s S3Settings) Valid() error {
	u, err := url.Parse(s.Endpoint)
	switch {
	case err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.User != nil:
		return errors.New("the endpoint is a web address with no path, " +
			"such as https://s3.eu-west-1.amazonaws.com")
	case u.Scheme != "https" && !(u.Scheme == "http" && isLocal(u.Hostname())):
		return errors.New("the endpoint must be https; http only for this " +
			"computer")
	case !regionName.MatchString(s.Region):
		return errors.New("the region is a name such as eu-west-1 " +
			"(use us-east-1 if the service has none)")
	case !bucketName.MatchString(s.Bucket):
		return errors.New("the bucket name is not valid")
	case s.Prefix != "" && (!prefixText.MatchString(s.Prefix) ||
		strings.Contains("/"+s.Prefix+"/", "/./") ||
		strings.Contains("/"+s.Prefix+"/", "/../")):
		return errors.New("the folder is letters, digits, . _ - and /")
	case !keyText.MatchString(s.AccessKey) || !keyText.MatchString(s.SecretKey):
		return errors.New("the access key and the secret key are needed")
	}
	return nil
}

func isLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// S3 keeps the files in a bucket: PREFIX/blobs/NAME and PREFIX/progress/NAME.
type S3 struct {
	cfg    S3Settings
	client *http.Client
	now    func() time.Time
}

// NewS3 makes a backend for the settings, which must be valid.
func NewS3(cfg S3Settings) (*S3, error) {
	if err := cfg.Valid(); err != nil {
		return nil, err
	}
	cfg.Endpoint = strings.TrimSuffix(cfg.Endpoint, "/")
	return &S3{cfg: cfg, now: time.Now, client: &http.Client{
		Timeout: 60 * time.Second,
		// credentials go to the endpoint only
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}, nil
}

func (s *S3) key(kind, name string) string {
	key := kind + "/" + name
	if s.cfg.Prefix != "" {
		key = s.cfg.Prefix + "/" + key
	}
	return key
}

func (s *S3) do(
	ctx context.Context, method, path string, query url.Values, body []byte,
) (*http.Response, error) {
	u := s.cfg.Endpoint + "/" + s.cfg.Bucket + path
	if len(query) > 0 {
		u += "?" + strings.ReplaceAll(query.Encode(), "+", "%20")
	}
	req, err := http.NewRequestWithContext(
		ctx, method, u, bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	sign(req, hex.EncodeToString(sum[:]), s.cfg.Region, s.cfg.AccessKey,
		s.cfg.SecretKey, s.now())
	return s.client.Do(req)
}

// problem turns an answer that is not a success into an error. The body is
// read for the service's own words, and never includes the credentials.
func problem(what string, res *http.Response) error {
	var e struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	_ = xml.Unmarshal(data, &e)
	if e.Code != "" {
		return fmt.Errorf("%s: %s (%s)", what, e.Message, e.Code)
	}
	return fmt.Errorf("%s: the service answered %s", what, res.Status)
}

func (s *S3) Get(ctx context.Context, kind, name string) ([]byte, error) {
	res, err := s.do(ctx, http.MethodGet, "/"+s.key(kind, name), nil, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case res.StatusCode != http.StatusOK:
		return nil, problem("cannot read from the bucket", res)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	return data, err
}

func (s *S3) Put(ctx context.Context, kind, name string, data []byte) error {
	res, err := s.do(ctx, http.MethodPut, "/"+s.key(kind, name), nil, data)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return problem("cannot write to the bucket", res)
	}
	return nil
}

func (s *S3) Size(ctx context.Context, kind, name string) (int64, error) {
	res, err := s.do(ctx, http.MethodHead, "/"+s.key(kind, name), nil, nil)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return res.ContentLength, nil
	case http.StatusNotFound:
		return 0, ErrNotFound
	}
	return 0, fmt.Errorf("the bucket answered %s", res.Status)
}

func (s *S3) List(ctx context.Context, kind string) ([]Entry, error) {
	prefix := s.key(kind, "")
	var out []Entry
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		res, err := s.do(ctx, http.MethodGet, "/", q, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []struct {
				Key  string `xml:"Key"`
				Size int64  `xml:"Size"`
			} `xml:"Contents"`
			Truncated bool   `xml:"IsTruncated"`
			Next      string `xml:"NextContinuationToken"`
		}
		if res.StatusCode != http.StatusOK {
			err = problem("cannot list the bucket", res)
		} else {
			err = xml.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&page)
		}
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, c := range page.Contents {
			out = append(out, Entry{
				Name: strings.TrimPrefix(c.Key, prefix), Size: c.Size,
			})
		}
		if !page.Truncated || page.Next == "" {
			return filterNames(out), nil
		}
		token = page.Next
	}
}

func (s *S3) Drive() (int64, int64, bool, error) { return 0, 0, false, nil }

func (s *S3) Describe() string {
	where := "the bucket " + s.cfg.Bucket + " at " + s.cfg.Endpoint
	if s.cfg.Prefix != "" {
		where += " in " + s.cfg.Prefix
	}
	return where
}

// Check tries the bucket the way the copy will use it: it writes a small file,
// reads it back, and lists. It leaves one small file behind, which the copy
// does not count.
func (s *S3) Check(ctx context.Context) error {
	const kind, name = "check", "check"
	text := []byte("interlinked storage check " + s.now().UTC().Format(time.RFC3339))
	if err := s.Put(ctx, kind, name, text); err != nil {
		return err
	}
	back, err := s.Get(ctx, kind, name)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, text) {
		return errors.New("the bucket returned something else than was written")
	}
	_, err = s.List(ctx, Kinds[0])
	return err
}
