package storage

import (
	"errors"
	"os"

	"github.com/interlinked-project/storage/modules/internal"
)

// filterNames keeps the entries that are named like a file of a copy.
func filterNames(in []Entry) []Entry {
	out := in[:0]
	for _, e := range in {
		if internal.ValidName.MatchString(e.Name) {
			out = append(out, e)
		}
	}
	return out
}

// S3Enabled says whether the S3 feature is switched on: STORE_S3=on. It is
// off unless set, so that a copy never starts using a bucket by accident.
func S3Enabled() bool { return os.Getenv("STORE_S3") == "on" }

// ErrS3Off is what a copy and its tools answer when a bucket is asked for and
// the feature is off.
var ErrS3Off = errors.New(
	"S3 is switched off: set STORE_S3=on (in the .env of the copy, or in the " +
		"environment) and restart the copy once",
)
