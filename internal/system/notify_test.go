package system

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTerminalArgs(t *testing.T) {
	bin := "/home/me/.local/bin/kitten-meta"
	cases := []struct {
		base string
		want []string
	}{
		{"gnome-terminal.wrapper", []string{"-T", "Kitten Meta", "-e", bin, "--page=settings"}},
		{"gnome-terminal", []string{"--title=Kitten Meta", "--", bin, "--page=settings"}},
		{"xfce4-terminal", []string{"--title=Kitten Meta", "-x", bin, "--page=settings"}},
		{"konsole", []string{"-p", "tabtitle=Kitten Meta", "-e", bin, "--page=settings"}},
		{"xterm", []string{"-e", bin, "--page=settings"}},
	}
	for _, c := range cases {
		got := terminalArgs(c.base, bin, "--page=settings")
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s: got %q want %q", c.base, got, c.want)
		}
	}
}

func TestOpenURIDoesNotKillDetachedProcess(t *testing.T) {
	binDir := t.TempDir()
	outFile := filepath.Join(binDir, "opened.txt")
	script := filepath.Join(binDir, "xdg-open")
	body := "#!/bin/sh\nsleep 0.08\necho \"$1\" > " + outFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	if err := OpenURI("https://example.com"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(outFile); err == nil && len(data) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("xdg-open child was killed before completing")
}
