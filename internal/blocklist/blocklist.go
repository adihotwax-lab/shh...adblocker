// Package blocklist parses ad and tracker lists and answers whether a domain
// is on them.
package blocklist

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"net/netip"
	"strings"
)

// builtin is a snapshot of the StevenBlack hosts list (MIT, see
// builtin-LICENSE.txt), so blocking works before the first download.
//
//go:embed builtin.hosts.gz
var builtin []byte

// Set is an immutable collection of rules once it has been built.
type Set struct {
	exact  map[string]struct{} // hosts-file entries: this name only
	suffix map[string]struct{} // adblock entries: this name and its subdomains
	except map[string]struct{} // @@ entries: never block this name or its subdomains
}

func NewSet() *Set {
	return &Set{
		exact:  map[string]struct{}{},
		suffix: map[string]struct{}{},
		except: map[string]struct{}{},
	}
}

// Len is the number of blocking rules.
func (s *Set) Len() int { return len(s.exact) + len(s.suffix) }

// Blocks reports whether name should be blocked. name must be normalized.
func (s *Set) Blocks(name string) bool {
	_, blocked := s.exact[name]
	for d := name; d != ""; d = Parent(d) {
		if _, ok := s.except[d]; ok {
			return false
		}
		if _, ok := s.suffix[d]; ok {
			blocked = true
		}
	}
	return blocked
}

// Parent drops the leftmost label, returning "" after the last one.
func Parent(name string) string {
	_, rest, _ := strings.Cut(name, ".")
	return rest
}

// Add reads one list into the set and returns how many blocking rules it held.
// It understands hosts files, plain domain lists and adblock-style ||domain^
// rules. Rules that only make sense inside a browser are skipped.
func (s *Set) Add(r io.Reader) (int, error) {
	n := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == '!' || line[0] == '[' {
			continue
		}
		if rule, ok := strings.CutPrefix(line, "@@||"); ok {
			if d, ok := adblockDomain(rule); ok {
				s.except[d] = struct{}{}
			}
			continue
		}
		if rule, ok := strings.CutPrefix(line, "||"); ok {
			if d, ok := adblockDomain(rule); ok {
				s.suffix[d] = struct{}{}
				n++
			}
			continue
		}
		// Only " #" starts a comment. "site.com##.banner" is a browser-only rule
		// and must not turn into a rule against site.com.
		line, _, _ = strings.Cut(strings.ReplaceAll(line, "\t", " "), " #")
		fields := strings.Fields(line)
		if len(fields) > 1 {
			if _, err := netip.ParseAddr(fields[0]); err != nil {
				continue
			}
			fields = fields[1:]
		}
		for _, f := range fields {
			if d, ok := Normalize(f); ok {
				s.exact[d] = struct{}{}
				n++
			}
		}
	}
	return n, sc.Err()
}

func adblockDomain(rule string) (string, bool) {
	d, ok := strings.CutSuffix(rule, "^")
	if !ok {
		return "", false // has a path or browser-only options
	}
	return Normalize(d)
}

// AddBuiltin adds the embedded snapshot.
func (s *Set) AddBuiltin() error {
	zr, err := gzip.NewReader(bytes.NewReader(builtin))
	if err != nil {
		return err
	}
	_, err = s.Add(zr)
	return err
}

// Normalize lowercases a domain, drops a trailing dot and checks that it is a
// plausible multi-label name (not an IP address, URL or bare word).
func Normalize(d string) (string, bool) {
	d = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
	if len(d) > 253 || !strings.Contains(d, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return "", false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 {
			return "", false
		}
		for _, c := range []byte(label) {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "", false
			}
		}
	}
	return d, true
}
