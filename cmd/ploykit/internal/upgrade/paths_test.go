package upgrade

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeJoinRejectsUnsafeRelativePaths(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"../evil", "a/../../evil", "/etc/passwd", `C:\evil`, "a/", "a//b", "./x"} {
		if _, err := safeJoin(root, rel); err == nil {
			t.Errorf("safeJoin(%q) = nil error, want rejection", rel)
		}
	}
	full, err := safeJoin(root, "cmd/app/main.go")
	if err != nil {
		t.Fatalf("safeJoin valid: %v", err)
	}
	want := filepath.Join(root, "cmd", "app", "main.go")
	if full != want {
		t.Errorf("safeJoin = %q, want %q", full, want)
	}
}

func TestSafeJoinRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, rel := range []string{"linkdir/secret.txt", "linkdir/new.txt", "leak.txt"} {
		if _, err := safeJoin(root, rel); err == nil {
			t.Errorf("safeJoin(%q) = nil error, want symlink escape rejection", rel)
		}
	}
	// Symlink resolving inside the root is allowed.
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := safeJoin(root, "alias/file.txt"); err != nil {
		t.Errorf("safeJoin internal symlink: %v", err)
	}
}

func TestDiskStateConfinedToSiteRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	st := &diskState{
		dir:    root,
		files:  map[string][]byte{},
		exists: map[string]bool{},
		orig:   map[string]cachedFile{},
	}
	for _, rel := range []string{"linkdir/new.txt", "leak.txt"} {
		if err := st.write(rel, []byte("pwned\n")); err == nil {
			t.Errorf("write(%q) succeeded through symlink escape", rel)
		}
		if _, _, err := st.read(rel); err == nil {
			t.Errorf("read(%q) succeeded through symlink escape", rel)
		}
		if err := st.remove(rel); err == nil {
			t.Errorf("remove(%q) succeeded through symlink escape", rel)
		}
		if _, _, err := readDiskFile(root, rel); err == nil {
			t.Errorf("readDiskFile(%q) succeeded through symlink escape", rel)
		}
	}
	if err := st.writeSidecar("linkdir/new.txt", ".ploykit-new", []byte("pwned\n")); err == nil {
		t.Error("writeSidecar succeeded through symlink escape")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("file created outside site root: stat err=%v", err)
	}
	data, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatalf("outside secret disappeared: %v", err)
	}
	if string(data) != "secret\n" {
		t.Errorf("outside secret modified: %q", data)
	}
}
