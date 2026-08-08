package model

import "time"

// FolderSignature is a cheap fingerprint of a directory tree's contents -
// how many files it has, their total size, and the newest modification time
// among them - used to detect whether a folder changed since Mangarium last
// organized it, without reading any file's actual bytes.
type FolderSignature struct {
	FileCount  int
	TotalSize  int64
	MaxModTime time.Time
}

// Equal compares two signatures for the same instant/counts. It's a method
// rather than == because time.Time values that represent the same instant
// can still differ by monotonic reading or Location pointer, which would
// make a raw struct comparison spuriously report a change.
func (s FolderSignature) Equal(other FolderSignature) bool {
	return s.FileCount == other.FileCount && s.TotalSize == other.TotalSize && s.MaxModTime.Equal(other.MaxModTime)
}
