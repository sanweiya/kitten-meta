# Kitten Meta 第三轮复审评估与修复报告

- 修复日期：2026-12-05
- 依据文档：[review-fixes-round2-2026-12-05.md](file:///home/cx/App/kitten-meta/docs/review-fixes-round2-2026-12-05.md)
- 基线提交：`a892930`（本报告编写时已完成本地代码修改、全量验证与静态构建，尚未提交 git）

---

## 一、对复审意见的逐项评估与处理结论

| 复审条目 | 评估结论 | 处理方式 |
| --- | --- | --- |
| 1. 多 socket 实例仍共享数据、日志、PID 与内核路径 | 成立。仅把 `daemon.lock` 绑到 `<socket>.daemon.lock` 会放行同 runtime 下多个 daemon 并发读写同一份 `settings.json`、`profiles.json`、`config.yaml` 与 `daemon.log` | 将 `DaemonLock` 保持为运行目录级 `runtime/daemon.lock` 并在锁内记录 `pid` 与 `socket`：同 socket 竞争静默幂等退出（自启竞态），同 runtime 不同 socket 显式拒绝并提示设置独立 `KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME` |
| 2. 多 daemon 共享 `RotatingWriter` 相互破坏日志 | 成立。共享同一 `logs/daemon.log` 或 `logs/tray.log` 时跨进程轮转会丢失日志 | 通过运行目录级 `daemon.lock` 禁止同 data/runtime 下运行多个 daemon；`--socket` 连接到其他独立实例时前端自动按 socket 隔离 `TUILock` 与 `TUILog` |
| 3. `applyEnv` 忽略 `publishEnvChanges` 错误；`disableEnv` 消息失真 | 成立。`dbus-update-activation-environment` 或 `systemctl --user` 失败时用户看到成功提示且 `environment.d` 与会话状态不一致 | `runEnvTool` / `publishEnvChanges` 返回 `(synced, error)`：`applyEnv` 在同步失败时回滚新写出的 `environment.d` 文件/新建备份并向上返回错误；`applyEnv` 与 `disableEnv` 均根据 `synced` 区分「已实时同步会话」与「无可用会话同步工具」的中文提示 |
| 4. `syncInitialSystemProxy` 持 `opMu` 跨越长耗时探测 | 成立。虽然消除了竞态，但可能阻塞启动后的早期控制操作 | 改为两阶段：锁外读取 `proxyOpGen` 与配置并执行 `IsEnabled()` 探测（并将读/写超时从 5s 收敛到 2s）；仅在提交状态前获取 `opMu` 并复核 `shuttingDown`、`proxyOpGen` 与 `MixedPort` 未变更 |
| 5. `SetSystemProxy` 忽略 `settings.Set` 错误 | 成立。设置持久化失败时缺少日志与用户可见提示 | 显式处理所有 `c.settings.Set` 返回值：记录日志、按真实系统代理状态更新 `proxyActive` 并广播 `EventState`/`EventSettings`，同时向调用方返回明确持久化失败错误 |
| 6. `LoadProfiles` 旧索引迁移对只读 `profiles.json` 致命失败 | 成立。旧版本可只读加载的索引会在自动升级 `Version` 时因写盘失败而阻塞启动 | 旧格式迁移写盘失败降级为日志警告，保留内存中的 `CustomName` 迁移结果并允许继续运行，待下次可写操作时顺带落盘 |
| 7. `ensureDaemon` boot 日志与 `daemon` 日志初始化静默失败 | 部分成立。`daemon` 本已在 bind socket 前初始化 `daemon.log`，但 `setupLogging` 失败会静默回落到已删除的 `bootLog` FD | 使 `daemon` 的 `setupLogging` 返回错误，在开放 IPC socket 前即以明确错误退出，从而通过 `bootLog` 向 `ensureDaemon` 报告早退详情；TUI 侧 `setupLogging` 失败则向 stderr 输出警告 |
| 8. `RotatingWriter` 轮转打开失败后永久失效 | 成立。一次打开新文件失败会把 `file` 置为 `nil` 并被误判为 `os.ErrClosed` | 区分 `closed bool` 状态与当前句柄 `file == nil`；若上次轮转打开失败，后续 `Write` 会自动尝试重开 `path` 并通过 `Stat()` 校正 `size`；若 `Rename` 未成功也重新统计文件尺寸 |
| 9. TUI 锁与桌面重启参数未随 `--socket` 隔离 | 成立。连接其他独立实例的 `--socket` 不应被默认 `tui.lock` 与 `tui.log` 互斥 | `Paths.WithSocket`（及 `Resolve()` 配合 `KITTEN_META_SOCKET`）在非默认 socket 时隔离 `TUILock`（`<socket>.tui.lock`）与 `TUILog`（`logs/tui-<hash>.log`）；`--desktop` 拉起终端时透传 `--socket` |
| 10. 测试隔离与回归覆盖缺口 | 成立。`TestDuplicateTUIRunDoesNotRotateActiveLog` 未隔离 `$PATH` 中的窗口激活工具，且缺少前述修复的专项回归测试 | 隔离 `PATH`，用拒绝同 runtime 异 socket + 真正独立多目录多实例测试替换原测试，并补齐日志恢复、env 错误传播、只读迁移、同秒多损坏隔离、设置保存失败等回归用例 |
| 11. 恢复与迁移边界细节（同秒覆盖、无界面提示、`CustomName` 取舍） | 成立。同秒多次损坏可能覆盖备份/隔离目录；语义无效重置缺少 UI/桌面提示 | 提取 `uniqueCorruptPath` 避免同秒覆盖；`SettingsStore`/`ProfileStore` 记录并在读取后清空 `TakeRecoveryNotice()`，`daemon` 启动时通过 `system.Notify` 与 `Controller.AddWarning`（TUI 接入时推送 `warn` toast）通知用户；在文档说明 `CustomName=true` 取舍 |
| 12. 文档与报告表述校准 | 成立。原开发文档对「同 runtime 多 socket 实例」表述过宽 | 修正 [README.md](file:///home/cx/App/kitten-meta/README.md) 与 [development.md](file:///home/cx/App/kitten-meta/docs/development.md) 中的锁文件与多实例隔离要求 |

---

## 二、主要代码与文档改动

1. **运行目录级 daemon 锁、按 socket 隔离前端路径与日志自愈**：
   - [internal/paths/paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go)：将 `DaemonLock` 绑定为 `runtime/daemon.lock`；`Paths.WithSocket` 与 `Resolve()` 在自定义 socket 下将 `TUILock` 设为 `<socket>.tui.lock`、将 `TUILog` 设为 `logs/tui-<8位哈希>.log`；`RotatingWriter` 增加 `closed` 标记，支持轮转打开失败后的后续写入自动重开恢复。
   - [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go)：`acquireDaemonLock` 写入 `<pid>\n<socket>\n`，锁冲突时识别占有者 socket：同 socket 幂等退出，同 runtime 不同 socket 返回指导用户设置独立 `KITTEN_META_HOME/CONFIG/RUNTIME` 的错误；`setupLogging` 失败时直接中止 `daemon.Run`；同时将启动配置/订阅恢复告警注入 `Controller` 与桌面通知。
   - [internal/app/app.go](file:///home/cx/App/kitten-meta/internal/app/app.go)：`acquireTUILock` 确保自定义 socket 锁目录存在；`runDesktop` 透传 `--socket`；`setupLogging` 打开失败输出 stderr 警告。

2. **会话环境代理错误传播与诚实提示**：
   - [internal/system/proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go)：为 `NewEnvSystemProxy` 增加独立 `disableEnvSync` 标记以免误触真实环境工具；`runEnvTool`/`publishEnvChanges` 返回 `(synced, err)`；`applyEnv` 在会话同步命令真实失败时回滚新写出的 `environment.d` 文件与新建备份并向上返回错误；无可用同步工具时，`applyEnv`/`disableEnv` 均给出准确的非实时同步中文提示；`gsettings` 超时收紧至 `2s`。

3. **控制器两阶段探测、`settings.Set` 显式错误处理与恢复告警队列**：
   - [internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go)：`syncInitialSystemProxy` 将耗时 `IsEnabled()` 探测移出 `opMu`，仅在加锁提交前复核 `shuttingDown`、`proxyOpGen` 与 `MixedPort`；`SetSystemProxy` 显式检查并传播 `settings.Set` 持久化错误；新增 `AddWarning` 与断连恢复队列，在下次 TUI 连接 `SetTUIConnected(true)` 时投递 `warn` toast。

4. **配置/订阅恢复防覆盖、非致命迁移与多维测试**：
   - [internal/config/settings.go](file:///home/cx/App/kitten-meta/internal/config/settings.go)、[internal/config/profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go)：新增 `uniqueCorruptPath` 防止同秒多次损坏备份/隔离互相覆盖；为两个 Store 增加 `TakeRecoveryNotice()`；旧格式 `Version < 2` 订阅索引迁移写盘失败改为警告而非阻塞启动。
   - 测试增强（全部使用 `t.TempDir()` 与环境变量隔离）：
     - [internal/paths/paths_test.go](file:///home/cx/App/kitten-meta/internal/paths/paths_test.go)：`TestWithSocketScopesTUIPathsAndPreservesRuntimeDaemonLock`、`TestRotatingWriterRecoversAfterRotationOpenFailure`
     - [internal/daemon/daemon_test.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon_test.go)：`TestRunRejectsDifferentSocketInSameRuntime`、`TestRunAllowsIsolatedMultiInstance`
     - [internal/app/app_test.go](file:///home/cx/App/kitten-meta/internal/app/app_test.go)：隔离 `PATH` 以避免重复启动测试调用宿主窗口管理工具
     - [internal/system/proxy_test.go](file:///home/cx/App/kitten-meta/internal/system/proxy_test.go)：修正 `TestEnvDisableFailureKeepsBackupAndRetrySucceeds` 并新增 `TestApplyEnvPropagatesPublishFailureAndRollsBackEnvFile`、`TestEnvApplyAndDisableDistinguishSkippedSessionSync`
     - [internal/controller/controller_test.go](file:///home/cx/App/kitten-meta/internal/controller/controller_test.go)：`TestSetSystemProxySurfacesSettingsSaveFailure`
     - [internal/config/settings_test.go](file:///home/cx/App/kitten-meta/internal/config/settings_test.go)、[internal/config/profiles_test.go](file:///home/cx/App/kitten-meta/internal/config/profiles_test.go)：`TestLoadProfilesLegacyMigrationSucceedsWhenReadOnly`、`TestLoadProfilesSameSecondCorruptionDoesNotOverwriteQuarantine` 与 `TakeRecoveryNotice` 断言。

5. **文档更新与取舍说明**：
   - 更新 [README.md](file:///home/cx/App/kitten-meta/README.md) 与 [development.md](file:///home/cx/App/kitten-meta/docs/development.md)：明确同 `runtime` 仅允许单 daemon 实例，并行多实例必须配置独立的 `KITTEN_META_HOME`、`KITTEN_META_CONFIG` 与 `KITTEN_META_RUNTIME`。
   - 设计取舍记录：旧版 v1 `profiles.json` 升级时对既有 `remote` 订阅设置 `CustomName=true` 以防止原有手动改名被上游 `Profile-Title` 覆盖；该选择意味着未曾手动重命名的旧远程订阅也不会自动随上游响应头改名，用户若需同步可在订阅页手动重命名。

---

## 三、变更后实测验证结果

所有测试均在修改完成且工作区隔离环境变量下实测通过：

| 检查命令 | 结果 |
| --- | --- |
| `gofmt -l .` | 输出为空（全部格式合规） |
| `go mod tidy -diff` | 退出码 0（依赖无漂移） |
| `go vet ./...` | 退出码 0（通过） |
| `go test -count=1 -cover ./...` | 全部通过：`app` 35.6%、`config` 74.5%、`controller` 18.9%、`core` 13.9%、`daemon` 42.2%、`geodata` 15.7%、`ipc` 61.5%、`mihomo` 9.5%、`netutil` 58.1%、`paths` 71.1%、`system` 44.9%、`tray` 47.7%、`tui` 55.1% |
| `go test -race -count=1 ./...` | 全包通过（无数据竞争） |
| `go test -shuffle=on -count=1 ./...` | 全包通过（乱序执行无顺序依赖） |
| `make build` | 退出码 0（`CGO_ENABLED=0` 构建 `bin/kitten-meta`、`bin/kitten-meta-daemon`、`bin/kitten-meta-tray` 成功） |

---

## 四、三审复审跟进修复与完善（`fix/round3-review-followups`）

针对 [review-fixes-round3-2026-12-05.md](file:///home/cx/App/kitten-meta/docs/review-fixes-round3-2026-12-05.md) 的高、中优先级问题与边界缺口，已在分支 `fix/round3-review-followups` 完成以下修复并完善验证；本节内容覆盖前文第 1、2、3、10、11、12 项中的最终实现。

### 1. 系统代理事务化、逐通道追踪与错误提示联动

- [internal/system/proxy.go](file:///home/cx/App/kitten-meta/internal/system/proxy.go)：
  - `applyEnv` 在修改前快照 `environment.d` 与 `envBackup`，并在备份中记录 `PrevWritten`（前一次 Kitten Meta 写入的端口变量）与逐通道状态 `Channels` / `PendingChannels`（`dbus`、`systemd`）；
  - `publishEnvChanges` 按通道返回执行集合，部分失败时根据旧环境文件或原始备份反向恢复会话变量；若反向恢复仍未完全确认，则移除 `environment.d`（或在不覆盖原手动代理时清理）并保留包含 `PrevWritten` 与 `Channels`/`PendingChannels` 的备份，避免后续 `Disable` 将旧端口误判为“用户手动修改”；
  - `disableEnv` 逐通道校验当年写入的 `dbus` / `systemd` 是否全部完成清理：即使其中之一仍工作、另一个通道已不可用（如缺少 `DBUS_SESSION_BUS_ADDRESS`），也会保留 `PendingChannels` 与备份并返回带 `警告：` 前缀的非完整清理提示，待工具恢复后再次 `Disable` 即可补清剩余通道并清理备份；且重试只对仍待清理的通道运行 `systemd` 手动编辑保护；
  - `gsettings` 后端的 `Apply` 在分步写入失败时自动调用 `restoreBackup()` 回滚已修改的 `host`/`port`/`mode` 键值，仅在回滚本身失败时保留备份；
  - 新增 `NeedsCleanup()`，`disableSystemProxy` 在代理文件已移除但仍存在未清备份时仍会触发清理。
- [internal/controller/controller.go](file:///home/cx/App/kitten-meta/internal/controller/controller.go)：新增 `toastSessionSync`，将 `Apply`/`Disable` 返回的 `警告：` 消息以 `warn` toast 推送至界面，覆盖 `SetSystemProxy`、`startLocked` 与 `disableSystemProxy`。
- 回归测试：
  - `TestApplyEnvPartialSessionFailureUndoesWrittenValues`、`TestReapplyEnvFailureRestoresPreviousProxyState`、`TestReapplyPartialRollbackRetainsPrevWrittenForDisable`；
  - `TestDisableEnvRetainsBackupWhenTrackedChannelBecomesUnavailable`（验证 `dbus` 与 `systemd` 双通道启用、`dbus` 不可用时 `Disable` 保留备份并警告、恢复后重试完成清理）；
  - `TestGSettingsApplyFailureRollsBackPartialChanges`、`TestSetSystemProxySurfacesSkippedSessionSync`、`TestEnvApplyAndDisableDistinguishSkippedSessionSync`。

### 2. 三根互斥与旧版锁探测、前端隔离

- [internal/paths/paths.go](file:///home/cx/App/kitten-meta/internal/paths/paths.go)：新增 `DaemonLockDir()` 与 `DaemonLockForRoot()`，锁目录位于 `$XDG_RUNTIME_DIR/kitten-meta-locks/`（无 `XDG_RUNTIME_DIR` 时回退 `/tmp/kitten-meta-locks-<uid>/`，权限 `0700`），按 `Data`/`Config`/`Runtime` 三个根生成哈希锁文件；`EnsurePrivateDir` 对外复用。
- [internal/daemon/daemon.go](file:///home/cx/App/kitten-meta/internal/daemon/daemon.go)：
  - `acquireDaemonLocks` 按排序后的三根锁路径依次加锁，任一共享根冲突即释放已持有锁并报错；无法读取占有者 socket 时显式返回错误；
  - 新增 `checkLegacyDaemonLocks` 在不创建新文件的前提下探测既有 `<runtime>/daemon.lock`、`<runtime>/control.sock.daemon.lock` 与 `<socket>.daemon.lock` 是否正被旧版后台进程持有，防范跨版本升级窗口的隐蔽冲突；
  - `setupLogging` 失败提前中止启动；`ipc.NewServer` 注册 `SetOnClientsChanged` 后立即同步 `ctrl.SetTUIConnected(server.HasRole("tui"))`，消除首个 TUI 连接在回调注册前到达时丢失 `pendingWarnings` 的窗口。
- [internal/ipc/server.go](file:///home/cx/App/kitten-meta/internal/ipc/server.go) 与 [internal/app/app.go](file:///home/cx/App/kitten-meta/internal/app/app.go)：新增只读控制指令封装 `ipc.CallCommand`（与 `SendCommand` 共享路径且不声明 `"tui"` 角色），`runDesktop` 通过目标 socket 查询实时 `SilentStart` 设置，使跨实例 `--socket` 桌面启动不再误读本地配置；`--desktop` 拉起终端继续透传 `--socket`。
- 回归测试：`TestRunRejectsSharedDataAcrossDifferentRuntimes`、`TestDaemonLockPathsGuardEachSharedRoot`、`TestRunRejectsHeldLegacyLockFile`、`TestRunAllowsIsolatedMultiInstance`、`TestDesktopSilentStartQueriesTargetSocket`、`TestRotatingWriterContinuesWhenRenameFails`。

### 3. 启动/退出通知非阻塞化与配置隔离边界修正

- `daemon.Run` 的恢复通知改为异步 `go system.Notify(...)`，且 [internal/system/notify.go](file:///home/cx/App/kitten-meta/internal/system/notify.go) 超时收紧至 `2s`；`Controller.onCoreExit` 将 `system.Notify` 移出 `opMu` 锁外执行。
- [internal/config/profiles.go](file:///home/cx/App/kitten-meta/internal/config/profiles.go)：`quarantineOrphanProfiles` 返回移动失败计数，损坏恢复日志与 `recoveryNotice` 区分全部隔离、部分隔离与未能隔离，并消除备份失败时日志中的空路径双空格。
- 回归测试：`TestRunSlowNotificationDoesNotDelaySocketAndDeliversRecoveryToast`（阻塞 `notify-send` 时 socket 就绪仍远低于 2s，且新连入 TUI 收到恢复 `warn` toast）、`TestLoadProfilesReportsQuarantineFailureWithoutBlankPath`。

### 4. 测试隔离

- `daemon_test.go` 中的真实 daemon 测试全部将 `HOME`、`XDG_CONFIG_HOME`、`XDG_RUNTIME_DIR`、`PATH` 隔离至 `t.TempDir()`，防止访问宿主 `~/.config/environment.d`、`~/.config/autostart` 或宿主锁定路径。
- [README.md](file:///home/cx/App/kitten-meta/README.md) 与 [development.md](file:///home/cx/App/kitten-meta/docs/development.md) 已同步锁目录、三根互斥及桌面级全局资源说明。

### 5. 本轮最终实测验证

| 检查命令 | 结果 |
| --- | --- |
| `gofmt -l .` | 输出为空（全部格式合规） |
| `go mod tidy -diff` | 无差异（退出码 0） |
| `go vet ./...` | 通过（退出码 0） |
| `go test -count=1 -cover ./...` | 全包通过：`app` 37.3%、`config` 74.1%、`controller` 19.2%、`core` 13.9%、`daemon` 47.8%、`geodata` 15.7%、`ipc` 61.2%、`mihomo` 9.5%、`netutil` 58.7%、`paths` 72.1%、`system` 65.3%、`tray` 47.7%、`tui` 55.1% |
| `go test -race -count=1 ./...` | 全包通过 |
| `go test -shuffle=on -count=1 ./...` | 全包通过 |
| `make build` | `CGO_ENABLED=0` 构建 `bin/kitten-meta`、`bin/kitten-meta-daemon`、`bin/kitten-meta-tray` 成功 |

### 6. 仍然存在的限制

- 系统代理（`environment.d` 与 `gsettings`）、`autostart` 桌面入口、默认代理端口与 TUI 窗口标题激活（`ActivateWindow`）仍是桌面级全局资源；多目录隔离仅隔离进程状态、配置、数据与日志，建议并行多实例时最多让一个实例接管系统代理并错开端口。
- 当环境变量备份完全丢失且没有 `systemctl` 时（无历史 `Channels` 记录的降级路径），`disableEnv` 只能依据当前 `environment.d` 与进程环境变量清理。
- 旧版本 daemon 不在新的共享锁目录中持锁；`checkLegacyDaemonLocks` 仅能检测并拒绝仍在运行且使用已知旧锁文件名（`daemon.lock`、`control.sock.daemon.lock`、`<socket>.daemon.lock`）的跨版本同 runtime 实例。
