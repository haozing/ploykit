//go:build !windows

package storagex

import "os"

// renameReplacing renames src over dst. rename(2) replaces an open destination
// atomically — open handles keep reading the old inode — so the Windows-only
// reader tolerance (replace_windows.go) has nothing to do here; sum is the
// sha256 hex of src's content and is unused.
func renameReplacing(src, dst, sum string) error {
	return os.Rename(src, dst)
}
