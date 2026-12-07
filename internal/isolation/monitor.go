package isolation

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

const (
	// A pass is valid for passLifetime. Its scheduled refresh starts earlier,
	// so a quiet host re-verifies in the background without pausing launches.
	passLifetime = time.Hour
	refreshAfter = 50 * time.Minute
)

var errHostEvents = errors.New("isolation monitor cannot observe host network or wake changes")

type Monitor struct {
	options  Options
	recheck  chan struct{}
	revision uint64

	mu         sync.Mutex
	changed    func() (bool, error)
	ctx        context.Context
	expires    time.Time
	refreshAt  time.Time
	passed     bool
	lastReport Report
	checkedAt  int64

	vmlinks vmLinks
}

func NewMonitor(options Options) *Monitor {
	return &Monitor{options: options, recheck: make(chan struct{}, 1)}
}

// Current rechecks the host's change indicators at the launch boundary. This
// also catches changes before the monitor's idle ticker has delivered them.
func (m *Monitor) Current() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.passed || m.ctx.Err() != nil {
		return false
	}
	changed, err := m.changed()
	if changed || err != nil || !time.Now().Before(m.expires) {
		slog.Info("isolation pass invalidated at launch", "host_changed", changed, "observer_error", err != nil)
		m.passed = false
		select {
		case m.recheck <- struct{}{}:
		default:
		}
	}
	return m.passed
}

// Run owns host monitoring until cancellation. Only the real behavioural
// check can publish a pass. Callbacks run serially, outside the monitor lock.
func (m *Monitor) Run(ctx context.Context, publish func(Status)) error {
	m.mu.Lock()
	if m.ctx != nil {
		m.mu.Unlock()
		return errors.New("isolation monitor already started")
	}
	m.ctx = ctx
	m.mu.Unlock()
	for ctx.Err() == nil {
		events, closeSource, err := observeHost()
		if err != nil {
			publish(Inconclusive)
		} else {
			var teardown map[string]bool
			var invalid bool
			changed := func() (bool, error) {
				owned, pending := m.vmlinks.ownedWithBridges(teardown)
				dirty, err := events(owned, pending)
				dirty = dirty || invalid
				invalid = false
				teardown = nil
				return dirty, err
			}
			err = m.run(ctx, publish, changed, func(ctx context.Context) Status {
				m.mu.Lock()
				options, revision := m.options, m.revision
				m.mu.Unlock()
				if gateways, err := runtimeGateways(ctx); err == nil {
					m.vmlinks.setGateways(gateways)
				}
				report := check(ctx, options, func(ctx context.Context, names []string) {
					var allowed map[string]bool
					if names != nil {
						var err error
						allowed, err = probeLinks(ctx, names)
						if err != nil {
							invalid = true
						}
						teardown = allowed
					}
					// The scan between these two checkpoints has no VM lifecycle
					// operations. Every network change in that interval is external.
					owned, pending := m.vmlinks.ownedWithBridges(allowed)
					dirty, err := events(owned, pending)
					invalid = invalid || dirty || err != nil
				})
				m.mu.Lock()
				if revision == m.revision {
					m.lastReport, m.checkedAt = report, time.Now().Unix()
				}
				m.mu.Unlock()
				logReport(report)
				return report.Status
			})
			closeSource()
			if !errors.Is(err, errHostEvents) {
				return err
			}
		}
		// A host observer outage suspends starts while active jobs finish.
		// A replacement observer always starts with a new behavioural check.
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
	return ctx.Err()
}

func (m *Monitor) run(ctx context.Context, publish func(Status), changed func() (bool, error), check func(context.Context) Status) error {
	m.mu.Lock()
	m.ctx, m.changed = ctx, changed
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.passed = false
		m.mu.Unlock()
		publish(Inconclusive)
	}()

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	reason, refresh := "startup", false
	for ctx.Err() == nil {
		var again bool
		var err error
		m.mu.Lock()
		if refresh {
			// Keep the current pass while it is re-verified, unless the host
			// changed since the last tick: then this is a full re-check.
			dirty, err := changed()
			if err != nil {
				m.mu.Unlock()
				return errHostEvents
			}
			if dirty {
				refresh, reason = false, "host network change"
			}
		}
		if !refresh {
			m.passed = false
			select {
			case <-m.recheck:
			default:
			}
			_, err = changed() // consume changes which this probe is about to test
			revision := m.revision
			m.expires = time.Now().Add(passLifetime)
			m.mu.Unlock()
			publish(Inconclusive)
			if err != nil {
				return errHostEvents
			}
			slog.Info("isolation re-check started, new runner starts paused", "reason", reason)
			again, err = m.cycle(ctx, publish, changed, check, revision)
		} else {
			revision := m.revision
			m.mu.Unlock()
			slog.Info("isolation scheduled refresh started, launches continue on the current pass")
			again, err = m.cycle(ctx, publish, changed, check, revision)
		}
		if err != nil {
			return err
		}
		if again {
			reason, refresh = "host changed during the check", false
			continue
		}

		reason, refresh = m.wait(ctx, changed, tick)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reason == "" {
			return errHostEvents
		}
	}
	return ctx.Err()
}

