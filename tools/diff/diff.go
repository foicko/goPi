// Package diff 做按行的文本 diff，给 edit / write 工具生成两种输出：
//
//   - Display：带行号、只保留改动附近几行上下文的展示格式，和 pi 的 generateDiffString
//     （reference/pi-mono/packages/coding-agent/src/core/tools/edit-diff.ts）逐字节一致，
//     会放进工具结果的 details 里给 UI 渲染；
//   - Unified：标准 unified patch（--- / +++ / @@），对应 pi 的 generateUnifiedPatch。
//
// pi 用的是 npm 包 jsdiff；这里手写了 Myers O(ND) 算法。行按 jsdiff diffLines 的方式切分：
// 每行带着自己的 "\n"，所以 "a\n" 和 "a"（文件末尾没有换行）是不同的行。
//
// 由 Claude 提供（基础设施 A4），不属于学习部分。
package diff

import (
	"fmt"
	"strconv"
	"strings"
)

// Kind 是一行的变化类型。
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

// Part 是一段连续的同类行。Lines 里的每一行都带着原来的 "\n"（文件最后一行可能没有）。
// 一处修改里 Delete 段总是排在 Insert 段前面，和 jsdiff 一样。
type Part struct {
	Kind  Kind
	Lines []string
}

// SplitLines 把文本切成行，每行保留结尾的 "\n"。空串返回 nil。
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

// Lines 计算 a 到 b 的按行 diff。
func Lines(a, b string) []Part {
	return group(edits(SplitLines(a), SplitLines(b)))
}

// edit 是一行的编辑操作：保留（Equal）、删除（Delete，来自旧文本）、插入（Insert，来自新文本）。
type edit struct {
	kind Kind
	line string
}

