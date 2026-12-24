package main

import (
	"fmt"
	"os"
	"slices"

	"shh/internal/winsys"
)

func platformMain(args []string) {
	cmd := "setup"
	if len(args) > 0 {
		cmd = args[0]
	}
	quiet := slices.Contains(args, "--quiet")

	var err error
	switch cmd {
	case "service":
		err = winsys.RunService(version)
		quiet = true
	case "setup": // double-clicked
		question := "Install Shh and block ads in every browser and app on this laptop?"
		if winsys.Installed() {
			question = "Shh is already installed. Update it to version " + version + "? Your rules are kept."
		}
		if !winsys.Ask(question) {
			return
		}
		if err = winsys.Install(version); err == nil {
			winsys.OpenDashboard()
		}
	case "install":
		err = winsys.Install(version)
	case "uninstall":
		if !quiet && !winsys.Ask("Remove Shh and go back to your previous DNS settings?") {
			return
		}
		if err = winsys.Uninstall(); err == nil && !quiet {
			winsys.Tell("Shh is removed and your DNS settings are back to what they were.")
		}
	case "restore-dns":
		err = winsys.RestoreDNS()
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if !quiet {
			winsys.Warn("Something went wrong.\n\n" + err.Error())
		}
		os.Exit(1)
	}
}
