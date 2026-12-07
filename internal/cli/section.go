package cli

import (
	"path/filepath"
	"strings"

	"github.com/deligoez/hc/internal/diff"
)

// Git attributes a hunk to the nearest declaration STRICTLY BEFORE its first
// changed line. A hunk that changes a declaration line itself -- adding a
// parameter to a signature is the common case -- is therefore labeled with
// the PRECEDING function, which makes an atomic signature change look like it
// spans two sections. The hunk's own changed lines carry the truth, so this
// file re-attributes from them before any section signal is derived.

// declKeywords introduce a named function or method. Type-level keywords
// (class, struct, ...) are deliberately absent: a hunk touching a type
// declaration alongside method hunks really does span two sections.
var declKeywords = map[string]bool{
	"func": true, "function": true, "def": true, "defp": true,
	"fn": true, "sub": true, "proc": true, "method": true,
}

// importKeywords introduce a line that imports, includes or aliases
// something. A hunk made only of these is not a section of its own: imports
// ride with the code that needs them.
var importKeywords = map[string]bool{
	"import": true, "use": true, "using": true, "from": true,
	"require": true, "require_once": true, "include": true, "include_once": true,
}

// hunkSectionLabel returns the short label of the section a hunk really
// belongs to: for a prose document the heading it sits under, otherwise the
// function it declares if its changed lines declare one, "" if it only moves
// imports around, and git's reported section as the fallback.
func hunkSectionLabel(path string, h diff.Hunk) string {
	if isProseFile(path) {
		return headingLabel(h.Section)
	}
	if _, name := declaringLine(h.Lines); name != "" {
		return name
	}
	if isImportOnlyHunk(h.Lines) {
		return ""
	}
	return sectionLabel(h.Section)
}

// hunkSection returns the raw section line to display for a hunk: the heading
// for a prose document, else the declaration its own lines carry, else git's
// reported one. Keeping the displayed section and the derived label on the
// same source avoids showing an agent one section while grouping by another.
func hunkSection(path string, h diff.Hunk) string {
	if isProseFile(path) {
		if headingLabel(h.Section) == "" {
			return ""
		}
		return h.Section
	}
	if line, name := declaringLine(h.Lines); name != "" {
		return line
	}
	return h.Section
}

// declaringLine finds the declaration a hunk's own change makes, and returns
// that line with the name it declares.
//
// Only the hunk's LEADING changed line can be misattributed: git labels a
// hunk by the nearest declaration strictly before its first changed line, so
// the label is wrong exactly when that first line is itself a declaration. A
// declaration further down the hunk is a separate block the hunk merely
// contains -- git's label for the start still holds, and overriding it would
// also clobber the synthetic sections of an expanded new file, whose first
// group deliberately carries the preamble and the helpers before its test.
//
// A modified declaration appears as its old line then its new one; the added
// spelling wins, so a renamed function is attributed to the name it now has.
func declaringLine(lines []diff.Line) (line, name string) {
	var first, firstAdd *diff.Line
	for i := range lines {
		switch lines[i].Op {
		case diff.OpContext:
			continue
		case diff.OpAdd:
			if first == nil {
				first = &lines[i]
			}
			firstAdd = &lines[i]
		case diff.OpDelete:
			if first == nil {
				first = &lines[i]
			}
			continue
		}
		break
	}
	for _, l := range []*diff.Line{firstAdd, first} {
		if l == nil {
			continue
		}
		text := strings.TrimRight(l.Content, "\r\n")
		if name := declaredName(text); name != "" {
			return strings.TrimSpace(text), name
		}
	}
	return "", ""
}

// declaredName returns the name a source line declares, or "" when the line
// declares nothing nameable. Two guards keep incidental keywords out:
// everything before the keyword must be plain modifier words (so comments,
// string literals, assignments and inline `foo(function ...)` callbacks are
// rejected), and the keyword must be followed by an identifier (so anonymous
// closures are rejected). A Go method receiver between the two is skipped.
func declaredName(line string) string {
	for i := 0; i < len(line); {
		if !isIdentByte(line[i]) {
			if !isSpaceByte(line[i]) {
				return "" // punctuation before the keyword: not a declaration
			}
			i++
			continue
		}
		j := i
		for j < len(line) && isIdentByte(line[j]) {
			j++
		}
		if declKeywords[strings.ToLower(line[i:j])] {
			return nameAfterKeyword(line[j:])
		}
		i = j
	}
	return ""
}

// nameAfterKeyword reads the declared name out of the text following a
// declaration keyword, skipping a leading parenthesized group (Go's method
// receiver) when one is present.
func nameAfterKeyword(rest string) string {
	i := 0
	for i < len(rest) && isSpaceByte(rest[i]) {
		i++
	}
	if i < len(rest) && rest[i] == '(' {
		depth := 0
		for ; i < len(rest); i++ {
			if rest[i] == '(' {
				depth++
			} else if rest[i] == ')' {
				depth--
				if depth == 0 {
					i++
					break
				}
			}
		}
		for i < len(rest) && isSpaceByte(rest[i]) {
			i++
		}
	}
	j := i
	for j < len(rest) && isIdentByte(rest[j]) {
		j++
	}
	name := rest[i:j]
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		return ""
	}
	return name
}

