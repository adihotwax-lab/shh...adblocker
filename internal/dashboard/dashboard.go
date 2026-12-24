// Package dashboard serves the control page on this computer only.
package dashboard

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"time"

	"shh/internal/app"
)

const (
	Addr = "127.0.0.1:7447"
	URL  = "http://" + Addr + "/"
)

//go:embed index.html
var page []byte

// Adapter is one network connection and whether its lookups come to us.
type Adapter struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	// OwnDNS marks connections Shh leaves alone on purpose, such as VPNs.
	OwnDNS  bool   `json:"ownDns,omitempty"`
	Problem string `json:"problem,omitempty"`
}

type status struct {
	app.Status
	Version  string    `json:"version"`
	Adapters []Adapter `json:"adapters"`
	AddonDir string    `json:"addonDir"`
}

// Handler serves the page and its API. adapters may return nil when the
// program isn't managing the system's DNS settings.
func Handler(a *app.App, version, addonDir string, adapters func() []Adapter) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, status{a.Status(), version, adapters(), addonDir}, nil)
	})
	mux.HandleFunc("POST /api/enabled", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled bool `json:"enabled"`
			Minutes int  `json:"minutes"`
		}
		if read(w, r, &in) {
			reply(w, struct{}{}, a.SetEnabled(in.Enabled, time.Duration(max(in.Minutes, 0))*time.Minute))
		}
	})
	mux.HandleFunc("POST /api/rule", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Domain, Action string }
		if read(w, r, &in) {
			reply(w, struct{}{}, a.SetRule(in.Domain, in.Action))
		}
	})
	// The browser add-on checks in here to learn whether to block, and which
	// version of itself is installed.
	mux.HandleFunc("POST /api/addon", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Browser string }
		if read(w, r, &in) {
			reply(w, map[string]any{"active": a.SeenBrowser(in.Browser), "version": version}, nil)
		}
	})
	mux.HandleFunc("POST /api/update", func(w http.ResponseWriter, r *http.Request) {
		reply(w, struct{}{}, a.Update(context.WithoutCancel(r.Context())))
	})
	return guard(mux)
}

// guard keeps websites out. Checking Host stops DNS rebinding, and requiring a
// custom header on writes stops other sites from posting to this address.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != Addr || r.Method != http.MethodGet && r.Header.Get("X-Shh") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}
