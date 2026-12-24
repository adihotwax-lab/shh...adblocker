// Package addon holds the browser extension that removes YouTube ads. DNS
// can't do that, because the ads come from the same servers as the videos.
package addon

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed extension
var files embed.FS

// Write puts the extension into dir, replacing an older copy. Browsers load it
// from there, and it reloads itself when its version changes.
func Write(dir, version string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	src, err := fs.Sub(files, "extension")
	if err != nil {
		return err
	}
	return fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		if name == "manifest.json" {
			b = []byte(strings.Replace(string(b), `"0.0.0"`, `"`+version+`"`, 1))
		}
		return os.WriteFile(filepath.Join(dir, name), b, 0o644)
	})
}
