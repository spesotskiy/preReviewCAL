package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	for _, arg := range []string{"version", "--version", "-v"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := Run([]string{arg}, &stdout, &stderr); code != 0 {
				t.Fatalf("Run() = %d, want 0", code)
			}
			if !strings.HasPrefix(stdout.String(), "prereviewcal ") || !strings.HasSuffix(stdout.String(), "\n") {
				t.Fatalf("unexpected version output %q", stdout.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", stderr.String())
			}
		})
	}
}

func TestHelpMentionsVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run() = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "prereviewcal version") || stderr.Len() != 0 {
		t.Fatalf("help output missing version command: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
