// Command kitten-meta-daemon owns the mihomo core and the tray companion. It
// stays alive when the terminal TUI closes.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/sanweiya/kitten-meta/internal/daemon"
	"github.com/sanweiya/kitten-meta/internal/version"
)

func main() {
	if _, ok := os.LookupEnv("GOGC"); !ok {
		debug.SetGCPercent(30)
	}
	if _, ok := os.LookupEnv("GOMEMLIMIT"); !ok {
		debug.SetMemoryLimit(16 << 20)
	}
	var (
		socket = flag.String("socket", "", "control socket path")
		noTray = flag.Bool("no-tray", false, "do not start the tray companion")
		debug  = flag.Bool("debug", false, "also log to stderr")
		ver    = flag.Bool("version", false, "print version")
	)
	flag.Parse()
	if *ver {
		fmt.Printf("%s daemon %s (%s)\n", version.AppName, version.Version, version.Commit)
		return
	}
	if err := daemon.Run(daemon.Options{Socket: *socket, NoTray: *noTray, Debug: *debug}); err != nil {
		fmt.Fprintln(os.Stderr, "kitten-meta-daemon:", err)
		os.Exit(1)
	}
}
