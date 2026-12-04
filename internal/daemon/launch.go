package daemon

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cx/kitten-meta/internal/system"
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
	term := system.TerminalHint()
	if term == "" {
		system.Notify("Kitten Meta", "没有找到可用的终端模拟器")
		return
	}
	args := []string{}
	if page != "" {
		args = append(args, "--page="+page)
	}
	var cmd *exec.Cmd
	switch filepath.Base(term) {
	case "gnome-terminal":
		cmd = exec.Command(term, append([]string{"--title=Kitten Meta", "--", bin}, args...)...)
	case "xfce4-terminal":
		cmd = exec.Command(term, append([]string{"--title=Kitten Meta", "-x", bin}, args...)...)
	case "konsole":
		cmd = exec.Command(term, append([]string{"-p", "tabtitle=Kitten Meta", "-e", bin}, args...)...)
	default:
		cmd = exec.Command(term, append([]string{"-e", bin}, args...)...)
	}
	if err := cmd.Start(); err != nil {
		system.Notify("Kitten Meta", "启动终端失败："+err.Error())
	}
}
