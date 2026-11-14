package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/edit-diff.ts：edit 的匹配、替换和 diff。
//
//	normalizeToLF                 ← normalizeToLF
//	applyReplacementsToOriginal   ← applyReplacementsToOriginal（把在 LF 文本上算出的替换套回原文，保留 CRLF）
//	getLineEndingAt               ← getLineEndingAt
//	normalizeForFuzzyMatch        ← normalizeForFuzzyMatch
//	fuzzyFindText                 ← fuzzyFindText（先精确，再宽松）
//	widenReplacementsToLines      ← widenReplacementsToLines（宽松匹配时只改动到的行用规范化后的文字）
//	applyEditsToNormalizedContent ← applyEditsToNormalizedContent（多处编辑的总流程）
//	generateEditDiff              ← generateEditDiff（pi 只在替换附近的窗口里算 diff 以省时间；
//	                                 goPi 直接对整个文件算，输出相同，见 tools/diff）
//
// 整个流程：
//
//	原文 ──去 BOM──▶ content ──CRLF→LF──▶ normalized
//	                                        │ 每个 edit 都和 normalized 匹配（不是逐个累加）
//	                                        ▼
//	                       精确匹配全部成功？ 是：在 normalized 上替换
//	                                        否：在"宽松规范化"后的文本上匹配，再把改动扩展到整行，
//	                                            只有改动到的行用规范化后的文字，其余行保持原样
//	                                        ▼
//	                       replacements（相对 normalized 的偏移）
//	                                        ▼
//	          原文本来就是 LF：直接用新文本；否则 applyReplacementsToOriginal 套回原文，保留 CRLF
//
// 偏移量：pi 的字符串下标是 UTF-16 码元，Go 是字节。整个流程都在同一种字符串上取下标，所以换成字节没有问题。

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"gopi/tools/diff"
)

// Edit 是一处替换。
type Edit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// textReplacement 是"把 matchIndex 开始的 matchLength 个字节换成 newText"。
type textReplacement struct {
	matchIndex  int
	matchLength int
	newText     string
}

type matchedEdit struct {
	editIndex int
	textReplacement
}

