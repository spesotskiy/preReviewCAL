package lsp

import (
	"path"
	"path/filepath"
	"strings"
)

// FileURIToPath converts a file:// URI to a filesystem path. Windows drive
// letters (including percent-encoded colons such as "c%3A") and UNC shares are
// recognized, percent escapes are decoded, and POSIX paths are returned with
// forward slashes. It reports false when uri is not a valid file URI.
func FileURIToPath(uri string) (string, bool) {
	if len(uri) < 5 || !strings.EqualFold(uri[:5], "file:") {
		return "", false
	}
	rest := uri[5:]
	if !strings.HasPrefix(rest, "//") {
		return "", false
	}
	rest = rest[2:]

	authority := ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		authority, rest = rest[:i], rest[i:]
	} else {
		authority, rest = rest, ""
	}
	decoded, err := percentDecodePath(rest)
	if err != nil {
		return "", false
	}
	if authority != "" {
		if a, err := percentDecodePath(authority); err == nil {
			authority = a
		}
		if strings.EqualFold(authority, "localhost") {
			authority = ""
		}
	}
	if authority != "" {
		// UNC path: file://server/share/dir -> \\server\share\dir.
		host := strings.Trim(authority, "\\/")
		if host == "" {
			return "", false
		}
		slashed := strings.ReplaceAll(decoded, "\\", "/")
		cleaned := path.Clean("/" + strings.TrimLeft(slashed, "/"))
		cleaned = strings.TrimPrefix(cleaned, "/")
		if cleaned == "" {
			return `\\` + host, true
		}
		return `\\` + host + `\` + strings.ReplaceAll(cleaned, "/", `\`), true
	}
	if decoded == "" {
		return "", false
	}
	if isWindowsDrivePath(decoded) {
		drive := strings.ToUpper(decoded[1:2])
		return buildWindowsDrivePath(drive, decoded[3:]), true
	}
	if len(decoded) >= 2 && isASCIIAlpha(decoded[0]) && decoded[1] == ':' {
		drive := strings.ToUpper(decoded[0:1])
		return buildWindowsDrivePath(drive, decoded[1:]), true
	}
	// POSIX path. Backslashes in the path portion are normalized to slashes so
	// URIs produced from Windows-style paths still decode consistently.
	slashed := strings.ReplaceAll(decoded, "\\", "/")
	return path.Clean(slashed), true
}

// PathToFileURI converts a filesystem path to a canonical file:// URI.
// Backslashes and forward slashes are accepted; spaces and non-ASCII bytes
// are percent-encoded. Windows drive letters are uppercased.
func PathToFileURI(p string) string {
	if p == "" {
		return "file:///"
	}
	slash := strings.ReplaceAll(p, "\\", "/")
	// UNC path: \\server\share\dir -> file://server/share/dir.
	if strings.HasPrefix(slash, "//") {
		rest := strings.TrimLeft(slash, "/")
		host, tail, _ := strings.Cut(rest, "/")
		if host == "" {
			return "file:///"
		}
		if tail == "" {
			return "file://" + encodePathSegment(host)
		}
		tail = path.Clean("/" + tail)
		return "file://" + encodePathSegment(host) + encodePath(tail)
	}
	if len(slash) >= 2 && isASCIIAlpha(slash[0]) && slash[1] == ':' {
		drive := strings.ToUpper(slash[0:1])
		rest := slash[2:]
		if rest == "" {
			rest = "/"
		}
		if !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		cleaned := path.Clean(rest)
		return "file:///" + drive + ":" + encodePath(cleaned)
	}
	if !strings.HasPrefix(slash, "/") {
		if abs, err := filepath.Abs(p); err == nil {
			return PathToFileURI(abs)
		}
		slash = "/" + slash
	}
	return "file://" + encodePath(path.Clean(slash))
}

// CanonicalURI returns a normalized form of a file URI suitable as a map key.
// Percent escapes, dot segments and Windows drive-letter casing are
// normalized; non-file URIs are returned unchanged.
func CanonicalURI(uri string) string {
	if p, ok := FileURIToPath(uri); ok {
		return PathToFileURI(p)
	}
	return uri
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// isWindowsDrivePath reports whether decoded starts with "/X:" or legacy
// "/X|" after URI decoding.
func isWindowsDrivePath(decoded string) bool {
	if len(decoded) < 3 || decoded[0] != '/' || !isASCIIAlpha(decoded[1]) {
		return false
	}
	return decoded[2] == ':' || decoded[2] == '|'
}

func buildWindowsDrivePath(drive, rest string) string {
	slash := strings.ReplaceAll(rest, "\\", "/")
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	cleaned := path.Clean(slash)
	if cleaned == "/" || cleaned == "." {
		return drive + `:\`
	}
	cleaned = strings.TrimPrefix(cleaned, "/")
	return drive + `:\` + strings.ReplaceAll(cleaned, "/", `\`)
}

// percentDecodePath decodes percent escapes as UTF-8 bytes. Unlike
// url.QueryUnescape it does not treat '+' as a space, and unlike
// url.PathUnescape it accepts malformed UTF-8 byte sequences verbatim.
func percentDecodePath(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", errInvalidPercentEscape
		}
		hi, ok1 := fromHex(s[i+1])
		lo, ok2 := fromHex(s[i+2])
		if !ok1 || !ok2 {
			return "", errInvalidPercentEscape
		}
		b.WriteByte(hi<<4 | lo)
		i += 2
	}
	return b.String(), nil
}

type percentEscapeError struct{}

func (percentEscapeError) Error() string { return "invalid percent escape" }

var errInvalidPercentEscape = percentEscapeError{}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

const upperHex = "0123456789ABCDEF"

func encodePath(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreservedPathByte(c) || c == '/' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0f])
	}
	return b.String()
}

func encodePathSegment(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreservedPathByte(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0f])
	}
	return b.String()
}

func isUnreservedPathByte(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == '_' || c == '~'
}
