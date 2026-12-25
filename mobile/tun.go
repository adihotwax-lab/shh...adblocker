//go:build unix

package mobile

import (
	"encoding/binary"
	"errors"
	"io"
	"os"

	"github.com/miekg/dns"
	"golang.org/x/sys/unix"

	"shh/internal/resolver"
)

const (
	protoTCP   = 6
	protoUDP   = 17
	maxPacket  = 65535
	maxLookups = 256
	maxReply   = 4096
)

func openTun(fd int) (*os.File, error) {
	if fd < 0 {
		return nil, errors.New("the VPN has no file descriptor")
	}
	// Non-blocking, so that Close interrupts a waiting Read.
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "tun"), nil
}

// serve answers DNS packets until rw is closed. Android sends nothing else
// here, because the VPN only has a route to its own DNS address.
func serve(rw io.ReadWriter, r *resolver.Resolver) {
	slots := make(chan struct{}, maxLookups)
	buf := make([]byte, maxPacket)
	for {
		n, err := rw.Read(buf)
		if err != nil {
			return
		}
		p, ok := parse(buf[:n])
		if !ok {
			continue
		}
		if p.proto == protoTCP {
			// Refuse at once: Android tries encrypted DNS over TCP first, and
			// would otherwise wait for a timeout.
			if reply := p.reset(); reply != nil {
				rw.Write(reply)
			}
			continue
		}
		if p.dstPort != 53 {
			continue
		}
		req := new(dns.Msg)
		if req.Unpack(p.payload) != nil || req.Response {
			continue
		}
		p.payload = nil // points into buf
		select {
		case slots <- struct{}{}:
		default:
			continue // flooded; the app will ask again
		}
		go func() {
			defer func() { <-slots }()
			if out, err := pack(req, r.Answer(req)); err == nil {
				rw.Write(p.udpReply(out))
			}
		}()
	}
}

func pack(req, resp *dns.Msg) ([]byte, error) {
	size := dns.MinMsgSize
	if o := req.IsEdns0(); o != nil {
		size = min(max(int(o.UDPSize()), dns.MinMsgSize), maxReply)
	}
	resp.Truncate(size)
	// "Truncated" makes the app retry over TCP, which isn't served here. Some
	// of the addresses are as good as all of them.
	if resp.Truncated && len(resp.Answer) > 0 {
		if t := resp.Answer[len(resp.Answer)-1].Header().Rrtype; t == dns.TypeA || t == dns.TypeAAAA {
			resp.Truncated = false
		}
	}
	return resp.Pack()
}

// packet is one UDP or TCP packet. src and dst share memory with nothing.
type packet struct {
	src, dst         []byte
	proto            byte
	srcPort, dstPort uint16
	payload          []byte // UDP only
	seq              uint32 // TCP only
	flags            byte   // TCP only
	length           int    // TCP only: how much sequence space it takes up
}

func parse(b []byte) (p packet, ok bool) {
	if len(b) == 0 {
		return p, false
	}
	var body []byte
	switch b[0] >> 4 {
	case 4:
		if len(b) < 20 {
			return p, false
		}
		head, total := int(b[0]&15)*4, int(binary.BigEndian.Uint16(b[2:]))
		fragment := binary.BigEndian.Uint16(b[6:]) & 0x3fff
		if head < 20 || total < head || total > len(b) || fragment != 0 {
			return p, false
		}
		p.proto, p.src, p.dst = b[9], clone(b[12:16]), clone(b[16:20])
		body = b[head:total]
	case 6:
		if len(b) < 40 {
			return p, false
		}
		total := 40 + int(binary.BigEndian.Uint16(b[4:]))
		if total > len(b) {
			return p, false
		}
		p.proto, p.src, p.dst = b[6], clone(b[8:24]), clone(b[24:40])
		body = b[40:total]
	default:
		return p, false
	}
	switch p.proto {
	case protoUDP:
		if len(body) < 8 {
			return p, false
		}
		n := int(binary.BigEndian.Uint16(body[4:]))
		if n < 8 || n > len(body) {
			return p, false
		}
		p.payload = body[8:n]
	case protoTCP:
		if len(body) < 20 {
			return p, false
		}
		head := int(body[12]>>4) * 4
		if head < 20 || head > len(body) {
			return p, false
		}
		p.seq, p.flags = binary.BigEndian.Uint32(body[4:]), body[13]
		p.length = len(body) - head + int(p.flags>>1&1) + int(p.flags&1) // SYN and FIN count
	default:
		return p, false
	}
	p.srcPort, p.dstPort = binary.BigEndian.Uint16(body), binary.BigEndian.Uint16(body[2:])
	return p, true
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }

func (p packet) udpReply(payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint16(b, p.dstPort)
	binary.BigEndian.PutUint16(b[2:], p.srcPort)
	binary.BigEndian.PutUint16(b[4:], uint16(8+len(payload)))
	return p.reply(append(b, payload...), 6)
}

// reset refuses a TCP connection. It returns nil when p is itself a reset.
func (p packet) reset() []byte {
	const rst, ack = 4, 16
	if p.flags&rst != 0 {
		return nil
	}
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, p.dstPort)
	binary.BigEndian.PutUint16(b[2:], p.srcPort)
	binary.BigEndian.PutUint32(b[8:], p.seq+uint32(p.length))
	b[12], b[13] = 5<<4, rst|ack
	return p.reply(b, 16)
}

// reply wraps body in an IP header going back to the sender. sumAt is where
// the checksum goes in body.
func (p packet) reply(body []byte, sumAt int) []byte {
	pseudo := append(append(clone(p.dst), p.src...), 0, p.proto, byte(len(body)>>8), byte(len(body)))
	sum := checksum(pseudo, body)
	if sum == 0 && p.proto == protoUDP {
		sum = 0xffff // zero means "no checksum"
	}
	binary.BigEndian.PutUint16(body[sumAt:], sum)
	var h []byte
	if len(p.src) == 4 {
		h = make([]byte, 20)
		h[0], h[8], h[9] = 0x45, 64, p.proto
		binary.BigEndian.PutUint16(h[2:], uint16(20+len(body)))
		copy(h[12:], p.dst)
		copy(h[16:], p.src)
		binary.BigEndian.PutUint16(h[10:], checksum(h))
	} else {
		h = make([]byte, 40)
		h[0], h[6], h[7] = 0x60, p.proto, 64
		binary.BigEndian.PutUint16(h[4:], uint16(len(body)))
		copy(h[8:], p.dst)
		copy(h[24:], p.src)
	}
	return append(h, body...)
}

// checksum is the Internet checksum. Every part but the last must have an
// even length.
func checksum(parts ...[]byte) uint16 {
	var sum uint32
	for _, b := range parts {
		for i := 0; i+1 < len(b); i += 2 {
			sum += uint32(b[i])<<8 | uint32(b[i+1])
		}
		if len(b)%2 == 1 {
			sum += uint32(b[len(b)-1]) << 8
		}
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}
