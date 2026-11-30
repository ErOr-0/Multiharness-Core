package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxStatusLines = 200
	maxDiffStat    = 8 << 10
	gitTimeout     = 20 * time.Second
)

// GitEvidence is what Git reports about the workspace after the run, so the
// reviewer does not have to rely on the inner agent's own account. Status is
// null when there is no Git evidence and empty when the tree is clean.
// JobChanges is null when there is no evidence and empty when the job changed
// nothing.
type GitEvidence struct {
	DirtyBefore int      `json:"dirty_before"`
	Status      []string `json:"status"`
	// JobChanges lists only the paths that changed while the job ran.
	JobChanges []string `json:"job_changes"`
	DiffStat   string   `json:"diff_stat,omitempty"`
	// JobDiffStat is git diff --stat between the before and after snapshots.
	JobDiffStat string `json:"job_diff_stat,omitempty"`
	Note        string `json:"note,omitempty"`
}

func gitStatus(ctx context.Context, dir string) ([]string, error) {
	return gitLines(ctx, dir, "status", "--porcelain=v1")
}

// gitEvidence reports the workspace after the run and what the job itself
// changed. beforeTree is the working-tree snapshot from before the run and
// treeErr is why that snapshot could not be taken.
func gitEvidence(dir string, before []string, beforeErr error, beforeTree string, treeErr error) *GitEvidence {
	if beforeErr != nil {
		return &GitEvidence{Note: "no Git evidence: " + gitProblem(beforeErr)}
	}
	ctx := context.Background()
	after, err := gitStatus(ctx, dir)
	if err != nil {
		return &GitEvidence{Note: "no Git evidence: " + gitProblem(err)}
	}
	ev := &GitEvidence{DirtyBefore: len(before), Status: append([]string{}, after[:min(len(after), maxStatusLines)]...)}
	var notes []string
	if len(before) > 0 {
		notes = append(notes, fmt.Sprintf("%d paths were already uncommitted before this run; status and diff_stat include them, job_changes and job_diff_stat do not", len(before)))
	}
	if len(after) > maxStatusLines {
		notes = append(notes, fmt.Sprintf("status lists the first %d of %d paths", maxStatusLines, len(after)))
	}
	stat, err := gitLines(ctx, dir, "diff", "HEAD", "--stat")
	if err != nil {
		stat, _ = gitLines(ctx, dir, "diff", "--stat") // a repository without commits
	}
	ev.DiffStat = Clip(strings.Join(stat, "\n"), maxDiffStat)
	switch {
	case treeErr != nil:
		notes = append(notes, "no job-only diff: "+gitProblem(treeErr))
	default:
		afterTree, err := snapshotTree(ctx, dir)
		if err != nil {
			notes = append(notes, "no job-only diff: "+gitProblem(err))
			break
		}
		nameStatus, err := gitLines(ctx, dir, "diff", "--no-renames", "--name-status", beforeTree, afterTree)
		if err != nil {
			notes = append(notes, "no job-only diff: "+gitProblem(err))
			break
		}
		jobStat, err := gitLines(ctx, dir, "diff", "--stat", beforeTree, afterTree)
		if err != nil {
			notes = append(notes, "no job-only diff: "+gitProblem(err))
			break
		}
		changes := make([]string, 0, len(nameStatus))
		for _, line := range nameStatus {
			changes = append(changes, strings.Replace(line, "\t", " ", 1))
		}
		ev.JobChanges = changes
		if len(changes) > maxStatusLines {
			ev.JobChanges = changes[:maxStatusLines]
			notes = append(notes, fmt.Sprintf("job_changes lists the first %d of %d paths", maxStatusLines, len(changes)))
		}
		ev.JobDiffStat = Clip(strings.Join(jobStat, "\n"), maxDiffStat)
	}
	ev.Note = strings.Join(notes, "; ")
	return ev
}

func gitLines(ctx context.Context, dir string, args ...string) ([]string, error) {
	return gitLinesEnv(ctx, dir, nil, args...)
}

// gitLinesEnv runs one git command like gitLines, with extra environment
// entries on top of the process environment.
func gitLinesEnv(ctx context.Context, dir string, env []string, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=false", "-C", dir}, args...)...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// snapshotTree returns a tree hash for the current working tree, ignored files
// excluded. It works through a temporary index, so the user's real index and
// HEAD never change.
func snapshotTree(ctx context.Context, dir string) (string, error) {
	idx, err := gitLines(ctx, dir, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if len(idx) == 0 {
		return "", errors.New("git rev-parse --git-path index printed nothing")
	}
	realIndex := idx[0]
	if !filepath.IsAbs(realIndex) {
		realIndex = filepath.Join(dir, realIndex)
	}
	tmp, err := os.MkdirTemp("", "harness-bridge-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	tempIndex := filepath.Join(tmp, "index")
	// Copy the real index so git can reuse its stat cache. A missing index is
	// left missing: git treats it as empty and rejects a zero-byte file.
	if data, err := os.ReadFile(realIndex); err == nil {
		if err := os.WriteFile(tempIndex, data, 0o600); err != nil {
			return "", err
		}
	}
	env := []string{"GIT_INDEX_FILE=" + tempIndex}
	if _, err := gitLinesEnv(ctx, dir, env, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := gitLinesEnv(ctx, dir, env, "write-tree")
	if err != nil {
		return "", err
	}
	if len(tree) == 0 {
		return "", errors.New("git write-tree printed nothing")
	}
	return tree[0], nil
}

func gitProblem(err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "git is not installed"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n"); line != "" {
			return strings.TrimPrefix(line, "fatal: ")
		}
	}
	return err.Error()
}
