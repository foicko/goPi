package diff

import (
	"fmt"
	"strconv"
	"strings"
)

type Kind int

const (
	Equal Kind = iota
	Delete
	Insert
)

func (k Kind) String() string {
	switch k {
	case Delete:
		return "delete"
	case Insert:
		return "insert"
	}
	return "equal"
}

type Part struct {
	Kind  Kind
	Lines []string
}

func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func Lines(a, b string) []Part {
	return group(edits(SplitLines(a), SplitLines(b)))
}

type edit struct {
	kind Kind
	line string
}

func edits(a, b []string) []edit {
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
		out = append(out, edit{Equal, l})
	}
	out = append(out, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		out = append(out, edit{Equal, l})
	}
	return out
}

func myers(a, b []string) []edit {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	max := min(n+m, 1024)
	off := max + 1
	v := make([]int, 2*max+3)
	var trace [][]int
	for d := 0; d <= max; d++ {
		snap := make([]int, 2*d+3)
		copy(snap, v[off-d-1:off+d+2])
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(a, b, trace)
			}
		}
	}
	// Fall back to replacing the changed region once the trace reaches 8 MiB.
	out := make([]edit, 0, n+m)
	for _, line := range a {
		out = append(out, edit{Delete, line})
	}
	for _, line := range b {
		out = append(out, edit{Insert, line})
	}
	return out
}

func backtrack(a, b []string, trace [][]int) []edit {
	var rev []edit
	x, y := len(a), len(b)
	for d := len(trace) - 1; d >= 0; d-- {
		snap := trace[d]
		at := func(k int) int { return snap[k+d+1] }
		k := x - y
		var prevK int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, edit{Equal, a[x]})
		}
		if d > 0 {
			if x == prevX {
				y--
				rev = append(rev, edit{Insert, b[y]})
			} else {
				x--
				rev = append(rev, edit{Delete, a[x]})
			}
		}
		x, y = prevX, prevY
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func group(es []edit) []Part {
	var parts []Part
	push := func(k Kind, l string) {
		if n := len(parts); n > 0 && parts[n-1].Kind == k {
			parts[n-1].Lines = append(parts[n-1].Lines, l)
			return
		}
		parts = append(parts, Part{Kind: k, Lines: []string{l}})
	}
	for i := 0; i < len(es); {
		if es[i].kind == Equal {
			push(Equal, es[i].line)
			i++
			continue
		}
		j := i
		for j < len(es) && es[j].kind != Equal {
			j++
		}
		for _, e := range es[i:j] {
			if e.kind == Delete {
				push(Delete, e.line)
			}
		}
		for _, e := range es[i:j] {
			if e.kind == Insert {
				push(Insert, e.line)
			}
		}
		i = j
	}
	return parts
}

func countLines(s string) int { return strings.Count(s, "\n") + 1 }

func Display(oldText, newText string, contextLines int) (diff string, firstChangedLine int) {
	return display(Lines(oldText, newText), oldText, newText, contextLines)
}

func Render(path, oldText, newText string, contextLines int) (string, string, int) {
	es := edits(SplitLines(oldText), SplitLines(newText))
	text, first := display(group(es), oldText, newText, contextLines)
	return text, unified(path, es, contextLines), first
}

func display(parts []Part, oldText, newText string, contextLines int) (string, int) {
	firstChangedLine := 0
	width := len(strconv.Itoa(max(countLines(oldText), countLines(newText))))
	num := func(n int) string { return fmt.Sprintf("%*d", width, n) }
	ellipsis := " " + strings.Repeat(" ", width) + " ..."

	var out []string
	oldLine, newLine := 1, 1
	lastWasChange := false
	for i, p := range parts {
		raw := make([]string, len(p.Lines))
		for j, l := range p.Lines {
			raw[j] = strings.TrimSuffix(l, "\n")
		}
		if p.Kind != Equal {
			if firstChangedLine == 0 {
				firstChangedLine = newLine
			}
			for _, l := range raw {
				if p.Kind == Insert {
					out = append(out, "+"+num(newLine)+" "+l)
					newLine++
				} else {
					out = append(out, "-"+num(oldLine)+" "+l)
					oldLine++
				}
			}
			lastWasChange = true
			continue
		}

		context := func(lines []string) {
			for _, l := range lines {
				out = append(out, " "+num(oldLine)+" "+l)
				oldLine++
				newLine++
			}
		}
		skip := func(n int) {
			oldLine += n
			newLine += n
		}
		leading := lastWasChange
		trailing := i < len(parts)-1 && parts[i+1].Kind != Equal
		switch {
		case leading && trailing:
			if len(raw) <= contextLines*2 {
				context(raw)
			} else {
				context(raw[:contextLines])
				out = append(out, ellipsis)
				skip(len(raw) - 2*contextLines)
				context(raw[len(raw)-contextLines:])
			}
		case leading:
			shown := raw[:min(contextLines, len(raw))]
			context(shown)
			if n := len(raw) - len(shown); n > 0 {
				out = append(out, ellipsis)
				skip(n)
			}
		case trailing:
			n := max(0, len(raw)-contextLines)
			if n > 0 {
				out = append(out, ellipsis)
				skip(n)
			}
			context(raw[n:])
		default:
			skip(len(raw))
		}
		lastWasChange = false
	}
	return strings.Join(out, "\n"), firstChangedLine
}

func Unified(path, oldText, newText string, contextLines int) string {
	return unified(path, edits(SplitLines(oldText), SplitLines(newText)), contextLines)
}
func unified(path string, es []edit, contextLines int) string {
	var b strings.Builder
	b.WriteString("--- " + path + "\n+++ " + path + "\n")

	oldBefore := make([]int, len(es)+1)
	newBefore := make([]int, len(es)+1)
	for i, e := range es {
		oldBefore[i+1], newBefore[i+1] = oldBefore[i], newBefore[i]
		if e.kind != Insert {
			oldBefore[i+1]++
		}
		if e.kind != Delete {
			newBefore[i+1]++
		}
	}

	for i := 0; i < len(es); {
		if es[i].kind == Equal {
			i++
			continue
		}
		start := max(0, i-contextLines)
		end := i
		for {
			for end < len(es) && es[end].kind != Equal {
				end++
			}
			next := end
			for next < len(es) && es[next].kind == Equal {
				next++
			}
			if next < len(es) && next-end <= 2*contextLines {
				end = next
				continue
			}
			break
		}
		stop := min(len(es), end+contextLines)

		oldStart, newStart := oldBefore[start]+1, newBefore[start]+1
		oldCount, newCount := oldBefore[stop]-oldBefore[start], newBefore[stop]-newBefore[start]
		if oldCount == 0 {
			oldStart--
		}
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, e := range es[start:stop] {
			prefix := " "
			switch e.kind {
			case Delete:
				prefix = "-"
			case Insert:
				prefix = "+"
			}
			b.WriteString(prefix + e.line)
			if !strings.HasSuffix(e.line, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = stop
	}
	return b.String()
}
