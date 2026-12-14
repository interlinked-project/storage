// Package internal is what the server and the client share.
package internal

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// Verify checks a signature made by the holder of signer.
func Verify(signer, signature string, message []byte) bool {
	key, err1 := hex.DecodeString(signer)
	sig, err2 := hex.DecodeString(signature)
	return err1 == nil && err2 == nil && len(key) == ed25519.PublicKeySize &&
		ed25519.Verify(key, message, sig)
}

// HashHex is the fingerprint a blob is named by.
func HashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func MAC(key []byte, parts ...string) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return h.Sum(nil)
}