// isImportOnlyHunk reports whether every changed line in a hunk is an import,
// include or `use` statement.
func isImportOnlyHunk(lines []diff.Line) bool {
	changed := 0
	for _, l := range lines {
		if l.Op == diff.OpContext {
			continue
		}
		s := strings.TrimSpace(strings.TrimRight(l.Content, "\r\n"))
		if s == "" {
			continue
		}
		first := strings.ToLower(strings.Fields(s)[0])
		if !importKeywords[strings.TrimSuffix(first, ";")] {
			return false
		}
		changed++
	}
	return changed > 0
}

// proseExtensions are documents whose sections are HEADINGS, not code. Git's
// DEFAULT funcname regex treats any line starting with a letter as context,
// so an ordinary English sentence becomes a hunk's "section" -- and because
// technical prose names functions with their parens attached
// (“ `definition()` “ in a doc), no code-shape test can tell the two apart.
// Attribution for these files therefore comes from headings alone.
var proseExtensions = map[string]bool{
	".md": true, ".markdown": true, ".mdown": true, ".mkd": true, ".mkdn": true,
	".rst": true, ".adoc": true, ".asciidoc": true, ".txt": true, ".text": true,
}

// isProseFile reports whether a path is a prose document by extension.
func isProseFile(path string) bool {
	return proseExtensions[strings.ToLower(filepath.Ext(path))]
}

