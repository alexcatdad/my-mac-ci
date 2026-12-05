package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexcatdad/my-mac-ci/internal/dispatch"
)

func serveSnapshot(t *testing.T, reply any) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mmc-status-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "helper.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 16)
			n, _ := conn.Read(buf)
			if string(buf[:n]) == "snapshot\n" {
				_ = json.NewEncoder(conn).Encode(reply)
			}
			_ = conn.Close()
		}
	}()
	return path
}

func TestStatusPrintsCapLabelsAndJobs(t *testing.T) {
	now := time.Unix(1_700_000_600, 0)
	snap := dispatch.Snapshot{
		Version:   "2026.12.05.0",
		Cap:       dispatch.CapHealth{CPUs: 12, MemoryBytes: 18 << 30, UsedCPUs: 4, UsedMemoryBytes: 6 << 30},
		Isolation: dispatch.IsolationHealth{Status: "pass", LastStatus: "pass", CheckedAt: now.Unix() - 120},
		Labels: []dispatch.LabelHealth{
			{Repo: "example/project", Label: "homelab-ci", Enabled: false, Running: 2, Queued: 1, CPUs: 2, MemoryBytes: 3 << 30, Max: 3, LastContact: now.Unix() - 5},
		},
		Jobs: []dispatch.JobHealth{
			{Runner: "mmc-aaa", Repo: "example/project", Label: "homelab-ci", State: "running", Workflow: ".github/workflows/ci.yml", Job: "test", Event: "pull_request", StartedAt: now.Unix() - 252},
			{Runner: "mmc-bbb", Repo: "example/project", Label: "homelab-ci", State: "starting", StartedAt: now.Unix() - 3},
		},
	}
	socket := serveSnapshot(t, map[string]any{"state": "dispatching", "health": snap})
	var out bytes.Buffer
	if err := status(context.Background(), []string{"-socket", socket}, &out, now); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"2026.12.05.0", "12 CPU / 18.0 GB, in use 4 CPU / 6.0 GB", "pass, checked 2m0s ago", "OFF", "2 CPU / 3.0 GB, max 3",
		"mmc-aaa", "4m12s", "ci.yml · test (pull_request)", "waiting for GitHub to assign a job"} {
		if !strings.Contains(got, want) {
			t.Errorf("status output missing %q:\n%s", want, got)
		}
	}
	out.Reset()
	if err := status(context.Background(), []string{"-socket", socket, "-json"}, &out, now); err != nil || !strings.Contains(out.String(), `"runner": "mmc-aaa"`) {
		t.Fatalf("json output: %v\n%s", err, out.String())
	}
}

func TestStatusExplainsWhyThereIsNothingToShow(t *testing.T) {
	err := status(context.Background(), []string{"-socket", "/tmp/mmc-no-such.sock"}, &bytes.Buffer{}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("missing socket: %v", err)
	}
	socket := serveSnapshot(t, map[string]string{"state": "awaiting_credentials"})
	err = status(context.Background(), []string{"-socket", socket}, &bytes.Buffer{}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "awaiting_credentials") {
		t.Fatalf("no health: %v", err)
	}
	if status(context.Background(), []string{"extra"}, &bytes.Buffer{}, time.Now()) == nil {
		t.Fatal("accepted a stray argument")
	}
}

func TestVersionFlag(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, &out); err != nil || !strings.HasPrefix(out.String(), "mmc ") {
		t.Fatalf("version output %q, %v", out.String(), err)
	}
}

func validConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"registry":"registry.invalid/ci","cap":{"cpus":4,"memory":"8g"},
"isolation":{"image":"probe@sha256:` + strings.Repeat("a", 64) + `","hostLAN":"192.168.1.2","tailnetResolver":"100.100.100.100","probeBinary":"/x"},
"repos":{"example/project":{"linux":{"image":"runner@sha256:` + strings.Repeat("b", 64) + `","cpus":2,"memory":"3g"}}}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReloadWaitsForTheHelperToApplyTheEdit(t *testing.T) {
	cfg := validConfig(t)
	info, _ := os.Stat(cfg)
	socket := serveSnapshot(t, map[string]any{"state": "dispatching", "health": dispatch.Snapshot{ConfigCheckedAt: info.ModTime().UnixMilli() + 5}})
	var out bytes.Buffer
	if err := reload(context.Background(), []string{"-socket", socket, "-config", cfg}, &out, time.Second); err != nil || !strings.Contains(out.String(), "applied") {
		t.Fatalf("applied config: %v %q", err, out.String())
	}
	socket = serveSnapshot(t, map[string]any{"state": "dispatching", "health": dispatch.Snapshot{ConfigCheckedAt: info.ModTime().UnixMilli() + 5, ConfigError: "The helper could not apply the configuration."}})
	if err := reload(context.Background(), []string{"-socket", socket, "-config", cfg}, &out, time.Second); err == nil || !strings.Contains(err.Error(), "could not apply") {
		t.Fatalf("helper refusal: %v", err)
	}
	socket = serveSnapshot(t, map[string]any{"state": "dispatching", "health": dispatch.Snapshot{ConfigCheckedAt: 1}})
	if err := reload(context.Background(), []string{"-socket", socket, "-config", cfg}, &out, 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "not picked up") {
		t.Fatalf("helper that never applied: %v", err)
	}
}

func TestReloadRefusesAnInvalidFileBeforeAskingTheHelper(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(bad, []byte("{nope"), 0600); err != nil {
		t.Fatal(err)
	}
	err := reload(context.Background(), []string{"-socket", "/tmp/mmc-none.sock", "-config", bad}, &bytes.Buffer{}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("invalid config: %v", err)
	}
}
