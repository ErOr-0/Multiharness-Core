package agent

import (
	"slices"
	"strings"
	"testing"
)

func TestSplitCommand(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
		err  string
	}{
		{in: "go test ./...", want: []string{"go", "test", "./..."}},
		{in: "go test -run 'TestA|TestB' ./x", want: []string{"go", "test", "-run", "TestA|TestB", "./x"}},
		{in: `"C:\Program Files\Go\bin\go.exe" vet`, want: []string{`C:\Program Files\Go\bin\go.exe`, "vet"}},
		{in: `echo "" x`, want: []string{"echo", "", "x"}},
		{in: `.\scripts\check.cmd`, want: []string{`.\scripts\check.cmd`}},
		{in: `a"b c"d`, want: []string{"ab cd"}},
		{in: `echo "say \"hi\""`, want: []string{"echo", `say "hi"`}},
		{in: "go test ./... | tee x", err: "no meaning here"},
		{in: "make && make test", err: "no meaning here"},
		{in: "echo $HOME", err: "no meaning here"},
		{in: "a > b", err: "no meaning here"},
		{in: "'open", err: "unterminated quote"},
		{in: "   ", err: "the check is empty"},
	} {
		got, err := SplitCommand(tc.in)
		switch {
		case tc.err != "":
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("SplitCommand(%q) = %q, %v; want an error containing %q", tc.in, got, err, tc.err)
			}
		case err != nil:
			t.Errorf("SplitCommand(%q): %v", tc.in, err)
		case !slices.Equal(got, tc.want):
			t.Errorf("SplitCommand(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

// On Windows a .cmd/.bat shim runs through cmd.exe, whose quoting rules can
// split or inject arguments; unsafe values must be refused before the run.
func TestCheckShimValues(t *testing.T) {
	if err := checkShimValues("x.CMD", []string{"a&b"}); err == nil {
		t.Error("a .CMD shim must refuse an unsafe argument")
	}
	if err := checkShimValues("x.exe", []string{"a&b"}); err != nil {
		t.Errorf("a .exe is not run by cmd.exe: %v", err)
	}
	if err := checkShimValues("x.cmd", []string{"ok"}); err != nil {
		t.Errorf("a safe argument: %v", err)
	}
}

func TestNextHintReportsFailedChecks(t *testing.T) {
	zero, one := 0, 1
	codex := Report{Harness: "codex", Status: StatusCompleted, SessionID: "s1",
		Checks: []CheckResult{{Command: "a", ExitCode: &zero}, {Command: "b", ExitCode: &one}}}
	if hint := NextHint(codex, false); !strings.HasPrefix(hint, "1 of 2 checks failed; to send fixes:") {
		t.Fatalf("codex hint %q", hint)
	}
	muse := Report{Harness: "muse", Status: StatusCompleted,
		Checks: []CheckResult{{Command: "a", Error: "a&b is not installed or not on PATH"}}}
	want := "1 of 1 checks failed; send fixes as a new job with the full context"
	if hint := NextHint(muse, false); hint != want {
		t.Fatalf("muse hint %q, want %q", hint, want)
	}
	skipped := Report{Harness: "codex", Status: StatusCompleted, SessionID: "s1",
		Checks: []CheckResult{{Command: "a", Error: "skipped: the agent did not complete (status failed)"}}}
	if hint := NextHint(skipped, false); hint != "to send fixes: harness-bridge start --to codex --session s1" {
		t.Fatalf("skipped checks must not change the hint: %q", hint)
	}
}
