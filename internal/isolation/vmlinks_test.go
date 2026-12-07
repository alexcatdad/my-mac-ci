package isolation

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

const ifacePrefix = "State:/Network/Interface"

func TestLinkQualityAloneIsNotAChange(t *testing.T) {
	same := map[string]int{"en1": 7}
	if hard, delta, _ := classifyChanges([]string{ifacePrefix + "/en1/LinkQuality"}, same, same, nil); hard || len(delta) != 0 {
		t.Fatalf("link quality reading misclassified: hard=%v delta=%v", hard, delta)
	}
	for _, k := range []string{ifacePrefix + "/en1/Link", ifacePrefix + "/en1/IPv4", "State:/Network/Global/IPv4"} {
		if hard, _, _ := classifyChanges([]string{ifacePrefix + "/en1/LinkQuality", k}, same, same, nil); !hard {
			t.Fatalf("%s next to a link quality reading must still be a hard change", k)
		}
	}
}

func TestClassifyChangesSeparatesHardFromInterfaceDelta(t *testing.T) {
	before := map[string]int{"en0": 1}
	after := map[string]int{"en0": 1, "vmenet9": 5}
	keys := []string{ifacePrefix, ifacePrefix + "/vmenet9/Link"}
	if hard, delta, _ := classifyChanges(keys, before, after, nil); hard || !delta["vmenet9"] || len(delta) != 1 {
		t.Fatalf("interface attach misclassified: hard=%v delta=%v", hard, delta)
	}
	for _, k := range []string{ifacePrefix + "/en0/Link", "State:/Network/Global/IPv4", "Setup:/Network/Service/x"} {
		hard, _, culprit := classifyChanges(append(keys, k), before, after, nil)
		if !hard || culprit != k {
			t.Fatalf("%s must be a hard change, got hard=%v culprit=%q", k, hard, culprit)
		}
	}
	if hard, _, _ := classifyChanges(keys, before, map[string]int{"en0": 2, "vmenet9": 5}, nil); !hard {
		t.Fatal("renumbered existing interface must be a hard change")
	}
}

// The batches below are the ones the helper log recorded on 2026-12-07 while
// MMC's own probe and job VMs attached to bridges that already existed.
func TestOwnedExistingInterfacesAreAttributable(t *testing.T) {
	bridges := map[string]int{"en1": 7, "bridge100": 20, "bridge101": 21}
	owned := set("bridge100", "bridge101")

	lone := []string{ifacePrefix + "/bridge101/IPv6"}
	if hard, _, _ := classifyChanges(lone, bridges, bridges, owned); hard {
		t.Fatal("IPv6 on an owned existing bridge must be attributable")
	}
	if hard, _, culprit := classifyChanges(lone, bridges, bridges, nil); !hard || culprit != lone[0] {
		t.Fatalf("the same key on an unowned bridge must be hard, got hard=%v culprit=%q", hard, culprit)
	}

	after := map[string]int{"en1": 7, "bridge100": 20, "bridge101": 21, "vmenet3": 30}
	attach := []string{
		ifacePrefix + "/vmenet3/Link", ifacePrefix + "/vmenet3/LinkQuality", ifacePrefix,
		ifacePrefix + "/bridge100/Link", ifacePrefix + "/bridge100/IPv4", ifacePrefix + "/bridge100/IPv6",
	}
	if hard, delta, culprit := classifyChanges(attach, bridges, after, owned); hard || !delta["vmenet3"] {
		t.Fatalf("probe attach to an existing owned bridge misclassified: hard=%v culprit=%q", hard, culprit)
	}
	if hard, _, _ := classifyChanges(attach, bridges, after, nil); !hard {
		t.Fatal("the same attach with no owned bridge must be hard")
	}

	recreated := map[string]int{"en1": 7, "bridge100": 22, "bridge101": 21}
	if hard, _, _ := classifyChanges(nil, bridges, recreated, owned); hard {
		t.Fatal("an owned bridge re-created between snapshots must be attributable")
	}
	if hard, _, _ := classifyChanges(nil, bridges, recreated, nil); !hard {
		t.Fatal("an unowned bridge re-created between snapshots must be hard")
	}
}

func TestPhysicalWiFiKeysStayHard(t *testing.T) {
	same := map[string]int{"en1": 7, "bridge100": 20}
	owned := set("bridge100")
	for _, k := range []string{ifacePrefix + "/en1/AirPort/SSID", ifacePrefix + "/en1/IPv4", "State:/Network/Service/*/DNS"} {
		if hard, _, culprit := classifyChanges([]string{ifacePrefix + "/bridge100/Link", k}, same, same, owned); !hard || culprit != k {
			t.Fatalf("%s must stay a hard change, got hard=%v culprit=%q", k, hard, culprit)
		}
	}
}

func TestSettleDefersOnlyWhilePending(t *testing.T) {
	delta := set("vmenet9")
	if dirty, s := settle(false, delta, nil, set("vmenet9"), false); dirty || len(s) != 0 {
		t.Fatal("owned link invalidated")
	}
	// Unowned link while a job VM resolves: held, not invalidated.
	dirty, s := settle(false, delta, nil, set(), true)
	if dirty || !s["vmenet9"] {
		t.Fatal("pending VM did not defer an unowned link")
	}
	// Resolved to include it: cleared.
	if dirty, s := settle(false, nil, s, set("vmenet9"), false); dirty || len(s) != 0 {
		t.Fatal("suspect that became owned still invalidated")
	}
	// Resolved without it (or gave up): invalidates.
	if dirty, _ := settle(false, nil, set("vmenet9"), set("vmenet3"), false); !dirty {
		t.Fatal("foreign link was never invalidated once nothing was pending")
	}
	// No VM pending at all: unowned link invalidates immediately.
	if dirty, _ := settle(false, delta, nil, set(), false); !dirty {
		t.Fatal("foreign link ignored")
	}
	// Hard changes are never deferred.
	if dirty, _ := settle(true, nil, nil, set(), true); !dirty {
		t.Fatal("hard change deferred")
	}
}

func TestTrackedVMLinksOwnedThenRetiredThenForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var v vmLinks
		attempts := 0
		v.track(t.Context(), "mmc-a", func(context.Context) (map[string]bool, error) {
			if attempts++; attempts < 3 {
				return nil, errHostEvents
			}
			return set("bridge100", "vmenet7"), nil
		})
		if _, pending := v.owned(nil); !pending {
			t.Fatal("unresolved VM not pending")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		owned, pending := v.owned(set("probe"))
		if pending || !owned["vmenet7"] || !owned["bridge100"] || !owned["probe"] {
			t.Fatalf("resolved links not owned: %v pending=%v", owned, pending)
		}
		v.untrack("mmc-a")
		owned, pending = v.owned(nil)
		if pending || !owned["vmenet7"] {
			t.Fatal("links dropped before in-flight notifications could arrive")
		}
		time.Sleep(retiredLinkTTL + time.Second)
		if owned, _ := v.owned(nil); owned["vmenet7"] {
			t.Fatal("retired links never expired")
		}
	})
}

func TestUnresolvableVMStopsDeferring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var v vmLinks
		v.track(t.Context(), "mmc-b", func(context.Context) (map[string]bool, error) { return nil, errors.New("no") })
		time.Sleep(linkResolveTimeout + time.Second)
		synctest.Wait()
		owned, pending := v.owned(nil)
		if pending || len(owned) != 0 {
			t.Fatalf("unresolvable VM kept deferring or owned links: %v %v", owned, pending)
		}
	})
}
