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
	if hard, delta := classifyChanges([]string{ifacePrefix + "/en1/LinkQuality"}, same, same); hard || len(delta) != 0 {
		t.Fatalf("link quality reading misclassified: hard=%v delta=%v", hard, delta)
	}
	for _, k := range []string{ifacePrefix + "/en1/Link", ifacePrefix + "/en1/IPv4", "State:/Network/Global/IPv4"} {
		if hard, _ := classifyChanges([]string{ifacePrefix + "/en1/LinkQuality", k}, same, same); !hard {
			t.Fatalf("%s next to a link quality reading must still be a hard change", k)
		}
	}
}

func TestClassifyChangesSeparatesHardFromInterfaceDelta(t *testing.T) {
	before := map[string]int{"en0": 1}
	after := map[string]int{"en0": 1, "vmenet9": 5}
	keys := []string{ifacePrefix, ifacePrefix + "/vmenet9/Link"}
	if hard, delta := classifyChanges(keys, before, after); hard || !delta["vmenet9"] || len(delta) != 1 {
		t.Fatalf("interface attach misclassified: hard=%v delta=%v", hard, delta)
	}
	for _, k := range []string{ifacePrefix + "/en0/Link", "State:/Network/Global/IPv4", "Setup:/Network/Service/x"} {
		if hard, _ := classifyChanges(append(keys, k), before, after); !hard {
			t.Fatalf("%s must be a hard change", k)
		}
	}
	if hard, _ := classifyChanges(keys, before, map[string]int{"en0": 2, "vmenet9": 5}); !hard {
		t.Fatal("renumbered existing interface must be a hard change")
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
