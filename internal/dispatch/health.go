package dispatch

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alexcatdad/my-mac-ci/internal/isolation"
	"github.com/alexcatdad/my-mac-ci/internal/runnerimage"
	"github.com/alexcatdad/my-mac-ci/internal/scheduler"
	"github.com/alexcatdad/my-mac-ci/internal/version"
)

// Health gives the supervising app a view of the current dispatch session.
type Health struct {
	store              string
	configMu           sync.Mutex
	configChecked      time.Time
	configErr          string
	controller         atomic.Pointer[Controller]
	quitMu             sync.Mutex
	draining, stopping bool
}
type sessionKey struct{}

func WithHealth(ctx context.Context, h *Health) context.Context {
	return context.WithValue(ctx, sessionKey{}, h)
}

func (h *Health) Controller() *Controller {
	if h == nil {
		return nil
	}
	return h.controller.Load()
}

type Snapshot struct {
	Version string `json:"version"`
	// ConfigCheckedAt is when the helper last tried to apply the configuration
	// (unix milliseconds); ConfigError is non-empty when that attempt failed.
	ConfigCheckedAt int64           `json:"configCheckedAt"`
	ConfigError     string          `json:"configError,omitempty"`
	Labels          []LabelHealth   `json:"labels"`
	Jobs            []JobHealth     `json:"jobs"`
	Cap             CapHealth       `json:"cap"`
	Isolation       IsolationHealth `json:"isolation"`
}

// CapHealth is the global limit and what the active runners reserve of it.
type CapHealth struct {
	CPUs            int   `json:"cpus"`
	MemoryBytes     int64 `json:"memoryBytes"`
	UsedCPUs        int   `json:"usedCpus"`
	UsedMemoryBytes int64 `json:"usedMemoryBytes"`
}

// JobHealth describes one active runner. Workflow and Job are empty until
// GitHub reports the job as started.
type JobHealth struct {
	Runner      string `json:"runner"`
	Repo        string `json:"repo"`
	Label       string `json:"label"`
	State       string `json:"state"` // "starting" or "running"
	Workflow    string `json:"workflow,omitempty"`
	Job         string `json:"job,omitempty"`
	Event       string `json:"event,omitempty"`
	StartedAt   int64  `json:"startedAt"`
	CPUs        int    `json:"cpus"`
	MemoryBytes int64  `json:"memoryBytes"`
	Recovered   bool   `json:"recovered,omitempty"`
}

type LabelHealth struct {
	Repo             string `json:"repo"`
	Label            string `json:"label"`
	Digest           string `json:"digest"`
	Starting         int    `json:"starting"`
	Running          int    `json:"running"`
	Queued           int    `json:"queued"`
	Enabled          bool   `json:"enabled"`
	CPUs             int    `json:"cpus"`
	MemoryBytes      int64  `json:"memoryBytes"`
	Max              int    `json:"max,omitempty"`
	LastContact      int64  `json:"lastContact"`
	Stale            bool   `json:"stale"`
	ImageUnavailable bool   `json:"imageUnavailable"`
	StartFailed      bool   `json:"startFailed"`
	SessionConflict  bool   `json:"sessionConflict"`
	ListenerFailure  bool   `json:"listenerFailure"`
	VersionBehind    *bool  `json:"versionBehind,omitempty"`
}

type IsolationHealth struct {
	LastStatus isolation.Status        `json:"lastStatus,omitempty"`
	Status     isolation.Status        `json:"status"`
	CheckedAt  int64                   `json:"checkedAt"`
	Targets    []isolation.CheckResult `json:"targets"`
}