// edits 先剥掉公共前缀和后缀（真实编辑里通常占绝大部分），再对中间部分跑 Myers。
func edits(a, b []string) []edit {
	// 例：a = [x y z]，b = [x Y z]：公共前缀 1 行（x），公共后缀 1 行（z），只需要对 [y] 和 [Y] 跑 Myers。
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

// myers 是 Eugene Myers 1986 年的 O(ND) 最短编辑脚本算法。
//
// 在编辑图上，x 走 a、y 走 b；向右是删除、向下是插入、对角线是相同的行（"蛇"）。
// 对每个编辑距离 d，v[k] 记录对角线 k = x - y 上能走到的最远 x。
// 每一轮的 v 都保存进 trace，找到终点后再倒着走回去还原路径。
//
// 小例子：a = [A B C]，b = [A C]。
//
//	d=0：从 (0,0) 沿对角线走，A==A，到 (1,1)；B!=C，停下。v[0]=1。
//	d=1：k=-1（插入一行）走到 (1,2)，再走不动；k=+1（删除 B）走到 (2,1)，
//	     接着 C==C 沿对角线到 (3,2) = 终点。最短编辑脚本：保留 A、删除 B、保留 C。
func myers(a, b []string) []edit {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	max := n + m
	// v 的下标 k 可能是负数（-d..d），Go 的切片不能用负下标，所以整体偏移 off。
	off := max + 1
	v := make([]int, 2*max+3)
	var trace [][]int // trace[d] 是第 d 轮开始前 v 在 [-d-1, d+1] 上的快照
	for d := 0; d <= max; d++ {
		snap := make([]int, 2*d+3)
		copy(snap, v[off-d-1:off+d+2])
		trace = append(trace, snap)
		// k 每次加 2：走了 d 步之后，x - y 和 d 的奇偶性相同，另一半对角线根本到不了。
		for k := -d; k <= d; k += 2 {
			var x int
			// 选择从哪条相邻对角线过来：k == -d 只能从上面（k+1）下来；k == d 只能从左边（k-1）过来；
			// 否则选走得更远的那个。两者一样远时选向右（删除），所以删除倾向于排在插入前面。
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1] // 从 k+1 向下走：插入
			} else {
				x = v[off+k-1] + 1 // 从 k-1 向右走：删除
			}
			y := x - k
			// 沿"蛇"免费前进：相同的行不消耗编辑次数，一直走到不同为止。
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
	panic("diff: unreachable")
}

// backtrack 从终点 (len(a), len(b)) 倒着走：对每个 d，用当时的 v 快照判断"这一步是从哪条对角线来的"
// （和前进时的选择规则完全一样），先倒退这一步之后的蛇（相同的行），再倒退这一步本身（一次插入或删除）。
// 倒着收集完再反转，就得到从头到尾的编辑序列。
func backtrack(a, b []string, trace [][]int) []edit {
	var rev []edit
	x, y := len(a), len(b)
	for d := len(trace) - 1; d >= 0; d-- {
		snap := trace[d]
		// 快照只保存了 [-d-1, d+1] 这一段，at 把对角线编号换算成快照里的下标。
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

// group 把逐行编辑合并成段；在两段相同行之间，先放全部删除、再放全部插入。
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
		// 找到每一段连续的非 Equal 编辑，把其中的删除和插入分别归拢。例：[-a +x -b +y] → [-a -b] [+x +y]。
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

// countLines 和 pi 一样按 text.split("\n").length 计数（空串算 1 行）。
func countLines(s string) int { return strings.Count(s, "\n") + 1 }

// Display 生成 pi 风格的展示 diff：
//
//	+12 新增的行
//	-12 删除的行
//	 13 上下文行
//	    ...
//
// 行号右对齐到两份文本里最大行数的位数；改动前后各保留 contextLines 行上下文，
// 中间省略的部分用 "..." 表示。firstChangedLine 是第一处改动在新文件里的行号（1 起），
// 没有改动时为 0。
func Display(oldText, newText string, contextLines int) (diff string, firstChangedLine int) {
	parts := Lines(oldText, newText)
	width := len(strconv.Itoa(max(countLines(oldText), countLines(newText))))
	num := func(n int) string { return fmt.Sprintf("%*d", width, n) }
	ellipsis := " " + strings.Repeat(" ", width) + " ..."

	var out []string
	oldLine, newLine := 1, 1
	lastWasChange := false
	for i, p := range parts {
		// 去掉每行结尾的 "\n"，用于显示；pi 用 split("\n") 再丢掉最后的空串，效果相同。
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
		// 一段相同的行夹在两处改动之间：不超过 2*context 行就全部显示，否则头尾各留 context 行，中间用 "..."。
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

// Unified 生成标准 unified patch（与 jsdiff 的 createTwoFilesPatch + FILE_HEADERS_ONLY 相同）：
// 头部是 "--- path" 和 "+++ path"，每个 hunk 带 contextLines 行上下文，
// 两处改动之间的相同行不超过 2*contextLines 时合并成一个 hunk。
// 文件末尾没有换行的行后面跟一行 "\ No newline at end of file"。没有改动时只有头部两行。
func Unified(path, oldText, newText string, contextLines int) string {
	es := edits(SplitLines(oldText), SplitLines(newText))
	var b strings.Builder
	b.WriteString("--- " + path + "\n+++ " + path + "\n")

	// 每个位置之前已经出现过多少旧行 / 新行，用来算 hunk 的起始行号。
	// 前缀和：oldBefore[i] 是 es[:i] 里旧文件的行数（Equal + Delete），newBefore 同理。
	// 这样任意一段 es[start:stop] 的起始行号和行数都能 O(1) 算出来。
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
		// 从第 i 个编辑（一处改动的开始）往前留 contextLines 行上下文；
		// 然后不断向后合并：两处改动之间相同的行不超过 2*contextLines，就放进同一个 hunk。
		start := max(0, i-contextLines)
		end := i // hunk 内最后一个改动之后的位置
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
		// unified diff 的老规矩：某一侧行数为 0 时（纯插入或纯删除），起始行号写成"前一行"，所以要减 1。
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
