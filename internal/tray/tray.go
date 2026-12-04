// Package tray implements the separate kitten-meta-tray executable: a
// StatusNotifierItem and dbusmenu that talks to the TUI over a Unix socket.
package tray

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/cx/kitten-meta/internal/ipc"
	"github.com/cx/kitten-meta/internal/system"
)

// Options configures the tray process.
type Options struct {
	Socket           string
	ExitOnDisconnect bool
	ParentPID        int
}

// Run starts the tray and blocks until it is closed.
func Run(opts Options) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	t := &app{opts: opts}
	t.setCancel(cancel)
	sni, err := NewSNI(t.show, t.toggle, t.menu)
	if err != nil {
		return err
	}
	t.sni = sni
	defer sni.Close()
	client := ipc.NewClient(opts.Socket, t.onState, t.onGone)
	t.client = client
	client.Start(ctx)
	if opts.ParentPID > 0 {
		go t.watchParent(ctx)
	}
	log.Printf("托盘已启动：socket=%s", opts.Socket)
	<-ctx.Done()
	client.Stop()
	return nil
}

type app struct {
	opts   Options
	sni    *SNI
	client *ipc.Client

	mu            sync.Mutex
	connected     bool
	everConnected bool
	lastState     ipc.State
	goneTimer     *time.Timer
	quitOnce      sync.Once
	cancel        context.CancelFunc
}

func (a *app) setCancel(cancel context.CancelFunc) { a.cancel = cancel }

func (a *app) onState(state ipc.State) {
	a.mu.Lock()
	if a.connected && a.lastState.Equal(state) {
		a.mu.Unlock()
		return
	}
	a.connected = true
	a.everConnected = true
	a.lastState = state
	if a.goneTimer != nil {
		a.goneTimer.Stop()
		a.goneTimer = nil
	}
	a.mu.Unlock()
	a.sni.Update(state, true)
}

func (a *app) onGone() {
	a.mu.Lock()
	was := a.connected
	a.connected = false
	a.mu.Unlock()
	if was {
		a.sni.Update(ipc.State{}, false)
	}
	a.mu.Lock()
	ever := a.everConnected
	a.mu.Unlock()
	if a.opts.ExitOnDisconnect && ever {
		a.mu.Lock()
		if a.goneTimer == nil {
			a.goneTimer = time.AfterFunc(5*time.Second, func() {
				a.mu.Lock()
				ever := a.everConnected
				a.mu.Unlock()
				if ever {
					log.Printf("后台服务已断开，关闭托盘")
					a.quit()
				}
			})
		}
		a.mu.Unlock()
	}
}

func (a *app) quit() {
	a.quitOnce.Do(func() {
		if a.cancel != nil {
			a.cancel()
		}
	})
}

func (a *app) menu(id int32) {
	cmd, args, ok := a.sni.Action(id)
	if !ok {
		return
	}
	if cmd == ipc.CmdQuitTray {
		// Disconnected tray: nothing else is running.
		a.quit()
		return
	}
	timeout := 15 * time.Second
	progress := ""
	switch cmd {
	case ipc.CmdToggleCore:
		timeout, progress = 180*time.Second, "正在切换内核…"
	case ipc.CmdSetSystemProxy:
		timeout, progress = 180*time.Second, "正在应用系统代理设置…"
	case ipc.CmdSetTUN:
		timeout, progress = 180*time.Second, "正在应用 TUN 设置…"
	case ipc.CmdSetLAN:
		timeout, progress = 180*time.Second, "正在应用局域网设置…"
	case ipc.CmdSelectProfile:
		timeout, progress = 180*time.Second, "正在切换订阅…"
	case ipc.CmdUpdateProfile:
		timeout, progress = 180*time.Second, "正在更新订阅…"
	case ipc.CmdSetAutostart, ipc.CmdCopyEnv:
		timeout = 15 * time.Second
	case ipc.CmdQuit:
		timeout = 5 * time.Second
	}
	if progress != "" {
		system.Notify("Kitten Meta", progress)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := a.client.Call(ctx, cmd, args, nil); err != nil {
		log.Printf("托盘命令 %s 失败：%v", cmd, err)
		system.Notify("Kitten Meta 操作失败", err.Error())
		return
	}
	// The menu checkbox/tooltip is the feedback for normal toggles. Keep a
	// notification only for operations whose result is otherwise invisible.
	if cmd == ipc.CmdCopyEnv {
		system.Notify("Kitten Meta", "代理环境变量已复制")
	}
}

func (a *app) show() {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if connected {
		if err := a.client.Send(ipc.CmdShow, nil); err == nil {
			return
		}
	}
	launchTUI()
}

func (a *app) toggle() {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if connected {
		_ = a.client.Send(ipc.CmdToggleCore, nil)
	}
}

func (a *app) watchParent(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !processAlive(a.opts.ParentPID) {
				a.quit()
				return
			}
		}
	}
}

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return err == syscall.EPERM
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(stat)
	if i := lastIndexByte(s, ')'); i >= 0 {
		fields := fieldsAfter(s[i+1:])
		if len(fields) > 0 && fields[0] == "Z" {
			return false
		}
	}
	return true
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func fieldsAfter(s string) []string {
	var out []string
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

func launchTUI() {
	exe, err := os.Executable()
	if err != nil {
		system.Notify("Kitten Meta", "找不到主程序")
		return
	}
	bin := filepath.Join(filepath.Dir(exe), "kitten-meta")
	if _, err := os.Stat(bin); err != nil {
		if p, err := exec.LookPath("kitten-meta"); err == nil {
			bin = p
		} else {
			system.Notify("Kitten Meta", "找不到 kitten-meta，可执行文件未安装")
			return
		}
	}
	term := system.TerminalHint()
	if term == "" {
		system.Notify("Kitten Meta", "没有找到可用的终端模拟器")
		return
	}
	var cmd *exec.Cmd
	switch filepath.Base(term) {
	case "gnome-terminal":
		cmd = exec.Command(term, "--title=Kitten Meta", "--", bin)
	case "xfce4-terminal":
		cmd = exec.Command(term, "--title=Kitten Meta", "-x", bin)
	case "konsole":
		cmd = exec.Command(term, "-p", "tabtitle=Kitten Meta", "-e", bin)
	default:
		cmd = exec.Command(term, "-e", bin)
	}
	if err := cmd.Start(); err != nil {
		system.Notify("Kitten Meta", "启动终端失败："+err.Error())
	}
}
