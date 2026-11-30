package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"multiharness-core/internal/agent"
	"multiharness-core/internal/cli"
	"multiharness-core/internal/config"
	"multiharness-core/internal/job"
	"multiharness-core/internal/testkit"
)

func TestRunCodexReportsChangesAndGitEvidence(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-ok")
	dir := testkit.GitRepo(t)
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "add hello")
	if code != cli.ExitOK || r.Status != agent.StatusCompleted {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	// The implementer gets the brief first, then the plan.
	if r.SessionID != "thread-123" || !strings.HasPrefix(r.Message, "Created hello.txt for: You are the implementer of this harness-bridge job.") || !strings.HasSuffix(r.Message, "add hello") {
		t.Fatalf("session %q, message %q", r.SessionID, r.Message)
	}
	if !slices.Equal(r.FilesChanged, []string{"hello.txt"}) {
		t.Fatalf("files_changed %v", r.FilesChanged)
	}
	if len(r.Commands) != 1 || r.Commands[0].ExitCode == nil || *r.Commands[0].ExitCode != 0 {
		t.Fatalf("commands %+v", r.Commands)
	}
	if r.Git == nil || !slices.Contains(r.Git.Status, "?? hello.txt") || r.Git.DirtyBefore != 0 {
		t.Fatalf("git %+v", r.Git)
	}
	if !slices.Equal(r.Git.JobChanges, []string{"A hello.txt"}) || !strings.Contains(r.Git.JobDiffStat, "hello.txt") {
		t.Fatalf("job_changes %v, job_diff_stat %q", r.Git.JobChanges, r.Git.JobDiffStat)
	}
	if !strings.Contains(r.Next, "--session thread-123") || len(r.Usage) == 0 || r.Recent != nil {
		t.Fatalf("next %q, usage %s, recent %v", r.Next, r.Usage, r.Recent)
	}
	if again, _ := testkit.Bridge(t, Run, "wait", r.Job, "--max", "0"); again.Status != agent.StatusCompleted || again.SessionID != r.SessionID {
		t.Fatalf("a finished job reads back as %+v", again)
	}
}

func TestRunClaudeReportsDenials(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "claude-ok")
	r, code := testkit.Bridge(t, Run, "run", "--to", "claude", "--bin", testkit.TestExe(t), "--dir", t.TempDir(), "--prompt", "write notes")
	if code != cli.ExitOK || r.Status != agent.StatusCompleted || r.SessionID != "sess-9" || r.Message != "Wrote notes.md" {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	if !slices.Equal(r.FilesChanged, []string{"notes.md"}) || !slices.Equal(r.Denied, []string{"Bash(rm -rf x)"}) || r.CostUSD != 0.01 {
		t.Fatalf("files %v, denied %v, cost %v", r.FilesChanged, r.Denied, r.CostUSD)
	}
	if !strings.HasPrefix(r.Next, "allow what was denied") {
		t.Fatalf("next %q", r.Next)
	}
	if r.Git == nil || r.Git.Status != nil || r.Git.JobChanges != nil || !strings.HasPrefix(r.Git.Note, "no Git evidence") {
		t.Fatalf("a folder without Git reports %+v", r.Git)
	}
}

func TestJobChangesLeaveOutEarlierEdits(t *testing.T) {
	dir := testkit.GitRepo(t)
	testkit.Write(t, filepath.Join(dir, "tracked.txt"), "one\n")
	for _, args := range [][]string{
		{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "add", "tracked.txt"},
		{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "init"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v %s", strings.Join(args, " "), err, out)
		}
	}
	// Two changes that were already there before the job ran.
	testkit.Write(t, filepath.Join(dir, "tracked.txt"), "two\n")
	testkit.Write(t, filepath.Join(dir, "old.txt"), "old\n")
	t.Setenv(testkit.FakeEnv, "codex-ok")
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "add hello")
	if code != cli.ExitOK || r.Status != agent.StatusCompleted {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	if r.Git == nil || r.Git.DirtyBefore != 2 {
		t.Fatalf("git %+v", r.Git)
	}
	for _, line := range []string{" M tracked.txt", "?? old.txt", "?? hello.txt"} {
		if !slices.Contains(r.Git.Status, line) {
			t.Fatalf("status %v is missing %q", r.Git.Status, line)
		}
	}
	if !slices.Equal(r.Git.JobChanges, []string{"A hello.txt"}) {
		t.Fatalf("job_changes %v", r.Git.JobChanges)
	}
	if !strings.Contains(r.Git.JobDiffStat, "hello.txt") || strings.Contains(r.Git.JobDiffStat, "tracked.txt") || strings.Contains(r.Git.JobDiffStat, "old.txt") {
		t.Fatalf("job_diff_stat %q", r.Git.JobDiffStat)
	}
	if !strings.Contains(r.Git.Note, "job_changes and job_diff_stat do not") {
		t.Fatalf("note %q", r.Git.Note)
	}
	out, err := exec.Command("git", "-C", dir, "diff", "--cached", "--name-only").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("the user's index changed: %s", out)
	}
}

