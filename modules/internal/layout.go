package internal

import (
	"regexp"
)

// Where a copy keeps its files, and the paths it serves them under.
const (
	Blobs = "blobs"
	// Records keeps the name the first app gave it, so that copies already
	// running and the files they hold stay as they are
	Records = "progress"
)

// ValidName also keeps a request inside the data folder.
var ValidName = regexp.MustCompile(`^[0-9a-f]{64}$`)
