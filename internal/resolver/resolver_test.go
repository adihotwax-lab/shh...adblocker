package resolver

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

type policy struct {
	blocked, allowed map[string]bool
	log              []string
}

func (p *policy) Blocks(n string) (bool, bool) {
	if p.allowed[n] {
		return false, true
	}
	return p.blocked[n], false
}
func (p *policy) Record(n string, _ uint16, b bool) { p.log = append(p.log, fmt.Sprint(n, " ", b)) }

func serve(t *testing.T, h dns.HandlerFunc) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	u, c := &dns.Server{PacketConn: pc, Handler: h}, &dns.Server{Listener: l, Handler: h}
	go u.ActivateAndServe()
	go c.ActivateAndServe()
	t.Cleanup(func() { pc.Close(); l.Close() })
	return pc.LocalAddr().String()
}

func rr(s string) dns.RR {
	r, err := dns.NewRR(s)
	if err != nil {
		panic(err)
	}
	return r
}

func upstream(w dns.ResponseWriter, q *dns.Msg) {
	m := new(dns.Msg).SetReply(q)
	switch n := q.Question[0].Name; n {
	case "cloaked.example.":
		m.Answer = []dns.RR{rr("cloaked.example. 60 IN CNAME Tracker.example."), rr("tracker.example. 60 IN A 9.9.9.9")}
	case "big.example.":
		for i := range 200 {
			m.Answer = append(m.Answer, rr(fmt.Sprintf("big.example. 60 IN A 10.0.0.%d", i)))
		}
		if _, udp := w.RemoteAddr().(*net.UDPAddr); udp {
			m.Truncate(512)
		}
	default:
		m.Answer = []dns.RR{rr(n + " 60 IN A 1.2.3.4")}
	}
	w.WriteMsg(m)
}

func ask(t *testing.T, r *Resolver, name string, typ uint16) *dns.Msg {
	t.Helper()
	return r.answer(new(dns.Msg).SetQuestion(name, typ))
}

func TestAnswers(t *testing.T) {
	up := serve(t, upstream)
	p := &policy{blocked: map[string]bool{"ads.example": true, "tracker.example": true}, allowed: map[string]bool{}}
	r := &Resolver{Policy: p, Upstreams: func() []string { return []string{up} }}

	for _, c := range []struct {
		name string
		typ  uint16
		want string
	}{
		{"ok.example.", dns.TypeA, "1.2.3.4"},
		{"ADS.example.", dns.TypeA, "0.0.0.0"},
		{"ads.example.", dns.TypeAAAA, "::"},
		{"cloaked.example.", dns.TypeA, "0.0.0.0"},
	} {
		m := ask(t, r, c.name, c.typ)
		if len(m.Answer) != 1 || !strings.HasSuffix(m.Answer[0].String(), "\t"+c.want) {
			t.Errorf("%s %d: got %v, want %s", c.name, c.typ, m.Answer, c.want)
		}
	}
	if m := ask(t, r, "ads.example.", dns.TypeHTTPS); len(m.Answer) != 0 || m.Rcode != 0 {
		t.Errorf("blocked HTTPS record leaked: %v", m)
	}
	if m := ask(t, r, "use-application-dns.net.", dns.TypeA); m.Rcode != dns.RcodeNameError {
		t.Errorf("canary rcode = %d", m.Rcode)
	}
	p.allowed["cloaked.example"] = true
	if m := ask(t, r, "cloaked.example.", dns.TypeA); len(m.Answer) != 2 {
		t.Errorf("user allow rule did not win over the CNAME check: %v", m.Answer)
	}
}

func TestLargeAnswers(t *testing.T) {
	up := serve(t, upstream)
	r := &Resolver{Policy: &policy{}, Upstreams: func() []string { return []string{up} }}
	if m := ask(t, r, "big.example.", dns.TypeA); len(m.Answer) != 200 || m.Truncated {
		t.Fatalf("got %d answers, truncated=%v", len(m.Answer), m.Truncated)
	}
	stop, err := r.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop()
}

func TestFailover(t *testing.T) {
	good := serve(t, upstream)
	dead := "127.0.0.1:1"
	refuse := serve(t, func(w dns.ResponseWriter, q *dns.Msg) {
		w.WriteMsg(new(dns.Msg).SetRcode(q, dns.RcodeRefused))
	})
	try := func(ups []string, name string) *dns.Msg {
		r := &Resolver{Policy: &policy{}, Upstreams: func() []string { return ups }, Fallback: []string{good}}
		return ask(t, r, name, dns.TypeA)
	}
	if m := try([]string{dead}, "ok.example."); len(m.Answer) != 1 {
		t.Error("fallback not used when upstream is dead")
	}
	if m := try([]string{refuse}, "ok.example."); m.Rcode != dns.RcodeRefused {
		t.Error("fallback used although the network's DNS answered")
	}
	if m := try([]string{dead}, "printer.lan."); m.Rcode != dns.RcodeServerFailure {
		t.Error("local name was sent to the public fallback")
	}
	r := &Resolver{}
	r.markDown("a")
	if got := r.order([]string{"a", "b"}); got[0] != "b" {
		t.Errorf("dead server still first: %v", got)
	}
}

func TestUsableUpstream(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.1": "192.168.1.1:53", "127.0.0.1": "", "::1": "", "fd00::1": "[fd00::1]:53", "junk": "", "0.0.0.0": "",
	} {
		if got, _ := UsableUpstream(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
