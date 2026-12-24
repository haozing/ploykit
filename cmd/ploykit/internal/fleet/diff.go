package fleet

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
)

const (
	diffContextLines = 3
	// maxDiffBytes bounds text files diffed line-by-line; binary content or
	// files larger than this are summarized as "binary changed".
	maxDiffBytes = 512 * 1024
	// maxDiffCells bounds the LCS table (lines_old * lines_new) for large
	// text files; beyond this they are summarized like binary changes.
	maxDiffCells = 9_000_000
)

// UnifiedDiff returns a unified diff for one file change with `--- a/<path>` /
// `+++ b/<path>` headers (missing sides use /dev/null), 3 lines of context,
// and `@@ -old,count +new,count @@` hunk headers. Identical inputs return "".
// Binary or oversized files are summarized as "binary changed".
func UnifiedDiff(path string, oldData []byte, oldExists bool, newData []byte, newExists bool) string {
	if !oldExists {
		oldData = nil
	}
	if !newExists {
		newData = nil
	}
	if !oldExists && !newExists {
		return ""
	}
	if oldExists == newExists && bytes.Equal(oldData, newData) {
		return ""
	}
	rel := strings.TrimPrefix(filepath.ToSlash(path), "/")
	oldName := "a/" + rel
	if !oldExists {
		oldName = "/dev/null"
	}
	newName := "b/" + rel
	if !newExists {
		newName = "/dev/null"
	}
	if isBinary(oldData) || isBinary(newData) || len(oldData) > maxDiffBytes || len(newData) > maxDiffBytes {
		return summarizeDiff(oldName, newName, len(oldData), len(newData))
	}
	oldLines := splitDiffLines(oldData)
	newLines := splitDiffLines(newData)
	if int64(len(oldLines))*int64(len(newLines)) > maxDiffCells {
		return summarizeDiff(oldName, newName, len(oldData), len(newData))
	}
	ops := buildDiffOps(oldLines, newLines)
	return unifiedFromOps(oldName, newName, ops)
}

// DiffPlan returns concatenated unified diffs for planned upgrade changes.
func DiffPlan(changes []upgrade.FileChange) string {
	if len(changes) == 0 {
		return ""
	}
	sorted := append([]upgrade.FileChange(nil), changes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var sb strings.Builder
	for _, c := range sorted {
		sb.WriteString(UnifiedDiff(c.Path, c.Old, c.OldExists, c.New, c.NewExists))
	}
	return sb.String()
}

func summarizeDiff(oldName, newName string, oldSize, newSize int) string {
	return fmt.Sprintf("--- %s\n+++ %s\nbinary changed (%d -> %d bytes)\n", oldName, newName, oldSize, newSize)
}

func isBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	if bytes.IndexByte(data[:n], 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

// splitDiffLines splits data into lines that retain their trailing '\n' so
// newline-at-EOF differences participate in line comparison.
func splitDiffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	s := string(data)
	var lines []string
	for len(s) > 0 {
		idx := strings.IndexByte(s, '\n')
		if idx < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:idx+1])
		s = s[idx+1:]
	}
	return lines
}

type diffOp struct {
	kind    byte // ' ' equal, '-' delete, '+' insert
	text    string
	oldLine int // 1-based line number in old before this op
	newLine int // 1-based line number in new before this op
}

// buildDiffOps computes a shortest edit script (LCS-based) for a and b.
func buildDiffOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	dp := make([]int32, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[at(i, j)] = dp[at(i+1, j+1)] + 1
			case dp[at(i+1, j)] >= dp[at(i, j+1)]:
				dp[at(i, j)] = dp[at(i+1, j)]
			default:
				dp[at(i, j)] = dp[at(i, j+1)]
			}
		}
	}
	ops := make([]diffOp, 0, n+m)
	oldLine, newLine := 1, 1
	appendOp := func(kind byte, text string) {
		ops = append(ops, diffOp{kind: kind, text: text, oldLine: oldLine, newLine: newLine})
		switch kind {
		case ' ':
			oldLine++
			newLine++
		case '-':
			oldLine++
		case '+':
			newLine++
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			appendOp(' ', a[i])
			i++
			j++
		case dp[at(i+1, j)] >= dp[at(i, j+1)]:
			appendOp('-', a[i])
			i++
		default:
			appendOp('+', b[j])
			j++
		}
	}
	for i < n {
		appendOp('-', a[i])
		i++
	}
	for j < m {
		appendOp('+', b[j])
		j++
	}
	return ops
}

func unifiedFromOps(oldName, newName string, ops []diffOp) string {
	var changed []int
	for i, op := range ops {
		if op.kind != ' ' {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return ""
	}
	type group struct{ first, last int }
	var groups []group
	for _, ci := range changed {
		if len(groups) == 0 || ci-groups[len(groups)-1].last-1 > 2*diffContextLines {
			groups = append(groups, group{first: ci, last: ci})
		} else {
			groups[len(groups)-1].last = ci
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", oldName, newName)
	total := len(ops)
	for _, g := range groups {
		start := g.first - diffContextLines
		if start < 0 {
			start = 0
		}
		end := g.last + diffContextLines
		if end > total-1 {
			end = total - 1
		}
		oldCount, newCount := 0, 0
		for k := start; k <= end; k++ {
			if ops[k].kind != '+' {
				oldCount++
			}
			if ops[k].kind != '-' {
				newCount++
			}
		}
		oldStart := ops[start].oldLine
		newStart := ops[start].newLine
		if oldCount == 0 {
			oldStart = ops[start].oldLine - 1
		}
		if newCount == 0 {
			newStart = ops[start].newLine - 1
		}
		if oldStart < 0 {
			oldStart = 0
		}
		if newStart < 0 {
			newStart = 0
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k <= end; k++ {
			op := ops[k]
			sb.WriteByte(op.kind)
			if strings.HasSuffix(op.text, "\n") {
				sb.WriteString(strings.TrimSuffix(op.text, "\n"))
				sb.WriteByte('\n')
			} else {
				sb.WriteString(op.text)
				sb.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return sb.String()
}