func TestJobChangesEmptyWhenNothingChanged(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-fail")
	dir := testkit.GitRepo(t)
	r, _ := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "x")
	if r.Git == nil || r.Git.JobChanges == nil || len(r.Git.JobChanges) != 0 {
		t.Fatalf("git %+v", r.Git)
	}
	data, err := json.Marshal(r.Git)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"job_changes":[]`) {
		t.Fatalf("git JSON %s", data)
	}
}

func TestRunReportsChecks(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-ok")
	dir := testkit.GitRepo(t)
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "add hello",
		"--check", "git --version", "--check", "git no-such-subcommand-xyz", "--check", "no-such-tool-xyz")
	if code != cli.ExitOK || r.Status != agent.StatusCompleted {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	if len(r.Checks) != 3 {
		t.Fatalf("checks %+v", r.Checks)
	}
	if c := r.Checks[0]; c.ExitCode == nil || *c.ExitCode != 0 || !strings.Contains(c.Output, "git version") {
		t.Fatalf("the first check: %+v", c)
	}
	if c := r.Checks[1]; c.ExitCode == nil || *c.ExitCode == 0 {
		t.Fatalf("the failing check: %+v", c)
	}
	if c := r.Checks[2]; c.ExitCode != nil || !strings.Contains(c.Error, "not installed") {
		t.Fatalf("the missing tool: %+v", c)
	}
	if !strings.HasPrefix(r.Next, "2 of 3 checks failed; to send fixes:") {
		t.Fatalf("next %q", r.Next)
	}
	if log := testkit.Read(t, filepath.Join(filepath.Dir(r.Log), "checks.log")); !strings.Contains(log, "$ git --version") {
		t.Fatalf("checks.log:\n%s", log)
	}
	if !slices.Equal(r.Git.JobChanges, []string{"A hello.txt"}) {
		t.Fatalf("job_changes %v", r.Git.JobChanges)
	}
}

func TestChecksSkippedWhenTheAgentFails(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-fail")
	r, _ := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", t.TempDir(), "--prompt", "x", "--check", "git --version")
	if len(r.Checks) != 1 {
		t.Fatalf("checks %+v", r.Checks)
	}
	if c := r.Checks[0]; c.ExitCode != nil || !strings.HasPrefix(c.Error, "skipped: the agent did not complete") {
		t.Fatalf("check: %+v", c)
	}
}

func TestRunFailures(t *testing.T) {
	for _, tc := range []struct {
		mode, to, status, error string
	}{
		{"codex-fail", "codex", agent.StatusFailed, "model overloaded"},
		{"codex-crash", "codex", agent.StatusFailed, "the inner agent exited with status 2: error: unexpected argument '--bogus'"},
		{"claude-denied", "claude", agent.StatusNeedsPermission, "Claude Code ended with error_during_execution"},
		{"opencode-denied", "opencode", agent.StatusNeedsPermission, "stopped after an action was denied"},
		{"commandcode-auth", "commandcode", agent.StatusFailed, "Command Code is not signed in; run `command-code login` or set COMMAND_CODE_API_KEY: invalid token"},
		{"commandcode-denied", "commandcode", agent.StatusNeedsPermission, "Command Code stopped because an action was not permitted"},
		{"muse-fail", "muse", agent.StatusFailed, "quota exhausted"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv(testkit.FakeEnv, tc.mode)
			r, code := testkit.Bridge(t, Run, "run", "--to", tc.to, "--bin", testkit.TestExe(t), "--dir", t.TempDir(), "--prompt", "x")
			if code != cli.ExitFailed || r.Status != tc.status || r.Error != tc.error {
				t.Fatalf("exit %d, status %q, error %q", code, r.Status, r.Error)
			}
		})
	}
}

func TestRunMissingHarness(t *testing.T) {
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", "harness-bridge-no-such-cli", "--dir", t.TempDir(), "--prompt", "x")
	if code != cli.ExitFailed || r.Status != agent.StatusFailed || !strings.Contains(r.Error, "is not installed; run `harness-bridge setup --implementer codex`") {
		t.Fatalf("exit %d, report %+v", code, r)
	}
}

func TestRunTimeout(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-slow")
	started := time.Now()
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", t.TempDir(), "--prompt", "x", "--timeout", "1s")
	if code != cli.ExitFailed || r.Status != agent.StatusTimedOut || r.SessionID != "thread-123" {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatalf("the timeout took %s to stop the harness", elapsed)
	}
}

func TestStartWaitCompletes(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-ok")
	dir := testkit.GitRepo(t)
	r, code := testkit.Bridge(t, Run, "start", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "add hello")
	if code != cli.ExitOK || r.Status != agent.StatusRunning || !job.IDPattern.MatchString(r.Job) || r.Next != "harness-bridge wait "+r.Job {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	w, code := testkit.Bridge(t, Run, "wait", r.Job, "--max", "30s")
	if code != cli.ExitOK || w.Status != agent.StatusCompleted || !slices.Equal(w.FilesChanged, []string{"hello.txt"}) {
		t.Fatalf("exit %d, report %+v", code, w)
	}
}

func TestStartThenCancel(t *testing.T) {
	t.Setenv(testkit.FakeEnv, "codex-slow")
	r, _ := testkit.Bridge(t, Run, "start", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", t.TempDir(), "--prompt", "x")
	deadline := time.Now().Add(20 * time.Second)
	for {
		w, code := testkit.Bridge(t, Run, "wait", "--max", "1s", r.Job)
		if code != cli.ExitOK || w.Status != agent.StatusRunning {
			t.Fatalf("exit %d, report %+v", code, w)
		}
		if w.SessionID == "thread-123" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("progress never showed the session: %+v", w)
		}
	}
	c, code := testkit.Bridge(t, Run, "cancel", r.Job)
	if code != cli.ExitFailed || c.Status != agent.StatusCancelled || c.SessionID != "thread-123" {
		t.Fatalf("exit %d, report %+v", code, c)
	}
}

func TestJobsListsARunJob(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	t.Setenv(testkit.FakeEnv, "codex-ok")
	dir := testkit.GitRepo(t)
	r, code := testkit.Bridge(t, Run, "run", "--to", "codex", "--bin", testkit.TestExe(t), "--dir", dir, "--prompt", "add hello")
	if code != cli.ExitOK || r.Status != agent.StatusCompleted {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"jobs", "--dir", dir}, strings.NewReader(""), &out, &errOut); code != cli.ExitOK {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	var list []job.Summary
	if err := json.Unmarshal(out.Bytes(), &list); err != nil {
		t.Fatalf("jobs output %q: %v", out.String(), err)
	}
	if len(list) != 1 || list[0].Job != r.Job || list[0].Status != agent.StatusCompleted || list[0].Task != "add hello" {
		t.Fatalf("jobs %+v", list)
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"jobs", "--status", "bogus"}, strings.NewReader(""), &out, &errOut); code != cli.ExitUsage {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
}

func TestUnknownCommandAndJobID(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"bogus"}, nil, &out, &errOut); code != cli.ExitUsage || !strings.Contains(errOut.String(), `unknown command "bogus"`) {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	errOut.Reset()
	if code := Run([]string{"wait", "../../etc"}, nil, &out, &errOut); code != cli.ExitUsage || !strings.Contains(errOut.String(), "is not a job ID") {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
}

func TestDevNullIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if cli.IsTerminal(f) {
		t.Fatal("a file from os.DevNull counts as a terminal")
	}
	config, _ := config.Path()
	var out, errOut bytes.Buffer
	if code := Run([]string{}, f, &out, &errOut); code != cli.ExitUsage || !strings.Contains(errOut.String(), "--planner") {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if _, err := os.Stat(config); err == nil {
		t.Fatal("the wizard ran and wrote files without a terminal")
	}
}
