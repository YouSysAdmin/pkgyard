// Package textdiff renders unified diffs for the run reports and the bundle comparison.
// A line-level LCS, enough for config files.
package textdiff

import (
	"fmt"
	"slices"
	"strings"
)

// maxDiffBytes caps what gets rendered as a unified diff. Above it the change is reported without detail,
// since a diff of a large binary or a generated blob helps nobody and bloats the report.
const maxDiffBytes = 256 << 10

// maxDiffCells caps the LCS table, lines times lines of what differs once the common head and tail are set aside.
// Short lines pass the byte cap in the hundreds of thousands, and their table would not fit in memory.
const maxDiffCells = 4 << 20

// tooLarge is what a change too large to render reads as.
const tooLarge = "(content differs, too large to show)"

// Unified renders a plain unified diff between two texts with three lines of context. It is a line-level LCS,
// enough for config files, and deliberately not a full Myers implementation.
func Unified(name string, from, to []byte) string {
	diff, _, _ := UnifiedWithin(name, from, to, maxDiffCells)

	return diff
}

// UnifiedWithin is Unified for a caller that shares a budget over many diffs. It reports the LCS cells the diff
// took, and ok false with nothing done when its table would pass budget, a smaller limit than the package's own.
func UnifiedWithin(name string, from, to []byte, budget int64) (diff string, cells int64, ok bool) {
	if len(from) > maxDiffBytes || len(to) > maxDiffBytes {
		return tooLarge, 0, true
	}

	if !IsText(from) || !IsText(to) {
		return "(binary content differs)", 0, true
	}

	a := splitLines(string(from))
	b := splitLines(string(to))
	pre, suf := commonEnds(a, b)
	cells = int64(len(a)-pre-suf+1) * int64(len(b)-pre-suf+1)
	if cells > maxDiffCells {
		return tooLarge, 0, true
	}

	if cells > budget {
		return "", 0, false
	}

	ops := lcsOps(a, b, pre, suf)

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", name, name)

	const ctx = 3
	i := 0
	for i < len(ops) {
		// Skip to the next change.
		for i < len(ops) && ops[i].kind == opEqual {
			i++
		}

		if i >= len(ops) {
			break
		}

		start := max(i-ctx, 0)
		end := i
		// Extend the hunk while changes keep arriving within 2*ctx equal lines.
		for end < len(ops) {
			if ops[end].kind != opEqual {
				end++

				continue
			}

			run := 0
			for end+run < len(ops) && ops[end+run].kind == opEqual {
				run++
			}

			if run > 2*ctx || end+run >= len(ops) {
				end += min(run, ctx)

				break
			}

			end += run
		}

		writeHunk(&sb, ops[start:end])
		i = end
	}

	return sb.String(), cells, true
}

type opKind int

const (
	opEqual opKind = iota
	opDelete
	opInsert
)

type op struct {
	kind opKind
	a, b int
	text string
}

func writeHunk(sb *strings.Builder, ops []op) {
	aStart, bStart := -1, -1
	if len(ops) > 0 {
		aStart, bStart = ops[0].a, ops[0].b
	}

	aCount, bCount := 0, 0
	for _, o := range ops {
		switch o.kind {
		case opEqual:
			aCount++
			bCount++
		case opDelete:
			aCount++
		case opInsert:
			bCount++
		}
	}

	fmt.Fprintf(sb, "@@ -%d,%d +%d,%d @@\n", aStart+1, aCount, bStart+1, bCount)
	for _, o := range ops {
		switch o.kind {
		case opEqual:
			sb.WriteString(" " + o.text + "\n")
		case opDelete:
			sb.WriteString("-" + o.text + "\n")
		case opInsert:
			sb.WriteString("+" + o.text + "\n")
		}
	}
}

// commonEnds counts the lines a and b share at their head and, of the rest, at their tail.
func commonEnds(a, b []string) (pre, suf int) {
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}

	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}

	return pre, suf
}

// lcsOps aligns a and b line by line. The common head and tail, pre and suf lines, are matched as they are and only
// the middle goes through the table, whose size the caller has checked.
func lcsOps(a, b []string, pre, suf int) []op {
	n, m := len(a)-pre-suf, len(b)-pre-suf
	ops := make([]op, 0, pre+suf+n+m)
	for k := range pre {
		ops = append(ops, op{kind: opEqual, a: k, b: k, text: a[k]})
	}

	ops = append(ops, middleOps(a[pre:pre+n], b[pre:pre+m], pre)...)
	for k := range suf {
		ops = append(ops, op{kind: opEqual, a: pre + n + k, b: pre + m + k, text: a[pre+n+k]})
	}

	return ops
}

// middleOps is the LCS of a and b through the full table, their line numbers counted from off.
func middleOps(a, b []string, off int) []op {
	n, m := len(a), len(b)
	// at(i, j) is the LCS length of a[i:] and b[j:], one flat table of 32-bit cells: the caller bounds it at
	// maxDiffCells, far below what a cell holds.
	w := m + 1
	dp := make([]int32, (n+1)*w)
	at := func(i, j int) int32 { return dp[i*w+j] }

	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i*w+j] = at(i+1, j+1) + 1
			} else {
				dp[i*w+j] = max(at(i+1, j), at(i, j+1))
			}
		}
	}

	var ops []op
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, op{kind: opEqual, a: off + i, b: off + j, text: a[i]})
			i++
			j++
		case at(i+1, j) >= at(i, j+1):
			ops = append(ops, op{kind: opDelete, a: off + i, b: off + j, text: a[i]})
			i++
		default:
			ops = append(ops, op{kind: opInsert, a: off + i, b: off + j, text: b[j]})
			j++
		}
	}

	for ; i < n; i++ {
		ops = append(ops, op{kind: opDelete, a: off + i, b: off + j, text: a[i]})
	}

	for ; j < m; j++ {
		ops = append(ops, op{kind: opInsert, a: off + i, b: off + j, text: b[j]})
	}

	return ops
}

// splitLines is the lines of s. A last line without its newline carries the marker diff and git print after it, so
// two texts that differ only there differ as lines.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}

	s, ended := strings.CutSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	if !ended {
		lines[len(lines)-1] += noNewline
	}

	return lines
}

const noNewline = "\n\\ No newline at end of file"

// IsText says whether a blob is worth diffing as lines.
func IsText(b []byte) bool {
	return !slices.Contains(b, 0)
}
