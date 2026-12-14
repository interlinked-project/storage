// Package disk says how much room a drive has.
package disk

import "golang.org/x/sys/windows"

// Usage returns the free and total bytes of the drive that holds dir.
func Usage(dir string) (free, total int64, err error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var f, t uint64
	err = windows.GetDiskFreeSpaceEx(p, &f, &t, nil)
	return int64(f), int64(t), err
}