func (h *Health) Snapshot() *Snapshot {
	c := h.Controller()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	h.configMu.Lock()
	checked, configErr := h.configChecked, h.configErr
	h.configMu.Unlock()
	s := &Snapshot{ConfigCheckedAt: checked.UnixMilli(), ConfigError: configErr, Version: version.String(), Labels: make([]LabelHealth, 0, len(c.labels)), Jobs: []JobHealth{}, Cap: CapHealth{CPUs: c.cap.CPUs, MemoryBytes: c.cap.Memory}, Isolation: IsolationHealth{Status: c.status, Targets: []isolation.CheckResult{}}}
	if s.Isolation.Status == "" {
		s.Isolation.Status = isolation.Inconclusive
	}
	if c.report != nil {
		report, checked := c.report()
		s.Isolation.CheckedAt = checked
		s.Isolation.LastStatus = report.Status
		s.Isolation.Targets = append(s.Isolation.Targets, report.Checks...)
	}
	type counts struct{ starting, running int }
	active := make(map[scheduler.Key]counts)
	for name, r := range c.runners {
		n := active[r.key]
		state := "starting"
		if r.working {
			n.running++
			state = "running"
		} else {
			n.starting++
		}
		active[r.key] = n
		started := r.created
		if !r.job.StartedAt.IsZero() {
			started = r.job.StartedAt
		}
		s.Cap.UsedCPUs += r.job.CPUs
		s.Cap.UsedMemoryBytes += r.job.MemoryBytes
		s.Jobs = append(s.Jobs, JobHealth{Runner: name, Repo: r.key.Repo, Label: r.key.Label, State: state, Workflow: r.job.Workflow,
			Job: r.job.Job, Event: r.job.Event, StartedAt: started.Unix(), CPUs: r.job.CPUs, MemoryBytes: r.job.MemoryBytes, Recovered: r.recovered})
	}
	for key, l := range c.labels {
		_, digest, _ := strings.Cut(l.Image, "@")
		row := LabelHealth{Repo: key.Repo, Label: key.Label, Digest: digest, Starting: active[key].starting, Running: active[key].running,
			Queued: max(0, l.assigned-active[key].starting-active[key].running), Enabled: !c.disabled[key],
			CPUs: l.CPUs, MemoryBytes: l.Memory, Max: l.Max,
			ImageUnavailable: l.imageUnavailable, StartFailed: l.startFailed, SessionConflict: l.conflict, ListenerFailure: l.listenerFailure, VersionBehind: l.versionBehind}
		since := l.lastContact
		if since.IsZero() {
			since = l.created
		} else {
			row.LastContact = since.Unix()
		}
		row.Stale = now.Sub(since) >= 5*time.Minute
		s.Labels = append(s.Labels, row)
	}
	slices.SortFunc(s.Jobs, func(a, b JobHealth) int {
		return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.Runner, b.Runner))
	})
	slices.SortFunc(s.Labels, func(a, b LabelHealth) int { return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Label, b.Label)) })
	return s
}

func (c *Controller) refreshVersions(ctx context.Context) {
	for ctx.Err() == nil {
		c.mu.Lock()
		refs := make([]string, 0, len(c.labels))
		for _, l := range c.labels {
			refs = append(refs, l.Image)
		}
		c.mu.Unlock()
		status := runnerimage.Check(ctx, refs)
		c.mu.Lock()
		for _, l := range c.labels {
			if v, ok := status[l.Image]; ok && v.Latest != "" && v.Version != "" {
				l.versionBehind = new(v.Outdated)
			}
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		case <-c.imagesChanged:
		}
	}
}

// SetLabelEnabled switches new runner starts for one label. The choice is
// remembered across helper restarts when the Health has a store.
func (h *Health) SetLabelEnabled(repo, label string, enabled bool) error {
	c := h.Controller()
	if c == nil {
		return errReload
	}
	return c.SetLabelEnabled(scheduler.Key{Repo: repo, Label: label}, enabled)
}

// NoteConfig records an attempt to apply the configuration file. An empty
// message means it was applied.
func (h *Health) NoteConfig(failure string) {
	h.configMu.Lock()
	defer h.configMu.Unlock()
	h.configChecked, h.configErr = time.Now(), failure
}
