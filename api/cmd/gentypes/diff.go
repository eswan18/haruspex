package main

import (
	"bytes"
	"fmt"
	"strings"
)

// maxDiffCells bounds the line-diff table (lines of one file times lines of
// the other). The generated file is about a thousand lines; past the bound
// only the first differing line is reported.
const maxDiffCells = 16 << 20

// unifiedDiff returns a unified diff, with three lines of context, that
// turns a into b; "" when they are equal. It is a plain longest-common-
// subsequence diff over lines, which is plenty for one generated file and
// needs no tool that CI might lack.
func unifiedDiff(aName, bName string, a, b []byte) string {
	if bytes.Equal(a, b) {
		return ""
	}
	al, bl := splitLines(a), splitLines(b)
	var buf strings.Builder
	fmt.Fprintf(&buf, "--- %s\n+++ %s\n", aName, bName)
	if (len(al)+1)*(len(bl)+1) > maxDiffCells {
		line := 0
		for line < len(al) && line < len(bl) && al[line] == bl[line] {
			line++
		}
		fmt.Fprintf(&buf, "(too large to diff here; the first difference is at line %d)\n", line+1)
		return buf.String()
	}
	edits := diffLines(al, bl)

	// aAt[k], bAt[k]: how many lines of a and of b come before edit k.
	aAt := make([]int, len(edits)+1)
	bAt := make([]int, len(edits)+1)
	var changes []int
	for k, e := range edits {
		aAt[k+1], bAt[k+1] = aAt[k], bAt[k]
		if e.op != '+' {
			aAt[k+1]++
		}
		if e.op != '-' {
			bAt[k+1]++
		}
		if e.op != ' ' {
			changes = append(changes, k)
		}
	}
	if len(changes) == 0 {
		buf.WriteString("(the files differ only in their final newline)\n")
		return buf.String()
	}
	const context = 3
	for h := 0; h < len(changes); {
		start := max(changes[h]-context, 0)
		end := min(changes[h]+1+context, len(edits))
		for h++; h < len(changes) && changes[h]-context <= end; h++ {
			end = min(changes[h]+1+context, len(edits))
		}
		fmt.Fprintf(&buf, "@@ -%s +%s @@\n", hunkRange(aAt[start], aAt[end]-aAt[start]), hunkRange(bAt[start], bAt[end]-bAt[start]))
		for _, e := range edits[start:end] {
			buf.WriteByte(e.op)
			buf.WriteString(e.text)
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

// hunkRange is a hunk header's "start,length" for lines [before, before+n):
// 1-based, and the line before the hunk when it is empty, as diff -u writes.
func hunkRange(before, n int) string {
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", before)
	case 1:
		return fmt.Sprintf("%d", before+1)
	}
	return fmt.Sprintf("%d,%d", before+1, n)
}

func splitLines(b []byte) []string {
	lines := strings.Split(string(b), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// edit is one line of a diff: ' ' kept, '-' only in a, '+' only in b.
type edit struct {
	op   byte
	text string
}

func diffLines(a, b []string) []edit {
	n, m := len(a), len(b)
	// lcs[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:].
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out []edit
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, edit{' ', a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, edit{'-', a[i]})
			i++
		default:
			out = append(out, edit{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, edit{'-', a[i]})
	}
	for ; j < m; j++ {
		out = append(out, edit{'+', b[j]})
	}
	return out
}
