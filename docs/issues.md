# 已知问题、架构边界与待改进项

本文档基于三轮代码审阅与后续修复收敛（截至提交 `f84cc45`）整理，**仅保留当前仍然成立的已知问题、架构边界与技术债**；已修复并完成回归验证的问题已归档至历史审阅报告中，不在此重复列出。

---

## 一、待改进的性能与并发细节

### 1. `Controller.opMu` 在系统代理切换期间仍跨越外部命令执行

- **位置**：[internal/controller/controller.go](../internal/controller/controller.go)（`startLocked`、`stopLocked`、`Shutdown`、`SetSystemProxy`）与 [internal/system/proxy.go](../internal/system/proxy.go)（`Apply`、`Disable`、`runEnvTool`）
- **现状**：`syncInitialSystemProxy` 已改为两阶段锁外探测，`onCoreExit` 的桌面通知也已移出 `opMu`；但 `SetSystemProxy`、启停流程与 `Shutdown` 仍持有 `opMu` 执行 `gsettings`（单次超时 `2s`）或 `dbus-update-activation-environment` / `systemctl`（单次超时 `5s`，失败回滚时最多串行多条命令）。
- **影响**：桌面会话 D-Bus、`systemctl --user` 或 `gsettings` 响应卡顿时，启停与系统代理操作仍会被同步阻塞数秒至十余秒。
- **改进方向**：进一步压缩环境变量工具超时，或将系统代理应用/恢复拆分为「锁内登记目标状态与代次 → 锁外执行外部命令 → 校验代次提交」的异步状态机。

### 2. 少数非主路径的辅助写入错误仍做尽力忽略

