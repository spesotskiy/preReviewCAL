package finsql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/textpos"
)

// LogIssue is a diagnostic extracted from a finsql log file or from
// navcommandresult.txt. Line is 1-based (0 when unknown).
type LogIssue struct {
	ObjectType string
	ObjectID   int
	Message    string
	Severity   string // "error" or "warning"
	Procedure  string
	Trigger    string
	Line       int
	Raw        string
}

// CommandResult is the parsed content of navcommandresult.txt.
type CommandResult struct {
	Present bool
	HasCode bool
	Code    int
	Success bool
	Message string
	Raw     string
}

const localeTypePattern = `Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query|Таблица|Форма|Отчет|Отчёт|Датапорт|Кодюнит|Кодъюнит|XMLпорт|Менюсьют|Страница|Запрос`

var (
	objRefStartRe       = regexp.MustCompile(`(?i)^\{?\s*(` + localeTypePattern + `)\s+(\d+)\b(.*)$`)
	objHeaderLabelRe    = regexp.MustCompile(`(?i)^(?:object|объект)\s*[:=]\s*(.*)$`)
	procLabelRe         = regexp.MustCompile(`(?i)^(?:procedure|function|proc|процедура|функция)\s*[:=]\s*(.*)$`)
	triggerLabelRe      = regexp.MustCompile(`(?i)^(?:trigger|триггер)\s*[:=]\s*(.*)$`)
	lineLabelRe         = regexp.MustCompile(`(?i)^(?:line|строка|стр\.?)\s*[:=]\s*(\d+)\s*$`)
	severityLabelRe     = regexp.MustCompile(`(?i)^(error|warning|ошибка|предупреждение)(?:\s+\d+)?\s*[:]\s*(.*)$`)
	lineWordRe          = regexp.MustCompile(`(?i)(?:line|строк[аеуи]?|стр\.?)\s*[:\-]?\s*(\d+)`)
	navCodeRecordRe     = regexp.MustCompile(`^\s*\[(\d+)\]\s+([\s\S]+)$`)
	navObjectTrailerRe  = regexp.MustCompile(`(?i)\s+--\s+(?:object|объект)\s*:\s*(` + localeTypePattern + `)\s+(\d+)(?:\s+[^\r\n]*)?\s*$`)
	navImportStoppedRe  = regexp.MustCompile(`(?i)^(?:the\s+import\s+stopped\s+at\s+line\s+\d+\.?|импорт\s+остановлен\s+(?:в|на)\s+строк[аеуи]?\s+\d+\.?)$`)
	triggerHintRe       = regexp.MustCompile(`(?i)\((?:trigger|триггер)\)`)
	lineStartRe         = regexp.MustCompile(`(?i)^(?:line|строка|стр\.?)\s*[:]?\s*(\d+)\s*(?:[:,\-—]\s*(.*))?$`)
	bracketLineRe       = regexp.MustCompile(`(?i)^\[(?:line|строка|стр\.?)\s*:?\s*(\d+)(?:\s*[,;:]\s*(?:column|колонка|стлб\.?)?\s*\d+)?\]\s*(.*)$`)
	memberDotRe         = regexp.MustCompile(`(?i)\.\s*"?([\p{L}_][\p{L}\p{N}_]*)"?`)
	memberInRightRe     = regexp.MustCompile(`(?i)^"?([\p{L}_][\p{L}\p{N}_]*)"?\s*\(\s*(?:line|строка|trigger|триггер)?\s*:?\s*(\d*)\s*\)\s*(?:[-—:]\s*)?(.*)$`)
	memberLineRightRe   = regexp.MustCompile(`(?i)^"?([\p{L}_][\p{L}\p{N}_]*)"?\s+(?:line|строка)\s+(\d+)\s*(?:[-—:]\s*)?(.*)$`)
	memberPlainPrefixRe = regexp.MustCompile(`^"?([\p{L}_][\p{L}\p{N}_]*)"?\s*([:\-—])\s*(.*)$`)
	keywordMemberRe     = regexp.MustCompile(`(?i)\b(?:procedure|function|процедура|функция|trigger|триггер)\s+"?([\p{L}_][\p{L}\p{N}_]*)"?`)
	identRe             = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*`)
	cmdCodeBracketRe    = regexp.MustCompile(`^\s*\[([+-]?\d+)\]`)
	cmdCodePlainRe      = regexp.MustCompile(`(?i)^\s*(?:result|результат)\s*[:=]\s*([+-]?\d+)\s*$`)
	cmdPrefixRe         = regexp.MustCompile(`^\[[^\]]*\]\s*(?:\[[^\]]*\]\s*)?`)
)

func canonicalLocaleType(word string) string {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "table", "таблица":
		return "Table"
	case "form", "форма":
		return "Form"
	case "report", "отчет", "отчёт":
		return "Report"
	case "dataport", "датапорт":
		return "Dataport"
	case "codeunit", "кодюнит", "кодъюнит":
		return "Codeunit"
	case "xmlport", "xmlпорт":
		return "XMLport"
	case "menusuite", "менюсьют":
		return "MenuSuite"
	case "page", "страница":
		return "Page"
	case "query", "запрос":
		return "Query"
	default:
		return word
	}
}

func severityFromWord(word string) string {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "warning", "предупреждение":
		return "warning"
	default:
		return "error"
	}
}

func isSuccessMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	for _, marker := range []string{
		"completed successfully",
		"compiled successfully",
		"successfully compiled",
		"successfully imported",
		"успешно",
		"команда выполнена",
		"no errors",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ParseCommandResult parses navcommandresult.txt. A leading [0] code means
// success; any non-zero code or error wording means failure.
func ParseCommandResult(text string) CommandResult {
	raw := strings.TrimSpace(stripBOM(text))
	res := CommandResult{Raw: raw}
	if raw == "" {
		return res
	}
	res.Present = true
	if m := cmdCodeBracketRe.FindStringSubmatch(raw); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			res.HasCode = true
			res.Code = code
			res.Success = code == 0
		}
	} else if m := cmdCodePlainRe.FindStringSubmatch(raw); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			res.HasCode = true
			res.Code = code
			res.Success = code == 0
		}
	}
	msg := raw
	if res.HasCode {
		msg = strings.TrimSpace(cmdPrefixRe.ReplaceAllString(raw, ""))
	}
	res.Message = msg
	if !res.HasCode {
		lower := strings.ToLower(raw)
		switch {
		case strings.Contains(lower, "success") || strings.Contains(lower, "успешн") || strings.Contains(lower, "выполнена"):
			res.Success = true
		case strings.Contains(lower, "error") || strings.Contains(lower, "fail") ||
			strings.Contains(lower, "ошибк") || strings.Contains(lower, "не удалось") ||
			strings.Contains(lower, "невозможно"):
			res.Success = false
		default:
			res.Success = false
		}
	}
	return res
}

// ParseLog parses a NAV 2017 finsql log file in either English or Russian.
// It understands real NAV 2017 C/SIDE bracketed error-code records
// ("[code] message -- Object: Type ID Name" with bare CR internal line breaks
// and CRLF record separators), inline location lines, block-style fields
// (Object/Procedure/Trigger/Line/Error), and bracketed [Line N] entries.
func ParseLog(text string) []LogIssue {
	// Keep CRLF record boundaries distinct from bare CR characters inside a
	// single NAV 2017 C/SIDE log record before splitting into lines.
	rawText := strings.ReplaceAll(stripBOM(text), "\r\n", "\n")
	rawLines := strings.Split(rawText, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		if navCodeRecordRe.MatchString(rl) {
			lines = append(lines, rl)
			continue
		}
		if strings.ContainsRune(rl, '\r') {
			lines = append(lines, strings.Split(rl, "\r")...)
			continue
		}
		lines = append(lines, rl)
	}

	var (
		issues            []LogIssue
		curType           string
		curID             int
		curProc           string
		curTrigger        string
		pendingLine       int
		pending           *LogIssue
		pendingMsg        []string
		pendingRaw        []string
		hasNonZeroNavCode bool
		zeroStoppedIdx    []int
	)

	flush := func() {
		if pending == nil {
			return
		}
		msg := strings.TrimSpace(strings.Join(pendingMsg, "\n"))
		pending.Message = msg
		if msg != "" {
			pending.Raw = strings.TrimSpace(strings.Join(pendingRaw, "\n"))
			if pending.Severity == "" {
				pending.Severity = "error"
			}
			issues = append(issues, *pending)
		}
		pending = nil
		pendingMsg = nil
		pendingRaw = nil
	}

	startPending := func(issue LogIssue, line string) {
		flush()
		pending = &issue
		if strings.TrimSpace(issue.Message) != "" {
			pendingMsg = []string{strings.TrimSpace(issue.Message)}
		} else {
			pendingMsg = nil
		}
		pendingRaw = []string{line}
	}

	appendContinuation := func(line string) {
		if pending == nil {
			return
		}
		pendingRaw = append(pendingRaw, line)
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			pendingMsg = append(pendingMsg, trimmed)
		}
	}

	memberFromContext := func() (proc, trigger string) {
		return curProc, curTrigger
	}

	for _, rawLine := range lines {
		// Handle real NAV 2017 C/SIDE records: "[code] message [-- Object: ...]".
		if issue, code, isImportStopped, matched := parseNavCodeRecord(rawLine); matched {
			flush()
			if issue != nil {
				if code != 0 {
					hasNonZeroNavCode = true
				} else if isImportStopped {
					zeroStoppedIdx = append(zeroStoppedIdx, len(issues))
				}
				issues = append(issues, *issue)
			}
			continue
		}

		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}

		// Skip known boilerplate headers when no entry is being collected.
		if pending == nil && (strings.HasPrefix(trimmed, "Microsoft Dynamics NAV") ||
			strings.EqualFold(trimmed, "Development Environment") ||
			strings.EqualFold(trimmed, "Среда разработки") ||
			isSeparatorLine(trimmed)) {
			continue
		}

		// Object header with explicit label: Object: Codeunit 50100 "Name".
		if m := objHeaderLabelRe.FindStringSubmatch(trimmed); m != nil {
			if typ, id, name, ok := parseHeaderObject(m[1]); ok {
				flush()
				curType, curID = typ, id
				_ = name
				curProc, curTrigger, pendingLine = "", "", 0
				continue
			}
		}

		// Plain object header line: Codeunit 50100 "Name": / Codeunit 50100 Name.
		if typ, id, _, ok := parseHeaderObject(trimmed); ok {
			flush()
			curType, curID = typ, id
			curProc, curTrigger, pendingLine = "", "", 0
			continue
		}

		// Block-style field labels.
		if m := procLabelRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			name := parseMemberName(m[1])
			if strings.Contains(strings.ToLower(m[1]), "(trigger") || strings.Contains(strings.ToLower(m[1]), "(триггер") {
				curTrigger, curProc = name, ""
			} else {
				curProc, curTrigger = name, ""
			}
			pendingLine = 0
			continue
		}
		if m := triggerLabelRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			curTrigger, curProc = parseMemberName(m[1]), ""
			pendingLine = 0
			continue
		}
		if m := lineLabelRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			if n, err := strconv.Atoi(m[1]); err == nil {
				pendingLine = n
			}
			continue
		}

		// Inline object reference with a colon and message.
		if issue, ok := parseInlineIssue(line); ok {
			flush()
			issues = append(issues, issue)
			continue
		}

		// Bracketed [Line N] entry under the current object.
		if m := bracketLineRe.FindStringSubmatch(trimmed); m != nil {
			lineNo, _ := strconv.Atoi(m[1])
			msg := strings.TrimSpace(m[2])
			sev := "error"
			if sm := severityLabelRe.FindStringSubmatch(msg); sm != nil {
				sev = severityFromWord(sm[1])
				msg = sm[2]
			}
			proc, trig := memberFromContext()
			if name, rest, ok := consumeMemberPrefix(msg); ok {
				if looksLikeTriggerName(name) {
					trig, proc = name, ""
				} else {
					proc, trig = name, ""
				}
				msg = rest
			}
			issue := LogIssue{
				ObjectType: curType,
				ObjectID:   curID,
				Message:    strings.TrimSpace(msg),
				Severity:   sev,
				Procedure:  proc,
				Trigger:    trig,
				Line:       lineNo,
			}
			startPending(issue, line)
			continue
		}

		// "Line 12: message" style entry under current object.
		if m := lineStartRe.FindStringSubmatch(trimmed); m != nil && curType != "" {
			lineNo, _ := strconv.Atoi(m[1])
			msg := strings.TrimSpace(m[2])
			sev := "error"
			if len(m) > 2 && msg != "" {
				if sm := severityLabelRe.FindStringSubmatch(msg); sm != nil {
					sev = severityFromWord(sm[1])
					msg = sm[2]
				}
			}
			if msg == "" {
				continue
			}
			proc, trig := memberFromContext()
			if name, rest, ok := consumeMemberPrefix(msg); ok {
				if looksLikeTriggerName(name) {
					trig, proc = name, ""
				} else {
					proc, trig = name, ""
				}
				msg = rest
			}
			issue := LogIssue{
				ObjectType: curType,
				ObjectID:   curID,
				Message:    strings.TrimSpace(msg),
				Severity:   sev,
				Procedure:  proc,
				Trigger:    trig,
				Line:       lineNo,
			}
			startPending(issue, line)
			continue
		}

		// Severity label: Error: / Warning: / Ошибка: / Предупреждение:.
		if m := severityLabelRe.FindStringSubmatch(trimmed); m != nil {
			sev := severityFromWord(m[1])
			msg := strings.TrimSpace(m[2])
			if msg == "" && curType == "" {
				// Localized section heading such as "Ошибка:" at the top of a
				// log file, not an actual diagnostic entry.
				flush()
				continue
			}
			proc, trig := memberFromContext()
			issue := LogIssue{
				ObjectType: curType,
				ObjectID:   curID,
				Message:    msg,
				Severity:   sev,
				Procedure:  proc,
				Trigger:    trig,
				Line:       pendingLine,
			}
			pendingLine = 0
			startPending(issue, line)
			if msg == "" {
				// Message arrives on following continuation lines; nothing extra.
			}
			continue
		}

		// Continuation line of the current diagnostic entry.
		if pending != nil {
			appendContinuation(line)
			continue
		}
		// Otherwise ignore non-diagnostic informational lines.
	}

	flush()
	if hasNonZeroNavCode && len(zeroStoppedIdx) > 0 {
		drop := make(map[int]bool, len(zeroStoppedIdx))
		for _, i := range zeroStoppedIdx {
			drop[i] = true
		}
		filtered := make([]LogIssue, 0, len(issues)-len(zeroStoppedIdx))
		for i, issue := range issues {
			if !drop[i] {
				filtered = append(filtered, issue)
			}
		}
		issues = filtered
	}
	return issues
}

// normalizeLogText collapses CRLF and bare CR runs (used by NAV 2017 inside a
// single log record) into clean LF-separated non-empty lines.
func normalizeLogText(s string) string {
	s = stripBOM(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	parts := strings.Split(s, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, "\n")
}

// parseNavCodeRecord parses a real NAV 2017 finsql.exe log record of the form:
//
//	[23462397] You have specified an unknown variable.\r\rVariabl\r\rDefine... -- Object: Codeunit 10 Type Helper
//	[21364758] There is a syntax error in the import on line 8 in position 2 :   BADSECTION.\r\rA '}' (ListEnd) is expected here.
//	[18023703] You do not have permission to run the 'File, Import, Text' System.\r\rContact your system administrator...
//
// It returns matched=true whenever the line starts with "[<digits>] ".
// When the record is a [0] success message, issue is nil and matched is true.
func parseNavCodeRecord(rawLine string) (issue *LogIssue, code int, isImportStopped bool, matched bool) {
	m := navCodeRecordRe.FindStringSubmatch(rawLine)
	if m == nil {
		return nil, 0, false, false
	}
	codeStr := m[1]
	parsedCode, err := strconv.Atoi(codeStr)
	if err != nil {
		return nil, 0, false, false
	}
	body := m[2]

	// Extract optional trailing "-- Object: <Type> <ID> [Name]" or Russian equivalent.
	objType := ""
	objID := 0
	if tm := navObjectTrailerRe.FindStringSubmatchIndex(body); tm != nil {
		objType = canonicalLocaleType(body[tm[2]:tm[3]])
		if n, err := strconv.Atoi(body[tm[4]:tm[5]]); err == nil {
			objID = n
		}
		body = strings.TrimSpace(body[:tm[0]])
	}

	normalizedBody := normalizeLogText(body)
	if normalizedBody == "" {
		return nil, parsedCode, false, true
	}

	// Ignore [0] success summaries (for example "[0] [25.12.26 16:07:35] The command completed successfully.").
	if parsedCode == 0 {
		msgCheck := strings.TrimSpace(cmdPrefixRe.ReplaceAllString(normalizedBody, ""))
		if isSuccessMessage(normalizedBody) || isSuccessMessage(msgCheck) {
			return nil, 0, false, true
		}
		if navImportStoppedRe.MatchString(normalizedBody) {
			isImportStopped = true
		}
	}

	sev := "error"
	if sm := severityLabelRe.FindStringSubmatch(normalizedBody); sm != nil {
		sev = severityFromWord(sm[1])
	}

	lineNo := 0
	if lm := lineWordRe.FindStringSubmatch(normalizedBody); lm != nil {
		if n, err := strconv.Atoi(lm[1]); err == nil {
			lineNo = n
		}
	}

	return &LogIssue{
		ObjectType: objType,
		ObjectID:   objID,
		Message:    "[" + codeStr + "] " + normalizedBody,
		Severity:   sev,
		Line:       lineNo,
		Raw:        normalizeLogText(rawLine),
	}, parsedCode, isImportStopped, true
}

func isSeparatorLine(s string) bool {
	if len(s) < 3 {
		return false
	}
	allDash, allEq := true, true
	for _, r := range s {
		switch r {
		case '-', '_':
			allEq = false
		case '=':
			allDash = false
		case ' ', '\t':
		default:
			return false
		}
	}
	return allDash || allEq
}

func parseHeaderObject(s string) (typ string, id int, name string, ok bool) {
	inner := strings.TrimSpace(s)
	if m := objHeaderLabelRe.FindStringSubmatch(inner); m != nil {
		inner = strings.TrimSpace(m[1])
	}
	m := objRefStartRe.FindStringSubmatch(inner)
	if m == nil {
		return "", 0, "", false
	}
	typ = canonicalLocaleType(m[1])
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, "", false
	}
	rest := strings.TrimSpace(m[3])
	if rest == "" {
		return typ, n, "", true
	}
	if strings.HasPrefix(rest, "\"") {
		end := strings.Index(rest[1:], "\"")
		if end < 0 {
			return "", 0, "", false
		}
		name = rest[1 : 1+end]
		after := strings.TrimSpace(rest[2+end:])
		if after == "" || after == ":" {
			return typ, n, name, true
		}
		return "", 0, "", false
	}
	if strings.HasPrefix(rest, ":") {
		return "", 0, "", false
	}
	if strings.HasSuffix(rest, ":") {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, ":"))
		if rest == "" {
			return typ, n, "", true
		}
	}
	if strings.ContainsAny(rest, "()") || lineWordRe.MatchString(rest) || strings.Contains(rest, ":") {
		return "", 0, "", false
	}
	return typ, n, strings.TrimSpace(rest), true
}

func parseMemberName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"`)
	s = strings.TrimSpace(s)
	if strings.Contains(s, "(") {
		s = strings.TrimSpace(s[:strings.Index(s, "(")])
	}
	if s == "" {
		return ""
	}
	// Keep the first identifier-like token if extra text follows.
	if m := identRe.FindString(s); m != "" {
		return m
	}
	return s
}

