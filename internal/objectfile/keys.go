package objectfile

// KeyFieldSpan describes one field name inside a Table KEYS entry. Start and
// End are byte offsets relative to the KEYS section body passed to
// ExtractKeyFieldSpans; Raw is the exact source spelling (including quotes)
// and Name is the unquoted field name used for lookup.
type KeyFieldSpan struct {
	Name  string
	Raw   string
	Start int
	End   int
}

// ExtractKeyFieldSpans parses a Table KEYS section body and returns the exact
// spans of all field names in all key entries (primary and secondary,
// including comma-separated composite fields). Only the field-list column of
// each entry is considered; key properties and their values are ignored.
// Incomplete entries without a closing brace yield no spans.
func ExtractKeyFieldSpans(body string) []KeyFieldSpan {
	var out []KeyFieldSpan
	for _, entry := range extractTopLevelBraceEntrySpans(body) {
		parts := splitEntryPartSpans(entry.body)
		if len(parts) < 2 {
			continue
		}
		fields := parts[1]
		visitCommaFields(fields.text, func(name, raw string, offset int) {
			start := entry.start + fields.start + offset
			out = append(out, KeyFieldSpan{Name: name, Raw: raw, Start: start, End: start + len(raw)})
		})
	}
	return out
}
