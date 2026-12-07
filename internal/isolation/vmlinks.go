package isolation

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	// A job VM attaches its host link a moment after the container CLI starts.
	// Link resolution is retried for this long before the VM is given up on.
	linkResolveTimeout = 30 * time.Second
	linkResolveEvery   = 250 * time.Millisecond
	// The change notification for a stopped VM's link can arrive after the VM
	// is confirmed gone, so its links stay known for a short while.
	retiredLinkTTL = 10 * time.Second
)

// vmLinks records the host interfaces MMC's own job VMs attach, so that their
// starting and stopping is not mistaken for an external network change.
// Links are only ever learned from the container runtime's own inventory
// (the same MAC-to-interface proof used for the probe VMs); an interface that
// cannot be tied to a tracked VM stays foreign and invalidates the pass.
type vmLinks struct {
	mu       sync.Mutex
	vms      map[string]*trackedVM
	retired  map[string]time.Time
	gateways map[string]bool // the runtime's network gateways, see runtimeGateways
}

type trackedVM struct {
	links    map[string]bool
	resolved bool
	cancel   context.CancelFunc
}

// Track starts attributing the host links of the named job VM. Call it right
// after the VM's container CLI was started; pair it with Untrack.
func (m *Monitor) Track(ctx context.Context, name string) {
	m.vmlinks.track(ctx, name, func(ctx context.Context) (map[string]bool, error) {
		return probeLinks(ctx, []string{name})
	})
}

// Untrack ends attribution after the VM is confirmed absent. Its links remain
// owned briefly, to cover notifications that are still in flight.
func (m *Monitor) Untrack(name string) { m.vmlinks.untrack(name) }

func (v *vmLinks) track(ctx context.Context, name string, resolve func(context.Context) (map[string]bool, error)) {
	ctx, cancel := context.WithTimeout(ctx, linkResolveTimeout)
	v.mu.Lock()
	if v.vms == nil {
		v.vms = map[string]*trackedVM{}
	}
	if old := v.vms[name]; old != nil {
		old.cancel()
	}
	vm := &trackedVM{cancel: cancel}
	v.vms[name] = vm
	v.mu.Unlock()
	go func() {
		defer cancel()
		for {
			links, err := resolve(ctx)
			v.mu.Lock()
			if v.vms[name] != vm {
				v.mu.Unlock()
				return
			}
			if err == nil {
				vm.links, vm.resolved = links, true
				v.mu.Unlock()
				return
			}
			if ctx.Err() != nil {
				// Unattributable: stop deferring, so its events invalidate.
				vm.resolved = true
				v.mu.Unlock()
				slog.Warn("could not attribute a job VM's network links, its changes will pause starts")
				return
			}
			v.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(linkResolveEvery):
			}
		}
	}()
}

func (v *vmLinks) untrack(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	vm := v.vms[name]
	if vm == nil {
		return
	}
	vm.cancel()
	delete(v.vms, name)
	if v.retired == nil {
		v.retired = map[string]time.Time{}
	}
	for link := range vm.links {
		v.retired[link] = time.Now().Add(retiredLinkTTL)
	}
}

// owned returns the links of tracked and recently retired job VMs, and
// whether any tracked VM is still waiting for its links to be resolved.
func (v *vmLinks) owned(base map[string]bool) (map[string]bool, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]bool, len(base))
	for k := range base {
		out[k] = true
	}
	now := time.Now()
	for link, until := range v.retired {
		if now.After(until) {
			delete(v.retired, link)
			continue
		}
		out[link] = true
	}
	pending := false
	for _, vm := range v.vms {
		if !vm.resolved {
			pending = true
		}
		for link := range vm.links {
			out[link] = true
		}
	}
	return out, pending
}

func (v *vmLinks) setGateways(gateways map[string]bool) {
	v.mu.Lock()
	v.gateways = gateways
	v.mu.Unlock()
}

// ownedWithBridges is owned plus the host bridges that carry the container
// runtime's own networks, proven by their gateway addresses.
func (v *vmLinks) ownedWithBridges(base map[string]bool) (map[string]bool, bool) {
	v.mu.Lock()
	gateways := v.gateways
	v.mu.Unlock()
	v.remember(runtimeBridges(gateways))
	return v.owned(base)
}

// remember keeps names owned for the retirement window, so notifications that
// trail a runtime bridge's removal are still attributed.
func (v *vmLinks) remember(names map[string]bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.retired == nil {
		v.retired = map[string]time.Time{}
	}
	for name := range names {
		v.retired[name] = time.Now().Add(retiredLinkTTL)
	}
}

// settle decides whether a classified batch invalidates the pass. Interfaces
// that appeared or disappeared and are not (yet) owned are held as suspects
// while a job VM is still resolving its links; once nothing is pending, any
// suspect that is still not owned invalidates.
func settle(hard bool, delta, suspects, owned map[string]bool, pending bool) (bool, map[string]bool) {
	if hard {
		return true, nil
	}
	next := map[string]bool{}
	for name := range suspects {
		if !owned[name] {
			next[name] = true
		}
	}
	for name := range delta {
		if !owned[name] {
			next[name] = true
		}
	}
	if len(next) == 0 {
		return false, nil
	}
	if pending {
		return false, next
	}
	return true, nil
}
