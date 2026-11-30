package job

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"multiharness-core/internal/agent"
	"multiharness-core/internal/jsonfile"
)

// writeJob builds one job folder by hand under Root().
func writeJob(t *testing.T, id string, req agent.Request, status, result *agent.Report) {
	t.Helper()
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := jsonfile.Write(filepath.Join(dir, requestFile), req); err != nil {
		t.Fatal(err)
	}
	if status != nil {
		if err := jsonfile.Write(filepath.Join(dir, StatusFile), status); err != nil {
			t.Fatal(err)
		}
	}
	if result != nil {
		if err := jsonfile.Write(filepath.Join(dir, ResultFile), result); err != nil {
			t.Fatal(err)
		}
	}
}

func TestListNewestFirstAndTheTaskLine(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	dir, now := t.TempDir(), time.Now()
	writeJob(t, "20261130-010101-aaaaaa", agent.Request{Harness: "codex", Dir: dir, Prompt: "old work"}, nil,
		&agent.Report{Status: agent.StatusCompleted, StartedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour)})
	writeJob(t, "20261130-020202-bbbbbb", agent.Request{Harness: "codex", Dir: dir, Prompt: "\n\n  add hello  \nsecond line"}, nil,
		&agent.Report{Status: agent.StatusCompleted, StartedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour)})
	writeJob(t, "20261130-030303-cccccc", agent.Request{Harness: "codex", Dir: dir, Prompt: "new work"}, nil,
		&agent.Report{Status: agent.StatusCompleted, StartedAt: now.Add(-time.Hour), UpdatedAt: now})
	list, err := List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("listed %d jobs: %+v", len(list), list)
	}
	for i, want := range []string{"20261130-030303-cccccc", "20261130-020202-bbbbbb", "20261130-010101-aaaaaa"} {
		if list[i].Job != want {
			t.Fatalf("entry %d is %s, want %s: %+v", i, list[i].Job, want, list)
		}
	}
	if list[1].Task != "add hello" {
		t.Fatalf("task %q, want the first non-empty line", list[1].Task)
	}
}

func TestListPrefersTheResult(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	now := time.Now()
	writeJob(t, "20261130-010101-aaaaaa", agent.Request{Harness: "codex", Dir: t.TempDir(), Prompt: "x"},
		&agent.Report{Status: agent.StatusRunning, StartedAt: now.Add(-time.Minute), UpdatedAt: now},
		&agent.Report{Status: agent.StatusCompleted, SessionID: "s-1", StartedAt: now.Add(-time.Minute), UpdatedAt: now})
	list, err := List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Status != agent.StatusCompleted || list[0].SessionID != "s-1" {
		t.Fatalf("list %+v", list)
	}
}

func TestListShowsADeadRunnerAsLost(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	now := time.Now()
	writeJob(t, "20261130-010101-aaaaaa", agent.Request{Harness: "codex", Dir: t.TempDir(), Prompt: "x"}, &agent.Report{
		Status: agent.StatusRunning, StartedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)}, nil)
	writeJob(t, "20261130-020202-bbbbbb", agent.Request{Harness: "codex", Dir: t.TempDir(), Prompt: "y"}, &agent.Report{
		Status: agent.StatusRunning, StartedAt: now.Add(-time.Minute), UpdatedAt: now}, nil)
	list, err := List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list %+v", list)
	}
	if list[0].Status != agent.StatusRunning {
		t.Fatalf("the job updated now shows %q: %+v", list[0].Status, list[0])
	}
	if list[1].Status != agent.StatusLost || !strings.Contains(list[1].Error, workerLogFile) {
		t.Fatalf("the stale job shows %+v", list[1])
	}
}

func TestListFiltersByDirAndStatus(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	dirA, dirB, now := t.TempDir(), t.TempDir(), time.Now()
	writeJob(t, "20261130-010101-aaaaaa", agent.Request{Harness: "codex", Dir: dirA, Prompt: "a"}, nil,
		&agent.Report{Status: agent.StatusCompleted, StartedAt: now, UpdatedAt: now})
	writeJob(t, "20261130-020202-bbbbbb", agent.Request{Harness: "codex", Dir: dirB, Prompt: "b"}, nil,
		&agent.Report{Status: agent.StatusFailed, StartedAt: now, UpdatedAt: now})
	for _, tc := range []struct {
		opts ListOptions
		want string
	}{{ListOptions{Dir: dirA}, "20261130-010101-aaaaaa"}, {ListOptions{Dir: dirB}, "20261130-020202-bbbbbb"},
		{ListOptions{Status: agent.StatusFailed}, "20261130-020202-bbbbbb"}} {
		list, err := List(tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Job != tc.want {
			t.Fatalf("%+v listed %+v", tc.opts, list)
		}
	}
	list, err := List(ListOptions{Status: agent.StatusCancelled})
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("a status nothing matches: %+v, %v", list, err)
	}
}

func TestListLimit(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	dir, now := t.TempDir(), time.Now()
	for _, id := range []string{"20261130-010101-aaaaaa", "20261130-020202-bbbbbb"} {
		writeJob(t, id, agent.Request{Harness: "codex", Dir: dir, Prompt: "x"}, nil,
			&agent.Report{Status: agent.StatusCompleted, StartedAt: now, UpdatedAt: now})
	}
	list, err := List(ListOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Job != "20261130-020202-bbbbbb" {
		t.Fatalf("limit 1: %+v", list)
	}
	// A limit below 1 means the default of 20: the same jobs as limit 0.
	zero, err := List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	negative, err := List(ListOptions{Limit: -1})
	if err != nil {
		t.Fatal(err)
	}
	if len(zero) != 2 || len(negative) != 2 || negative[0].Job != zero[0].Job || negative[1].Job != zero[1].Job {
		t.Fatalf("limit 0: %+v\nlimit -1: %+v", zero, negative)
	}
}

func TestListEmptyRoot(t *testing.T) {
	t.Setenv("HARNESS_BRIDGE_HOME", t.TempDir())
	list, err := List(ListOptions{})
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("a missing jobs root: %+v, %v", list, err)
	}
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	list, err = List(ListOptions{})
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("an empty jobs root: %+v, %v", list, err)
	}
}
