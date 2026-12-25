//go:build unix

package mobile

import (
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/miekg/dns"

	"shh/internal/resolver"
)

type policy struct{}

func (policy) Blocks(name string) (bool, bool) { return name == "ads.example.com", false }
func (policy) Record(string, uint16, bool)     {}

type pipe struct {
	io.Reader
	io.Writer
}

func upstream(t *testing.T) string {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg).SetReply(r)
		n := 1
		if r.Question[0].Name == "big.example.com." {
			n = 100
		}
		for i := range n {
			m.Answer = append(m.Answer, &dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: 1, Ttl: 60}, A: net.IPv4(192, 0, 2, byte(i))})
		}
		w.WriteMsg(m)
	}), UDPSize: 4096}
	go s.ActivateAndServe()
	t.Cleanup(func() { pc.Close() })
	return pc.LocalAddr().String()
}

// ask sends one packet into serve and returns the packet that comes back.
func ask(t *testing.T, up string, in []byte) packet {
	t.Helper()
	toR, toW := io.Pipe()
	fromR, fromW := io.Pipe()
	r := &resolver.Resolver{Policy: policy{}, Upstreams: func() []string { return []string{up} }}
	go serve(pipe{toR, fromW}, r)
	defer toW.Close()
	toW.Write(in)
	b := make([]byte, maxPacket)
	n, _ := fromR.Read(b)
	b = b[:n]
	p, ok := parse(b)
	if !ok {
		t.Fatalf("unreadable reply %x", b)
	}
	// A correct checksum makes the sum over everything, itself included, zero.
	head := len(b) - 40
	if b[0]>>4 == 4 {
		head = 20
		if checksum(b[:20]) != 0 {
			t.Error("bad IP checksum")
		}
	} else {
		head = 40
	}
	body := b[head:]
	if checksum(append(append(clone(p.src), p.dst...), 0, p.proto, byte(len(body)>>8), byte(len(body))), body) != 0 {
		t.Error("bad UDP or TCP checksum")
	}
	return p
}

func query(name string, v6 bool) []byte {
	q := new(dns.Msg).SetQuestion(name, dns.TypeA)
	b, _ := q.Pack()
	// A reply to a packet from the server is a packet to the server.
	p := packet{src: []byte{198, 18, 53, 2}, dst: []byte{198, 18, 53, 1}, proto: protoUDP, srcPort: 53, dstPort: 40000}
	if v6 {
		p.src, p.dst = net.ParseIP("fd53::2"), net.ParseIP("fd53::1")
	}
	return p.udpReply(b)
}

func TestLookups(t *testing.T) {
	up := upstream(t)
	for _, c := range []struct {
		name, want string
		v6         bool
	}{
		{"ads.example.com.", "0.0.0.0", false}, {"ads.example.com.", "0.0.0.0", true},
		{"www.example.com.", "192.0.2.0", false}, {"www.example.com.", "192.0.2.0", true},
	} {
		p := ask(t, up, query(c.name, c.v6))
		m := new(dns.Msg)
		if err := m.Unpack(p.payload); err != nil {
			t.Fatal(err)
		}
		if p.srcPort != 53 || p.dstPort != 40000 || len(m.Answer) != 1 || m.Answer[0].(*dns.A).A.String() != c.want {
			t.Errorf("%s: %+v from port %d to %d", c.name, m, p.srcPort, p.dstPort)
		}
	}
}

func TestBigAnswerNeedsNoTCP(t *testing.T) {
	p := ask(t, upstream(t), query("big.example.com.", false))
	m := new(dns.Msg)
	if err := m.Unpack(p.payload); err != nil {
		t.Fatal(err)
	}
	if m.Truncated || len(m.Answer) < 5 || len(p.payload) > dns.MinMsgSize {
		t.Errorf("truncated=%v answers=%d size=%d", m.Truncated, len(m.Answer), len(p.payload))
	}
}

func TestTCPIsRefused(t *testing.T) {
	syn := make([]byte, 20)
	binary.BigEndian.PutUint16(syn, 40000)
	binary.BigEndian.PutUint16(syn[2:], 853)
	binary.BigEndian.PutUint32(syn[4:], 1000)
	syn[12], syn[13] = 5<<4, 2
	in := packet{src: []byte{198, 18, 53, 2}, dst: []byte{198, 18, 53, 1}, proto: protoTCP}.reply(syn, 16)
	p := ask(t, "", in)
	if p.flags != 4|16 || p.srcPort != 853 || p.dstPort != 40000 {
		t.Errorf("got %+v, want a reset", p)
	}
}

func TestBadPacketsAreIgnored(t *testing.T) {
	good := query("ads.example.com.", false)
	for n := range len(good) {
		parse(good[:n])
	}
	for i := range good {
		b := clone(good)
		b[i] = 0xff
		parse(b)
	}
}
