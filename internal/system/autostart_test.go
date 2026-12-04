package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutostartLaunchesDaemonWithoutTerminal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	exe := "/home/user/.local/bin/kitten-meta-daemon"
	if err := SetAutostart(true, exe); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(AutostartPath())
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "Exec="+exe) {
		t.Fatalf("missing Exec: %s", text)
	}
	if !strings.Contains(text, "Terminal=false") {
		t.Fatalf("autostart must not open a terminal: %s", text)
	}
	if !AutostartEnabled() {
		t.Fatal("entry not detected")
	}
	if err := SetAutostart(false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "autostart", "kitten-meta.desktop")); !os.IsNotExist(err) {
		t.Fatal("entry not removed")
	}
}
