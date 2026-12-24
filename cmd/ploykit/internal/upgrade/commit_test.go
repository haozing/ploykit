package upgrade

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
)

func oldManifestBytes() []byte {
	return []byte(`{
  "template": "site",
  "version": "1.0.0",
  "schema_version": 1,
  "answers": {
    "name": "Old",
    "domain": "old.example",
    "lang": "en",
    "collections": [
      {
        "key": "guides",
        "base": "/guides",
        "pageSize": 12,
        "tags": true,
        "templates": null
      }
    ]
  },
  "files": {}
}
`)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDiskStateStagesUntilCommit verifies writes, removes and sidecars only
// mutate the in-memory state until commit runs.
func TestDiskStateStagesUntilCommit(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.txt"), "old-a")
	st := newDiskState(dir)
	if _, _, err := st.read("a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := st.write("a.txt", []byte("new-a")); err != nil {
		t.Fatal(err)
	}
	if err := st.write("new.txt", []byte("new-file")); err != nil {
		t.Fatal(err)
	}
	if err := st.writeSidecar("a.txt", ".ploykit-local", []byte("backup")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil || string(got) != "old-a" {
		t.Fatalf("stage write modified disk: err=%v data=%q", err, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("stage write created new.txt on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt.ploykit-local")); !os.IsNotExist(err) {
		t.Errorf("stage sidecar created on disk: %v", err)
	}
	changes := st.changes()
	if len(changes) != 2 {
		t.Fatalf("changes = %d, want 2 (a.txt, new.txt): %+v", len(changes), changes)
	}
}

// TestDiskStateCommitRollsBackOnRenameFailure injects a failure into the
// rename phase and verifies commit restores already-replaced files, leaves the
// old manifest intact, and cleans up temporary files.
func TestDiskStateCommitRollsBackOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.txt"), "old-a")
	writeTestFile(t, filepath.Join(dir, "b.txt"), "old-b")
	manifestPath := filepath.Join(dir, sitegen.ManifestFile)
	oldManifest := oldManifestBytes()
	if err := os.WriteFile(manifestPath, oldManifest, 0o644); err != nil {
		t.Fatal(err)
	}

	st := newDiskState(dir)
	for _, rel := range []string{"a.txt", "b.txt"} {
		if _, _, err := st.read(rel); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.write("a.txt", []byte("new-a")); err != nil {
		t.Fatal(err)
	}
	if err := st.write("b.txt", []byte("new-b")); err != nil {
		t.Fatal(err)
	}
	if err := st.writeSidecar("a.txt", ".ploykit-local", []byte("backup")); err != nil {
		t.Fatal(err)
	}
	m := sitegen.Manifest{
		Template:      sitegen.TemplateName,
		Version:       "2.0.0",
		SchemaVersion: sitegen.SchemaVersion,
		Answers:       sitegen.Answers{Name: "New", Domain: "new.example", Lang: "en"},
		Files:         map[string]sitegen.FileRecord{"a.txt": {SHA256: sitegen.HashBytes([]byte("new-a")), Owner: sitegen.OwnerTemplate}},
	}

	calls := 0
	oldRename := renameFile
	renameFile = func(oldpath, newpath string) error {
		calls++
		if calls == 2 {
			return errors.New("injected rename failure")
		}
		return os.Rename(oldpath, newpath)
	}
	defer func() { renameFile = oldRename }()

	err := st.commit(&m)
	if err == nil || !strings.Contains(err.Error(), "injected rename failure") {
		t.Fatalf("commit error = %v, want injected rename failure", err)
	}
	if calls != 2 {
		t.Errorf("rename calls = %d, want 2", calls)
	}
	for name, want := range map[string]string{"a.txt": "old-a", "b.txt": "old-b"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s after rollback: %v", name, err)
		}
		if string(data) != want {
			t.Errorf("%s after rollback = %q, want %q", name, data, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt.ploykit-local")); !os.IsNotExist(err) {
		t.Errorf("rollback left sidecar behind: %v", err)
	}
	manifestAfter, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(manifestAfter, oldManifest) {
		t.Errorf("manifest changed after failed commit:\n%s", manifestAfter)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".ploykit-tmp-") || strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temporary file left after rollback: %s", e.Name())
		}
	}

	// Without the injected failure the same staged state commits cleanly.
	renameFile = oldRename
	if err := st.commit(&m); err != nil {
		t.Fatalf("commit after rollback: %v", err)
	}
	for name, want := range map[string]string{"a.txt": "new-a", "b.txt": "new-b", "a.txt.ploykit-local": "backup"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s after commit: %v", name, err)
		}
		if string(data) != want {
			t.Errorf("%s after commit = %q, want %q", name, data, want)
		}
	}
	mAfter, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	if mAfter.Version != "2.0.0" || mAfter.Answers.Name != "New" {
		t.Errorf("manifest after commit = %+v", mAfter)
	}
}
