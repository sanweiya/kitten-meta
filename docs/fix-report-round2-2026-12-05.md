# Kitten Meta 复审问题修复报告（二轮）

- 修复日期：2026-12-05
- 对应复审报告：[review-fixes-2026-12-05.md](review-fixes-2026-12-05.md)（针对提交 `e9111ad` 与 [fix-report-2026-12-05.md](fix-report-2026-12-05.md)）
- 修复范围：全部 6 项高优先级回归/遗漏问题、全部 8 项中优先级问题、文档对齐与隔离回归测试
- 构建约束：严格保持 `CGO_ENABLED=0` 纯 Go、低内存设计、`t.TempDir()` / 环境变量测试隔离

---

## 验证基线对比

| 检查 | 复审前（`e9111ad`） | 本轮修复后 |
| --- | --- | --- |
| `go test -count=1 ./...` | 通过 | 通过（全部 11 个有测试包） |
| `go test -race -count=1 ./...` | 通过 | 通过（零竞态告警） |
| `go vet ./...` | 通过 | 通过 |
| `gofmt -l .` | 输出为空 | 输出为空 |
| `go mod tidy -diff` | 无差异 | 无差异 |
| `make build`（`CGO_ENABLED=0`） | 通过 | 通过（三进程二进制正常生成） |

### 关键包覆盖率变化

| 包 | 复审前 | 修复后 | 新增测试覆盖重点 |
| --- | ---: | ---: | --- |
| `internal/app` | 0.7% | 36.1% | 重复 TUI 不轮转活跃日志、`ensureDaemon` 早期启动报错与临时启动日志清理 |
| `internal/daemon` | 22.7% | 41.0% | 同 runtime 不同 `--socket` 并发启动、重复启动不轮转日志、托盘重启失败计数 |
| `internal/paths` | 50.0% | 66.0% | `WithSocket`、`IsLockContention` 锁错误区分、`RotatingWriter` 连续按大小轮转 |
| `internal/config` | 72.2% | 73.8% | 旧版 `profiles.json` 迁移、`Validate` 无效设置恢复、孤儿 YAML 隔离与缺失回滚 |
| `internal/controller` | 15.0% | 17.8% | 初始化探测与 `SetSystemProxy(false)` 并发、`SetSystemProxy(false)` 失败保留真实状态 |
| `internal/system` | 37.4% | 39.9% | `Disable()` 失败保留备份并支持重试、不覆盖手动修改的代理变量 |
| `internal/tui` | 54.6% | 55.1% | 快速往返切页不回写旧 `LastPage` |

---

## 高优先级问题修复明细

### 1. daemon 锁按 socket 作用域隔离，恢复多实例支持

