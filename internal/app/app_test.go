package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newApp(t *testing.T, dir string) *App {
	t.Helper()
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func blocks(a *App, n string) bool { b, _ := a.Blocks(n); return b }

func TestRulesPersistAndMostSpecificWins(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir)
	for _, r := range [][2]string{{"Example.com", "block"}, {"shop.example.com", "allow"}, {"ad.doubleclick.net", "allow"}} {
		if err := a.SetRule(r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	if a.SetRule("not a domain", "block") == nil || a.SetRule("a.com", "nope") == nil {
		t.Error("bad input accepted")
	}
	a = newApp(t, dir)
	for n, want := range map[string]bool{
		"example.com": true, "x.example.com": true, "shop.example.com": false, "a.shop.example.com": false,
		"ad.doubleclick.net": false, "github.com": false,
	} {
		if blocks(a, n) != want {
			t.Errorf("Blocks(%s) != %v", n, want)
		}
	}
	a.SetRule("ad.doubleclick.net", "remove")
	if !blocks(a, "ad.doubleclick.net") {
		t.Error("removing the rule did not bring back the list's answer")
	}
}

func TestPauseAndOff(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir)
	const ad = "ad.doubleclick.net"
	a.SetEnabled(false, 50*time.Millisecond)
	if blocks(a, ad) || a.Status().PausedUntil == nil {
		t.Error("pause did not pause")
	}
	time.Sleep(60 * time.Millisecond)
	if !blocks(a, ad) {
		t.Error("pause did not end")
	}
	a.SetEnabled(false, 0)
	if blocks(newApp(t, dir), ad) {
		t.Error("off was forgotten after a restart")
	}
	a.SetEnabled(true, 0)
	if !blocks(a, ad) {
		t.Error("could not turn back on")
	}
}

func TestUpdateKeepsGoodCopy(t *testing.T) {
	body := &strings.Builder{}
	for i := range minRules {
		fmt.Fprintf(body, "||ad%d.test.example^\n", i)
	}
	page := body.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(page)) }))
	defer srv.Close()

	dir := t.TempDir()
	a := newApp(t, dir)
	a.settings.Lists = []string{srv.URL}
	if err := a.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	page = "<html>Sign in to the Wi-Fi</html>"
	if a.Update(context.Background()) == nil || a.Status().ListError == "" {
		t.Error("a login page was accepted as a list")
	}
	if !blocks(a, "ad7.test.example") {
		t.Error("previous copy was lost")
	}
}

func TestRecord(t *testing.T) {
	a := newApp(t, t.TempDir())
	for i := range recentSize + 50 {
		a.Record(fmt.Sprint(i, ".example"), 1, i%2 == 0)
	}
	a.Record("same.example", 1, true)
	a.Record("same.example", 28, true)
	s := a.Status()
	if len(s.Recent) != recentSize || s.Recent[0].Name != "same.example" || s.Recent[1].Name == "same.example" {
		t.Errorf("recent = %d entries, first %v", len(s.Recent), s.Recent[:2])
	}
	if s.Total != recentSize+52 || s.Top[0].Count != 2 {
		t.Errorf("total %d top %v", s.Total, s.Top[0])
	}
}

func TestLeaveAlone(t *testing.T) {
	a := newApp(t, t.TempDir())
	const tracker = "hb-analytics.hotstar.com"
	if !a.set.Load().Blocks(tracker) {
		t.Fatal("the lists no longer block this name, so the test proves nothing")
	}
	if blocked, final := a.Blocks(tracker); blocked || !final {
		t.Error("a JioHotstar name is still blocked")
	}
	if blocks(a, "nothotstar.com") || !blocks(a, "ad.doubleclick.net") {
		t.Error("the exception reaches too far")
	}
	a.SetRule("hotstar.com", "block")
	if !blocks(a, tracker) {
		t.Error("the user's own rule must win")
	}
}
