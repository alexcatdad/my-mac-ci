package dispatch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alexcatdad/my-mac-ci/internal/config"
	"github.com/alexcatdad/my-mac-ci/internal/github"
	"github.com/alexcatdad/my-mac-ci/internal/isolation"
	"github.com/alexcatdad/my-mac-ci/internal/scheduler"
)

func TestSnapshotShowsJobsQueueCapAndSizing(t *testing.T) {
	cfg := dispatchConfig()
	label := cfg.Repos[labelKey.Repo][labelKey.Label]
	label.Max = 3
	cfg.Repos[labelKey.Repo][labelKey.Label] = label
	cfg.Cap = config.Resources{CPUs: 4, Memory: 4 << 30}
	c := New(cfg, nil)
	assigned := time.Now().Add(-90 * time.Second)
	c.runners["mmc-a"] = &runner{key: labelKey, created: time.Now(), job: allocation(labelKey, label.Resources, "")}
	c.runners["mmc-b"] = &runner{key: labelKey, created: time.Now().Add(-time.Second), job: allocation(labelKey, label.Resources, "")}
	c.Update(labelKey, github.Update{
		Assigned: new(3), JIT: func(context.Context, string) (string, error) { return "", nil },
		Started: []github.Job{{Runner: "mmc-a", Workflow: ".github/workflows/ci.yml", Display: "test", Event: "pull_request", AssignedAt: assigned}},
	})
	h := new(Health)
	h.controller.Store(c)
	s := h.Snapshot()
	if len(s.Jobs) != 2 {
		t.Fatalf("jobs = %+v", s.Jobs)
	}
	var running, starting JobHealth
	for _, j := range s.Jobs {
		if j.State == "running" {
			running = j
		} else {
			starting = j
		}
	}
	if running.Runner != "mmc-a" || running.Workflow != ".github/workflows/ci.yml" || running.Job != "test" || running.Event != "pull_request" ||
		running.StartedAt != assigned.Unix() || starting.Runner != "mmc-b" || starting.Workflow != "" {
		t.Fatalf("incorrect job rows: %+v", s.Jobs)
	}
	row := s.Labels[0]
	if row.Queued != 1 || !row.Enabled || row.CPUs != 1 || row.MemoryBytes != 1<<30 || row.Max != 3 {
		t.Fatalf("incorrect label row: %+v", row)
	}
	if s.Cap.CPUs != 4 || s.Cap.UsedCPUs != 2 || s.Cap.UsedMemoryBytes != 2<<30 {
		t.Fatalf("incorrect cap: %+v", s.Cap)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), cfg.Registry) {
		t.Fatal("registry escaped through the snapshot")
	}
}

func TestDisabledLabelStartsNothingAndIsRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disabled-labels.json")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var starts atomic.Int32
		c := New(dispatchConfig(), func(_ context.Context, _ string, _ scheduler.Key, _ string, _ config.Resources, _ string, authorize func(func() error) error) (<-chan error, error) {
			if err := authorize(func() error { starts.Add(1); return nil }); err != nil {
				return nil, err
			}
			return make(chan error), nil
		})
		h := NewHealth(path)
		h.attach(c)
		if err := h.SetLabelEnabled(labelKey.Repo, labelKey.Label, false); err != nil {
			t.Fatal(err)
		}
		c.SetIsolation(isolation.Pass)
		c.Update(labelKey, github.Update{Assigned: new(1), JIT: func(context.Context, string) (string, error) { return "test", nil }})
		go c.Run(ctx)
		synctest.Wait()
		if starts.Load() != 0 || h.Snapshot().Labels[0].Enabled || h.Snapshot().Labels[0].Queued != 1 {
			t.Fatal("a switched-off label started a runner or hid its queue")
		}
		if err := h.SetLabelEnabled(labelKey.Repo, labelKey.Label, true); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if starts.Load() != 1 || !h.Snapshot().Labels[0].Enabled {
			t.Fatal("switching the label back on did not start the queued job")
		}
		if err := h.SetLabelEnabled("other/repo", "none", false); err == nil {
			t.Fatal("unknown label accepted")
		}
	})

	// The off state survives a helper restart, and the file is private.
	if err := saveDisabled(path, []scheduler.Key{labelKey}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("label switch file is not private")
	}
	c := New(dispatchConfig(), nil)
	h := NewHealth(path)
	h.attach(c)
	if h.Snapshot().Labels[0].Enabled {
		t.Fatal("saved off state was not restored")
	}
}
