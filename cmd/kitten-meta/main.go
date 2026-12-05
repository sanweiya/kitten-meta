// Command kitten-meta is the Bubble Tea proxy console.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/sanweiya/kitten-meta/internal/app"
	"github.com/sanweiya/kitten-meta/internal/version"
)

func main() {
	var opts app.Options
	flag.StringVar(&opts.Page, "page", "", "initial page: overview, proxies, profiles, connections, rules, logs, settings")
	flag.BoolVar(&opts.Desktop, "desktop", false, "desktop-shortcut mode (honours the silent-start setting)")
	flag.BoolVar(&opts.NoTray, "no-tray", false, "do not start the tray companion")
	flag.BoolVar(&opts.Show, "show", false, "wake an already running instance")
	flag.StringVar(&opts.Socket, "socket", "", "override the control socket path")
	flag.BoolVar(&opts.Debug, "debug", false, "also log to stderr")
	flag.BoolVar(&opts.Version, "version", false, "print version")
	flag.BoolVar(&opts.NoColor, "no-color", false, "disable color output")
	flag.Parse()
	if opts.Version {
		fmt.Printf("%s %s (%s, %s)\n", version.AppName, version.Version, version.Commit, version.BuildTime)
		return
	}
	if err := app.Run(opts); err != nil {
		fmt.Fprintln(os.Stderr, "kitten-meta:", err)
		os.Exit(1)
	}
}