// headingLabel returns the title of an ATX markdown heading ("## Errors" ->
// "Errors"), or "" for anything else -- which is every prose line, so a
// document only yields sections where it really has them.
//
// Git reports headings as funcnames only when the file uses its built-in
// markdown driver, i.e. the repository maps it in .gitattributes:
//
//	*.md diff=markdown
//
// This is the same opt-in that indented-method languages already need (see
// `*.php diff=php`). Without it a prose file simply has no sections, and
// `hc plan` falls back to contiguity gaps.
func headingLabel(section string) string {
	s := strings.TrimSpace(section)
	level := 0
	for level < len(s) && s[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level == len(s) {
		return ""
	}
	if s[level] != ' ' && s[level] != '\t' {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(s[level:], " \t#"))
}

// relabelSections corrects the sections git reports where git's rule -- the
// nearest match strictly before the hunk -- names the wrong one:
//
//   - In a prose file, git's markdown driver matches any line that LOOKS like
//     an ATX heading, and it does not know about fenced code blocks: a
//     "# comment" inside a ```bash example becomes the section of every hunk
//     below it until the next real heading.
//   - In a code file, a hunk that starts with decoration (a docblock, comment
//     or attribute) belongs to the declaration that decoration sits on, which
//     is below it -- where git never looks.
//
// Either way one section reads as two in `hc plan` and the granularity
// warning, and the agent is shown the wrong section.
//
// Git takes the funcname from the hunk's PRE-image, so base returns that side
// of the file (the index for a working-tree diff, the parent for a commit).
// A file is read only when one of its hunks needs it; a read error leaves the
// file as git labeled it.
func relabelSections(files []diff.FileDiff, base func(path string) ([]byte, error)) {
	for i := range files {
		fd := &files[i]
		prose := isProseFile(fd.Path)
		if fd.IsNew || fd.IsBinary ||
			(prose && !hasHeadingSection(fd.Hunks)) ||
			(!prose && !hasDecorationHunk(fd.Hunks)) {
			continue
		}
		content, err := base(fd.Path)
		if err != nil {
			continue
		}
		if prose {
			relabelFencedHeadings(fd.Hunks, strings.Split(string(content), "\n"))
			continue
		}
		// Decoration belongs to what stands below it AFTER the change, and
		// base plus every hunk of the file is exactly that.
		post, err := diff.Reconstruct(content, fd.Hunks)
		if err != nil {
			continue
		}
		relabelDecoratedDeclarations(fd.Hunks, strings.Split(string(post), "\n"))
	}
}

func relabelFencedHeadings(hunks []diff.Hunk, lines []string) {
	fenced := fencedLines(lines)
	for j := range hunks {
		if headingLabel(hunks[j].Section) != "" {
			hunks[j].Section = unfencedHeading(lines, fenced, hunks[j])
		}
	}
}

func relabelDecoratedDeclarations(hunks []diff.Hunk, post []string) {
	for j := range hunks {
		if decl := decoratedDeclaration(hunks[j], post); decl != "" {
			hunks[j].Section = decl
		}
	}
}

func hasDecorationHunk(hunks []diff.Hunk) bool {
	for _, h := range hunks {
		if startsWithDecoration(h.Lines) {
			return true
		}
	}
	return false
}

// startsWithDecoration reports whether a hunk's first non-blank changed line
// is decoration (see isDecorationLine).
func startsWithDecoration(lines []diff.Line) bool {
	for _, l := range lines {
		if l.Op == diff.OpContext || isBlankLine(l.Content) {
			continue
		}
		return isDecorationLine(l.Content)
	}
	return false
}

// decoratedDeclaration returns the declaration line a hunk's leading
// decoration belongs to, or "" when it belongs to none. The walk follows the
// post-image down from the hunk's first changed line: leading blank lines are
// skipped, then decoration lines; the first line after them decides, and only
// a declaration (declaredName) names a section. A blank line between the
// decoration and that line ends the walk, as it does in decorationStart.
//
// The walk runs through the hunk's added lines first. When every changed line
// is decoration or blank, it continues below the hunk in the post-image, so a
// declaration another hunk of the file renames is read as it now stands. A
// deleted line that is neither keeps the walk inside the hunk: the hunk then
// changes code as well, and git's label for that code stands. A hunk that
// only deletes walks its deleted lines instead: removed decoration belonged
// to the declaration below.
func decoratedDeclaration(h diff.Hunk, post []string) string {
	if !startsWithDecoration(h.Lines) {
		return ""
	}
	onlyDecoration := true
	var added, deleted []string
	for _, l := range h.Lines {
		text := strings.TrimRight(l.Content, "\r\n")
		switch l.Op {
		case diff.OpAdd:
			added = append(added, text)
		case diff.OpDelete:
			deleted = append(deleted, text)
			onlyDecoration = onlyDecoration && (isBlankLine(text) || isDecorationLine(text))
		}
	}
	walk := added
	if len(walk) == 0 {
		walk = deleted
	}
	if decl, decided := declarationAfterDecoration(walk); decided || !onlyDecoration {
		return decl
	}
	below := int(h.NewStart) // a pure deletion sits after new line NewStart
	if h.NewCount > 0 {
		below = int(h.NewStart + h.NewCount - 1)
	}
	if below > len(post) {
		return ""
	}
	decl, _ := declarationAfterDecoration(append(walk, post[below:]...))
	return decl
}

// declarationAfterDecoration walks lines past leading blanks and then
// decoration, and reports what the first other line declares. decided is
// false only when the lines ran out first.
func declarationAfterDecoration(lines []string) (decl string, decided bool) {
	seen := false
	for _, raw := range lines {
		text := strings.TrimRight(raw, "\r")
		switch {
		case isBlankLine(text) && !seen:
			continue
		case isDecorationLine(text):
			seen = true
			continue
		}
		if seen && declaredName(text) != "" {
			return strings.TrimSpace(text), true
		}
		return "", true
	}
	return "", false
}

func isBlankLine(s string) bool { return strings.TrimSpace(s) == "" }

func hasHeadingSection(hunks []diff.Hunk) bool {
	for _, h := range hunks {
		if headingLabel(h.Section) != "" {
			return true
		}
	}
	return false
}

// unfencedHeading finds the line git reported as h's section and, when that
// line sits inside a fenced block, returns the nearest heading above it that
// does not ("" when there is none). Git searches backwards from the line
// before the hunk's first deleted line, or from the line a pure insertion
// follows; starting at OldStart covers both, and a line that is not git's
// match leaves the section unchanged.
func unfencedHeading(lines []string, fenced []bool, h diff.Hunk) string {
	want := strings.TrimSpace(h.Section)
	for p := min(int(h.OldStart), len(lines)) - 1; p >= 0; p-- {
		if !strings.HasPrefix(strings.TrimSpace(lines[p]), want) {
			continue
		}
		if !fenced[p] {
			return h.Section
		}
		for q := p - 1; q >= 0; q-- {
			if !fenced[q] && headingLabel(lines[q]) != "" {
				return strings.TrimRight(lines[q], " \t\r")
			}
		}
		return ""
	}
	return h.Section
}

// fencedLines marks every line that belongs to a fenced code block, fences
// included, following CommonMark: a run of three or more backticks or tildes
// indented at most three spaces opens a block (a backtick fence whose info
// string holds a backtick is inline code, not a fence), and a run of the same
// character at least as long, with nothing after it, closes it. A block left
// open runs to the end of the file.
func fencedLines(lines []string) []bool {
	fenced := make([]bool, len(lines))
	var fenceChar byte
	fenceLen := 0
	for i, line := range lines {
		char, n, rest := fenceRun(line)
		switch {
		case fenceLen == 0 && n >= 3 && (char == '~' || !strings.Contains(rest, "`")):
			fenceChar, fenceLen = char, n
			fenced[i] = true
		case fenceLen > 0:
			fenced[i] = true
			if char == fenceChar && n >= fenceLen && strings.TrimSpace(rest) == "" {
				fenceLen = 0
			}
		}
	}
	return fenced
}

// fenceRun returns the backtick or tilde run a line opens with (after at most
// three spaces of indentation), its length, and what follows it.
func fenceRun(line string) (char byte, n int, rest string) {
	s := strings.TrimRight(line, "\r")
	indent := 0
	for indent < len(s) && indent < 4 && s[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent == len(s) || (s[indent] != '`' && s[indent] != '~') {
		return 0, 0, ""
	}
	char = s[indent]
	end := indent
	for end < len(s) && s[end] == char {
		end++
	}
	return char, end - indent, s[end:]
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' }
