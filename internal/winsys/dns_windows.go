// Package winsys is everything that touches Windows itself: the DNS settings
// of network adapters, the background service and the installer.
package winsys

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"shh/internal/app"
	"shh/internal/dashboard"
	"shh/internal/resolver"
)

const (
	loop4 = "127.0.0.1"
	loop6 = "::1"

	keyV4 = `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces`
	keyV6 = `SYSTEM\CurrentControlSet\Services\Tcpip6\Parameters\Interfaces`
)

// siteLocal holds the placeholder servers Windows lists for an adapter that
// has no IPv6 DNS. They go nowhere, so they are not a leak.
var siteLocal = netip.MustParsePrefix("fec0::/10")

type adapter struct {
	guid   string
	name   string
	index4 uint32
	index6 uint32
	dns    []netip.Addr
	// managed is true for real internet connections: Ethernet, Wi-Fi and
	// mobile broadband with a gateway. VPN tunnels keep their own DNS, because
	// overriding it would break names inside the VPN.
	managed bool
}

func adapters() ([]adapter, error) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_INCLUDE_GATEWAYS
	size := uint32(32 * 1024)
	var buf []byte
	for {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_NO_DATA) {
			return nil, nil
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return nil, err
		}
	}
	var out []adapter
	for p := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); p != nil; p = p.Next {
		if p.OperStatus != windows.IfOperStatusUp || p.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		a := adapter{
			guid:   strings.ToUpper(windows.BytePtrToString(p.AdapterName)),
			name:   windows.UTF16PtrToString(p.FriendlyName),
			index4: p.IfIndex,
			index6: p.Ipv6IfIndex,
		}
		for d := p.FirstDnsServerAddress; d != nil; d = d.Next {
			if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok {
				a.dns = append(a.dns, ip.Unmap())
			}
		}
		const wwanGSM, wwanCDMA = 243, 244
		switch p.IfType {
		case windows.IF_TYPE_ETHERNET_CSMACD, windows.IF_TYPE_IEEE80211, wwanGSM, wwanCDMA:
			a.managed = p.FirstGatewayAddress != nil
		}
		out = append(out, a)
	}
	return out, nil
}

// leaks reports whether lookups on this adapter can go to a server other than
// ours, for each IP version.
func (a adapter) leaks() (v4, v6 bool) {
	for _, d := range a.dns {
		switch {
		case d.IsLoopback():
		case d.Is4():
			v4 = true
		case !siteLocal.Contains(d.WithZone("")):
			v6 = true
		}
	}
	return
}

func (a adapter) hasLoop4() bool { return slices.Contains(a.dns, netip.MustParseAddr(loop4)) }

// original is what an adapter used before Shh. Empty means automatic (DHCP).
type original struct {
	V4 []string `json:"v4,omitempty"`
	V6 []string `json:"v6,omitempty"`
}

// DNSGuard points network connections at the local resolver and can put every
// one of them back the way it was.
type DNSGuard struct {
	path string // where the original settings are kept
	v6   bool   // whether the resolver also listens on ::1

	mu     sync.Mutex
	saved  map[string]original
	view   []dashboard.Adapter
	ups    []string
	failed map[string]string
}

func NewDNSGuard(path string, v6 bool) *DNSGuard {
	g := &DNSGuard{path: path, v6: v6, saved: map[string]original{}, failed: map[string]string{}}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &g.saved); err != nil || g.saved == nil {
			log.Printf("saved DNS settings are unreadable: %v", err)
			g.saved = map[string]original{}
		}
	}
	return g
}

func (g *DNSGuard) Adapters() []dashboard.Adapter {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.view)
}

// Upstreams lists the DNS servers the current networks handed out, or the ones
// the user had typed in before Shh was installed.
func (g *DNSGuard) Upstreams() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.ups)
}

// Learn reads the networks' DNS servers without changing anything, so that
// the resolver has somewhere to forward to before it takes over.
func (g *DNSGuard) Learn() { g.tick(false) }

// Enforce points any adapter that isn't using us at us. It runs every few
// seconds, which is how new Wi-Fi networks, docks and VPNs are picked up.
func (g *DNSGuard) Enforce() { g.tick(true) }

func (g *DNSGuard) tick(change bool) {
	list, err := adapters()
	if err != nil {
		log.Printf("listing network adapters: %v", err)
		return
	}
	changed := false
	if change {
		for _, a := range list {
			if a.managed && g.protect(a) {
				changed = true
			}
		}
	}
	if changed {
		FlushDNS()
		if list, err = adapters(); err != nil {
			return
		}
	}

	view, ups := []dashboard.Adapter{}, []string{}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, a := range list {
		v4, v6 := a.leaks()
		if !a.managed {
			if v4 || v6 {
				view = append(view, dashboard.Adapter{Name: a.name, OwnDNS: true, Problem: "Uses its own DNS, as VPNs do"})
			}
			continue
		}
		servers := g.saved[a.guid].V4
		if len(servers) == 0 {
			servers = splitServers(regString(keyV4, a.guid, "DhcpNameServer"))
		}
		for _, s := range servers {
			if u, ok := resolver.UsableUpstream(s); ok && !slices.Contains(ups, u) {
				ups = append(ups, u)
			}
		}
		d := dashboard.Adapter{Name: a.name, Protected: !v4 && !v6 && a.hasLoop4()}
		if !d.Protected {
			d.Problem = g.failed[a.guid]
		}
		view = append(view, d)
	}
	g.view, g.ups = view, ups
}

