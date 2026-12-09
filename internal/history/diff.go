package history

import (
	"fmt"
	"strings"
)

// diffContext is the number of unchanged lines shown around each change.
const diffContext = 3

// maxDiffEdits bounds the Myers search. Past it, the changed middle is shown
// as a plain removal followed by an addition, which is still a correct diff.
const maxDiffEdits = 4000

// edit is one line of a line diff: ' ' kept, '-' removed from a, '+' added from b.
type edit struct {
	op   byte
	line string // includes its trailing "\n" when it had one
}

// splitLines splits text into lines that keep their trailing newline, so a
// missing newline at the end of a file shows up as a change.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffLines returns the edit script turning a into b.
func diffLines(a, b []string) []edit {
	// Strip the common prefix and suffix; most config edits are small.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}

	out := make([]edit, 0, len(a)+len(b))
	for _, l := range a[:pre] {
		out = append(out, edit{' ', l})
	}
	out = append(out, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		out = append(out, edit{' ', l})
	}
	return out
}

// myers is the classic O(ND) shortest edit script with a stored trace for backtracking.
func myers(a, b []string) []edit {
	n, m := len(a), len(b)
	if n == 0 || m == 0 || n+m > 2*maxDiffEdits*8 {
		return replaceAll(a, b)
	}
	limit := min(n+m, maxDiffEdits)
	offset := limit + 1
	v := make([]int, 2*limit+3)
	var trace [][]int
	found := false
	for d := 0; d <= limit && !found; d++ {
		snapshot := make([]int, len(v))
		copy(snapshot, v)
		trace = append(trace, snapshot)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1] // step down: insertion
			} else {
				x = v[offset+k-1] + 1 // step right: deletion
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
	}
	if !found {
		return replaceAll(a, b)
	}

	// Backtrack from (n, m) through the trace.
	var rev []edit
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		tv := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && tv[offset+k-1] < tv[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := tv[offset+prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, edit{' ', a[x]})
		}
		if x == prevX {
			y--
			rev = append(rev, edit{'+', b[y]})
		} else {
			x--
			rev = append(rev, edit{'-', a[x]})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, edit{' ', a[x]})
	}

	out := make([]edit, len(rev))
	for i, e := range rev {
		out[len(rev)-1-i] = e
	}
	return out
}

// replaceAll is the trivial script: remove all of a, add all of b.
func replaceAll(a, b []string) []edit {
	out := make([]edit, 0, len(a)+len(b))
	for _, l := range a {
		out = append(out, edit{'-', l})
	}
	for _, l := range b {
		out = append(out, edit{'+', l})
	}
	return out
}

// formatUnified renders an edit script as unified diff hunks.
func formatUnified(edits []edit, labelA, labelB string) string {
	changed := false
	for _, e := range edits {
		if e.op != ' ' {
			changed = true
			break
		}
	}
	if !changed {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", labelA, labelB)

	// Line numbers (1-based) of each edit in a and b.
	aLine := make([]int, len(edits))
	bLine := make([]int, len(edits))
	ai, bi := 1, 1
	for i, e := range edits {
		aLine[i], bLine[i] = ai, bi
		if e.op != '+' {
			ai++
		}
		if e.op != '-' {
			bi++
		}
	}

	i := 0
	for i < len(edits) {
		// Find the next change.
		for i < len(edits) && edits[i].op == ' ' {
			i++
		}
		if i >= len(edits) {
			break
		}
		start := max(0, i-diffContext)
		// Extend the hunk while changes are within 2*context of each other.
		end := i
		for end < len(edits) {
			if edits[end].op != ' ' {
				end++
				continue
			}
			run := end
			for run < len(edits) && edits[run].op == ' ' {
				run++
			}
			if run >= len(edits) || run-end > 2*diffContext {
				end = min(len(edits), end+diffContext)
				break
			}
			end = run
		}

		aCount, bCount := 0, 0
		for _, e := range edits[start:end] {
			if e.op != '+' {
				aCount++
			}
			if e.op != '-' {
				bCount++
			}
		}
		aStart, bStart := aLine[start], bLine[start]
		if aCount == 0 {
			aStart--
		}
		if bCount == 0 {
			bStart--
		}
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", hunkRange(aStart, aCount), hunkRange(bStart, bCount))
		for _, e := range edits[start:end] {
			sb.WriteByte(e.op)
			sb.WriteString(e.line)
			if !strings.HasSuffix(e.line, "\n") {
				sb.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = end
	}
	return sb.String()
}

// hunkRange formats "start,count", omitting a count of 1 like GNU diff.
func hunkRange(start, count int) string {
	if count == 1 {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}
