package storagex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sumHex(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRenameReplacing_ReplacesExisting pins the plain contract on every
// platform: the source lands at the destination, replacing what was there.
func TestRenameReplacing_ReplacesExisting(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, dst, "old")
	writeFile(t, src, "new")

	if err := renameReplacing(src, dst, sumHex("new")); err != nil {
		t.Fatalf("renameReplacing: %v", err)
	}
	if got := readFile(t, dst); got != "new" {
		t.Fatalf("dst = %q, want the replacement", got)
	}
}

// TestRenameReplacing_MissingDestination: a first write (no destination yet)
// is a plain rename.
func TestRenameReplacing_MissingDestination(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	writeFile(t, src, "first")

	if err := renameReplacing(src, dst, sumHex("first")); err != nil {
		t.Fatalf("renameReplacing: %v", err)
	}
	if got := readFile(t, dst); got != "first" {
		t.Fatalf("dst = %q", got)
	}
}

// TestRenameReplacing_MissingSourceIsAnError: an unrelated failure is never
// retried or masked — the destination holds other bytes, so no escape applies.
func TestRenameReplacing_MissingSourceIsAnError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	writeFile(t, dst, "other")

	err := renameReplacing(filepath.Join(dir, "absent"), dst, sumHex("same"))
	if err == nil {
		t.Fatal("a missing source must surface its rename error")
	}
	if got := readFile(t, dst); got != "other" {
		t.Fatalf("the failed rename must leave the destination intact, got %q", got)
	}
}

// TestLocalBackend_PutSameKeyTwice: rewriting a key replaces the object and
// its metadata sidecar (size + sha256 follow the new bytes).
func TestLocalBackend_PutSameKeyTwice(t *testing.T) {
	backend, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "video/ws/objects/doc.json"

	if _, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"a":1}`)); err != nil {
		t.Fatalf("first put: %v", err)
	}
	obj, err := backend.Put(ctx, key, "application/json", strings.NewReader(`{"a":2222}`))
	if err != nil {
		t.Fatalf("second put: %v", err)
	}
	if obj.Size != int64(len(`{"a":2222}`)) || obj.SHA256 != sumHex(`{"a":2222}`) {
		t.Fatalf("metadata must follow the new bytes: %+v", obj)
	}
	rc, opened, err := backend.Open(ctx, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != `{"a":2222}` {
		t.Fatalf("body = %q", body)
	}
	if opened.SHA256 != sumHex(`{"a":2222}`) {
		t.Fatalf("sidecar sha256 = %s", opened.SHA256)
	}
}