func looksLikeTriggerName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "onrun", "onvalidate", "oninsert", "onmodify", "ondelete", "onrename",
		"onlookup", "onaction", "onaftergetrecord", "onaftergetcurrentkey",
		"onbeforeinsert", "onafterinsert", "onbeforemodify", "onaftermodify",
		"onbeforedelete", "onafterdelete", "onbeforevalidate", "onaftervalidate",
		"onbeforegetrecord", "onnewrecord", "ondrilldown", "onopenpage",
		"onclosepage", "oninit", "onquerycloseshape", "onactivatepage":
		return true
	}
	return false
}

// parseInlineIssue parses lines such as:
//
//	Codeunit 50100 "Name".Procedure line 12: message
//	Codeunit 50100 "Name": Procedure (Line 12) - message
//	Кодюнит 50100 "Name".OnRun(Trigger): message
func parseInlineIssue(line string) (LogIssue, bool) {
	s := strings.TrimSpace(line)
	sev := "error"
	if m := severityLabelRe.FindStringSubmatch(s); m != nil {
		sev = severityFromWord(m[1])
		s = strings.TrimSpace(m[2])
		if s == "" {
			return LogIssue{}, false
		}
	}
	m := objRefStartRe.FindStringSubmatch(s)
	if m == nil {
		return LogIssue{}, false
	}
	typ := canonicalLocaleType(m[1])
	id, err := strconv.Atoi(m[2])
	if err != nil {
		return LogIssue{}, false
	}
	rest := m[3]
	if strings.TrimSpace(rest) == "" {
		return LogIssue{}, false
	}
	colon := indexColonOutsideQuotes(rest)
	if colon < 0 {
		return LogIssue{}, false
	}
	left := rest[:colon]
	right := strings.TrimSpace(rest[colon+1:])

	proc := ""
	lineNo := 0
	trigHint := triggerHintRe.MatchString(rest)

	if mm := memberDotRe.FindStringSubmatch(left); mm != nil {
		proc = mm[1]
	}
	if lm := lineWordRe.FindStringSubmatch(rest); lm != nil {
		if n, err := strconv.Atoi(lm[1]); err == nil {
			lineNo = n
		}
	}
	if km := keywordMemberRe.FindStringSubmatch(rest); km != nil && proc == "" {
		proc = km[1]
		lowerMatched := strings.ToLower(km[0])
		if strings.Contains(lowerMatched, "trigger") || strings.Contains(lowerMatched, "триггер") {
			trigHint = true
		}
	}

	// If the member/line are on the right side of the first colon
	// ("Name": Proc (Line 12) - message), consume them from the message.
	if proc == "" || lineNo == 0 {
		if mm := memberInRightRe.FindStringSubmatch(right); mm != nil {
			// Avoid consuming ordinary messages whose first word happens to
			// precede a parenthesized word; the regex requires a leading
			// identifier followed by "(...)" or "(Line N)".
			candidate := mm[1]
			if mm[2] != "" || looksLikeTriggerName(candidate) || strings.Contains(right, "(") {
				if proc == "" {
					proc = candidate
				}
				if lineNo == 0 && mm[2] != "" {
					lineNo, _ = strconv.Atoi(mm[2])
				}
				right = strings.TrimSpace(mm[3])
			}
		} else if mm := memberLineRightRe.FindStringSubmatch(right); mm != nil {
			if proc == "" {
				proc = mm[1]
			}
			if lineNo == 0 {
				lineNo, _ = strconv.Atoi(mm[2])
			}
			right = strings.TrimSpace(mm[3])
		} else if proc == "" {
			if mm := memberPlainPrefixRe.FindStringSubmatch(right); mm != nil {
				candidate := mm[1]
				restMsg := mm[3]
				// Consume only when the word looks like a procedure/trigger
				// name and does not start an ordinary English sentence.
				if candidate != "" && (looksLikeTriggerName(candidate) || mm[2] == ":" && !strings.HasPrefix(strings.ToLower(restMsg), "the ") && !strings.HasPrefix(strings.ToLower(restMsg), "произошла ")) {
					proc = candidate
					right = strings.TrimSpace(restMsg)
				}
			}
		}
	}

	// Severity prefix inside message.
	if sm := severityLabelRe.FindStringSubmatch(right); sm != nil {
		sev = severityFromWord(sm[1])
		right = strings.TrimSpace(sm[2])
	}

	right = strings.TrimLeft(right, "-—: ")
	right = strings.TrimSpace(right)
	if right == "" || isSuccessMessage(right) {
		return LogIssue{}, false
	}
	// Header-like lines without a message are not issues.
	if strings.TrimSpace(left) == "" && proc == "" && lineNo == 0 {
		return LogIssue{}, false
	}

	issue := LogIssue{
		ObjectType: typ,
		ObjectID:   id,
		Message:    right,
		Severity:   sev,
		Line:       lineNo,
		Raw:        strings.TrimSpace(line),
	}
	if proc != "" {
		if trigHint {
			issue.Trigger = proc
		} else {
			issue.Procedure = proc
		}
	}
	return issue, true
}

