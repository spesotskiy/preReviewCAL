package navtest

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"ripside/internal/codec"
)

var callStackLineRe = regexp.MustCompile(`(?i)^"([^"]*)"\(([A-Za-z]+)\s+(\d+)\)\.(.+?)\s+line\s+(\d+)(?:\s+-\s+(.*))?$`)

// DecodeCallStackBLOB decodes the [Call Stack] image column from [CAL Test
// Result]. Trailing NUL bytes are stripped; valid UTF-8 is used as-is, while
// other data is decoded as Windows-1251 with a raw string fallback.
func DecodeCallStackBLOB(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	trimmed := bytes.TrimRight(raw, "\x00")
	if len(trimmed) == 0 {
		return ""
	}
	var s string
	if utf8.Valid(trimmed) {
		s = string(trimmed)
	} else if decoded, err := codec.Decode(trimmed, "cp1251"); err == nil {
		s = decoded
	} else {
		s = string(trimmed)
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

// ParseCallStack parses a NAV 2017 GETLASTERRORCALLSTACK dump into frames.
// Unrecognized non-empty lines are preserved as raw-only frames.
func ParseCallStack(stack string) []CallStackFrame {
	normalized := strings.ReplaceAll(stack, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	var frames []CallStackFrame
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		m := callStackLineRe.FindStringSubmatch(line)
		if m == nil {
			frames = append(frames, CallStackFrame{Raw: line})
			continue
		}
		id, err := strconv.Atoi(m[3])
		if err != nil {
			frames = append(frames, CallStackFrame{Raw: line})
			continue
		}
		lineNo, err := strconv.Atoi(m[5])
		if err != nil {
			frames = append(frames, CallStackFrame{Raw: line})
			continue
		}
		procedure := cleanCallStackProcedure(strings.TrimSpace(m[4]))
		frames = append(frames, CallStackFrame{
			ObjectType: m[2],
			ObjectID:   id,
			ObjectName: m[1],
			Procedure:  procedure,
			Line:       lineNo,
			Raw:        line,
		})
	}
	return frames
}

// cleanCallStackProcedure strips surrounding double quotes from a quoted
// procedure name while keeping any trailing trigger suffix (e.g. "(Trigger)").
func cleanCallStackProcedure(proc string) string {
	if !strings.HasPrefix(proc, `"`) {
		return proc
	}
	rest := proc[1:]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return proc
	}
	inner := rest[:end]
	suffix := strings.TrimSpace(rest[end+1:])
	return strings.TrimSpace(inner + suffix)
}

// ParseClientError extracts the first meaningful error message from NAV
// client console output, stripping .NET exception type prefixes and inner
// exception tails so callers see a clean reason instead of a stack trace.
func ParseClientError(output string) string {
	if strings.TrimSpace(output) == "" {
		return ""
	}
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	candidate := ""
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "error :") || strings.HasPrefix(lower, "error:") {
			rest := strings.TrimSpace(line[len("error"):])
			rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
			if rest != "" {
				candidate = rest
				break
			}
			for j := i + 1; j < len(lines); j++ {
				next := strings.TrimSpace(lines[j])
				if next != "" {
					candidate = next
					break
				}
			}
			break
		}
		if strings.HasPrefix(line, "Microsoft.Dynamics.Nav.Types.") || strings.Contains(line, "Exception:") {
			candidate = line
			break
		}
	}
	if candidate == "" {
		return ""
	}

	// Strip a leading "Error :" if it was part of the same line.
	for {
		lower := strings.ToLower(candidate)
		if strings.HasPrefix(lower, "error :") || strings.HasPrefix(lower, "error:") {
			rest := strings.TrimSpace(candidate[len("error"):])
			rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
			if rest == "" {
				return ""
			}
			candidate = rest
			continue
		}
		break
	}

	// Strip the .NET exception type prefix.
	if strings.HasPrefix(candidate, "Microsoft.Dynamics.Nav.Types.") {
		if idx := strings.Index(candidate, ": "); idx >= 0 {
			candidate = strings.TrimSpace(candidate[idx+2:])
		} else if strings.HasSuffix(candidate, ":") {
			candidate = ""
		}
	} else if idx := strings.Index(candidate, "Exception: "); idx >= 0 {
		candidate = strings.TrimSpace(candidate[idx+len("Exception: "):])
	}

	// Cut off nested inner exception details.
	if idx := strings.Index(candidate, "--->"); idx >= 0 {
		candidate = strings.TrimSpace(candidate[:idx])
		candidate = strings.TrimSpace(strings.TrimRight(candidate, "-"))
	}
	if idx := strings.Index(candidate, " ---> "); idx >= 0 {
		candidate = strings.TrimSpace(candidate[:idx])
	}
	return strings.TrimSpace(candidate)
}
