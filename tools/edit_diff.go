package tools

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

type Edit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type textReplacement struct {
	matchIndex  int
	matchLength int
	newText     string
}

type matchedEdit struct {
	editIndex int
	textReplacement
}

func normalizeToLF(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

const utf8BOM = "\xEF\xBB\xBF"

func splitBom(text string) (bom, rest string) {
	if strings.HasPrefix(text, utf8BOM) {
		return utf8BOM, text[len(utf8BOM):]
	}
	return "", text
}

func applyReplacementsToOriginal(original string, replacements []textReplacement) string {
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

func getLineEndingAt(content string, offset int) string {
	lineFeed := -1
	if offset <= len(content) {
		if i := strings.IndexByte(content[offset:], '\n'); i >= 0 {
			lineFeed = offset + i
		}
	}
	if lineFeed == -1 {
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

type lineSpan struct{ start, end int }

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

func applyReplacements(content string, replacements []textReplacement, offset int) string {
	result := content
	for i := len(replacements) - 1; i >= 0; i-- {
		r := replacements[i]
		at := r.matchIndex - offset
		result = result[:at] + r.newText + result[at+r.matchLength:]
	}
	return result
}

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

type fuzzyMatch struct {
	found          bool
	index          int
	matchLength    int
	usedFuzzyMatch bool
}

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

func countOccurrences(content, oldText string) int {
	return strings.Count(normalizeForFuzzyMatch(content), normalizeForFuzzyMatch(oldText))
}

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

type appliedEdits struct {
	baseContent  string
	newContent   string
	replacements []textReplacement
}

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

type EditDetails struct {
	Diff             string `json:"diff"`
	Patch            string `json:"patch"`
	FirstChangedLine int    `json:"firstChangedLine,omitempty"`
}

func generateEditDiff(path, base, newContent string) EditDetails {
	d, first := diff.Display(base, newContent, 4)
	return EditDetails{Diff: d, Patch: diff.Unified(path, base, newContent, 4), FirstChangedLine: first}
}
