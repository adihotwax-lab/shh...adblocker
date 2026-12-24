package winsys

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"

	"shh/internal/app"
	"shh/internal/dashboard"
	"shh/internal/resolver"
)

const (
	serviceName  = "Shh"
	enforceEvery = 3 * time.Second
	maxLogSize   = 1 << 20
)

// PublicDNS is used only if none of the network's own servers respond.
var PublicDNS = []string{"1.1.1.1:53", "9.9.9.9:53"}

// RunService is what Windows starts at boot.
func RunService(version string) error {
	return svc.Run(serviceName, &service{version})
}

type service struct{ version string }

func (s *service) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending, WaitHint: 30000}
	dir := dataDir()
	os.MkdirAll(dir, 0o755)
	logPath := filepath.Join(dir, "shh.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > maxLogSize {
		os.Rename(logPath, logPath+".old")
	}
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	log.Printf("starting version %s", s.version)

	stop, err := s.start(dir)
	if err != nil {
		log.Printf("could not start: %v", err)
		// Never leave the laptop pointing at a DNS server that isn't there.
		if rerr := guardFor(dir, true).Restore(); rerr != nil {
			log.Printf("restoring DNS: %v", rerr)
		}
		return true, 1
	}
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range req {
		switch c.Cmd {
		case svc.Interrogate:
			st <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			st <- svc.Status{State: svc.StopPending, WaitHint: 15000}
			stop()
			log.Print("stopped")
			return false, 0
		}
	}
	return false, 0
}

func guardFor(dir string, v6 bool) *DNSGuard {
	return NewDNSGuard(filepath.Join(dir, "original-dns.json"), v6)
}

func (s *service) start(dir string) (stop func(), err error) {
	a, err := app.New(dir)
	if err != nil {
		return nil, err
	}
	a.OnChange = FlushDNS
	r := &resolver.Resolver{Policy: a, Fallback: PublicDNS}

	stop4, err := listen(r, net.JoinHostPort(loop4, "53"))
	if err != nil {
		return nil, fmt.Errorf("another program is already using the DNS port: %w", err)
	}
	stop6, err := r.Listen(net.JoinHostPort(loop6, "53"))
	if err != nil {
		log.Printf("not listening on IPv6: %v", err)
	}
	g := guardFor(dir, stop6 != nil)
	r.Upstreams = g.Upstreams
	g.Learn()

	ctx, cancel := context.WithCancel(context.Background())
	enforced := make(chan struct{})
	go func() {
		defer close(enforced)
		t := time.NewTicker(enforceEvery)
		defer t.Stop()
		for {
			g.Enforce()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go a.KeepUpdated(ctx)

	web := &http.Server{Addr: dashboard.Addr, Handler: dashboard.Handler(a, s.version, addonDir(), g.Adapters), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := web.ListenAndServe(); err != http.ErrServerClosed {
			log.Printf("control page: %v", err)
		}
	}()

	return func() {
		cancel()
		<-enforced
		// Hand DNS back before the resolver goes away, so there is no gap.
		if err := g.Restore(); err != nil {
			log.Printf("restoring DNS: %v", err)
		}
		web.Close()
		stop4()
		if stop6 != nil {
			stop6()
		}
	}, nil
}

// listen retries for a moment, because a previous copy may still be closing.
func listen(r *resolver.Resolver, addr string) (stop func(), err error) {
	for range 8 {
		if stop, err = r.Listen(addr); err == nil {
			return stop, nil
		}
		time.Sleep(time.Second)
	}
	return nil, err
}
