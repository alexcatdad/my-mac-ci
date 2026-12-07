//go:build darwin && cgo

package isolation

/*
#cgo LDFLAGS: -framework CoreFoundation -framework SystemConfiguration
#include <SystemConfiguration/SystemConfiguration.h>

static SCDynamicStoreRef watchNetwork(void) {
	SCDynamicStoreRef store = SCDynamicStoreCreate(NULL, CFSTR("MMC isolation monitor"), NULL, NULL);
	if (!store) return NULL;
	const void *patterns[] = { CFSTR("^(State|Setup):/Network/.*") };
	CFArrayRef keys = CFArrayCreate(NULL, patterns, 1, &kCFTypeArrayCallBacks);
	Boolean ok = keys && SCDynamicStoreSetNotificationKeys(store, NULL, keys);
	if (keys) CFRelease(keys);
	if (ok) return store;
	CFRelease(store);
	return NULL;
}

static Boolean networkKey(CFArrayRef keys, CFIndex index, char *buf, CFIndex size) {
 return CFStringGetCString(CFArrayGetValueAtIndex(keys,index),buf,size,kCFStringEncodingUTF8);
}
*/
import "C"

import (
	"log/slog"
	"net"
	"syscall"
)

func observeHost() (func(map[string]bool, bool) (bool, error), func(), error) {
	store := C.watchNetwork()
	if store == 0 {
		return nil, nil, errHostEvents
	}
	var lastWake string
	var before map[string]int
	var suspects map[string]bool
	changed := func(owned map[string]bool, pending bool) (bool, error) {
		changes := C.SCDynamicStoreCopyNotifiedKeys(store)
		if changes == 0 {
			return false, errHostEvents
		}
		defer C.CFRelease(C.CFTypeRef(changes))
		var keys []string
		var buf [1024]C.char
		for i := C.CFIndex(0); i < C.CFArrayGetCount(changes); i++ {
			if C.networkKey(changes, i, &buf[0], C.CFIndex(len(buf))) == 0 {
				return false, errHostEvents
			}
			keys = append(keys, C.GoString(&buf[0]))
		}
		ifaces, err := net.Interfaces()
		if err != nil {
			return false, errHostEvents
		}
		after := make(map[string]int, len(ifaces))
		for _, iface := range ifaces {
			after[iface.Name] = iface.Index
		}
		hard, delta, culprit := classifyChanges(keys, before, after, owned)
		var network bool
		network, suspects = settle(hard, delta, suspects, owned, pending)
		if network {
			slog.Info("host network change invalidated the isolation pass", "hard", hard, "culprit", describeKeys([]string{culprit})[0],
				"culprit_owned", owned[culpritInterface(culprit)], "pending", pending, "interfaces", sortedNames(delta), "key_count", len(keys))
		}
		before = after
		wake, err := syscall.Sysctl("kern.waketime")
		if err != nil {
			return false, errHostEvents
		}
		newWake := wake != lastWake
		lastWake = wake
		return network || newWake, nil
	}
	return changed, func() { C.CFRelease(C.CFTypeRef(store)) }, nil
}
