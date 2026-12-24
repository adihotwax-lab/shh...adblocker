//go:build !windows

package main

import (
	"fmt"
	"os"
)

func platformMain([]string) {
	fmt.Fprintln(os.Stderr, "Shh installs on Windows. For development, use: shh run")
	os.Exit(2)
}
