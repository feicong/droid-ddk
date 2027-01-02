# Droid DDK - dddk

DroidDDK内核模块构建组件提供Android ACK外部内核模块编译镜像与零本地Docker的`golinux`跨平台隔离运行后端。在macOS（arm64）与Linux（arm64、amd64）宿主机上无需安装或运行本地Docker守护进程，即可直接拉取并缓存`linux/arm64`目标镜像编译安卓外部内核模块（`.ko`）。镜像构建环境为Ubuntu 26.04，x86_64镜像内置Google官方x86_64 NDK，ARM64镜像内置SnowNF ARM64 NDK。

| `dddk`目标 | ACK源码分支 | NDK |
|---|---|---|
| `android13-5.15` | `android13-5.15-lts` | r25c |
| `android14-5.15` | `android14-5.15-lts` | r25c |
| `android14-6.1` | `android14-6.1-lts` | r25c |
| `android15-6.1` | `android14-6.1-lts` | r25c |
| `android15-6.6` | `android15-6.6-lts` | r25c |
| `android16-6.6` | `android15-6.6-lts` | r25c |
| `android16-6.12` | `android16-6.12-lts` | r29 |
| `android17-6.12` | `android16-6.12-lts` | r29 |
| `android17-6.18` | `android17-6.18-lts` | r29 |
| `android18-6.18` | `android17-6.18-lts` | r29 |
| `android18-7.3` | `android18-7.3-lts` | r29 |

`android15-6.1`、`android16-6.6`、`android17-6.12`与`android18-6.18`用于在较新安卓系统上继续匹配上一代ACK内核。选择目标时以设备`uname -r`中的ACK主版本和内核版本为准。

## 安装`dddk`与零Docker `dddk-golinux`

支持macOS与Linux宿主机。在仓库根目录运行安装脚本，会同时安装`dddk`并在存在Go工具链时自动以`CGO_ENABLED=0`编译安装零Docker后端`dddk-golinux`：

```bash
./host/install.sh
```

远程安装`dddk`脚本：

```bash
curl -fsSL https://raw.githubusercontent.com/feicong/droid-ddk/main/host/install.sh | sudo bash
```

也可单独编译零Docker后端（独立GPL-2.0模块`golinux/`，不依赖本地Docker或cgo）：

```bash
cd golinux
GOWORK=off CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /usr/local/bin/dddk-golinux .
```

直接从仓库路径执行`./scripts/dddk`且未预装`dddk-golinux`时，如宿主机已安装Go，`dddk`会自动将`golinux/`编译缓存到`${XDG_CACHE_HOME:-$HOME/.cache}/droid-ddk/bin/`。

首次运行会在当前项目目录生成`.dddk-config`（默认`mode=golinux`与`source=github`）。镜像同时发布到GHCR的`ghcr.io/feicong/droid-ddk`与DockerHub的`docker.io/fsx199/droid-ddk`。`golinux`模式在全部宿主架构上统一纯Go拉取`linux/arm64` OCI镜像并转为本地只读EROFS缓存；显式选择`docker`模式时按宿主架构自动拉取对应镜像。

也可直接创建项目配置：

```ini
version=android18-7.3
mode=golinux
source=github
slim=true
```

`.dddk-config`必须同时包含`version`、`mode`和`source`。`version`使用`android<主版本>-<内核版本>`格式，`mode`接受`golinux`（默认，零本地Docker）、`docker`（显式可选回退）或`local`，`source`接受`github`、`docker`或`cnb`。可选的`slim=true`选择同一目标的`droid-ddk-min`精简镜像；省略或设为`false`时使用完整镜像。`dddk`逐项解析该文件，不执行其中的Shell内容，也不读取或写入`$HOME/.droid-ddk/source`与`$HOME/.droid-ddk/mode`。

```bash
dddk doctor
dddk update
dddk list-all
dddk pull --target android15-6.6
dddk doctor --target android15-6.6
dddk list
dddk rmi --target android15-6.6
```

## 编译内核模块

模块目录至少包含模块源码和Kbuild文件。例如：

```makefile
obj-m += my_driver.o
```

使用完整镜像编译、清理和进入构建环境：

```bash
MODULE_DIR="$PWD/my-driver"
TARGET=android18-7.3

dddk pull --target "$TARGET"
dddk build --target "$TARGET" --module "$MODULE_DIR"
dddk build --target "$TARGET" --module "$MODULE_DIR" -- -j8 V=1
dddk clean --target "$TARGET" --module "$MODULE_DIR"
dddk shell --target "$TARGET" --module "$MODULE_DIR"
```

`--module`将模块目录挂载到镜像内的`/build`，并执行与镜像内核构建目录匹配的标准Kbuild命令。`.ko`及中间产物直接写入模块目录。

项目用`.dddk-config`固定默认目标：

```bash
dddk pull
dddk build --module "$PWD/my-driver" -- -j8
dddk clean --module "$PWD/my-driver"
```

命令行`--target`优先级高于`.dddk-config`中的`version`，`--mode`、`--source`、`--slim`与`--mem-mb`可用于当次调用覆盖配置。`golinux`模式固定使用`linux/arm64`镜像在隔离Linux内核中跨平台编译AArch64内核模块，无需安装Docker；缓存目录与临时目录可通过`DDDK_CACHE_DIR`、`DDDK_OCI_DIR`、`DDDK_TMP_DIR`自定义（拒绝使用`/tmp`）。仅在显式指定`mode=docker`时才调用本地`docker`命令。

## 许可证隔离说明

`golinux/`为独立Go模块（含独立`golinux/go.mod`），依赖`github.com/goccy/go-linux`（MIT）与`github.com/goccy/linuxwasm2go`（GPL-2.0-only），仅以独立可执行子进程`dddk-golinux`边界供`scripts/dddk`调用，不纳入其它仓库的`go.work`或被非GPL组件直接导入。

## 在GitHub Actions中编译

`feicong/android-kernel-build-action@v2`使用`dddk`编译ARM64外部内核模块。先上传模块源码Artifact，再调用Action：

```yaml
jobs:
  upload-module:
    runs-on: ubuntu-24.04
    steps:
      - uses: actions/checkout@v6
      - uses: actions/upload-artifact@v7
        with:
          name: hello-ko
          path: path/to/hello-ko

  build-module:
    needs: upload-module
    runs-on: ubuntu-24.04
    steps:
      - uses: feicong/android-kernel-build-action@v2
        with:
          tag: android18-7.3
          arch: aarch64
          module-path: hello-ko
          module-name: hello-ko
          registry: ghcr
```

模块目录需包含`Makefile`与同名`.c`文件。输出Artifact名为`Image-TAG-ARCH`，其中的模块文件名为`TAG_MODULE_NAME.ko`。

## 致谢

项目fork自Ylarod/ddk。
