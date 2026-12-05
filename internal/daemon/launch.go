package daemon

import (
	"os"
	"os/exec"

	"github.com/sanweiya/kitten-meta/internal/system"
)

func findDaemonBinary() string {
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	if p, err := exec.LookPath("kitten-meta-daemon"); err == nil {
		return p
	}
	return ""
}

func launchTUI(page string) {
	bin := findTUI()
	if bin == "" {
		system.Notify("Kitten Meta", "找不到 kitten-meta 主程序")
		return
	}
	args := []string{}
	if page != "" {
		args = append(args, "--page="+page)
	}
	if err := system.LaunchTerminal(bin, args...); err != nil {
		system.Notify("Kitten Meta", "启动终端失败："+err.Error())
	}
}