func indexColonOutsideQuotes(s string) int {
	inQuote := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inQuote = !inQuote
			continue
		}
		if s[i] == ':' && !inQuote {
			return i
		}
	}
	return -1
}

// consumeMemberPrefix recognizes a leading "ProcName:" / "ProcName -" prefix
// in a message line (used by bracketed and Line N entries).
func consumeMemberPrefix(msg string) (name, rest string, ok bool) {
	s := strings.TrimSpace(msg)
	if s == "" {
		return "", "", false
	}
	if m := memberPlainPrefixRe.FindStringSubmatch(s); m != nil {
		candidate := m[1]
		restMsg := strings.TrimSpace(m[3])
		lowerRest := strings.ToLower(restMsg)
		if looksLikeTriggerName(candidate) || (m[2] == ":" && !strings.HasPrefix(lowerRest, "the ") && !strings.HasPrefix(lowerRest, "произошла ") && !strings.HasPrefix(lowerRest, "ошибка")) {
			return candidate, restMsg, true
		}
	}
	return "", "", false
}

// BindDiagnostics converts parsed log issues into result diagnostics and
// attaches byte ranges in obj. When a log entry has no explicit line number
// but names a procedure or trigger, the diagnostic is bound to the line where
// that procedure/trigger starts in the original ObjectFile.
func BindDiagnostics(obj *objectfile.ObjectFile, issues []LogIssue) []Diagnostic {
	diags := make([]Diagnostic, 0, len(issues))
	if obj == nil {
		for _, issue := range issues {
			diags = append(diags, Diagnostic{
				Message:   issue.Message,
				Severity:  defaultSeverity(issue.Severity),
				Line:      issue.Line,
				Start:     -1,
				End:       -1,
				Procedure: issue.Procedure,
				Trigger:   issue.Trigger,
				Raw:       issue.Raw,
			})
		}
		return diags
	}
	idx := textpos.NewLineIndex(obj.Raw)
	lineCount := idx.LineCount()

	for _, issue := range issues {
		d := Diagnostic{
			Message:   issue.Message,
			Severity:  defaultSeverity(issue.Severity),
			Line:      issue.Line,
			Start:     -1,
			End:       -1,
			Procedure: issue.Procedure,
			Trigger:   issue.Trigger,
			Raw:       issue.Raw,
		}
		mismatch := issue.ObjectType != "" &&
			(!strings.EqualFold(issue.ObjectType, obj.ObjectType) || (issue.ObjectID != 0 && issue.ObjectID != obj.ObjectID))
		if !mismatch {
			line := issue.Line
			if line <= 0 {
				if issue.Procedure != "" {
					if headerStart, ok := findProcedureStart(obj, issue.Procedure); ok {
						abs := headerStart
						if obj.Code != nil {
							abs += obj.Code.StartOffset
						}
						line = obj.LineOfOffset(abs)
					}
				}
				// Fall back to a trigger by name if no procedure matched
				// (also handles logs that label OnRun as a procedure).
				if line <= 0 {
					name := issue.Trigger
					if name == "" {
						name = issue.Procedure
					}
					if name != "" {
						if tr, ok := findTrigger(obj, name); ok {
							line = obj.LineOfOffset(tr.StartOffset)
							if d.Trigger == "" {
								d.Trigger = tr.Name
							}
							if d.Procedure != "" && strings.EqualFold(d.Procedure, tr.Name) {
								d.Procedure = ""
							}
						}
					}
				}
			}
			if line > 0 {
				if line > lineCount {
					line = lineCount
				}
				d.Line = line
				d.Start = idx.LineStart(line - 1)
				d.End = idx.LineEnd(line - 1)
			}
		}
		diags = append(diags, d)
	}
	return diags
}

