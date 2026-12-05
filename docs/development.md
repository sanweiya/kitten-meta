# 开发与架构指南

本文档补充说明 `kitten-meta` 的进程架构、目录职责、常用构建测试命令与接口联动位置。

## 进程架构与内存预算

`kitten-meta` 采用三进程分离 + 本地 Unix Socket（newline-delimited JSON）通信，保持 `CGO_ENABLED=0` 纯 Go 构建，不引入 GTK 或其他 CGO 依赖：

- `cmd/kitten-meta`：Bubble Tea TUI 前端（`internal/app` → `internal/tui`）。通过 `TUILock`（`tui.lock`）保证单实例终端界面，重复启动时唤醒已有窗口；关闭终端仅断开 RPC，不影响后台内核与托盘。
- `cmd/kitten-meta-daemon`：常驻后台服务（`internal/daemon`），持有 `controller.Controller`、`core.Manager`（mihomo 子进程）、`ipc.Server` 与托盘守护管理。默认 `GOGC=30`、`GOMEMLIMIT=16MiB`。
- `cmd/kitten-meta-tray`：纯 Go 系统托盘（`internal/tray`，基于 `godbus/dbus/v5` 实现 StatusNotifierItem + D-Bus 菜单）。默认 `GOGC=25`、`GOMEMLIMIT=8MiB`。

### 低内存实践

- 避免在 `daemon` 与 `tray` 中常驻无用大对象（如完整订阅 YAML AST 或未连接 TUI 时的连接/规则缓存）。
- `controller` 与 `mihomo` 客户端优先保持流式 JSON 解码与按需拉取。

## 目录结构

- `cmd/`：三个可执行入口（`kitten-meta`、`kitten-meta-daemon`、`kitten-meta-tray`）
- `internal/app`：TUI 启动逻辑、`--desktop` 静默启动与终端拉起、单实例锁
- `internal/daemon`：后台服务主循环、IPC 分发、托盘子进程拉起与监控
- `internal/ipc`：Unix socket 协议定义（`Envelope`、`State`、`Event`）及 client/server/rpcclient
- `internal/controller`：核心控制面（状态聚合、设置与订阅操作、轮询、事件推送及面向 TUI 的 `Remote` 实现）
- `internal/core`：mihomo 内核查找、下载校验（`mihomo -t`）与启停管理
- `internal/mihomo`：mihomo REST API 与 WebSocket 客户端及数据结构
- `internal/config`：`settings.json`、`profiles.json`、订阅 YAML 存储与运行态 `config.yaml` 生成（`runtime.go`）
- `internal/geodata`：`geoip.metadb` 与 `geosite.dat` 校验及多源回退下载
- `internal/paths`：XDG 路径解析（`paths.Resolve()`）及测试/调试环境变量覆盖
- `internal/system`：系统代理（GNOME 等 GSettings / 会话环境变量 env）、开机自启、剪贴板、桌面通知、窗口激活
- `internal/tray`：SNI 接口（`sni.go`）、菜单构建（`menu.go`）、图标渲染/缓存（`icon.go`）
- `internal/tui`：Bubble Tea UI（`model.go`、`update.go`、`view.go`、`mouse.go`、`modal.go`、`commands.go`、`theme.go`、`chart.go` 及 7 个 `page_*.go`）
- `internal/atomicfile`、`internal/netutil`、`internal/version`：原子写文件、共享 HTTP 下载/超时工具、构建版本信息
- `assets/`、`packaging/`、`scripts/`、`docs/`：SVG 图标、`.desktop` 文件、安装与 `/proc` 资源采样脚本、文档

## 构建、测试与安装命令

```bash
# 构建全部二进制到 bin/（已在 .gitignore 中忽略）
make build

# 测试、静态检查与竞态检测
make test          # go test -count=1 ./...
make vet           # go vet ./...
make race          # go test -race -count=1 ./...

# 真实 mihomo 内核集成测试
make integration MIHOMO=/path/to/mihomo

# 安装到用户目录 (~/.local/bin, desktop entry, icon)
make install-user

# 采样运行中进程的资源占用（不含 mihomo）
./scripts/resource-test.py --seconds 30
```

## 测试隔离与接口联动细节

- **路径隔离变量**（见 `internal/paths/paths.go`）：
  - `KITTEN_META_HOME`（数据目录）
  - `KITTEN_META_CONFIG`（配置目录）
  - `KITTEN_META_RUNTIME`（socket 与 pid 目录；`Paths.Ensure()` 校验其为非符号链接、属主为当前 UID 且权限 `0700`，以 `sudo` 运行时须使用独立目录或取消 `XDG_RUNTIME_DIR`）
  - `KITTEN_META_SOCKET`（显式控制 socket 路径；后台实例锁位于 `$XDG_RUNTIME_DIR/kitten-meta-locks/`，未设置 `XDG_RUNTIME_DIR` 时为 `/tmp/kitten-meta-locks-<uid>/`，并按 `KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME` 三个目录分别加锁。任一目录被共享都会拒绝第二个 daemon，避免共享 `settings.json`、`profiles.json`、`config.yaml` 与轮转日志。并行多实例须同时设置独立的 `KITTEN_META_HOME`、`KITTEN_META_CONFIG` 与 `KITTEN_META_RUNTIME`；使用 `--socket` 连接其他独立实例时，前端会自动按 socket 隔离 `TUILock` 与 `TUILog`）
- **控制指令联动位置**：新增或修改控制指令时，注意同步检查 `internal/ipc/protocol.go`、`internal/daemon`、`internal/controller/remote.go`、`internal/tui/backend.go` 及 `internal/tray/menu.go`。
- **TUI 回归测试重点**：涉及页面布局、`footerHints`、弹窗或鼠标命中区域时，需同时兼容常规侧栏布局与窄屏 `compact` 模式，并检查 `internal/tui/render_test.go`、`toast_test.go`。