- **位置**：
  - `Controller.startLocked`（[internal/controller/controller.go](../internal/controller/controller.go#L512-L522)）：恢复系统代理失败时回滚 `SystemProxyPreference = false` 忽略 `settings.Set` 返回值。
  - `SystemProxy.applyEnv`（[internal/system/proxy.go](../internal/system/proxy.go#L663-L665)）：会话同步成功后更新 `Channels` 备份忽略 `writeEnvBackup` 错误。
- **影响**：常规情况下风险较低，但在只读权限或磁盘异常时可能无法保留最新的失败提示或通道记录。

---

## 二、已知架构边界与使用限制（设计取舍）

### 3. 多实例隔离仍受桌面级全局资源约束

- **现状**：`daemon.Run` 已通过 `$XDG_RUNTIME_DIR/kitten-meta-locks/`（无 `XDG_RUNTIME_DIR` 时回退 `/tmp/kitten-meta-locks-<uid>/`）对 `Data`、`Config`、`Runtime` 三个可变根目录加锁，禁止不同后台实例共享任一可变目录。但以下桌面级资源依然是用户会话全局共享的，不随环境变量目录隔离：
  - `env` 系统代理写入 `$XDG_CONFIG_HOME/environment.d/90-kitten-meta-proxy.conf` 及当前 systemd / D-Bus 会话环境变量；
  - `gsettings` 桌面系统代理配置；
  - 开机自启动文件 `$XDG_CONFIG_HOME/autostart/kitten-meta.desktop`；
  - 默认 `MixedPort` / `APIPort`；
  - TUI 窗口激活（[internal/system/notify.go](../internal/system/notify.go) 的 `ActivateWindow` 按窗口标题 `"Kitten Meta"` 匹配，多个实例同时打开 TUI 时 `--show` 或重复启动可能前置错误的终端窗口）。
- **使用约束**：运行多个独立实例时，需分别指定 `KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME`，错开端口，并最多让一个实例接管系统代理与自启动。

### 4. 跨版本混合升级窗口下的旧版锁探测边界

- **位置**：`checkLegacyDaemonLocks`（[internal/daemon/daemon.go](../internal/daemon/daemon.go#L224-L253)）
- **现状**：新版使用集中锁目录对三根加锁；启动时会以只读非阻塞 `flock` 探测当前 `Runtime` 下可能被旧版进程持有的 `<runtime>/daemon.lock`、`<runtime>/control.sock.daemon.lock` 与 `<socket>.daemon.lock`。但它无法探测「与新版使用不同 `Runtime`、却共享同一 `Data`/`Config`」的在运行旧版 `kitten-meta-daemon`。
- **建议**：跨版本升级时先停止旧版后台进程再启动新版。

### 5. `env` 代理备份文件缺失且无 `systemctl` 时的清理降级

- **位置**：`SystemProxy.disableEnv`（[internal/system/proxy.go](../internal/system/proxy.go#L705-L789)）
- **现状**：若 `state/system-proxy-env.json` 备份丢失，且系统不可用 `systemctl --user show-environment`（同时缺少历史 `Channels` 追踪记录），关闭代理时只能依据当前 `environment.d` 配置文件或进程环境变量执行清理，无法逐项校验用户是否曾手动改写会话变量。

### 6. 旧版 `profiles.json`（v1 → v2）迁移的 `CustomName` 取舍

- **位置**：`LoadProfiles`（[internal/config/profiles.go](../internal/config/profiles.go)）
- **现状**：为避免升级后原本手动改名过的远程订阅被服务器响应头 `Profile-Title` 覆盖，加载 `Version < 2` 的旧索引时统一将既有 `remote` 订阅标记为 `CustomName = true`。
- **影响**：此前从未手动改名、依赖自动同步上游标题的旧远程订阅，升级后不会再随服务端 `Profile-Title` 自动改名；如需同步可在订阅页手动重命名。

### 7. `ensurePrivateDir` 未逐级校验父目录权限

- **位置**：`ensurePrivateDir`（[internal/paths/paths.go](../internal/paths/paths.go#L179-L194)）
- **现状**：运行时目录与锁目录创建时会校验目标目录非符号链接、属于当前 UID 且权限为 `0700`，但不会向上递归校验所有父目录的所有权或权限。若用户主动把 `XDG_RUNTIME_DIR` 或 `KITTEN_META_RUNTIME` 指向其他用户可写的非 sticky 目录，理论上存在父目录替换的 TOCTOU 风险（默认 systemd `$XDG_RUNTIME_DIR` 与带 sticky bit 的 `/tmp` 不受影响）。

---

## 三、测试缺口、依赖与代码卫生

### 8. 部分核心包单元测试覆盖率偏低

截至第三轮合并后实测（`go test -count=1 -cover ./...`）：

| 包 | 覆盖率 | 主要待补场景 |
| --- | ---: | --- |
| `internal/mihomo` | `9.5%` | REST / WebSocket 客户端流式解码、异常 HTTP 状态与断线重连 |
| `internal/core` | `13.9%` | `Start`/`Stop`/`Restart` 全生命周期、内核下载解压与校验替换路径 |
| `internal/geodata` | `15.7%` | 多镜像回退下载、本地代理回退与校验失败分支 |
| `internal/controller` | `19.2%` | 节点/连接/规则轮询与多订阅切换完整状态流转 |

另外：

- [internal/paths/paths_test.go](../internal/paths/paths_test.go#L130-L133) 的 `TestRotatingWriterRecoversAfterRotationOpenFailure` 在 `os.Geteuid() == 0` 下会 `t.Skip`，因此在 root 容器内该恢复分支不会执行；
- 若未来增加端到端测试，仍需注意显式隔离 `HOME`、`XDG_CONFIG_HOME`、`XDG_RUNTIME_DIR` 与 `PATH`（避免触碰宿主 `environment.d`、`autostart`、`mihomo`、`notify-send` 与窗口管理工具）。

### 9. UI 依赖处于上游已标弃用的 v1 主版本

- **位置**：[go.mod](../go.mod)
- **现状**：TUI 直接依赖 `github.com/charmbracelet/bubbletea v1.3.10`、`github.com/charmbracelet/bubbles v1.0.0`、`github.com/charmbracelet/lipgloss v1.1.0`（上游模块已标 deprecated，迁移目标为 `charm.land/*/v2`），间接依赖中包含较旧的 `golang.org/x/text v0.3.8`。
- **评估**：v2 涉及全部 TUI 组件签名迁移，当前 v1 在 `CGO_ENABLED=0` 下稳定运行，建议作为独立里程碑按需评估升级。

### 10. 仓库地址标识与预留未调用符号

- **仓库标识差异**：[go.mod](../go.mod) 与 [AGENTS.md](../AGENTS.md) 使用模块路径 `github.com/cx/kitten-meta`，而 [README.md](../README.md) 的 `git clone` 示例为 `https://github.com/sanweiya/kitten-meta.git`，对外发布前需确认权威仓库地址。
- **保留未调用/仅预留符号**：
  - `Paths.Cache`、`Paths.Geo`、`Paths.AppLog`（目录会在 `Paths.Ensure` 中创建，但当前主流程无读写）；
  - `system.OpenURI`（除 `OpenPath` 供 `core.Manager.OpenDataDir` 复用外无直接调用）、`system.SessionType`；
  - `version.AppID`、`version.DesktopID`、`version.ConfigFile`；
  - `tray` 中的 `idRefresh` / `idSettings` 预留菜单动作分支（已有单测覆盖结构定义，运行期未对外挂载菜单项）。
