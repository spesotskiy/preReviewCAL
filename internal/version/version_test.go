package version

import (
	"runtime/debug"
	"testing"
)

func TestResolveVersionAndMetadata(t *testing.T) {
	tests := []struct {
		name, version, commit, date, want string
	}{
		{name: "default", version: "", want: "prereviewcal dev"},
		{name: "dev", version: "dev", want: "prereviewcal dev"},
		{name: "semantic version", version: "1.2.3", want: "prereviewcal 1.2.3"},
		{name: "version with v prefix", version: "v1.2.3", want: "prereviewcal v1.2.3"},
		{name: "commit only", version: "1.2.3", commit: "abc1234", want: "prereviewcal 1.2.3 (abc1234)"},
		{name: "date only", version: "1.2.3", date: "2026-12-15T00:00:00Z", want: "prereviewcal 1.2.3 (2026-12-15T00:00:00Z)"},
		{name: "both", version: "1.2.3", commit: "abc1234", date: "2026-12-15T00:00:00Z", want: "prereviewcal 1.2.3 (abc1234, 2026-12-15T00:00:00Z)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := format(resolve(tt.version, tt.commit, tt.date, nil))
			if got != tt.want {
				t.Fatalf("format() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveBuildInfoFallback(t *testing.T) {
	build := &debug.BuildInfo{
		Main: debug.Module{Version: "v2.3.4"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.time", Value: "2026-12-15T00:00:00Z"},
		},
	}
	got := resolve("dev", "", "", build)
	want := BuildInfo{Version: "v2.3.4", Commit: "0123456789ab", Date: "2026-12-15T00:00:00Z"}
	if got != want {
		t.Fatalf("resolve() = %#v, want %#v", got, want)
	}
	if text := format(got); text != "prereviewcal v2.3.4 (0123456789ab, 2026-12-15T00:00:00Z)" {
		t.Fatalf("format() = %q, want no extra separators", text)
	}
}

func TestResolvePreservesExplicitValues(t *testing.T) {
	build := &debug.BuildInfo{Main: debug.Module{Version: "v9.9.9"}}
	got := resolve("v1.2.3", "explicit", "explicit-date", build)
	want := BuildInfo{Version: "v1.2.3", Commit: "explicit", Date: "explicit-date"}
	if got != want {
		t.Fatalf("resolve() = %#v, want %#v", got, want)
	}
}
