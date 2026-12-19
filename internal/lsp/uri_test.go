package lsp

import "testing"

func TestFileURIToPath(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		want string
		ok   bool
	}{
		{
			name: "windows spaces",
			uri:  "file:///C:/Users/stanp/t50000%20-%20Name.txt",
			want: `C:\Users\stanp\t50000 - Name.txt`,
			ok:   true,
		},
		{
			name: "windows lowercase drive",
			uri:  "file:///c:/Users/stanp/test.txt",
			want: `C:\Users\stanp\test.txt`,
			ok:   true,
		},
		{
			name: "windows encoded colon",
			uri:  "file:///c%3A/Users/stanp/test.txt",
			want: `C:\Users\stanp\test.txt`,
			ok:   true,
		},
		{
			name: "windows encoded colon lowercase hex",
			uri:  "file:///C%3a/Users/stanp/test.txt",
			want: `C:\Users\stanp\test.txt`,
			ok:   true,
		},
		{
			name: "windows legacy pipe",
			uri:  "file:///C|/Users/stanp/test.txt",
			want: `C:\Users\stanp\test.txt`,
			ok:   true,
		},
		{
			name: "windows cyrillic",
			uri:  "file:///C:/%D0%BF%D1%80%D0%B8%D0%B2%D0%B5%D1%82/%D1%82%D0%B5%D1%81%D1%82.txt",
			want: `C:\привет\тест.txt`,
			ok:   true,
		},
		{
			name: "windows backslashes",
			uri:  `file:///C:\Users\stanp\test.txt`,
			want: `C:\Users\stanp\test.txt`,
			ok:   true,
		},
		{
			name: "windows dot segments",
			uri:  "file:///C:/Users/./stanp/../test.txt",
			want: `C:\Users\test.txt`,
			ok:   true,
		},
		{
			name: "windows drive root",
			uri:  "file:///C:/",
			want: `C:\`,
			ok:   true,
		},
		{
			name: "posix",
			uri:  "file:///home/user/test.txt",
			want: "/home/user/test.txt",
			ok:   true,
		},
		{
			name: "posix cyrillic",
			uri:  "file:///home/user/%D1%82%D0%B5%D1%81%D1%82.txt",
			want: "/home/user/тест.txt",
			ok:   true,
		},
		{
			name: "posix plus is literal",
			uri:  "file:///home/user/a+b.txt",
			want: "/home/user/a+b.txt",
			ok:   true,
		},
		{
			name: "localhost authority",
			uri:  "file://localhost/home/user/test.txt",
			want: "/home/user/test.txt",
			ok:   true,
		},
		{
			name: "unc share",
			uri:  "file://server/share/dir/test.txt",
			want: `\\server\share\dir\test.txt`,
			ok:   true,
		},
		{name: "not file", uri: "http://example.com/a", ok: false},
		{name: "missing slashes", uri: "file:/C:/test.txt", ok: false},
		{name: "empty", uri: "file://", ok: false},
		{name: "bad percent escape", uri: "file:///C:/%ZZ.txt", ok: false},
		{name: "truncated percent escape", uri: "file:///C:/%2", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := FileURIToPath(tt.uri)
			if ok != tt.ok {
				t.Fatalf("FileURIToPath(%q) ok = %v, want %v (path %q)", tt.uri, ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("FileURIToPath(%q) = %q, want %q", tt.uri, got, tt.want)
			}
		})
	}
}

func TestPathToFileURI(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "windows spaces",
			path: `C:\Users\stanp\t50000 - Name.txt`,
			want: "file:///C:/Users/stanp/t50000%20-%20Name.txt",
		},
		{
			name: "windows lowercase drive",
			path: `c:\Users\stanp\test.txt`,
			want: "file:///C:/Users/stanp/test.txt",
		},
		{
			name: "windows forward slashes",
			path: "C:/Users/stanp/test.txt",
			want: "file:///C:/Users/stanp/test.txt",
		},
		{
			name: "windows cyrillic",
			path: `C:\привет\тест.txt`,
			want: "file:///C:/%D0%BF%D1%80%D0%B8%D0%B2%D0%B5%D1%82/%D1%82%D0%B5%D1%81%D1%82.txt",
		},
		{
			name: "windows root",
			path: `C:\`,
			want: "file:///C:/",
		},
		{
			name: "posix",
			path: "/home/user/test.txt",
			want: "file:///home/user/test.txt",
		},
		{
			name: "posix space",
			path: "/home/user/t 1.txt",
			want: "file:///home/user/t%201.txt",
		},
		{
			name: "posix cyrillic",
			path: "/home/user/тест.txt",
			want: "file:///home/user/%D1%82%D0%B5%D1%81%D1%82.txt",
		},
		{
			name: "unc share",
			path: `\\server\share\dir\test.txt`,
			want: "file://server/share/dir/test.txt",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PathToFileURI(tt.path); got != tt.want {
				t.Fatalf("PathToFileURI(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestFileURIPathRoundTrip(t *testing.T) {
	paths := []string{
		`C:\Users\stanp\t50000 - Name.txt`,
		`C:\привет\тест.txt`,
		`C:\`,
		"/home/user/test.txt",
		"/home/user/t 1.txt",
		"/home/user/тест.txt",
		`\\server\share\dir\test.txt`,
	}
	for _, p := range paths {
		uri := PathToFileURI(p)
		got, ok := FileURIToPath(uri)
		if !ok {
			t.Fatalf("FileURIToPath(%q) failed", uri)
		}
		if got != p {
			t.Fatalf("roundtrip %q -> %q -> %q", p, uri, got)
		}
	}
}

func TestCanonicalURI(t *testing.T) {
	same := []string{
		"file:///C:/Users/stanp/test.txt",
		"file:///c:/Users/stanp/test.txt",
		"file:///c%3A/Users/stanp/test.txt",
		"file:///C%3a/Users/stanp/test.txt",
	}
	want := "file:///C:/Users/stanp/test.txt"
	for _, uri := range same {
		if got := CanonicalURI(uri); got != want {
			t.Fatalf("CanonicalURI(%q) = %q, want %q", uri, got, want)
		}
	}
	if got := CanonicalURI("file:///C:/Users/stanp/a%20b.txt"); got != "file:///C:/Users/stanp/a%20b.txt" {
		t.Fatalf("CanonicalURI escaped = %q", got)
	}
	if got := CanonicalURI("file:///home/User/a.txt"); got != "file:///home/User/a.txt" {
		t.Fatalf("CanonicalURI posix changed case: %q", got)
	}
	if got := CanonicalURI("untitled:Untitled-1"); got != "untitled:Untitled-1" {
		t.Fatalf("CanonicalURI non-file = %q", got)
	}
}
