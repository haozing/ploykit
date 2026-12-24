package fleet_test

import (
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
)

func TestUnifiedDiffModified(t *testing.T) {
	old := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\n"
	new := "line1\nline2\nline3\nline4\nline5 changed\nline6\nline7\nline8\nline9\n"
	got := fleet.UnifiedDiff("dir/file.txt", []byte(old), true, []byte(new), true)
	for _, want := range []string{
		"--- a/dir/file.txt\n",
		"+++ b/dir/file.txt\n",
		"@@ -2,7 +2,7 @@\n",
		" line3\n",
		"-line5\n",
		"+line5 changed\n",
		" line6\n",
		" line7\n",
		" line8\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("diff missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "-line1") || strings.Contains(got, "+line9") {
		t.Errorf("unexpected lines outside context:\n%s", got)
	}
}

func TestUnifiedDiffAddedDeletedAndUnchanged(t *testing.T) {
	added := fleet.UnifiedDiff("new.txt", nil, false, []byte("hello\nworld\n"), true)
	for _, want := range []string{
		"--- /dev/null\n",
		"+++ b/new.txt\n",
		"@@ -0,0 +1,2 @@\n",
		"+hello\n",
		"+world\n",
	} {
		if !strings.Contains(added, want) {
			t.Errorf("added diff missing %q:\n%s", want, added)
		}
	}
	deleted := fleet.UnifiedDiff("old.txt", []byte("bye\n"), true, nil, false)
	for _, want := range []string{
		"--- a/old.txt\n",
		"+++ /dev/null\n",
		"@@ -1,1 +0,0 @@\n",
		"-bye\n",
	} {
		if !strings.Contains(deleted, want) {
			t.Errorf("deleted diff missing %q:\n%s", want, deleted)
		}
	}
	if got := fleet.UnifiedDiff("same.txt", []byte("x\n"), true, []byte("x\n"), true); got != "" {
		t.Errorf("identical diff = %q, want empty", got)
	}
	if got := fleet.UnifiedDiff("none.txt", nil, false, nil, false); got != "" {
		t.Errorf("absent/absent diff = %q, want empty", got)
	}
	// Missing trailing newline is represented explicitly.
	noNL := fleet.UnifiedDiff("f.txt", []byte("a\nb"), true, []byte("a\nb\n"), true)
	if !strings.Contains(noNL, "\\ No newline at end of file") {
		t.Errorf("newline-only diff missing marker:\n%s", noNL)
	}
}

func TestUnifiedDiffBinaryAndLarge(t *testing.T) {
	bin := fleet.UnifiedDiff("img.bin", []byte{0x89, 'P', 'N', 'G', 0x00, 0x01}, true, []byte{0x89, 'P', 'N', 'G', 0x00, 0x02}, true)
	if !strings.Contains(bin, "--- a/img.bin") || !strings.Contains(bin, "+++ b/img.bin") ||
		!strings.Contains(bin, "binary changed") {
		t.Errorf("binary diff unexpected:\n%s", bin)
	}
	if strings.Contains(bin, "@@") {
		t.Errorf("binary diff should be summarized without hunks:\n%s", bin)
	}
	big := strings.Repeat("same line\n", 60_000) // > maxDiffBytes
	large := fleet.UnifiedDiff("big.txt", []byte(big), true, []byte(big+"extra\n"), true)
	if !strings.Contains(large, "binary changed") || strings.Contains(large, "@@") {
		t.Errorf("large diff unexpected:\n%.200s", large)
	}
}
