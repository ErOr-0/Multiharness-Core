package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// checkTimeout is the limit for one check; a check that hits it is stopped
// with its whole process tree.
var checkTimeout = 10 * time.Minute

const (
	// checksFile is the log of every check's full output, next to the job log.
	checksFile = "checks.log"
	// checkOutputTail is how much of a check's output its result carries.
	checkOutputTail = 4 << 10
)

// CheckResult is one check command harness-bridge ran itself after the turn.
// ExitCode is absent when the process never ran or did not exit on its own.
type CheckResult struct {
	Command  string `json:"command"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	Elapsed  string `json:"elapsed,omitempty"`
	Error    string `json:"error,omitempty"`
}

// SplitCommand turns a check into argv without a shell. Words are separated by
// spaces and tabs; '...' is literal, "..." keeps everything literal except \"
// and \\; quotes can join a word and can make an empty one. A backslash
// outside quotes is an ordinary character, so Windows paths work. Shell
// metacharacters outside quotes are refused: checks run without a shell.
func SplitCommand(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
			i++
		case c == '\'':
			inWord = true
			i++
			j := strings.IndexByte(s[i:], '\'')
			if j < 0 {
				return nil, errors.New("unterminated quote")
			}
			cur.WriteString(s[i : i+j])
			i += j + 1
		case c == '"':
			inWord = true
			i++
			for {
				if i >= len(s) {
					return nil, errors.New("unterminated quote")
				}
				if s[i] == '"' {
					i++
					break
				}
				if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
					cur.WriteByte(s[i+1])
					i += 2
					continue
				}
				cur.WriteByte(s[i])
				i++
			}
		case c == '|' || c == '&' || c == ';' || c == '<' || c == '>' || c == '$' || c == '`':
			return nil, fmt.Errorf("checks run without a shell, so %q has no meaning here; put the pipeline in a script and run the script", string(c))
		default:
			inWord = true
			cur.WriteByte(c)
			i++
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return nil, errors.New("the check is empty")
	}
	return words, nil
}

// checkShimValues refuses arguments a .cmd/.bat shim would pass through
// cmd.exe, where Go's argument quoting is not safe. Other binaries are
// unaffected.
func checkShimValues(bin string, args []string) error {
	if !strings.EqualFold(filepath.Ext(bin), ".cmd") && !strings.EqualFold(filepath.Ext(bin), ".bat") {
		return nil
	}
	for _, v := range args {
		if i := strings.IndexAny(v, cmdShimUnsafe); i >= 0 {
			return fmt.Errorf("argument %q can't be passed safely to %s through cmd.exe; it contains %q", v, filepath.Base(bin), string(v[i]))
		}
	}
	return nil
}

// skippedChecks reports every check as skipped for reason, or nil when the job
// carries no checks.
func skippedChecks(req Request, reason string) []CheckResult {
	if len(req.Checks) == 0 {
		return nil
	}
	results := make([]CheckResult, len(req.Checks))
	for i, command := range req.Checks {
		results[i] = CheckResult{Command: command, Error: "skipped: " + reason}
	}
	return results
}

// failedChecks counts the checks that failed: a non-zero exit, or an error
// that is not a skip note.
func failedChecks(results []CheckResult) int {
	failed := 0
	for _, c := range results {
		if (c.ExitCode != nil && *c.ExitCode != 0) || (c.Error != "" && !strings.HasPrefix(c.Error, "skipped")) {
			failed++
		}
	}
	return failed
}

// runChecks runs each check without a shell in the workspace, in order, all of
// them even after one fails. A cancelled job stops the run: the current check
// is cancelled and the rest are skipped. The full output goes to checks.log in
// the job folder; each result carries its tail.
func runChecks(ctx context.Context, turn Turn, req Request, t *Tracker) []CheckResult {
	logFile := appendFile(filepath.Join(turn.Dir, checksFile))
	defer logFile.Close()
	results := make([]CheckResult, 0, len(req.Checks))
	for _, command := range req.Checks {
		if ctx.Err() != nil {
			results = append(results, CheckResult{Command: command, Error: "skipped: the job was cancelled"})
			continue
		}
		t.mu.Lock()
		t.note("check: " + command)
		t.mu.Unlock()
		_, _ = logFile.Write([]byte("$ " + command + "\n"))
		results = append(results, runCheck(ctx, turn, req, command, logFile))
	}
	return results
}

func runCheck(ctx context.Context, turn Turn, req Request, command string, logFile quietFile) (res CheckResult) {
	res = CheckResult{Command: command}
	start := time.Now()
	defer func() { res.Elapsed = time.Since(start).Round(10 * time.Millisecond).String() }()
	argv, err := SplitCommand(command)
	if err != nil {
		res.Error = err.Error()
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, argv[0], argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Stdin = nil
	tail := &tailBuffer{limit: checkOutputTail}
	cmd.Stdout = io.MultiWriter(tail, logFile)
	cmd.Stderr = io.MultiWriter(tail, logFile)
	prepareHarness(cmd, turn.Detached)
	cmd.WaitDelay = 10 * time.Second
	if err := checkShimValues(cmd.Path, argv[1:]); err != nil {
		res.Error = err.Error()
		return
	}
	err = cmd.Run()
	res.Output = strings.TrimSpace(tail.String())
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		res.Error = "cancelled"
	case errors.Is(checkCtx.Err(), context.DeadlineExceeded):
		res.Error = "stopped after " + checkTimeout.String()
	case errors.Is(err, exec.ErrNotFound):
		res.Error = argv[0] + " is not installed or not on PATH; use ./name for a script in the project"
	case err == nil || errors.Is(err, exec.ErrWaitDelay) || errors.As(err, &exit):
		code := exitCode(err)
		res.ExitCode = &code
	default:
		res.Error = err.Error()
	}
	return
}
