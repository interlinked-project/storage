package storage

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"

	"github.com/interlinked-project/storage/modules/internal"
)

// SeedSize is the length of the secret a Key grows from.
const SeedSize = 32

// Key is a Signer made from a seed.
type Key struct{ private ed25519.PrivateKey }

// NewKey derives the signing key from the seed.
func NewKey(seed []byte) (Key, error) {
	if len(seed) != SeedSize {
		return Key{}, fmt.Errorf("a seed has %d bytes", SeedSize)
	}
	return Key{ed25519.NewKeyFromSeed(internal.MAC(seed, "sign"))}, nil
}

// Signer is the public key in hex.
func (k Key) Signer() string {
	return hex.EncodeToString(k.private.Public().(ed25519.PublicKey))
}

// Sign signs a message.
func (k Key) Sign(message []byte) []byte {
	return ed25519.Sign(k.private, message)
}

// HashHex is the fingerprint a blob is named by.
func HashHex(data []byte) string { return internal.HashHex(data) }
