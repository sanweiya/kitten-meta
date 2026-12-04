package system

import (
	"reflect"
	"testing"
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
