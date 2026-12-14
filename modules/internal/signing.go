package internal

import (
	"encoding/hex"
	"net/http"
	"strconv"
	"time"
)

// Signer signs requests to a copy.
type Signer interface {
	Signer() string // the public key in hex
	Sign(message []byte) []byte
}

// A request that changes the storage, or reads records, is signed. There is no
// shared password, so whoever the app removes is shut out at once.
const (
	HeaderSigner    = "X-Signer"
	HeaderTime      = "X-Time"
	HeaderSignature = "X-Signature"
	// maxSkew is how long a signed request stays good.
	maxSkew = 5 * time.Minute
)

func requestMessage(method, path string, body []byte, at string) []byte {
	return MAC(
		[]byte("storage request"), method, path, HashHex(body), at,
	)
}

func SignedHeaders(
	who Signer, method, path string, body []byte, now time.Time,
) map[string]string {
	at := strconv.FormatInt(now.Unix(), 10)
	return map[string]string{
		HeaderSigner: who.Signer(),
		HeaderTime:   at,
		HeaderSignature: hex.EncodeToString(
			who.Sign(requestMessage(method, path, body, at)),
		),
	}
}

// SignedBy returns who signed a request, if the signature is good and fresh.
func SignedBy(r *http.Request, body []byte, now time.Time) (string, bool) {
	at := r.Header.Get(HeaderTime)
	seconds, err := strconv.ParseInt(at, 10, 64)
	if err != nil || now.Sub(time.Unix(seconds, 0)).Abs() > maxSkew {
		return "", false
	}
	signer := r.Header.Get(HeaderSigner)
	return signer, Verify(signer, r.Header.Get(HeaderSignature),
		requestMessage(r.Method, r.URL.Path, body, at))
}
