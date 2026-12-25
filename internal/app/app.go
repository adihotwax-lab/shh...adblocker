// Package app holds the blocker's state: settings, lists, user rules and
// statistics. It has no platform-specific code.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"

	"shh/internal/blocklist"
)

const (
	updateEvery = 24 * time.Hour
	retryEvery  = 15 * time.Minute
	maxListSize = 64 << 20
	minRules    = 1000 // a smaller download is an error page, not a list
	recentSize  = 300
	maxTracked  = 5000
)

var defaultLists = []string{
	"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/multi.txt",
	"https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts",
}

// leaveAlone holds sites that are never blocked, including their subdomains,
// unless the user blocks them. JioHotstar users report accounts being locked
// for a day after ad blocking, so even its trackers get through:
// https://github.com/uBlockOrigin/uAssets/issues/35246
var leaveAlone = map[string]bool{
	"hotstar.com":              true,
	"jiohotstar.com":           true,
	"hotstarext.com":           true,
	"hotstar.pubnub.net":       true,
	"hotstar.worldgravity.com": true,
	"cws-hotstar.conviva.com":  true,
}

type Settings struct {
	Enabled bool     `json:"enabled"`
	Lists   []string `json:"lists"`
	Allow   []string `json:"allow"`
	Block   []string `json:"block"`
}

