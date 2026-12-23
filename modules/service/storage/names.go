package storage

import "github.com/interlinked-project/storage/modules/internal"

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
