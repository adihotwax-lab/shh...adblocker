//go:build unix

// Package mobile is the part of Shh that runs inside the Android app. gomobile
// turns its exported names into Java classes.
package mobile

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"shh/internal/app"
	"shh/internal/resolver"
)

// Core holds the lists, rules and DNS answers. It outlives the VPN, so the
// app can show rules and history while blocking is off.
type Core struct {
	app       *app.App
	version   string
	resolver  *resolver.Resolver
	upstreams atomic.Pointer[[]string]

	mu   sync.Mutex
	stop func()
}

// NewCore loads settings and lists from dir. It is slow enough to keep off
// the UI thread.
func NewCore(dir, version string) (*Core, error) {
	a, err := app.New(dir)
	if err != nil {
		return nil, err
	}
	c := &Core{app: a, version: version}
	c.upstreams.Store(&[]string{})
	c.resolver = &resolver.Resolver{
		Policy:    a,
		Upstreams: func() []string { return *c.upstreams.Load() },
		Fallback:  []string{"1.1.1.1:53", "9.9.9.9:53"},
	}
	return c, nil
}

// SetUpstreams takes the network's own DNS servers, separated by commas.
func (c *Core) SetUpstreams(csv string) {
	ups := []string{}
	for _, ip := range strings.Split(csv, ",") {
		if s, ok := resolver.UsableUpstream(ip); ok {
			ups = append(ups, s)
		}
	}
	c.upstreams.Store(&ups)
}

// Start answers lookups arriving on the VPN's file descriptor, which it takes
// over and closes. A previous one is stopped first.
func (c *Core) Start(fd int) error {
	f, err := openTun(fd)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop != nil {
		c.stop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.stop = func() { cancel(); f.Close() }
	go serve(f, c.resolver)
	go c.app.KeepUpdated(ctx)
	return nil
}

// Stop closes the VPN's file descriptor, which ends the VPN.
func (c *Core) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop != nil {
		c.stop()
		c.stop = nil
	}
}

// Status returns the same JSON the Windows control page uses.
func (c *Core) Status() (string, error) {
	b, err := json.Marshal(struct {
		app.Status
		Version string `json:"version"`
	}{c.app.Status(), c.version})
	return string(b), err
}

// Pause lets ads through for some minutes. Zero ends the pause.
func (c *Core) Pause(minutes int) error {
	return c.app.SetEnabled(minutes <= 0, time.Duration(minutes)*time.Minute)
}

// SetRule makes a domain always allowed or blocked, or removes its rule.
func (c *Core) SetRule(domain, action string) error { return c.app.SetRule(domain, action) }

// Update downloads the lists now.
func (c *Core) Update() error {
	if err := c.app.Update(context.Background()); err != nil {
		return fmt.Errorf("some lists could not be updated: %w", err)
	}
	return nil
}
