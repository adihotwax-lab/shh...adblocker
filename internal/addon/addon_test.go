package addon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReplacesOldCopy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "extension")
	os.MkdirAll(dir, 0o755)
	stale := filepath.Join(dir, "stale.js")
	os.WriteFile(stale, nil, 0o644)
	if err := Write(dir, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("old file was left behind")
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil || m.Version != "1.2.3" {
		t.Errorf("version %q, err %v", m.Version, err)
	}
}
