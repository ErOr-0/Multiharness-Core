package job

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"multiharness-core/internal/agent"
	"multiharness-core/internal/cli"
	"multiharness-core/internal/jsonfile"
)

// Statuses are the values --status and the MCP tool accept.
var Statuses = []string{agent.StatusRunning, agent.StatusCompleted, agent.StatusFailed, agent.StatusNeedsPermission, agent.StatusTimedOut, agent.StatusCancelled, agent.StatusLost}

// Summary is one job in a listing: enough to recognize it and find it again.
type Summary struct {
	Job       string    `json:"job"`
	Harness   string    `json:"harness"`
	Status    string    `json:"status"`
	Dir       string    `json:"dir"`
	Task      string    `json:"task"`
	SessionID string    `json:"session_id,omitempty"`
	StartedAt time.Time `json:"started_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Elapsed   string    `json:"elapsed,omitempty"`
	Error     string    `json:"error,omitempty"`
}

// ListOptions filters a listing. A Limit below 1 means 20.
type ListOptions struct {
	Dir, Status string
	Limit       int
}

// List returns recent jobs, newest first.
func List(opts ListOptions) ([]Summary, error) {
	root, err := Root()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []Summary{}, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && IDPattern.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	// Job ids start with a UTC timestamp, so descending names are newest
	// first.
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(b, a) })
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	want := ""
	if opts.Dir != "" {
		if want, err = filepath.Abs(opts.Dir); err != nil {
			return nil, err
		}
		want = filepath.Clean(want)
	}
	list := []Summary{}
	for _, id := range names {
		if len(list) >= limit {
			break
		}
		j := &Job{ID: id, dir: filepath.Join(root, id)}
		var req agent.Request
		if err := jsonfile.Read(j.Path(requestFile), &req); err != nil {
			continue
		}
		if want != "" {
			got := filepath.Clean(req.Dir)
			same := got == want
			if runtime.GOOS == "windows" {
				same = strings.EqualFold(got, want)
			}
			if !same {
				continue
			}
		}
		s := j.summarize(req)
		if opts.Status != "" && s.Status != opts.Status {
			continue
		}
		list = append(list, s)
	}
	return list, nil
}

// summarize reads the job's result, or its status when there is no result yet.
func (j *Job) summarize(req agent.Request) Summary {
	s := Summary{Job: j.ID, Harness: req.Harness, Dir: req.Dir, Task: taskLine(req.Prompt)}
	rep, err := ReadReport(j.Path(ResultFile))
	haveResult := err == nil
	if !haveResult {
		rep, err = ReadReport(j.Path(StatusFile))
	}
	if err != nil {
		s.Status, s.Error = agent.StatusLost, "the job status cannot be read"
		return s
	}
	s.Harness, s.Status, s.SessionID = rep.Harness, rep.Status, rep.SessionID
	s.StartedAt, s.UpdatedAt, s.Error = rep.StartedAt, rep.UpdatedAt, rep.Error
	if s.Harness == "" {
		s.Harness = req.Harness
	}
	if !haveResult && s.Status == agent.StatusRunning && time.Since(s.UpdatedAt) > lostAfter {
		// Unlike wait, this is a single look, so a job whose machine just
		// woke from sleep can briefly show as lost.
		s.Status, s.Error = agent.StatusLost, "the job stopped updating its status; see "+j.Path(workerLogFile)
	}
	if !s.StartedAt.IsZero() {
		end := s.UpdatedAt
		if s.Status == agent.StatusRunning {
			end = time.Now()
		}
		s.Elapsed = end.Sub(s.StartedAt).Round(time.Second).String()
	}
	return s
}

// taskLine is the first non-empty line of the prompt, trimmed and shortened.
func taskLine(prompt string) string {
	for _, line := range strings.Split(prompt, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return agent.Clip(line, 120)
		}
	}
	return ""
}

func CmdJobs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("jobs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var opts ListOptions
	fs.StringVar(&opts.Dir, "dir", "", "")
	fs.StringVar(&opts.Status, "status", "", "")
	fs.IntVar(&opts.Limit, "limit", 20, "")
	if err := fs.Parse(args); err != nil {
		return cli.UsageError(stdout, stderr, err)
	}
	if fs.NArg() > 0 {
		return cli.UsageError(stdout, stderr, fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if opts.Status != "" && !slices.Contains(Statuses, opts.Status) {
		return cli.UsageError(stdout, stderr, fmt.Errorf("--status %q: use one of %s", opts.Status, strings.Join(Statuses, ", ")))
	}
	list, err := List(opts)
	if err != nil {
		fmt.Fprintf(stderr, "harness-bridge: %v\n", err)
		return cli.ExitFailed
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // agents read this; keep & < > in commands readable
	enc.SetIndent("", "  ")
	if err := enc.Encode(list); err != nil {
		fmt.Fprintf(stderr, "harness-bridge: %v\n", err)
		return cli.ExitFailed
	}
	_, _ = stdout.Write(out.Bytes())
	return cli.ExitOK
}
