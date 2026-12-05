# Kitten Meta 审核问题修复报告

- 修复日期：2026-12-05
- 对应审核报告：[review-2026-12-05.md](review-2026-12-05.md)
- 修复范围：全部高优先级（7 项）、中优先级（9 项）与筛选后的低优先级/文档/构建卫生问题，以及对应隔离回归测试
- 构建约束：严格保持 `CGO_ENABLED=0` 纯 Go、低内存设计、`t.TempDir()` / 环境变量测试隔离

---

## 验证基线对比

| 检查 | 审核前 | 修复后 |
| --- | --- | --- |
| `go test -count=1 ./...` | 通过 | 通过（全部 11 个有测试包） |
| `go test -race -count=1 ./...` | 通过 | 通过（零竞态告警） |
| `go vet ./...` | 通过 | 通过 |
| `gofmt -l .` | 5 个文件未格式化 | 0 个（全部通过） |
| `go mod tidy -diff` | `go-runewidth` 误列为直接依赖 | 无差异 |
| `make build`（`CGO_ENABLED=0`） | — | 通过（三进程二进制正常生成） |

### 关键包覆盖率变化

| 包 | 审核前 | 修复后 | 说明 |
| --- | ---: | ---: | --- |
| `internal/daemon` | 0.0% | 22.7% | 新增单实例 `flock` 与托盘失败退避测试 |
| `internal/paths` | 0.0% | 50.0% | 新增隔离环境变量、0700 目录与日志轮转测试 |
| `internal/system` | 12.6% | 37.4% | 新增 `env` 代理备份恢复与 `OpenURI` 回收测试 |
| `internal/netutil` | 37.6% | 58.1% | 新增分块未知长度下载测试 |
| `internal/config` | 70.5% | 72.2% | 新增字段净化、损坏恢复与事务/重命名保护测试 |
| `internal/tui` | 53.9% | 54.6% | 新增 `pendingRestart`、toast 定时、未改跳过保存、`Ctrl+C` 测试 |
| `internal/controller` | 14.8% | 15.0% | 新增停机状态 `onCoreExit` 防误覆盖测试 |

---

## 高优先级问题修复明细

### 1. daemon 并发启动与 socket 竞态（已修复并补测）