type Query struct {
	Time    time.Time `json:"time"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Blocked bool      `json:"blocked"`
}

type Count struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Status struct {
	Enabled     bool       `json:"enabled"`
	PausedUntil *time.Time `json:"pausedUntil,omitempty"`
	Rules       int        `json:"rules"`
	ListsAt     *time.Time `json:"listsUpdated,omitempty"`
	ListError   string     `json:"listError,omitempty"`
	Since       time.Time  `json:"since"`
	Total       int        `json:"total"`
	Blocked     int        `json:"blocked"`
	Top         []Count    `json:"top"`
	Recent      []Query    `json:"recent"`
	Allow       []string   `json:"allow"`
	Block       []string   `json:"block"`
	Browsers    []Browser  `json:"browsers"`
}

// Browser is one that runs the YouTube add-on.
type Browser struct {
	Name     string    `json:"name"`
	LastSeen time.Time `json:"lastSeen"`
}

type App struct {
	dir string
	set atomic.Pointer[blocklist.Set]

	// OnChange runs after anything that changes answers, so the platform can
	// drop its own DNS cache.
	OnChange func()

	updating sync.Mutex

	mu          sync.Mutex
	settings    Settings
	allow       map[string]bool
	block       map[string]bool
	pausedUntil time.Time
	listsAt     time.Time
	listErr     string
	since       time.Time
	total       int
	blocked     int
	recent      []Query
	top         map[string]int
	browsers    map[string]time.Time
}

// New loads settings and lists from dir. It works offline: cached lists are
// used if there are any, otherwise the built-in snapshot.
func New(dir string) (*App, error) {
	if err := os.MkdirAll(filepath.Join(dir, "lists"), 0o755); err != nil {
		return nil, err
	}
	a := &App{dir: dir, since: time.Now(), top: map[string]int{}, browsers: map[string]time.Time{}, OnChange: func() {}}
	a.settings = Settings{Enabled: true, Lists: slices.Clone(defaultLists)}
	if b, err := os.ReadFile(a.settingsPath()); err == nil {
		if err := json.Unmarshal(b, &a.settings); err != nil {
			log.Printf("settings are unreadable, using defaults: %v", err)
			a.settings = Settings{Enabled: true, Lists: slices.Clone(defaultLists)}
		}
	}
	a.indexRules()
	if err := a.loadLists(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *App) settingsPath() string { return filepath.Join(a.dir, "settings.json") }

func (a *App) listPath(url string) string {
	return filepath.Join(a.dir, "lists", fmt.Sprintf("%x", sha256.Sum256([]byte(url)))[:16]+".txt")
}

func (a *App) indexRules() {
	a.allow, a.block = map[string]bool{}, map[string]bool{}
	for _, d := range a.settings.Allow {
		a.allow[d] = true
	}
	for _, d := range a.settings.Block {
		a.block[d] = true
	}
}

func (a *App) loadLists() error {
	a.mu.Lock()
	urls := slices.Clone(a.settings.Lists)
	a.mu.Unlock()
	set := blocklist.NewSet()
	var oldest time.Time
	for _, u := range urls {
		f, err := os.Open(a.listPath(u))
		if err != nil {
			continue
		}
		if info, err := f.Stat(); err == nil && (oldest.IsZero() || info.ModTime().Before(oldest)) {
			oldest = info.ModTime()
		}
		_, err = set.Add(f)
		f.Close()
		if err != nil {
			log.Printf("reading cached list %s: %v", u, err)
		}
	}
	if set.Len() < minRules {
		if err := set.AddBuiltin(); err != nil {
			return err
		}
	}
	a.set.Store(set)
	a.mu.Lock()
	a.listsAt = oldest
	a.mu.Unlock()
	return nil
}

// KeepUpdated refreshes the lists once a day until ctx ends.
func (a *App) KeepUpdated(ctx context.Context) {
	for {
		a.mu.Lock()
		wait := time.Until(a.listsAt.Add(updateEvery))
		a.mu.Unlock()
		if wait <= 0 {
			wait = updateEvery
			if err := a.Update(ctx); err != nil {
				log.Printf("list update: %v", err)
				wait = retryEvery
			}
		}
		// Wake at least hourly: timers don't advance while a laptop sleeps.
		select {
		case <-ctx.Done():
			return
		case <-time.After(min(wait, time.Hour)):
		}
	}
}

// Update downloads every list. A list that fails keeps its previous copy.
func (a *App) Update(ctx context.Context) error {
	a.updating.Lock()
	defer a.updating.Unlock()
	a.mu.Lock()
	urls := slices.Clone(a.settings.Lists)
	a.mu.Unlock()
	var errs []error
	for _, u := range urls {
		if err := a.download(ctx, u); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u, err))
		}
	}
	err := errors.Join(errs...)
	a.mu.Lock()
	a.listErr = ""
	if err != nil {
		a.listErr = err.Error()
	}
	a.mu.Unlock()
	if len(errs) < len(urls) {
		if lerr := a.loadLists(); lerr != nil {
			return errors.Join(err, lerr)
		}
		a.OnChange()
	}
	return err
}

func (a *App) download(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Join(a.dir, "lists"), "download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := blocklist.NewSet().Add(io.TeeReader(io.LimitReader(resp.Body, maxListSize), tmp))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n < minRules {
		return fmt.Errorf("only %d rules, keeping the previous copy", n)
	}
	return os.Rename(tmp.Name(), a.listPath(url))
}

// Blocks implements resolver.Policy.
func (a *App) Blocks(name string) (blocked, final bool) {
	a.mu.Lock()
	off := !a.active()
	if !off {
		// The most specific rule wins, so "allow shop.example.com" works
		// alongside "block example.com".
		for d := name; d != ""; d = blocklist.Parent(d) {
			if a.allow[d] {
				a.mu.Unlock()
				return false, true
			}
			if a.block[d] {
				a.mu.Unlock()
				return true, true
			}
		}
	}
	a.mu.Unlock()
	if off {
		return false, true
	}
	for d := name; d != ""; d = blocklist.Parent(d) {
		if leaveAlone[d] {
			return false, true
		}
	}
	return a.set.Load().Blocks(name), false
}

// Record implements resolver.Policy. History is kept in memory only.
func (a *App) Record(name string, qtype uint16, blocked bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.total++
	if blocked {
		a.blocked++
		if _, seen := a.top[name]; seen || len(a.top) < maxTracked {
			a.top[name]++
		}
	}
	// Browsers ask for A, AAAA and HTTPS at once; show that as one line.
	now := time.Now()
	for i := len(a.recent) - 1; i >= 0 && now.Sub(a.recent[i].Time) < 2*time.Second; i-- {
		if a.recent[i].Name == name && a.recent[i].Blocked == blocked {
			return
		}
	}
	if len(a.recent) >= recentSize {
		a.recent = slices.Delete(a.recent, 0, len(a.recent)-recentSize+1)
	}
	a.recent = append(a.recent, Query{now, name, dns.TypeToString[qtype], blocked})
}

func (a *App) Status() Status {
	set := a.set.Load()
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Status{
		Enabled: a.settings.Enabled, Rules: set.Len(), ListError: a.listErr,
		Since: a.since, Total: a.total, Blocked: a.blocked,
		Top: []Count{}, Recent: slices.Clone(a.recent),
		Allow: append([]string{}, a.settings.Allow...),
		Block: append([]string{}, a.settings.Block...),
	}
	if s.Recent == nil {
		s.Recent = []Query{}
	}
	slices.Reverse(s.Recent)
	if t := a.pausedUntil; time.Now().Before(t) {
		s.PausedUntil = &t
	}
	if t := a.listsAt; !t.IsZero() {
		s.ListsAt = &t
	}
	s.Browsers = []Browser{}
	for n, t := range a.browsers {
		s.Browsers = append(s.Browsers, Browser{n, t})
	}
	sort.Slice(s.Browsers, func(i, j int) bool { return s.Browsers[i].Name < s.Browsers[j].Name })
	for n, c := range a.top {
		s.Top = append(s.Top, Count{n, c})
	}
	sort.Slice(s.Top, func(i, j int) bool {
		if s.Top[i].Count != s.Top[j].Count {
			return s.Top[i].Count > s.Top[j].Count
		}
		return s.Top[i].Name < s.Top[j].Name
	})
	if len(s.Top) > 10 {
		s.Top = s.Top[:10]
	}
	return s
}

// SeenBrowser notes that a browser's add-on checked in, and reports whether
// it should be blocking right now.
func (a *App) SeenBrowser(name string) (active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	const maxBrowsers = 10
	if _, known := a.browsers[name]; name != "" && len(name) <= 40 && (known || len(a.browsers) < maxBrowsers) {
		a.browsers[name] = time.Now()
	}
	return a.active()
}

func (a *App) active() bool {
	return a.settings.Enabled && !time.Now().Before(a.pausedUntil)
}

// SetEnabled turns blocking on, or off for a while (pause > 0) or for good.
func (a *App) SetEnabled(on bool, pause time.Duration) error {
	return a.change(func() {
		a.pausedUntil = time.Time{}
		if !on && pause > 0 {
			a.settings.Enabled = true
			a.pausedUntil = time.Now().Add(pause)
			return
		}
		a.settings.Enabled = on
	})
}

// SetRule makes domain always allowed or always blocked, or removes its rule.
func (a *App) SetRule(domain, action string) error {
	d, ok := blocklist.Normalize(domain)
	if !ok {
		return fmt.Errorf("%q is not a domain name", domain)
	}
	if action != "allow" && action != "block" && action != "remove" {
		return fmt.Errorf("unknown action %q", action)
	}
	return a.change(func() {
		is := func(s string) bool { return s == d }
		a.settings.Allow = slices.DeleteFunc(a.settings.Allow, is)
		a.settings.Block = slices.DeleteFunc(a.settings.Block, is)
		switch action {
		case "allow":
			a.settings.Allow = append(a.settings.Allow, d)
		case "block":
			a.settings.Block = append(a.settings.Block, d)
		}
		a.indexRules()
	})
}

func (a *App) change(f func()) error {
	a.mu.Lock()
	f()
	b, err := json.MarshalIndent(a.settings, "", "  ")
	if err == nil {
		err = WriteFile(a.settingsPath(), b)
	}
	a.mu.Unlock()
	a.OnChange()
	return err
}

// WriteFile replaces path in one step, so a crash can't leave half a file.
func WriteFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
