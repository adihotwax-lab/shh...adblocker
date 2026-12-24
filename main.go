// Shh blocks ads and trackers for the whole computer by answering DNS lookups
// for ad domains itself.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"shh/internal/addon"
	"shh/internal/app"
	"shh/internal/dashboard"
	"shh/internal/resolver"
)

var version = "0.0.1" // set by build.sh; the add-on needs digits and dots

func main() {
	if len(os.Args) > 1 && os.Args[1] == "run" {
		if err := runForeground(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	platformMain(os.Args[1:])
}

// runForeground is for development, on any system. It doesn't change any
// system settings.
func runForeground(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:5353", "DNS address to listen on")
	upstream := fs.String("upstream", "1.1.1.1:53,9.9.9.9:53", "comma-separated DNS servers to forward to")
	data := fs.String("data", "shh-data", "folder for settings and lists")
	fs.Parse(args)

	a, err := app.New(*data)
	if err != nil {
		return err
	}
	ups := strings.Split(*upstream, ",")
	r := &resolver.Resolver{Policy: a, Upstreams: func() []string { return ups }}
	stop, err := r.Listen(*listen)
	if err != nil {
		return err
	}
	defer stop()
	go a.KeepUpdated(context.Background())
	log.Printf("DNS on %s, control page on %s", *listen, dashboard.URL)
	dir, err := filepath.Abs(filepath.Join(*data, "youtube-addon"))
	if err != nil {
		return err
	}
	if err := addon.Write(dir, version); err != nil {
		return err
	}
	none := func() []dashboard.Adapter { return nil }
	return http.ListenAndServe(dashboard.Addr, dashboard.Handler(a, version, dir, none))
}
