package blocklist

import (
	"strings"
	"testing"
)

func TestFormats(t *testing.T) {
	s := NewSet()
	n, err := s.Add(strings.NewReader(`# comment
! comment
[Adblock Plus]
127.0.0.1 localhost
0.0.0.0 0.0.0.0
0.0.0.0 Ads.Example.com # trailing
plain.example.net
||wide.example.org^
||shop.example/path^
||opts.example^$third-party
@@||good.wide.example.org^
example.com##.banner
`))
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || s.Len() != 3 {
		t.Fatalf("rules = %d, len = %d, want 3", n, s.Len())
	}
	for name, want := range map[string]bool{
		"ads.example.com":           true,
		"sub.ads.example.com":       false, // hosts entries match one name only
		"example.com":               false,
		"plain.example.net":         true,
		"wide.example.org":          true,
		"a.b.wide.example.org":      true,
		"notwide.example.org":       false,
		"good.wide.example.org":     false,
		"cdn.good.wide.example.org": false,
		"opts.example":              false,
		"localhost":                 false,
	} {
		if got := s.Blocks(name); got != want {
			t.Errorf("Blocks(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestBuiltin(t *testing.T) {
	s := NewSet()
	if err := s.AddBuiltin(); err != nil {
		t.Fatal(err)
	}
	if s.Len() < 50000 {
		t.Fatalf("builtin list has only %d rules", s.Len())
	}
	if !s.Blocks("ad.doubleclick.net") || s.Blocks("github.com") {
		t.Fatal("builtin list gives wrong answers")
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM.": "example.com", "1.2.3.4": "", "http://a.com": "", "word": "", "a..b": "", "::1": "",
	} {
		if got, _ := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
