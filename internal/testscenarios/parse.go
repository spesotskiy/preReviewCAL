package testscenarios

import (
	"bytes"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"ripside/internal/objectfile"
)

var (
	testCodeunitHeaderRe  = regexp.MustCompile(`(?i)^OBJECT\s+Codeunit\b`)
	testCodeunitSubtypeRe = regexp.MustCompile(`(?im)^[ \t]*Subtype[ \t]*=[ \t]*Test[ \t]*;?[ \t]*\r?$`)
)

// MightBeTestCodeunit is a cheap pre-filter that rejects non-codeunit objects,
// ordinary codeunits and files without Subtype=Test without invoking the full
// C/AL parser.
func MightBeTestCodeunit(raw []byte) bool {
	data := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	foundHeader := false
	for pos := 0; pos < len(data); {
		end := len(data)
		if idx := bytes.IndexByte(data[pos:], '\n'); idx >= 0 {
			end = pos + idx
		}
		line := bytes.TrimSpace(data[pos:end])
		if len(line) > 0 {
			if !testCodeunitHeaderRe.Match(line) {
				return false
			}
			foundHeader = true
			break
		}
		if end >= len(data) {
			break
		}
		pos = end + 1
	}
	if !foundHeader {
		return false
	}
	return testCodeunitSubtypeRe.Match(data)
}

type scannedComment struct {
	offset int // absolute byte offset in obj.Raw of "//"
	line   int // 1-based line number
	raw    string
	body   string
}

func lineStartPos(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	if idx := strings.LastIndexByte(s[:pos], '\n'); idx >= 0 {
		return idx + 1
	}
	return 0
}

func nextLineEndPos(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	if idx := strings.IndexByte(s[pos:], '\n'); idx >= 0 {
		return pos + idx + 1
	}
	return len(s)
}

