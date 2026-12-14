//go:build !windows

package disk

import "golang.org/x/sys/unix"

// Usage returns the free and total bytes of the drive that holds dir.
func Usage(dir string) (free, total int64, err error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return 0, 0, err
	}
	return int64(
		s.Bavail,
	) * int64(s.Bsize), int64(s.Blocks) * int64(s.Bsize), nil
}