// protect returns true if it changed the adapter.
func (g *DNSGuard) protect(a adapter) bool {
	v4, v6 := a.leaks()
	v4 = v4 || !a.hasLoop4()
	v6 = v6 && g.v6
	if !v4 && !v6 {
		return false
	}
	// Save first: if the laptop loses power halfway, uninstalling must still
	// be able to restore the user's own servers.
	g.mu.Lock()
	o := g.saved[a.guid]
	if s := regString(keyV4, a.guid, "NameServer"); s != loop4 {
		o.V4 = splitServers(s)
	}
	if s := regString(keyV6, a.guid, "NameServer"); s != loop6 {
		o.V6 = splitServers(s)
	}
	g.saved[a.guid] = o
	b, err := json.MarshalIndent(g.saved, "", "  ")
	if err == nil {
		err = app.WriteFile(g.path, b)
	}
	g.mu.Unlock()

	if err == nil && v4 {
		err = setDNS("ipv4", a.index4, []string{loop4})
	}
	if err == nil && v6 {
		err = setDNS("ipv6", a.index6, []string{loop6})
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		if g.failed[a.guid] == "" {
			log.Printf("%s: could not set DNS: %v", a.name, err)
		}
		g.failed[a.guid] = "Windows refused the DNS change"
		return false
	}
	delete(g.failed, a.guid)
	log.Printf("%s: now using Shh (before: v4=%v v6=%v)", a.name, o.V4, o.V6)
	return true
}

// Restore gives every adapter its original DNS settings back, including ones
// that are unplugged right now.
func (g *DNSGuard) Restore() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	index := map[string]adapter{}
	if list, err := adapters(); err == nil {
		for _, a := range list {
			index[a.guid] = a
		}
	}
	var errs []error
	for _, f := range []struct {
		family, key, ours string
		orig              func(original) []string
		idx               func(adapter) uint32
	}{
		{"ipv4", keyV4, loop4, func(o original) []string { return o.V4 }, func(a adapter) uint32 { return a.index4 }},
		{"ipv6", keyV6, loop6, func(o original) []string { return o.V6 }, func(a adapter) uint32 { return a.index6 }},
	} {
		// Go by what is really set in the registry, so this also works if the
		// file of saved settings was lost.
		for _, guid := range subkeys(f.key) {
			if regString(f.key, guid, "NameServer") != f.ours {
				continue
			}
			servers := f.orig(g.lookup(guid))
			if a, ok := index[strings.ToUpper(guid)]; ok {
				if err := setDNS(f.family, f.idx(a), servers); err != nil {
					log.Printf("restoring %s: %v", a.name, err)
				}
			}
			if regString(f.key, guid, "NameServer") == f.ours {
				if err := setRegString(f.key, guid, "NameServer", strings.Join(servers, ",")); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", guid, err))
				}
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	g.saved = map[string]original{}
	os.Remove(g.path)
	FlushDNS()
	return nil
}

func (g *DNSGuard) lookup(guid string) original {
	return g.saved[strings.ToUpper(guid)]
}

// setDNS sets an adapter's servers; none means automatic.
func setDNS(family string, index uint32, servers []string) error {
	name := "name=" + strconv.FormatUint(uint64(index), 10)
	if len(servers) == 0 {
		return netsh("interface", family, "set", "dnsservers", name, "source=dhcp")
	}
	if err := netsh("interface", family, "set", "dnsservers", name, "source=static", "address="+servers[0], "validate=no"); err != nil {
		return err
	}
	for i, s := range servers[1:] {
		if err := netsh("interface", family, "add", "dnsservers", name, "address="+s, "index="+strconv.Itoa(i+2), "validate=no"); err != nil {
			return err
		}
	}
	return nil
}

func netsh(args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(dir+`\netsh.exe`, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("netsh %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func splitServers(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func regString(key, guid, value string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key+`\`+guid, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(value)
	return strings.TrimSpace(s)
}

func setRegString(key, guid, name, value string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key+`\`+guid, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

func subkeys(key string) []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	return names
}

var dnsFlush = windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache")

// FlushDNS empties Windows' own DNS cache so changes apply at once.
func FlushDNS() {
	if dnsFlush.Find() == nil {
		dnsFlush.Call()
	}
}