// scanCALLineComments scans [start,end) in obj.Raw for whole-line // comments,
// skipping string literals, quoted identifiers and { ... } block comments.
func scanCALLineComments(obj *objectfile.ObjectFile, start, end int) []scannedComment {
	full := obj.Raw
	if start < 0 {
		start = 0
	}
	if end > len(full) {
		end = len(full)
	}
	var out []scannedComment
	for i := start; i < end; {
		ch := full[i]
		switch ch {
		case '\'':
			i++
			for i < end {
				if full[i] == '\'' {
					if i+1 < end && full[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				if full[i] == '\n' {
					break
				}
				i++
			}
		case '"':
			i++
			for i < end {
				if full[i] == '"' {
					if i+1 < end && full[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				if full[i] == '\n' {
					break
				}
				i++
			}
		case '{':
			depth := 1
			i++
			for i < end && depth > 0 {
				if full[i] == '{' {
					depth++
				} else if full[i] == '}' {
					depth--
				}
				i++
			}
		case '/':
			if i+1 < end && full[i+1] == '/' {
				lineStart := lineStartPos(full, i)
				wholeLine := true
				for k := lineStart; k < i; k++ {
					if full[k] != ' ' && full[k] != '\t' {
						wholeLine = false
						break
					}
				}
				lineEnd := i
				for lineEnd < len(full) && full[lineEnd] != '\n' && full[lineEnd] != '\r' {
					lineEnd++
				}
				if wholeLine {
					raw := full[i:lineEnd]
					out = append(out, scannedComment{
						offset: i,
						line:   obj.LineOfOffset(i),
						raw:    raw,
						body:   raw[2:],
					})
				}
				i = nextLineEndPos(full, i)
				if i <= lineEnd {
					i = lineEnd + 1
				}
				if i > end {
					i = end
				}
				continue
			}
			i++
		default:
			i++
		}
	}
	return out
}

func toCommentLines(comments []scannedComment) []CommentLine {
	out := make([]CommentLine, 0, len(comments))
	for _, c := range comments {
		out = append(out, CommentLine{Line: c.line, Raw: c.raw, Body: c.body})
	}
	return out
}

// attachedCommentsBefore returns the contiguous block of whole-line comments
// immediately preceding line procLine (without a blank/code line between them).
func attachedCommentsBefore(byLine map[int]scannedComment, procLine int) []scannedComment {
	var rev []scannedComment
	for line := procLine - 1; line >= 1; line-- {
		c, ok := byLine[line]
		if !ok {
			break
		}
		rev = append(rev, c)
	}
	out := make([]scannedComment, len(rev))
	for i := range rev {
		out[len(rev)-1-i] = rev[i]
	}
	return out
}

func normalizeObjectName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		name = name[1 : len(name)-1]
		name = strings.ReplaceAll(name, "\"\"", "\"")
	}
	return name
}

func relativePathFor(root, absPath string) string {
	abs := absPath
	if a, err := filepath.Abs(abs); err == nil {
		abs = a
	}
	if strings.TrimSpace(root) != "" {
		rootAbs := root
		if a, err := filepath.Abs(root); err == nil {
			rootAbs = a
		}
		if rel, err := filepath.Rel(rootAbs, abs); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(absPath)
}

// ParseFile parses a single NAV object file and returns its test scenarios when
// it is a Codeunit with Subtype=Test. ok is false with err == nil for any other
// object.
func ParseFile(reg *Registry, root, absPath string, raw []byte) (*CodeunitFile, bool, error) {
	if reg == nil {
		reg = DefaultRegistry()
	}
	if !MightBeTestCodeunit(raw) {
		return nil, false, nil
	}
	obj, err := objectfile.Parse(raw)
	if err != nil {
		return nil, false, err
	}
	if obj.ObjectType != "Codeunit" || !strings.EqualFold(strings.TrimSpace(obj.ObjectSubtype), "Test") {
		return nil, false, nil
	}

	abs := absPath
	if a, err := filepath.Abs(absPath); err == nil {
		abs = a
	}
	codeunitName := normalizeObjectName(obj.ObjectName)
	cf := &CodeunitFile{
		Path:         relativePathFor(root, absPath),
		AbsPath:      abs,
		CodeunitID:   obj.ObjectID,
		CodeunitName: codeunitName,
	}

	codeAbsStart := 0
	var codeComments []scannedComment
	if obj.Code != nil {
		codeAbsStart = obj.Code.StartOffset
		codeComments = scanCALLineComments(obj, obj.Code.StartOffset, obj.Code.StartOffset+len(obj.Code.Raw))
	}
	codeByLine := make(map[int]scannedComment, len(codeComments))
	for _, c := range codeComments {
		codeByLine[c.line] = c
	}

	// Codeunit-level comments: OnRun trigger comments, header of CODE and the
	// trailing documentation trigger.
	var cuComments []scannedComment
	for _, tr := range obj.Triggers {
		if strings.EqualFold(tr.Name, "OnRun") {
			cuComments = append(cuComments, scanCALLineComments(obj, tr.StartOffset, tr.EndOffset)...)
		}
	}

	var codeSec = obj.CodeSection()
	if obj.Code != nil {
		if codeSec != nil {
			// Header comments before the first procedure (or documentation).
			headerLimit := len(obj.Code.Raw)
			excludedLines := make(map[int]bool)
			if len(codeSec.Procedures) > 0 {
				first := codeSec.Procedures[0]
				headerLimit = first.StartOffset
				if first.HasAttribute("Test") {
					firstLine := obj.LineOfOffset(codeAbsStart + first.StartOffset)
					for _, c := range attachedCommentsBefore(codeByLine, firstLine) {
						excludedLines[c.line] = true
					}
				}
			} else if codeSec.DocStart >= 0 {
				headerLimit = codeSec.DocStart
			}
			for _, c := range codeComments {
				rel := c.offset - codeAbsStart
				if rel < 0 || rel >= headerLimit {
					continue
				}
				if excludedLines[c.line] {
					continue
				}
				cuComments = append(cuComments, c)
			}
			// Documentation trigger comments at the end of CODE.
			if codeSec.DocStart >= 0 && codeSec.DocEnd > codeSec.DocStart {
				docStartAbs := codeAbsStart + codeSec.DocStart
				docEndAbs := codeAbsStart + codeSec.DocEnd
				for _, c := range codeComments {
					if c.offset >= docStartAbs && c.offset < docEndAbs {
						cuComments = append(cuComments, c)
					}
				}
			}
		} else {
			cuComments = append(cuComments, codeComments...)
		}
	}

	cuComments = dedupSortComments(cuComments)
	codeunitFormat, codeunitFeatures, codeunitMatched := reg.ParseCodeunitHeader(toCommentLines(cuComments))
	cf.CodeunitFeatures = codeunitFeatures

	if codeSec != nil {
		for _, p := range codeSec.Procedures {
			if !p.HasAttribute("Test") {
				continue
			}
			procLine := obj.LineOfOffset(codeAbsStart + p.StartOffset)
			methodLine := obj.LineOfOffset(codeAbsStart + p.HeaderStart)

			preceding := attachedCommentsBefore(codeByLine, procLine)
			bodyEndRel := p.HeaderEnd
			if p.BodyEnd >= 0 {
				bodyEndRel = p.BodyEnd
			}
			var testComments []scannedComment
			testComments = append(testComments, preceding...)
			for _, c := range codeComments {
				rel := c.offset - codeAbsStart
				if rel >= p.StartOffset && rel < bodyEndRel {
					testComments = append(testComments, c)
				}
			}
			testComments = dedupSortComments(testComments)
			doc := reg.ParseTest(toCommentLines(testComments))

			ts := TestScenario{
				CodeunitID:   obj.ObjectID,
				CodeunitName: codeunitName,
				MethodName:   p.Name,
				MethodLine:   methodLine,
				Path:         cf.Path,
				AbsPath:      cf.AbsPath,
			}

			if doc.Matched {
				ts.Documented = true
				ts.Format = doc.Format
				ts.Features = mergeFeatures(codeunitFeatures, doc.Features)
				ts.ScenarioID = doc.ScenarioID
				ts.ScenarioTitle = doc.ScenarioTitle
				ts.ScenarioLine = doc.ScenarioLine
				ts.Blocks = doc.Blocks
			} else if codeunitMatched {
				ts.Documented = true
				ts.Format = codeunitFormat
				ts.Features = mergeFeatures(codeunitFeatures, nil)
			} else {
				ts.Documented = false
				ts.Format = ""
				ts.Features = nil
			}

			cf.Tests = append(cf.Tests, ts)
		}
	}

	return cf, true, nil
}

func dedupSortComments(comments []scannedComment) []scannedComment {
	if len(comments) == 0 {
		return nil
	}
	sort.SliceStable(comments, func(i, j int) bool {
		if comments[i].line != comments[j].line {
			return comments[i].line < comments[j].line
		}
		return comments[i].offset < comments[j].offset
	})
	out := comments[:0]
	seen := make(map[int]bool, len(comments))
	for _, c := range comments {
		// Whole-line comments are unique per line; keep the first one.
		if seen[c.line] && c.raw == out[len(out)-1].raw {
			continue
		}
		seen[c.line] = true
		out = append(out, c)
	}
	return out
}

// mergeFeatures combines codeunit and test tags, deduplicating case-insensitively
// while preserving first-seen order.
func mergeFeatures(codeunitFeatures, testFeatures []string) []string {
	var out []string
	for _, list := range [][]string{codeunitFeatures, testFeatures} {
		for _, f := range list {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			dup := false
			for _, existing := range out {
				if strings.EqualFold(existing, f) {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, f)
			}
		}
	}
	return out
}