- **问题原因**：`Paths.DaemonLock` 固定为 `runtime/daemon.lock`，`daemon.Run` 在覆盖 `opts.Socket` 时未绑定锁文件路径，导致同一 `KITTEN_META_RUNTIME` 下自定义 `--socket` 实例无法与默认实例共存。
- **改动**：
  - [internal/paths/paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go) 将默认 `DaemonLock` 改为 `<socket>.daemon.lock`，并新增 `(p Paths) WithSocket(socket string) Paths` 统一更新 `Socket` 与 `DaemonLock`。
  - [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go) 与 [internal/app/app.go](file:///home/cx/App/kitten-meta/internal/app/app.go) 在处理 `opts.Socket` 时均调用 `p.WithSocket(opts.Socket)`；`acquireDaemonLock` 在创建锁文件前先确保父目录存在。
- **验证**：`TestWithSocketScopesDaemonLock`、`TestRunAllowsCustomSocketAlongsideDefaultLock`（同 `KITTEN_META_RUNTIME` 下同时运行 `control.sock` 与 `custom.sock` 两个 daemon 实例）。

### 2. 修复快速切页防抖回写旧 `LastPage`

- **问题原因**：`Model.navigate` 仅当 `id != m.settings.LastPage` 时递增 `pageSaveSeq`；从已持久页面切出后在 600ms 内切回原页时序号未变，旧定时器触发仍误认为有效并写回旧页面。
- **改动**：
  - [internal/tui/model.go](file:///home/cx/App/kitten-meta/internal/tui/model.go) 每次调用 `navigate` 均先递增 `m.pageSaveSeq++`。
  - [internal/tui/update.go](file:///home/cx/App/kitten-meta/internal/tui/update.go) 在 `saveLastPageMsg` 分支中额外校验 `msg.page == m.currentPageID()`。
- **验证**：`TestNavigateRoundTripDoesNotPersistStalePage`。

### 3. 修复 `syncInitialSystemProxy` 与启停/关闭控制流的竞态

- **问题原因**：`syncInitialSystemProxy` 在无 `opMu` 与代次校验的情况下耗时探测 `IsEnabled`，随后直接写回 `c.proxyActive` 与 `SystemProxyPreference`，会覆盖启动期间用户的 `SetSystemProxy(false)` / `Stop` 结果。
- **改动**：[internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go) 新增 `proxyOpGen`（由 `SetSystemProxy`、`startLocked`、`stopLocked`、`Shutdown`、`onCoreExit` 递增）；`syncInitialSystemProxy` 持 `opMu` 并在读写前后检查 `!c.shuttingDown && c.proxyOpGen == 0`。
- **验证**：`TestSyncInitialSystemProxyDoesNotOverwriteConcurrentDisable`（使用临时目录 mock `gsettings` 模拟 80ms 探测延迟并并发调用 `SetSystemProxy(false)`）。

### 4. 修复 `SetSystemProxy(false)` 与 `Shutdown` 失败时无条件置 `proxyActive = false`

- **问题原因**：`SetSystemProxy(false)` 与 `Shutdown` 在 `Disable` 失败后仍强行把 `c.proxyActive = false` 或清零 `SystemProxyPreference`，导致推送状态与桌面实际状态不一致。
- **改动**：[internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go) 在 `SetSystemProxy(false)` 失败时通过 `c.systemProxy.IsEnabled(s.MixedPort)` 回读真实状态更新 `c.proxyActive`，仅当实际已关闭时清除 `SystemProxyPreference` 并始终返回错误；`Shutdown` 直接使用 `disableSystemProxy(false)` 的真实返回值更新 `c.proxyActive`。
- **验证**：`TestSetSystemProxyDisableFailurePreservesActiveState`。

### 5. 调整锁与日志轮转顺序，并消除 `ensureDaemon` 日志句柄分叉

- **问题原因**：`app.Run` 与 `daemon.Run` 先轮转日志再加锁，重复启动会把活跃进程的日志重命名为 `.1`；`ensureDaemon` 提前打开 `p.DaemonLog` 作为子进程标准输出，在子进程轮转后导致父子写入不同 inode。
- **改动**：
  - [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go) 改为先通过 `acquireDaemonLock` 与 `ipc.WaitForServer` 确认独占启动身份，再打开日志。
  - [internal/app/app.go](file:///home/cx/App/kitten-meta/internal/app/app.go) 改为先获得 `TUILock` 再初始化 TUI 日志；`ensureDaemon` 改用 `p.Runtime/daemon-boot-*.log` 临时文件捕获早期退出 stderr 并在返回前清理，不触碰活跃 `daemon.log`。
- **验证**：`TestRunDuplicateDoesNotRotateActiveDaemonLog`、`TestDuplicateTUIRunDoesNotRotateActiveLog`、`TestEnsureDaemonReportsBootFailureAndCleansBootLog`。

### 6. 旧格式 `profiles.json` 的 `CustomName` 自动迁移

- **问题原因**：旧版 `profiles.json` 没有 `custom_name` 字段，升级后 `CustomName` 默认为 `false`，用户重命名过的订阅在下次更新时可能被服务端 `Profile-Title` 覆盖。
- **改动**：[internal/config/profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) 将 `profileIndex.Version` 升级为 `2`；`LoadProfiles` 读取 `idx.Version < 2` 的旧索引时，为既有 `remote` 订阅设置 `CustomName = true` 并回写版本 `2`。
- **验证**：`TestLoadProfilesMigratesLegacyCustomName`。

---

## 中优先级与文档修正明细

| 复审项 | 处理方式 | 涉及文件 |
| --- | --- | --- |
| 7. 运行期日志有界与托盘重启失败计数 | 新增 `paths.RotatingWriter` 对 `daemon.log`、`tui.log`、`tray.log` 运行期持续按 2 MiB 单备份轮转；`trayManager.watch` 将 `startLocked` 失败纳入 `failures` 计数并触发 `onGiveUp` | [paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go)、[tray.go](file:///home/cx/App/kitten-meta/internal/daemon/tray.go) |
| 8. `ProfileStore` 缺失文件回滚孤儿 | `Update`/`SaveContent` 在更新前文件缺失（`os.ErrNotExist`）且 `saveLocked` 失败时删除新建 YAML | [profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) |
| 9. 配置语义无效与孤儿 YAML 恢复 | `LoadSettings` 在已有文件 `Validate()` 失败时同样备份 `.corrupt-*` 并恢复默认值；`LoadProfiles` 索引损坏时将孤儿 `*.yaml` 移入 `profiles/corrupt-orphans-<时间戳>/` 并打印恢复提示 | [settings.go](file:///home/cx/App/kitten-meta/internal/config/settings.go)、[profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go) |
| 10. `env` 代理恢复错误处理与手动改动保护 | `disableEnv` 检查当前 systemd 环境与 `Written` 是否一致，保留用户手动修改的变量；`publishEnvChanges` 返回错误并在成功后才移除配置文件与备份 | [proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go) |
| 11. `SystemProxy` 非阻塞读与测试隔离 | `Backend()`/`BackendLabel()` 非阻塞读取已探测值；新增 `NewEnvSystemProxy` 禁用外部命令探测供 `controller` 测试使用 | [proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go)、[controller_test.go](file:///home/cx/App/kitten-meta/internal/controller/controller_test.go)、[settings_event_test.go](file:///home/cx/App/kitten-meta/internal/controller/settings_event_test.go) |
| 12. 锁错误分类 | `paths.IsLockContention` 仅将 `EWOULDBLOCK`/`EAGAIN` 视为已有实例冲突，文件系统/权限类错误透传原始原因 | [paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go)、[daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go)、[server.go](file:///home/cx/App/kitten-meta/internal/ipc/server.go) |
| 13. `ensurePrivateDir` 所有者与文档提示 | 错误信息补充 `uid` 与 `sudo` 引导（指定独立 `KITTEN_META_RUNTIME` 或 `unset XDG_RUNTIME_DIR`） | [paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go)、[README.md](file:///home/cx/App/kitten-meta/README.md)、[development.md](file:///home/cx/App/kitten-meta/docs/development.md) |
| 14. 运行时配置字段净化 | `BuildRuntime` 改为清理全部 `external-*` 前缀字段（涵盖 CORS/routing-mark/TLS/unix/UI/DoH）后再设置 `external-controller` | [runtime.go](file:///home/cx/App/kitten-meta/internal/config/runtime.go) |
| 文档与一轮报告校准 | 移除 [README.md](file:///home/cx/App/kitten-meta/README.md) 中不存在的订阅面板按钮文案，补充 `<socket>.daemon.lock` / `<socket>.lock` 与 `0700` UID 说明，并同步校准 [fix-report-2026-12-05.md](file:///home/cx/App/kitten-meta/docs/fix-report-2026-12-05.md) | [README.md](file:///home/cx/App/kitten-meta/README.md)、[development.md](file:///home/cx/App/kitten-meta/docs/development.md)、[fix-report-2026-12-05.md](file:///home/cx/App/kitten-meta/docs/fix-report-2026-12-05.md) |
