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
	return foldPunctuation(strings.Join(lines, "\n"))
}

func foldPunctuation(s string) string {
	s = fuzzySingleQuotes.ReplaceAllString(s, "'")
	s = fuzzyDoubleQuotes.ReplaceAllString(s, `"`)
	s = fuzzyDashes.ReplaceAllString(s, "-")
	s = fuzzySpaces.ReplaceAllString(s, " ")
	return s
}

// Map a normalized byte boundary back to the original line. A single source
// character may expand to several characters; never split such an expansion.
func originalOffset(original, folded string, offset int) (int, error) {
	line := strings.Count(folded[:offset], "\n")
	start := 0
	for range line {
		start += strings.IndexByte(original[start:], '\n') + 1
	}
	column := offset - (strings.LastIndexByte(folded[:offset], '\n') + 1)
	raw, _, _ := strings.Cut(original[start:], "\n")
	raw = strings.TrimRightFunc(raw, unicode.IsSpace)
	for column > 0 && len(raw) > 0 {
		n := norm.NFKC.NextBoundaryInString(raw, true)
		if n <= 0 {
			break
		}
		segment := raw[:n]
		if n == 1 && segment[0] < 128 {
			column--
		} else {
			column -= len(foldPunctuation(norm.NFKC.String(segment)))
		}
		raw = raw[n:]
		start += n
	}
	if column != 0 {
		return 0, errors.New("The match splits a normalized character. Provide the original text.")
	}
	return start, nil
}

func matchEdit(original string, getFolded func() string, old, path string, index, total int) (int, int, error) {
	exact, err := uniqueIndex(original, old, path, index, total)
	if err != nil || exact >= 0 {
		return exact, exact + len(old), err
	}
	folded := getFolded()
	key := normalizeForFuzzyMatch(old)
	i, err := uniqueIndex(folded, key, path, index, total)
	if err != nil || i < 0 {
		return -1, -1, err
	}
	start, err := originalOffset(original, folded, i)
	if err != nil {
		return -1, -1, err
	}
	if key[0] == '\n' {
		start += strings.IndexByte(original[start:], '\n')
	}
	end, err := originalOffset(original, folded, i+len(key))
	if err != nil {
		return -1, -1, err
	}
	if end <= start || normalizeForFuzzyMatch(original[start:end]) != key {
		return -1, -1, nil
	}
	return start, end, nil
}

func notFoundError(path string, i, total int) error {
	if total == 1 {
		return fmt.Errorf("Could not find the exact text in %s. The old text must match exactly including all whitespace and newlines.", path)
	}
	return fmt.Errorf("Could not find edits[%d] in %s. The oldText must match exactly including all whitespace and newlines.", i, path)
}

func uniqueIndex(text, key, path string, i, total int) (int, error) {
	if key == "" {
		return -1, nil
	}
	first := strings.Index(text, key)
	if first < 0 {
		return -1, nil
	}
	// Searching one byte after the first start also catches overlapping matches.
	rest := text[first+1:]
	next := strings.Index(rest, key)
	if next < 0 {
		return first, nil
	}
	count := "2"
	if strings.Contains(rest[next+1:], key) {
		count = "multiple"
	}
	if total == 1 {
		return -1, fmt.Errorf("Found %s occurrences of the text in %s. The text must be unique. Please provide more context to make it unique.", count, path)
	}
	return -1, fmt.Errorf("Found %s occurrences of edits[%d] in %s. Each oldText must be unique. Please provide more context to make it unique.", count, i, path)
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
	var folded string
	var foldedReady bool
	getFolded := func() string {
		if !foldedReady {
			folded = normalizeForFuzzyMatch(normalized)
			foldedReady = true
		}
		return folded
	}
	matched := make([]matchedEdit, 0, len(edits))
	for i, e := range edits {
		old := normalizeToLF(e.OldText)
		if old == "" {
			return appliedEdits{}, emptyOldTextError(path, i, len(edits))
		}
		start, end, err := matchEdit(normalized, getFolded, old, path, i, len(edits))
		if err != nil {
			return appliedEdits{}, err
		}
		if start < 0 {
			return appliedEdits{}, notFoundError(path, i, len(edits))
		}
		matched = append(matched, matchedEdit{i, textReplacement{start, end - start, normalizeToLF(e.NewText)}})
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
	var b strings.Builder
	pos := 0
	for _, r := range replacements {
		b.WriteString(normalized[pos:r.matchIndex])
		b.WriteString(r.newText)
		pos = r.matchIndex + r.matchLength
	}
	b.WriteString(normalized[pos:])
	newContent := b.String()
	if newContent == normalized {
		return appliedEdits{}, noChangeError(path, len(edits))
	}
	return appliedEdits{baseContent: normalized, newContent: newContent, replacements: replacements}, nil
}

type EditDetails struct {
	Diff             string `json:"diff"`
	Patch            string `json:"patch"`
	FirstChangedLine int    `json:"firstChangedLine,omitempty"`
}

func generateEditDiff(path, base, newContent string) EditDetails {
	d, patch, first := diff.Render(path, base, newContent, 4)
	return EditDetails{Diff: d, Patch: patch, FirstChangedLine: first}
}