func defaultSeverity(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "warning") {
		return "warning"
	}
	return "error"
}

func findProcedureStart(obj *objectfile.ObjectFile, name string) (int, bool) {
	target := normalizeIdentifier(name)
	cs := obj.CodeSection()
	if cs == nil {
		return 0, false
	}
	for _, proc := range cs.Procedures {
		if normalizeIdentifier(proc.Name) == target {
			return proc.HeaderStart, true
		}
	}
	return 0, false
}

func findTrigger(obj *objectfile.ObjectFile, name string) (objectfile.TriggerBlock, bool) {
	target := normalizeIdentifier(name)
	for _, tr := range obj.Triggers {
		if normalizeIdentifier(tr.Name) == target {
			return tr, true
		}
	}
	return objectfile.TriggerBlock{}, false
}

func normalizeIdentifier(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"`)
	// Drop @ID suffix if a log ever includes it.
	if at := strings.LastIndexByte(s, '@'); at > 0 {
		if _, err := strconv.Atoi(s[at+1:]); err == nil {
			s = s[:at]
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// FormatIssuesForError renders diagnostics for CLI error output.
func FormatIssuesForError(diags []Diagnostic) string {
	var b strings.Builder
	for i, d := range diags {
		if i > 0 {
			b.WriteString("\n")
		}
		if d.Line > 0 {
			fmt.Fprintf(&b, "line %d: %s", d.Line, d.Message)
		} else {
			b.WriteString(d.Message)
		}
	}
	return b.String()
}
