//go:build windows

package storagex

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"syscall"
	"time"
)

// Windows cannot replace a file while another handle holds it open: files are
// opened without FILE_SHARE_DELETE, so os.Rename over an open destination fails
// with ERROR_ACCESS_DENIED ("Access is denied"), and while a replace is in
// flight a concurrent open of that file fails with ERROR_SHARING_VIOLATION
// ("being used by another process"). A content-addressed object that one
// goroutine reads back right after writing it — while another goroutine
// rewrites the same key with the same bytes — is the common shape (concurrent
// compiles of one artifact, two uploads of the same bytes).
//
// Put therefore serializes same-key writes (LocalBackend.putLock) and this
// helper makes the second and later writes no-ops: when the destination
// already holds the SAME bytes there is nothing to replace, so no replace
// window is ever opened under a reader. Readers are short-lived; the retry
// below covers a destination that is open for other reasons.
//
// renameRetryWindow / renameRetryStep are variables so tests can shorten them.
var (
	renameRetryWindow = 2 * time.Second
	renameRetryStep   = 20 * time.Millisecond
)

// errSharingViolation is ERROR_SHARING_VIOLATION (32) — the second shape of
// "the destination is open" (syscall does not export the constant).
var errSharingViolation = syscall.Errno(32)

// renameReplacing renames src over dst. sum is the sha256 hex of src's content.
//
//   - dst already holds the same bytes: the write is already done and nothing
//     is replaced;
//   - the replace is refused because dst is open: when dst meanwhile holds the
//     same bytes the write is done; otherwise the replace is retried until the
//     reader lets go. A dst with DIFFERENT bytes that stays open past the
//     retry window is a real failure and the last error is returned.
func renameReplacing(src, dst, sum string) error {
	if fileHasSum(dst, sum) {
		return nil
	}
	deadline := time.Now().Add(renameRetryWindow)
	for {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) && !errors.Is(err, errSharingViolation) {
			return err
		}
		if fileHasSum(dst, sum) {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(renameRetryStep)
	}
}

// fileHasSum reports whether path exists and hashes to the given sha256 hex.
// Any read error answers false (the caller then renames, retries or fails).
func fileHasSum(path, sum string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == sum
}
