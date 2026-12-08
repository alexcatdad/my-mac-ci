//go:build darwin && cgo

package isolation

/*
#cgo LDFLAGS: -framework CoreFoundation -framework SystemConfiguration
#include <stdlib.h>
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

// The interface a network service is bound to, from its Setup entry.
static Boolean serviceDevice(SCDynamicStoreRef store, const char *id, char *buf, CFIndex size) {
	CFStringRef service = CFStringCreateWithCString(NULL, id, kCFStringEncodingUTF8);
	if (!service) return false;
	CFStringRef key = SCDynamicStoreKeyCreateNetworkServiceEntity(NULL, kSCDynamicStoreDomainSetup, service, kSCEntNetInterface);
	CFRelease(service);
	if (!key) return false;
	CFDictionaryRef entry = SCDynamicStoreCopyValue(store, key);
	CFRelease(key);
	if (!entry) return false;
	Boolean ok = false;
	if (CFGetTypeID(entry) == CFDictionaryGetTypeID()) {
		CFStringRef name = CFDictionaryGetValue(entry, kSCPropNetInterfaceDeviceName);
		ok = name && CFGetTypeID(name) == CFStringGetTypeID() && CFStringGetCString(name, buf, size, kCFStringEncodingUTF8);
	}
	CFRelease(entry);
	return ok;
}

static Boolean networkKey(CFArrayRef keys, CFIndex index, char *buf, CFIndex size) {
 return CFStringGetCString(CFArrayGetValueAtIndex(keys,index),buf,size,kCFStringEncodingUTF8);
}
*/
import "C"

import (
	"log/slog"
	"net"
	"strings"
	"syscall"
	"unsafe"
)

// inertInterfaces names the interfaces that are down or hold no routable address.
func inertInterfaces(ifaces []net.Interface) map[string]bool {
	inert := make(map[string]bool)
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err == nil && interfaceInert(iface.Flags, addrs) {
			inert[iface.Name] = true
		}
	}
	return inert
}

func observeHost() (func(map[string]bool, bool) (bool, error), func(), error) {
	store := C.watchNetwork()
	if store == 0 {
		return nil, nil, errHostEvents
	}
	var lastWake string
	var before map[string]int
	var wasInert map[string]bool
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
		// An interface that was inert before and still is carries nothing;
		// its notifications (a switched-off USB modem flapping) are noise.
		nowInert := inertInterfaces(ifaces)
		inert := make(map[string]bool)
		for name := range nowInert {
			if wasInert[name] {
				inert[name] = true
			}
		}
		wasInert = nowInert
		devices := make(map[string]string)
		for _, key := range keys {
			for _, prefix := range []string{"State:/Network/Service/", "Setup:/Network/Service/"} {
				rest, ok := strings.CutPrefix(key, prefix)
				id, _, _ := strings.Cut(rest, "/")
				if !ok || id == "*" || devices[id] != "" {
					continue
				}
				cid := C.CString(id)
				var name [256]C.char
				if C.serviceDevice(store, cid, &name[0], C.CFIndex(len(name))) != 0 {
					devices[id] = C.GoString(&name[0])
				}
				C.free(unsafe.Pointer(cid))
			}
		}
		keys = dropInert(keys, inert, devices)
		hard, delta, culprit := classifyChanges(keys, before, after, owned)
		var network bool
		network, suspects = settle(hard, delta, suspects, owned, pending)
		if network {
			slog.Info("host network change invalidated the isolation pass", "hard", hard, "culprit", describeKeys([]string{culprit})[0],
				"culprit_owned", owned[culpritInterface(culprit)], "pending", pending, "interfaces", sortedNames(delta), "keys", describeKeys(keys))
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