// cycle runs one behavioural check and publishes its result. It reports
// again when the host changed during the check and the result is stale, and
// a non-nil error when the monitor must restart its host observer.
func (m *Monitor) cycle(ctx context.Context, publish func(Status), changed func() (bool, error), check func(context.Context) Status, revision uint64) (again bool, err error) {
	result := check(ctx)
	m.mu.Lock()
	stale, err := changed()
	reconfigured := revision != m.revision
	stale = stale || reconfigured
	m.passed = result == Pass && !stale && err == nil && ctx.Err() == nil
	if m.passed {
		now := time.Now()
		m.expires, m.refreshAt = now.Add(passLifetime), now.Add(refreshAfter)
	}
	m.mu.Unlock()

	if result == Fail && !reconfigured {
		publish(Fail)
	}
	if err != nil {
		return false, errHostEvents
	}
	if ctx.Err() != nil {
		return false, nil
	}
	if stale {
		return true, nil
	}
	if result != Fail {
		publish(result)
	}
	return false, nil
}

// wait blocks until the next check is due. It returns why, and whether the
// next check may keep the current pass (a scheduled refresh). An empty reason
// means the host observer failed.
func (m *Monitor) wait(ctx context.Context, changed func() (bool, error), tick *time.Ticker) (string, bool) {
	for {
		select {
		case <-ctx.Done():
			return "shutdown", false
		case <-m.recheck:
			return "re-check requested", false
		case <-tick.C:
			m.mu.Lock()
			dirty, err := changed()
			now := time.Now()
			hard := !now.Before(m.expires)
			soft := m.passed && !now.Before(m.refreshAt)
			if dirty || err != nil || hard {
				m.passed = false
			}
			m.mu.Unlock()
			switch {
			case err != nil:
				return "", false
			case dirty:
				return "host network change", false
			case hard:
				return "pass expired", false
			case soft:
				return "scheduled refresh", true
			}
		}
	}
}

// LastReport exposes only the fixed probe target names and classifications.
// Reports become immutable when the probe finishes.
func (m *Monitor) LastReport() (Report, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastReport, m.checkedAt
}

// Reconfigure invalidates the previous result before another launch can pass.
func (m *Monitor) Reconfigure(o Options) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.options = o
	m.revision++
	m.passed = false
	select {
	case m.recheck <- struct{}{}:
	default:
	}
}

// logReport records only the fixed target names and classifications, so the
// reason for a paused state survives in the log.
func logReport(r Report) {
	attrs := []any{"status", string(r.Status)}
	for _, c := range r.Checks {
		if c.Status != Pass {
			attrs = append(attrs, c.Name, string(c.Status))
		}
	}
	slog.Info("isolation check finished", attrs...)
}
