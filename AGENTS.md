# AGENTS.md

- **项目**：`github.com/sanweiya/kitten-meta`（Go `1.26.0`，纯 Go，`CGO_ENABLED=0`），三进程分离（`kitten-meta` TUI / `kitten-meta-daemon` / `kitten-meta-tray`）通过 Unix Socket 通信。
- **常用命令**：`make build`、`go test -count=1 ./...`、`go vet ./...`、`make install-user`（同步本地安装验证时使用）。

## 核心规则

1. **纯 Go 与低内存**：保持 `CGO_ENABLED=0` 可构建（不引入 GTK/CGO），避免在 `daemon` / `tray` 常驻无用大对象或缓存。
2. **测试隔离**：禁止读写宿主真实 XDG 目录或干扰运行中的 `kitten-meta-daemon` / `mihomo` / `kitten-meta-tray`；使用 `t.TempDir()` 或 `KITTEN_META_{HOME,CONFIG,RUNTIME,SOCKET}` 隔离。
3. **TUI 兼容**：页面、弹窗、底部提示与鼠标区域需同时兼容常规布局与 `compact` 模式，并保证 `$VISUAL`/`$EDITOR` 返回后鼠标上报正常恢复。
4. **语言规范**：用户可见文本、托盘菜单、通知与日志使用简体中文；代码注释与 docstring 使用简洁英文。
5. **变更验证**：修改 Go 代码后至少运行 `go test -count=1 ./...` 与 `go vet ./...`。
6. **Git 推送授权**：执行 `git push` 到远程仓库前，必须获得用户单次的明确授权；未经当次明确授权不得自行推送。
7. **版本管理**：同步维护 `Makefile`（`VERSION`）与 `internal/version/version.go`（`Version`）；`0.x.y` 迭代可根据实际改动自主决定递增，`1.0.0` 等大版本升级需由用户主动要求。

> 需要包结构、IPC 联动清单与进阶测试命令时，按需阅读 [docs/development.md](docs/development.md)。
