# DroidDDK内核模块构建组件 Go-Linux 零本地 Docker 隔离运行模块

本目录是 DroidDDK内核模块构建组件 的独立 Go 模块，用于在不安装、不启动本地 Docker / OrbStack / Podman 守护进程的情况下，于 macOS（arm64）与 Linux（arm64、amd64）宿主机上直接拉取并运行 `linux/arm64` OCI 格式的 DroidDDK 目标镜像，挂载宿主内核模块源码目录并编译安卓外部内核模块（`.ko`）。

## GPL-2.0 许可证与模块隔离边界

- 本模块依赖 `github.com/goccy/go-linux`（MIT）及其间接依赖 `github.com/goccy/linuxwasm2go`（GPL-2.0-only，包含转换为 Go 代码的 Linux 内核与 BusyBox initramfs）。
- 本目录必须保持独立的 `golinux/go.mod`，严禁纳入上级项目的 `go.work`，严禁被非 GPL 兼容的其它组件或设备代码直接导入。
- 宿主入口 `scripts/dddk` 仅通过独立子进程命令行边界调用编译生成的 `dddk-golinux` 可执行程序。

## 编译方式

```bash
cd golinux
GOWORK=off CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags='-s -w' -o ../dddk-golinux .
```

跨平台编译示例：

```bash
cd golinux
GOWORK=off CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /path/to/dddk-golinux-darwin-arm64 .
GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /path/to/dddk-golinux-linux-arm64 .
GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /path/to/dddk-golinux-linux-amd64 .
```

## 子命令

- `dddk-golinux pull [flags] <image-ref>`：纯 Go 拉取 `linux/arm64` OCI 镜像（或加载本地 OCI 归档/目录）并转换为只读 EROFS 缓存镜像。
- `dddk-golinux list [flags]`：列出本地缓存中的 DroidDDK 镜像（支持 `--filter` 按仓库前缀过滤）。
- `dddk-golinux rmi [flags] <ref-or-id>...`：清理本地缓存中的镜像。
- `dddk-golinux import --input <path> --output <img-path>`：将本地 EROFS `.img` 或 OCI `.tar`/目录导入为独立 `.img` 文件。
- `dddk-golinux doctor [flags]`：验证无 Docker 的 `go-linux` 内核启动、缓存与临时目录可用性；传入 `--image` 时同时验证目标镜像内的 `clang`、`ld.lld`、`make`、`/kernel/out`、`Module.symvers` 与 `modpost`。
- `dddk-golinux exec [flags] -- <cmd> [args...]`：挂载宿主源码目录（9P2000.L `cache=mmap` 或 `hostdir` 模式）、保留镜像构建环境变量并透传退出码与交互终端。

## 缓存与临时目录约束

- 默认 OCI 缓存目录：`$DDDK_OCI_DIR`，未设置时取 `${XDG_CACHE_HOME:-$HOME/.cache}/droid-ddk/golinux-oci`。
- 默认临时目录：`$DDDK_TMP_DIR`，未设置时取 `${XDG_CACHE_HOME:-$HOME/.cache}/droid-ddk/tmp`。
- `dddk-golinux` 在执行 OCI 转换前强制将 `TMPDIR`、`TMP`、`TEMP` 固定到受控临时目录，拒绝使用 `/tmp`。
