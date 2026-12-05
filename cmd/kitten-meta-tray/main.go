// Command kitten-meta-tray is the standalone system-tray companion.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/tray"
	"github.com/sanweiya/kitten-meta/internal/version"
)

func main() {
	if _, ok := os.LookupEnv("GOGC"); !ok {
		debug.SetGCPercent(25)
	}
	if _, ok := os.LookupEnv("GOMEMLIMIT"); !ok {
		debug.SetMemoryLimit(8 << 20)
	}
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
