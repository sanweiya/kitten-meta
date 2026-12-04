// Command kitten-meta-tray is the standalone system-tray companion.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/cx/kitten-meta/internal/paths"
	"github.com/cx/kitten-meta/internal/tray"
	"github.com/cx/kitten-meta/internal/version"
)

func main() {
	var (
		socket     = flag.String("socket", "", "Unix control socket path")
		parentPID  = flag.Int("parent-pid", 0, "exit when this process disappears")
		exitOnDisc = flag.Bool("exit-on-disconnect", true, "exit when the TUI disconnects")
		showVer    = flag.Bool("version", false, "print version")
	)
	flag.Parse()
	if *showVer {
		fmt.Printf("%s tray %s (%s)\n", version.AppName, version.Version, version.Commit)
		return
	}
	p := paths.Resolve()
	if *socket == "" {
		*socket = p.Socket
	}
	if err := tray.Run(tray.Options{
		Socket:           *socket,
		ExitOnDisconnect: *exitOnDisc,
		ParentPID:        *parentPID,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "kitten-meta-tray:", err)
		os.Exit(1)
	}
}
