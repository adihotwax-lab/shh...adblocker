// Package resolver is the local DNS server. It answers blocked names itself
// and forwards everything else to the network's own DNS servers.
package resolver

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// canary is the name browsers look up to ask whether they may switch to their
// own encrypted DNS by default. NXDOMAIN means "please use the system's DNS".
// It has no effect on users who turned encrypted DNS on themselves.
const canary = "use-application-dns.net"

const (
	blockedTTL  = 60
	udpTimeout  = 2 * time.Second
	tcpTimeout  = 4 * time.Second
	downFor     = 20 * time.Second
	maxUDPReply = 1232
)

// Policy decides what to do with each name and records what happened.
type Policy interface {
	// Blocks reports whether name is blocked. final is true when the decision
	// is a user's own rule, which CNAME targets must not override.
	Blocks(name string) (blocked, final bool)
	Record(name string, qtype uint16, blocked bool)
}

type Resolver struct {
	Policy Policy
	// Upstreams returns the network's DNS servers as host:port, best first.
	Upstreams func() []string
	// Fallback servers are used only when every upstream is unreachable.
	Fallback []string

	mu   sync.Mutex
	down map[string]time.Time
}

// Listen starts UDP and TCP servers on addr. It returns once both are bound,
// so the caller knows it is safe to point the system at them.
func (r *Resolver) Listen(addr string) (stop func(), err error) {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", pc.LocalAddr().String())
	if err != nil {
		pc.Close()
		return nil, err
	}
	udp := &dns.Server{PacketConn: pc, Handler: r, UDPSize: 4096}
	tcp := &dns.Server{Listener: l, Handler: r}
	var ready sync.WaitGroup
	ready.Add(2)
	udp.NotifyStartedFunc = ready.Done
	tcp.NotifyStartedFunc = ready.Done
	go udp.ActivateAndServe()
	go tcp.ActivateAndServe()
	ready.Wait()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		udp.ShutdownContext(ctx)
		tcp.ShutdownContext(ctx)
	}, nil
}

func (r *Resolver) ServeDNS(w dns.ResponseWriter, req *dns.Msg) {
	resp := r.Answer(req)
	if _, ok := w.RemoteAddr().(*net.UDPAddr); ok {
		size := dns.MinMsgSize
		if o := req.IsEdns0(); o != nil {
			size = min(max(int(o.UDPSize()), dns.MinMsgSize), maxUDPReply)
		}
		resp.Truncate(size)
	}
	w.WriteMsg(resp)
}

// Answer returns the reply to one lookup.
func (r *Resolver) Answer(req *dns.Msg) *dns.Msg {
	if req.Opcode != dns.OpcodeQuery || len(req.Question) != 1 {
		return new(dns.Msg).SetRcode(req, dns.RcodeNotImplemented)
	}
	q := req.Question[0]
	name := strings.ToLower(strings.TrimSuffix(q.Name, "."))
	if name == canary {
		return new(dns.Msg).SetRcode(req, dns.RcodeNameError)
	}

	blocked, final := r.Policy.Blocks(name)
	if blocked {
		r.Policy.Record(name, q.Qtype, true)
		return blockedReply(req)
	}
	resp, err := r.forward(req, name)
	if err != nil {
		r.Policy.Record(name, q.Qtype, false)
		return new(dns.Msg).SetRcode(req, dns.RcodeServerFailure)
	}
	// Trackers hide behind a site's own subdomain by using a CNAME, so check
	// where the name leads as well.
	if !final {
		for _, rr := range resp.Answer {
			c, ok := rr.(*dns.CNAME)
			if !ok {
				continue
			}
			if b, _ := r.Policy.Blocks(strings.ToLower(strings.TrimSuffix(c.Target, "."))); b {
				r.Policy.Record(name, q.Qtype, true)
				return blockedReply(req)
			}
		}
	}
	r.Policy.Record(name, q.Qtype, false)
	return resp
}

// blockedReply answers with the unspecified address, which makes connections
// fail at once instead of waiting for a timeout. Other types get no records.
func blockedReply(req *dns.Msg) *dns.Msg {
	m := new(dns.Msg).SetReply(req)
	m.RecursionAvailable = true
	q := req.Question[0]
	h := dns.RR_Header{Name: q.Name, Rrtype: q.Qtype, Class: dns.ClassINET, Ttl: blockedTTL}
	switch q.Qtype {
	case dns.TypeA:
		m.Answer = []dns.RR{&dns.A{Hdr: h, A: net.IPv4zero}}
	case dns.TypeAAAA:
		m.Answer = []dns.RR{&dns.AAAA{Hdr: h, AAAA: net.IPv6zero}}
	}
	return m
}

var errNoUpstream = errors.New("no DNS server answered")

func (r *Resolver) forward(req *dns.Msg, name string) (*dns.Msg, error) {
	var servFail *dns.Msg
	servers := r.order(r.Upstreams())
	if !localName(name) {
		servers = append(servers, r.Fallback...)
	}
	for _, s := range servers {
		if servFail != nil && contains(r.Fallback, s) {
			break // the network's DNS is up and gave its answer
		}
		resp, err := exchange(req, s)
		if err != nil {
			r.markDown(s)
			continue
		}
		if resp.Rcode == dns.RcodeServerFailure || resp.Rcode == dns.RcodeRefused {
			servFail = resp
			continue
		}
		return resp, nil
	}
	if servFail != nil {
		return servFail, nil
	}
	return nil, errNoUpstream
}

func exchange(req *dns.Msg, server string) (*dns.Msg, error) {
	out := req.Copy()
	out.Id = dns.Id()
	resp, _, err := (&dns.Client{Timeout: udpTimeout, UDPSize: 4096}).Exchange(out, server)
	if err == nil && resp.Truncated {
		if full, _, tcpErr := (&dns.Client{Net: "tcp", Timeout: tcpTimeout}).Exchange(out, server); tcpErr == nil {
			resp = full
		}
	}
	if err != nil {
		return nil, err
	}
	resp.Id = req.Id
	return resp, nil
}

// order moves servers that failed recently to the back, so one dead server
// doesn't add a timeout to every lookup.
func (r *Resolver) order(servers []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var up, down []string
	for _, s := range servers {
		if time.Since(r.down[s]) < downFor {
			down = append(down, s)
		} else {
			up = append(up, s)
		}
	}
	return append(up, down...)
}

func (r *Resolver) markDown(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down == nil {
		r.down = map[string]time.Time{}
	}
	r.down[s] = time.Now()
}

// localName reports names that only the local network can know. They are never
// sent to the public fallback servers.
func localName(name string) bool {
	if !strings.Contains(name, ".") {
		return true
	}
	for _, s := range []string{".local", ".lan", ".home", ".internal", ".corp", ".home.arpa", ".in-addr.arpa", ".ip6.arpa"} {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// UsableUpstream turns a server address from the network settings into
// host:port, rejecting our own loopback address (which would loop forever).
func UsableUpstream(ip string) (string, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil || a.IsLoopback() || a.IsUnspecified() {
		return "", false
	}
	return net.JoinHostPort(a.String(), "53"), true
}
