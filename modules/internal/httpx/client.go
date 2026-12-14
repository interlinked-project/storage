// Package httpx is how the services talk to each other and how they listen.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// client gives up on a service that is gone after a second, so that a missing
// storage copy does not hold a page up.
var client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
	DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
}}

// maxAnswer bounds what is read from another service.
const maxAnswer = 4 << 20

// ErrNotFound is a 404 answer.
var ErrNotFound = errors.New("not found")

// StatusError is any other answer that is not a success.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf(
		"answered %d: %s", e.Code, e.Message,
	)
}

// Request is one call to another service.
type Request struct {
	Method, URL string
	Headers     map[string]string
	Body        any // sent as JSON, unless it is already []byte
	Out         any // read from JSON, unless it is a *[]byte
}

// Do sends the request and reads the answer.
func Do(ctx context.Context, r Request) error {
	payload, ok := r.Body.([]byte)
	if !ok && r.Body != nil {
		var err error
		if payload, err = json.Marshal(r.Body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(
		ctx, r.Method, r.URL, bytes.NewReader(payload),
	)
	if err != nil {
		return err
	}
	for name, value := range r.Headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode/100 != 2:
		return &StatusError{
			Code: resp.StatusCode, Message: string(bytes.TrimSpace(data)),
		}
	}
	switch out := r.Out.(type) {
	case nil:
		return nil
	case *[]byte:
		*out = data
		return nil
	default:
		return json.Unmarshal(data, out)
	}
}