- **改动**：
  - [internal/paths/paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go) 新增 `Paths.DaemonLock`（`runtime/daemon.lock`）。
  - [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go) 在 `Run` 初期通过 `acquireDaemonLock` 对 `daemon.lock` 施加持久 `syscall.LOCK_EX|syscall.LOCK_NB`（锁文件永不删除）；竞争失败时识别 `errDaemonLocked`，记录日志后以 `nil` 退出。
  - [internal/ipc/server.go](file:///home/cx/App/kitten-meta/internal/ipc/server.go) 在 `NewServer` 内额外对 `<socket>.lock` 获取独占 `flock` 并持锁至 `Server.Close`，防止直接调用 `NewServer` 时发生并发删建 socket 竞态。
  - [internal/app/app.go](file:///home/cx/App/kitten-meta/internal/app/app.go) 的 `ensureDaemon` 在子进程正常退出（`err == nil`）后继续等待 `ipc.WaitForServer` 到超时截止，并在报错前再次复核 socket 是否已就绪。
- **验证**：`TestAcquireDaemonLockExclusive`、`TestRunReturnsNilWhenAlreadyLocked`、`TestNewServerConcurrentRace`（10 并发 × 20 轮，每轮严格仅 1 个胜出）。

### 2. 第三方订阅注入运行时监听配置（已修复并补测）

- **改动**：[internal/config/runtime.go](file:///home/cx/App/kitten-meta/internal/config/runtime.go) 的 `BuildRuntime` 在复制订阅配置后：
  - 显式删除 `port`、`socks-port`、`redir-port`、`tproxy-port`、`listeners`、`inbounds`、`authentication`、`skip-auth-prefixes`、`external-ui`、`external-ui-name`、`external-ui-url`、`external-controller-tls`、`external-controller-unix`、`external-controller-pipe`、`external-doh-server`。
  - 在 `AllowLAN == false` 时强制设置 `bind-address = "127.0.0.1"`。
  - 无论 TUN 启用与否，若存在 `dns` 映射则删除 `dns["listen"]`，阻止订阅额外绑定 DNS 监听端口。
- **验证**：`TestBuildRuntimeStripsUntrustedFields`。

### 3. `env` 系统代理破坏原有环境变量（已修复并补测）

- **改动**：[internal/system/proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go) 为 `env` 后端增加完整的备份与恢复机制：
  - `applyEnv` 写入 `90-kitten-meta-proxy.conf` 前，先通过 `systemctl --user show-environment`（不可用时回退进程环境）快照 8 个代理变量的存在性与原值到 `state/system-proxy-env.json`；若已有备份则保留原始备份，仅更新已写入值记录。
  - `disableEnv` 删除配置文件后读取 `system-proxy-env.json`：原有变量用 `set-environment` / `dbus-update-activation-environment` 恢复原值，仅原先不存在的变量执行 `unset-environment`；若无备份文件，则仅卸载仍与配置文件记录一致的变量，避免误删用户自定义设置。
  - `SystemProxy` 注入可替换命令执行器以便在纯隔离环境中测试，不触碰宿主真实 `systemctl`/`gsettings`。
- **验证**：`TestEnvBackendBackupAndRestorePreservesExistingVars`。

### 4. 外部进程未 `Wait` 与 `OpenURI` 立即被杀（已修复并补测）

- **改动**：
  - [internal/system/notify.go](file:///home/cx/App/kitten-meta/internal/system/notify.go) 的 `LaunchTerminal` 与 `OpenURI` 在 `cmd.Start()` 成功后统一启动 `go func() { _ = cmd.Wait() }()` 回收子进程；同时移除 `OpenURI` 中的 `context.WithTimeout` + `defer cancel()`，避免函数返回时立即向 `xdg-open` 发送 `SIGKILL`。
  - [internal/core/manager.go](file:///home/cx/App/kitten-meta/internal/core/manager.go) 的 `OpenDataDir` 改为直接复用 `system.OpenPath`，消除重复且未回收的启动逻辑。
- **验证**：`TestOpenURIDoesNotKillDetachedProcess`（模拟耗时 `xdg-open` 正常执行完成）。

### 5. 托盘启动失败无限重生（已修复并补测）

- **改动**：
  - [internal/daemon/tray.go](file:///home/cx/App/kitten-meta/internal/daemon/tray.go) 为 `trayManager` 增加指数退避（2s → 4s → 8s → 16s）与连续快速退出计数（运行时长 ≥ 15s 清零计数），连续快速失败达到 5 次后停止重试并写入托盘日志，同时通过 `onGiveUp` 回调通知上层；并将 `Running()` 中对 `cmd.ProcessState` 的无锁访问改为检查受 `t.mu` 保护的 `t.done`。
  - [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go) 在 `onGiveUp` 中记录错误日志并调用 `d.ctrl.SetShowTray(false)` 同步关闭设置状态。
- **验证**：`TestTrayManagerStopsAfterRepeatedFastFailures`。

### 6. 内核退出回调与启停/系统代理竞态（已修复并补测）

- **改动**：
  - [internal/core/manager.go](file:///home/cx/App/kitten-meta/internal/core/manager.go) 增加进程代次 `gen` 传入 `watch(cmd, waitCh, gen)`，仅当前代次进程退出时才清理 `core.pid` 与触发 `onExit`；使用只读状态和 `waitCh` 通道替代在 `Start`/`Running` 中并发读取 `cmd.ProcessState`。
  - [internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go) 使 `onCoreExit` 与 `SetSystemProxy` 均通过 `c.opMu` 串行化（`SetSystemProxy` 内部调用 `startLocked` 避免重入死锁），`onCoreExit` 在持锁后校验 `!c.shuttingDown && c.state == StateRunning && !c.core.Running()` 才会更新错误状态。
- **验证**：`TestOnCoreExitIgnoresStoppedState` 与 `go test -race -count=1 ./...`。

### 7. 关闭系统代理失败静默忽略（已修复，二轮补全 `SetSystemProxy(false)` 与 `Shutdown`）

- **改动**：[internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go) 提取统一辅助方法 `disableSystemProxy(notify bool) bool` 供 `stopLocked`、`Shutdown` 与 `onCoreExit` 调用：记录 `log.Printf`、必要时推送错误 `toast`，并通过 `IsEnabled` 回读真实代理状态赋值给 `c.proxyActive`；二轮复审中进一步补全了 `SetSystemProxy(false)` 与 `Shutdown` 的真实状态回读，失败时不再强制置 `false` 或提前清零设置偏好。

---

## 中优先级问题修复明细

| 序号 | 问题 | 处理方式 | 涉及文件 |
| ---: | --- | --- | --- |
| 8 | daemon 创建 socket 前同步探测桌面环境 | `NewSystemProxy` 改为异步 `detectOnce` 探测（`hasGSettings` 超时压至 1.5s）；`Controller.New` 的 `syncInitialSystemProxy` 移入后台 goroutine | [proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go)、[controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go) |
| 9 | 损坏 `settings.json` / `profiles.json` 阻止启动 | JSON 解析失败时重命名为 `.corrupt-<时间戳>` 保留现场，记录日志并恢复默认配置继续启动 | [settings.go](file:///home/cx/App/kitten-meta/internal/config/settings.go)、[profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) |
| 10 | 未知 `Content-Length` 预分配 64 MiB | 仅在 `total > 0` 时按 `min64(total, min64(maxBytes, 8<<20))` 预分配，未知长度从 64 KiB 起步 | [netutil.go](file:///home/cx/App/kitten-meta/internal/netutil/netutil.go) |
| 11 | 触发内核重启的 RPC 仅 15s 超时 | `SetPorts`、`SetLogLevel`、`SetCorePath` 改为 180s `callLong`；`AddRemoteProfile` 增至 180s | [remote.go](file:///home/cx/App/kitten-meta/internal/controller/remote.go) |
| 12 | `pendingRestart` 永不清除 | 记录安装时内核 `PID`/`StartedAt`，在真正重启（PID/时间变化）、停核或启停动作成功后清除 | [model.go](file:///home/cx/App/kitten-meta/internal/tui/model.go)、[update.go](file:///home/cx/App/kitten-meta/internal/tui/update.go) |
| 13 | base64 订阅存储不一致 | `addManualLocked`、`AddLocalFile`、`SaveContent` 统一先经 `DecodeBase64IfNeeded` 解码为明文 YAML 后再落盘 | [profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) |
| 14 | `ProfileStore` 非事务性写入与重命名冲突 | `Update`/`SaveContent` 先加锁确认条目存在再写盘；全部写操作在 `saveLocked` 失败时回滚内存切片/属性与文件；新增 `CustomName` 与 `uniqueNameExcludingLocked` 避免自动改名覆盖或重名 | [profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) |
| 15 | TUI `Update` 循环同步 RPC | 日志恢复（`p`）与清空日志（`c`）改为 `loadLogsCmd` / `clearLogsCmd` 异步 `tea.Cmd` | [commands.go](file:///home/cx/App/kitten-meta/internal/tui/commands.go)、[update.go](file:///home/cx/App/kitten-meta/internal/tui/update.go) |
| 16 | `/tmp` 运行时目录权限与所有权校验 | `Paths.Ensure` 通过 `ensurePrivateDir` 以 `0700` 创建/校验 `Runtime`，拒绝符号链接及非当前 UID 拥有的目录 | [paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go) |

---

## 低优先级与维护项处理判断

### 已处理项

- **格式化与依赖卫生**：执行 `gofmt -w .` 与 `go mod tidy`（将 `github.com/mattn/go-runewidth` 移至间接依赖）；[Makefile](file:///home/cx/App/kitten-meta/Makefile) 为 `test` 与 `race` 目标补齐 `-count=1`，并在 `uninstall-user` 中同步移除 autostart 文件。
- **文档与实际行为对齐**：
  - [README.md](file:///home/cx/App/kitten-meta/README.md)：修正托盘快捷节点数为前 `64` 个、订阅详情操作按钮列表与代码一致、代理页切换列键位为 `←`/`→`（`h`/`l`）。
  - [docs/development.md](file:///home/cx/App/kitten-meta/docs/development.md)：将系统代理说明修正为「GNOME 等 GSettings / 会话环境变量 env」，同步 `make test`/`make race` 的 `-count=1` 参数。
- **TUI 交互细节**：
  - `handleKey` 顶层优先响应 `ctrl+c`，使弹窗、搜索栏与命令栏下行为均与全局快捷键表一致。
  - 新增 `toastExpireMsg` + `toastSeq` 定时到期清除，修复非概览/连接页 toast 残留约 15 秒的问题；同时保持 `restoreMouse` 扁平批处理不破坏鼠标恢复检测。
  - 切页 `SetLastPage` 改为 600ms 防抖，减少快速切页引起的频繁 `fsync`。
  - 外部编辑器退出时比对 `original` 原文，内容未修改时跳过保存与内核重启。
- **日志轮转**：[paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go) 一轮提供启动前单次 `RotateLog(path, 2<<20)`；二轮改为“先获取锁、再轮转打开”并引入 `RotatingWriter` 对 `daemon.log`、`tui.log` 与 `tray.log` 进行运行期持续有界轮转（单备份 `.1`）。

### 主动延后 / 保持不变项

- **未执行 `bubbletea` / `lipgloss` / `bubbles` v1 → v2 大版本升级**：v2 为 `charm.land/*/v2` 跨主版本迁移，改动面涉及全部 UI 组件签名，当前补丁改动风险收益比不高，可作为独立里程碑评估。
- **未删除兼容常量与保留路径字段**：如 `Paths.{Cache,Geo,AppLog}`、`DaemonPID`、`version.{AppID,DesktopID,ConfigFile}`、`system.SessionType` 与 `tray` 菜单常量 `idSettings`/`idRefresh`（已有菜单测试引用），保留以避免破坏外部脚本或后续功能扩展。
- **模块路径与克隆仓库名**：`go.mod` 维持 `github.com/cx/kitten-meta`，`README.md` 维持 `github.com/sanweiya/kitten-meta`，仅作本地标识与上游地址区分。

---

## 本次验证结论

- 全部修改与新增测试完成后，在工作区干净执行以下全量校验，均以退出码 `0` 通过：
  1. `gofmt -l .`（输出为空）
  2. `go mod tidy -diff`（输出为空）
  3. `go test -count=1 ./...`
  4. `go test -race -count=1 ./...`
  5. `go vet ./...`
  6. `make build`（`CGO_ENABLED=0` 产物 `bin/kitten-meta`、`bin/kitten-meta-daemon`、`bin/kitten-meta-tray` 构建成功）

---

## 复审跟进改进（对应 [review-fixes-2026-12-05.md](review-fixes-2026-12-05.md)）

针对二轮复审提出的问题与边界缺口，已完成以下跟进修正与隔离回归测试：

1. **高优先级全部解决**：
   - **daemon 锁与 `--socket` 多实例作用域**：`Paths.DaemonLock` 改为绑定至 `p.Socket + ".daemon.lock"`，并提供 `Paths.WithSocket` 同步更新；`acquireDaemonLock` 与 `ipc.NewServer` 仅将 `EWOULDBLOCK`/`EAGAIN` 视为实例锁冲突，其他 `flock` 错误保留原始原因。
   - **切页防抖回写旧页面**：每次 `Model.navigate` 无条件递增 `pageSaveSeq`，`saveLastPageMsg` 额外校验 `msg.page == m.currentPageID()`，防止快速往返切页写回旧 `LastPage`。
   - **系统代理初始化竞态与关闭状态回读**：`syncInitialSystemProxy` 与 `SetSystemProxy`、`startLocked`、`stopLocked`、`Shutdown`、`onCoreExit` 共同受 `opMu` 与 `proxyOpGen` 代次保护；`SetSystemProxy(false)` / `Shutdown` 失败时回读实际 `IsEnabled` 状态。
   - **锁与日志轮转顺序及运行期有界**：`daemon` 与 `TUI` 均改为先持锁再轮转打开 `RotatingWriter`；`ensureDaemon` 改用临时启动日志文件收集早期 stderr 错误并及时清理，不持有活跃 `daemon.log` inode；`trayManager` 改用 `RotatingWriter`，并将重启阶段 `startLocked` 失败纳入连续失败计数与 `onGiveUp`。
   - **`CustomName` 旧格式索引迁移**：`LoadProfiles` 将 `Version < 2` 索引中的已有 `remote` 订阅迁移标记 `CustomName = true` 并升级索引版本为 `2`。
2. **中优先级与配置净化补强**：
   - `ProfileStore.Update`/`SaveContent` 在更新前 YAML 缺失且 `saveLocked` 失败时清理新建孤儿文件。
   - `LoadSettings` 在 `Validate()` 失败时同样备份至 `.corrupt-*` 并恢复默认设置；`LoadProfiles` 索引损坏重建时将孤儿 `*.yaml` 移入 `profiles/corrupt-orphans-<时间戳>/` 并打印提示。
   - `SystemProxy.disableEnv` 先检查当前 systemd 环境是否被手动改写（未改写才恢复/卸载），通过 `publishEnvChanges` 返回错误并在成功后才删除配置文件与备份。
   - 新增 `NewEnvSystemProxy` 隔离后台异步探测，同时让 `Backend()`/`BackendLabel()` 非阻塞读取；`controller` 单元测试全面使用隔离构造器与临时目录脚本。
   - `BuildRuntime` 清理所有 `external-*` 前缀控制器/UI/CORS/DoH 字段后再受控写回 `external-controller`。
   - [README.md](file:///home/cx/App/kitten-meta/README.md) 与 [docs/development.md](file:///home/cx/App/kitten-meta/docs/development.md) 补充 `control.sock.daemon.lock` / `control.sock.lock`、`0700` UID 所有权说明（含 `sudo` 使用提示）并移除不存在的订阅按钮文案。
3. **本轮全量验证（覆盖率变化）**：
   - `internal/app`: `0.7% → 36.1%`、`internal/daemon`: `22.7% → 41.0%`、`internal/paths`: `50.0% → 66.0%`、`internal/config`: `72.2% → 73.8%`、`internal/controller`: `15.0% → 17.8%`、`internal/system`: `37.4% → 39.9%`、`internal/tui`: `54.6% → 55.1%`。
   - `gofmt -l .`、`go mod tidy -diff`、`go test -count=1 ./...`、`go test -race -count=1 ./...`、`go vet ./...`、`make build` 均以退出码 `0` 通过。