// normalizeToLF 把 CRLF 和单独的 CR 都换成 LF。
func normalizeToLF(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// utf8BOM 是 U+FEFF 的 UTF-8 编码。写成字节转义：源代码里直接出现这个字符，Go 编译器会报错。
const utf8BOM = "\xEF\xBB\xBF"

// splitBom 去掉开头的 UTF-8 BOM（U+FEFF），返回 BOM 和剩下的文本。写回时再把 BOM 加回去。
func splitBom(text string) (bom, rest string) {
	if strings.HasPrefix(text, utf8BOM) {
		return utf8BOM, text[len(utf8BOM):]
	}
	return "", text
}

// applyReplacementsToOriginal 把在 normalizeToLF(original) 上算出的替换应用到 original 本身。
// 替换范围以外的字节（包括换行符）原样保留；新文本里的换行用"替换开始那一行"的换行风格。
func applyReplacementsToOriginal(original string, replacements []textReplacement) string {
	// toOriginal 把 LF 文本里的偏移换算成原文的偏移：前面每有一个 CRLF，原文就多一个字节。
	// replacements 按偏移升序，所以 CRLF 只需要从前往后数一遍。
	crlfBefore := 0
	nextCrlf := strings.Index(original, "\r\n")
	toOriginal := func(offset int) int {
		for nextCrlf != -1 && nextCrlf-crlfBefore < offset {
			crlfBefore++
			if i := strings.Index(original[nextCrlf+2:], "\r\n"); i >= 0 {
				nextCrlf = nextCrlf + 2 + i
			} else {
				nextCrlf = -1
			}
		}
		return offset + crlfBefore
	}

	var b strings.Builder
	endsWithCR := false
	push := func(part string) {
		if part == "" {
			return
		}
		// 上一段以单独的 CR 结尾、这一段以 LF 开头：直接拼起来会变成一个 CRLF（两个换行变成一个），
		// 所以中间补一个 LF。
		if endsWithCR && part[0] == '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(part)
		endsWithCR = part[len(part)-1] == '\r'
	}

	pos := 0
	for _, r := range replacements {
		start := toOriginal(r.matchIndex)
		push(original[pos:start])
		ending := getLineEndingAt(original, start)
		if ending == "\n" {
			push(r.newText)
		} else {
			push(strings.ReplaceAll(r.newText, "\n", ending))
		}
		pos = toOriginal(r.matchIndex + r.matchLength)
	}
	push(original[pos:])
	return b.String()
}

// getLineEndingAt 返回 offset 所在行的换行风格：本行的 LF 或 CRLF；最后一行没有换行时看上一行。
// 单独的 CR 只在整个文件一个 LF 都没有时才算换行（老式 Mac 文件），否则它更可能是行内的控制字符。
func getLineEndingAt(content string, offset int) string {
	lineFeed := -1
	if offset <= len(content) {
		if i := strings.IndexByte(content[offset:], '\n'); i >= 0 {
			lineFeed = offset + i
		}
	}
	if lineFeed == -1 {
		// JS 的 lastIndexOf("\n", offset) 包含 offset 位置本身。
		lineFeed = strings.LastIndexByte(content[:min(offset+1, len(content))], '\n')
	}
	if lineFeed == -1 {
		if strings.Contains(content, "\r") {
			return "\r"
		}
		return "\n"
	}
	if lineFeed > 0 && content[lineFeed-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

var (
	fuzzySingleQuotes = regexp.MustCompile("[\u2018\u2019\u201A\u201B]")
	fuzzyDoubleQuotes = regexp.MustCompile("[\u201C\u201D\u201E\u201F]")
	fuzzyDashes       = regexp.MustCompile("[\u2010\u2011\u2012\u2013\u2014\u2015\u2212]")
	fuzzySpaces       = regexp.MustCompile("[\u00A0\u2002-\u200A\u202F\u205F\u3000]")
)

// normalizeForFuzzyMatch 是宽松匹配用的规范化：
// NFKC（全角字母变半角等）→ 去掉每行末尾的空白 → 弯引号变直引号 → 各种破折号变 "-" → 特殊空格变普通空格。
// 模型复述代码时最常"改错"的就是这几样：行尾空格、引号和破折号的样式。
func normalizeForFuzzyMatch(text string) string {
	lines := strings.Split(norm.NFKC.String(text), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	s := strings.Join(lines, "\n")
	s = fuzzySingleQuotes.ReplaceAllString(s, "'")
	s = fuzzyDoubleQuotes.ReplaceAllString(s, `"`)
	s = fuzzyDashes.ReplaceAllString(s, "-")
	s = fuzzySpaces.ReplaceAllString(s, " ")
	return s
}

// lineSpan 是一行（含换行符）在文本里的 [start, end)。
type lineSpan struct{ start, end int }

// getLineSpans 按行切分（每行包含自己的 \n；最后一行可能没有）。
func getLineSpans(content string) []lineSpan {
	var spans []lineSpan
	for off := 0; off < len(content); {
		end := len(content)
		if i := strings.IndexByte(content[off:], '\n'); i >= 0 {
			end = off + i + 1
		}
		spans = append(spans, lineSpan{off, end})
		off = end
	}
	return spans
}

// getReplacementLineRange 返回替换覆盖的行范围 [startLine, endLine)。
func getReplacementLineRange(lines []lineSpan, r textReplacement) (int, int, error) {
	start, end := r.matchIndex, r.matchIndex+r.matchLength
	startLine := -1
	for i, l := range lines {
		if start >= l.start && start < l.end {
			startLine = i
			break
		}
	}
	if startLine == -1 {
		return 0, 0, errors.New("Replacement range is outside the base content.")
	}
	endLine := startLine
	for endLine < len(lines) && lines[endLine].end < end {
		endLine++
	}
	if endLine >= len(lines) {
		return 0, 0, errors.New("Replacement range is outside the base content.")
	}
	return startLine, endLine + 1, nil
}

// applyReplacements 从后往前替换，这样前面的偏移不会因为后面的替换而改变。offset 是 content 在原文里的起点。
func applyReplacements(content string, replacements []textReplacement, offset int) string {
	result := content
	for i := len(replacements) - 1; i >= 0; i-- {
		r := replacements[i]
		at := r.matchIndex - offset
		result = result[:at] + r.newText + result[at+r.matchLength:]
	}
	return result
}

// widenReplacementsToLines 把在 base（宽松规范化后的文本）上算出的替换，变成对 original 的整行替换：
// 每个替换扩展到它碰到的整行，这些行用 base 里的文字再套上替换；其余的行保留 original 的原样。
//
// 为什么要这样：宽松匹配时整个文件都被规范化了（行尾空格去掉、引号换掉），如果直接把规范化后的全文写回，
// 文件里没改的地方也会变。现在只有被编辑的那几行会变。
func widenReplacementsToLines(original, base string, replacements []textReplacement) ([]textReplacement, error) {
	origLines, baseLines := getLineSpans(original), getLineSpans(base)
	if len(origLines) != len(baseLines) {
		return nil, errors.New("Cannot preserve unchanged lines because the base content has a different line count.")
	}

	type group struct {
		startLine, endLine int
		replacements       []textReplacement
	}
	var groups []*group
	sorted := slices.Clone(replacements)
	slices.SortFunc(sorted, func(a, b textReplacement) int { return a.matchIndex - b.matchIndex })
	for _, r := range sorted {
		start, end, err := getReplacementLineRange(baseLines, r)
		if err != nil {
			return nil, err
		}
		// 和上一组的行有重叠：并进上一组（两处替换在同一行上）。
		if n := len(groups); n > 0 && start < groups[n-1].endLine {
			groups[n-1].endLine = max(groups[n-1].endLine, end)
			groups[n-1].replacements = append(groups[n-1].replacements, r)
			continue
		}
		groups = append(groups, &group{start, end, []textReplacement{r}})
	}

	out := make([]textReplacement, len(groups))
	for i, g := range groups {
		groupStart := baseLines[g.startLine].start
		groupEnd := baseLines[g.endLine-1].end
		origStart := origLines[g.startLine].start
		out[i] = textReplacement{
			matchIndex:  origStart,
			matchLength: origLines[g.endLine-1].end - origStart,
			newText:     applyReplacements(base[groupStart:groupEnd], g.replacements, groupStart),
		}
	}
	return out, nil
}

// fuzzyMatch 是 fuzzyFindText 的结果。
type fuzzyMatch struct {
	found          bool
	index          int
	matchLength    int
	usedFuzzyMatch bool
}

// fuzzyFindText 先精确查找；找不到时把两边都宽松规范化后再找。
func fuzzyFindText(content, oldText string) fuzzyMatch {
	if i := strings.Index(content, oldText); i >= 0 {
		return fuzzyMatch{found: true, index: i, matchLength: len(oldText)}
	}
	fc, fo := normalizeForFuzzyMatch(content), normalizeForFuzzyMatch(oldText)
	if i := strings.Index(fc, fo); i >= 0 {
		return fuzzyMatch{found: true, index: i, matchLength: len(fo), usedFuzzyMatch: true}
	}
	return fuzzyMatch{index: -1}
}

// countOccurrences 数 oldText 在宽松规范化后出现了几次（不重叠）。
func countOccurrences(content, oldText string) int {
	return strings.Count(normalizeForFuzzyMatch(content), normalizeForFuzzyMatch(oldText))
}

// 下面几个错误信息和 pi 逐字相同。只有一处编辑时不提 edits[i]，免得模型困惑。

func notFoundError(path string, i, total int) error {
	if total == 1 {
		return fmt.Errorf("Could not find the exact text in %s. The old text must match exactly including all whitespace and newlines.", path)
	}
	return fmt.Errorf("Could not find edits[%d] in %s. The oldText must match exactly including all whitespace and newlines.", i, path)
}

func duplicateError(path string, i, total, occurrences int) error {
	if total == 1 {
		return fmt.Errorf("Found %d occurrences of the text in %s. The text must be unique. Please provide more context to make it unique.", occurrences, path)
	}
	return fmt.Errorf("Found %d occurrences of edits[%d] in %s. Each oldText must be unique. Please provide more context to make it unique.", occurrences, i, path)
}

func emptyOldTextError(path string, i, total int) error {
	if total == 1 {
		return fmt.Errorf("oldText must not be empty in %s.", path)
	}
	return fmt.Errorf("edits[%d].oldText must not be empty in %s.", i, path)
}

func noChangeError(path string, total int) error {
	if total == 1 {
		return fmt.Errorf("No changes made to %s. The replacement produced identical content. This might indicate an issue with special characters or the text not existing as expected.", path)
	}
	return fmt.Errorf("No changes made to %s. The replacements produced identical content.", path)
}

// appliedEdits 是 applyEditsToNormalizedContent 的结果。
type appliedEdits struct {
	baseContent  string
	newContent   string
	replacements []textReplacement // 相对 baseContent，按偏移升序
}

// applyEditsToNormalizedContent 把多处编辑应用到 LF 文本上。
//
// 所有编辑都和同一份原文匹配（不是改完一处再在结果上找下一处），然后从后往前替换。
// 只要有一处需要宽松匹配，整批都在宽松规范化后的文本上匹配，最后用 widenReplacementsToLines 套回原文。
func applyEditsToNormalizedContent(normalized string, edits []Edit, path string) (appliedEdits, error) {
	ne := make([]Edit, len(edits))
	for i, e := range edits {
		ne[i] = Edit{OldText: normalizeToLF(e.OldText), NewText: normalizeToLF(e.NewText)}
	}
	for i, e := range ne {
		if e.OldText == "" {
			return appliedEdits{}, emptyOldTextError(path, i, len(ne))
		}
	}

	usedFuzzy := false
	for _, e := range ne {
		if fuzzyFindText(normalized, e.OldText).usedFuzzyMatch {
			usedFuzzy = true
		}
	}
	base := normalized
	if usedFuzzy {
		base = normalizeForFuzzyMatch(normalized)
	}

	matched := make([]matchedEdit, 0, len(ne))
	for i, e := range ne {
		m := fuzzyFindText(base, e.OldText)
		if !m.found {
			return appliedEdits{}, notFoundError(path, i, len(ne))
		}
		if n := countOccurrences(base, e.OldText); n > 1 {
			return appliedEdits{}, duplicateError(path, i, len(ne), n)
		}
		matched = append(matched, matchedEdit{editIndex: i, textReplacement: textReplacement{m.index, m.matchLength, e.NewText}})
	}

	slices.SortFunc(matched, func(a, b matchedEdit) int { return a.matchIndex - b.matchIndex })
	for i := 1; i < len(matched); i++ {
		prev, cur := matched[i-1], matched[i]
		if prev.matchIndex+prev.matchLength > cur.matchIndex {
			return appliedEdits{}, fmt.Errorf("edits[%d] and edits[%d] overlap in %s. Merge them into one edit or target disjoint regions.", prev.editIndex, cur.editIndex, path)
		}
	}

	replacements := make([]textReplacement, len(matched))
	for i, m := range matched {
		replacements[i] = m.textReplacement
	}
	if usedFuzzy {
		var err error
		if replacements, err = widenReplacementsToLines(normalized, base, replacements); err != nil {
			return appliedEdits{}, err
		}
	}

	newContent := applyReplacements(normalized, replacements, 0)
	if newContent == normalized {
		return appliedEdits{}, noChangeError(path, len(ne))
	}
	return appliedEdits{baseContent: normalized, newContent: newContent, replacements: replacements}, nil
}

// EditDetails 是 edit 结果的 details（pi 的 EditDiff）：给界面显示的 diff、标准 patch、第一处改动的行号。
type EditDetails struct {
	Diff             string `json:"diff"`
	Patch            string `json:"patch"`
	FirstChangedLine int    `json:"firstChangedLine,omitempty"`
}

// generateEditDiff 生成 edit 的 details。上下文 4 行，和 pi 相同。
func generateEditDiff(path, base, newContent string) EditDetails {
	d, first := diff.Display(base, newContent, 4)
	return EditDetails{Diff: d, Patch: diff.Unified(path, base, newContent, 4), FirstChangedLine: first}
}
