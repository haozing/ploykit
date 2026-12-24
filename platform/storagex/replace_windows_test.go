//go:build windows

package storagex

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// shortRenameRetry narrows the retry budget for the tests that must observe a
// refusal; restored on cleanup.
func shortRenameRetry(t *testing.T, window, step time.Duration) {
	t.Helper()
	oldWindow, oldStep := renameRetryWindow, renameRetryStep
	renameRetryWindow, renameRetryStep = window, step
	t.Cleanup(func() { renameRetryWindow, renameRetryStep = oldWindow, oldStep })
}

// TestRenameReplacing_SameBytesUnderOpenReader: the destination is open in a
// reader and already holds the SAME bytes — the write is already done, and
// the escape must not wait out the retry window.
func TestRenameReplacing_SameBytesUnderOpenReader(t *testing.T) {
	shortRenameRetry(t, 5*time.Second, 20*time.Millisecond)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, dst, "same bytes")
	writeFile(t, src, "same bytes")
	reader, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	start := time.Now()
	if err := renameReplacing(src, dst, sumHex("same bytes")); err != nil {
		t.Fatalf("same bytes under an open reader must succeed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("the same-bytes escape must be immediate, took %v", elapsed)
	}
	if got := readFile(t, dst); got != "same bytes" {
		t.Fatalf("dst = %q", got)
	}
}

// TestRenameReplacing_DifferentBytesWaitsForReader: the destination is open
// and holds OTHER bytes — the replace waits for the reader and then lands.
func TestRenameReplacing_DifferentBytesWaitsForReader(t *testing.T) {
	shortRenameRetry(t, 5*time.Second, 20*time.Millisecond)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, dst, "old")
	writeFile(t, src, "new")
	reader, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	closeReader := func() { once.Do(func() { reader.Close() }) }
	defer closeReader()
	go func() {
		time.Sleep(150 * time.Millisecond)
		closeReader()
	}()

	if err := renameReplacing(src, dst, sumHex("new")); err != nil {
		t.Fatalf("replace after the reader closed: %v", err)
	}
	if got := readFile(t, dst); got != "new" {
		t.Fatalf("dst = %q, want the replacement", got)
	}
}

// TestRenameReplacing_DifferentBytesReaderStaysOpen pins the premise and the
// failure mode: on Windows an open destination really does refuse the
// replace, and a DIFFERENT-bytes destination that never closes is reported as
// the rename error (never masked, destination left intact).
func TestRenameReplacing_DifferentBytesReaderStaysOpen(t *testing.T) {
	shortRenameRetry(t, 150*time.Millisecond, 10*time.Millisecond)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, dst, "old")
	writeFile(t, src, "new")
	reader, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	err = renameReplacing(src, dst, sumHex("new"))
	if err == nil {
		t.Fatal("an open destination holding other bytes must be reported, not skipped")
	}
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) && !errors.Is(err, errSharingViolation) {
		t.Fatalf("want the access/sharing refusal, got %v", err)
	}
	if got := readFile(t, dst); got != "old" {
		t.Fatalf("the refused replace must leave the destination intact, got %q", got)
	}
	if _, statErr := os.Stat(src); statErr != nil {
		t.Fatalf("the refused replace must leave the source for the caller's cleanup: %v", statErr)
	}
}

// TestLocalBackend_PutOverOpenReader is the end-to-end shape that surfaced the
// defect (concurrent compiles of one artifact): one goroutine holds the object
// open for its read-back while another Put rewrites the same key. Same bytes
// succeed at once; other bytes succeed once the reader finishes.
func TestLocalBackend_PutOverOpenReader(t *testing.T) {
	shortRenameRetry(t, 5*time.Second, 20*time.Millisecond)
	backend, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "video/ws/nodes/abc.manifest.json"
	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	rc, _, err := backend.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	closeReader := func() { once.Do(func() { rc.Close() }) }
	defer closeReader()

	start := time.Now()
	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":1}`)); err != nil {
		t.Fatalf("same bytes over an open reader must succeed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("same bytes must not wait for the reader, took %v", elapsed)
	}

	go func() {
		time.Sleep(150 * time.Millisecond)
		closeReader()
	}()
	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":2}`)); err != nil {
		t.Fatalf("new bytes once the reader closed: %v", err)
	}
	again, obj, err := backend.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	body, _ := io.ReadAll(again)
	if string(body) != `{"v":2}` || obj.SHA256 != sumHex(`{"v":2}`) {
		t.Fatalf("object/sidecar must follow the rewrite: %q %s", body, obj.SHA256)
	}
}

// TestLocalBackend_ConcurrentSameKeyPuts: many writers store the same bytes to
// one key while readers open it — every Put succeeds and the object reads back
// whole (the concurrent-compile shape).
func TestLocalBackend_ConcurrentSameKeyPuts(t *testing.T) {
	shortRenameRetry(t, 5*time.Second, 20*time.Millisecond)
	backend, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "video/ws/nodes/abc.bundle.json"
	payload := strings.Repeat(`{"artifact":{"protocolVersion":"9"}}`, 64)

	const n = 16
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(payload)); err != nil {
				errs[i] = err
			}
			if rc, _, err := backend.Open(ctx, key); err == nil {
				_, _ = io.ReadAll(rc)
				rc.Close()
			}
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	rc, obj, err := backend.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != payload || obj.SHA256 != sumHex(payload) {
		t.Fatal("the object must read back whole after the concurrent writes")
	}
}

// TestRenameReplacing_SameBytesAreNotReplaced: when the destination already
// holds the same bytes nothing is replaced — the file keeps its identity
// (its mtime stays), so a concurrent reader never meets a replace window.
func TestRenameReplacing_SameBytesAreNotReplaced(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, dst, "same")
	writeFile(t, src, "same")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dst, past, past); err != nil {
		t.Fatal(err)
	}

	if err := renameReplacing(src, dst, sumHex("same")); err != nil {
		t.Fatalf("same bytes: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatal("the destination was replaced although it already held the same bytes")
	}
}

// TestLocalBackend_PutSameBytesTwiceKeepsTheObject: through the backend — the
// second Put of the same bytes leaves the stored object untouched, while a
// Put of other bytes does replace it.
func TestLocalBackend_PutSameBytesTwiceKeepsTheObject(t *testing.T) {
	backend, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "video/ws/nodes/abc.bundle.json"
	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	p, err := backend.path(key)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p, past, past); err != nil {
		t.Fatal(err)
	}

	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":1}`)); err != nil {
		t.Fatalf("same bytes again: %v", err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatal("a same-bytes Put must not replace the stored object")
	}

	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"v":2}`)); err != nil {
		t.Fatalf("other bytes: %v", err)
	}
	info, err = os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().Equal(past) {
		t.Fatal("a Put of other bytes must replace the stored object")
	}
	if got := readFile(t, p); got != `{"v":2}` {
		t.Fatalf("object = %q", got)
	}
}
