# Droid DDK - dddk

DroidDDK provides Android ACK external kernel module build images and a zero-Docker `golinux` isolated Linux runtime. macOS (arm64) and Linux (arm64, amd64) hosts can pull and cache `linux/arm64` OCI target images and build Android external kernel modules (`.ko`) without installing or running a local Docker daemon. Images are based on Ubuntu 26.04, with the official Google x86_64 NDK in amd64 images and the SnowNF ARM64 NDK in arm64 images.

| `dddk` target | ACK source branch | NDK |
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

`android15-6.1`, `android16-6.6`, `android17-6.12`, and `android18-6.18` keep the previous ACK generation available for newer Android releases. Select a target that matches the ACK generation and kernel version reported by the device's `uname -r`.

## Install `dddk` and Zero-Docker `dddk-golinux`

Both macOS and Linux hosts are supported. Running the installer from a local checkout installs `dddk` and automatically builds `dddk-golinux` with `CGO_ENABLED=0` when Go is available:

```bash
./host/install.sh
```

Or install the standalone `dddk` script remotely:

```bash
curl -fsSL https://raw.githubusercontent.com/feicong/droid-ddk/main/host/install.sh | sudo bash
```

To build the zero-Docker backend directly from the standalone GPL-2.0 `golinux/` module:

```bash
cd golinux
GOWORK=off CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /usr/local/bin/dddk-golinux .
```

When running `./scripts/dddk` directly from the repository without a pre-installed `dddk-golinux`, `dddk` automatically builds and caches the binary under `${XDG_CACHE_HOME:-$HOME/.cache}/droid-ddk/bin/` if Go is installed.

On first use, `dddk` creates `.dddk-config` in the current project directory (defaulting to `mode=golinux` and `source=github`). Images are published to both `ghcr.io/feicong/droid-ddk` and `docker.io/fsx199/droid-ddk`. In `golinux` mode, `dddk-golinux` pulls the `linux/arm64` OCI image in pure Go and caches it as a read-only EROFS image on all host architectures; in explicit `docker` mode, `dddk` pulls the image matching the host architecture.

The project configuration can also be created directly:

```ini
version=android18-7.3
mode=golinux
source=github
slim=true
```

`.dddk-config` must contain `version`, `mode`, and `source`. `version` uses the `android<major>-<kernel>` format, `mode` accepts `golinux` (default, zero local Docker), `docker` (explicit optional fallback), or `local`, and `source` accepts `github`, `docker`, or `cnb`. Optional `slim=true` selects the target's reduced `droid-ddk-min` image; omitting it or setting it to `false` selects the full image. `dddk` parses the fields without executing shell content and does not read or write `$HOME/.droid-ddk/source` or `$HOME/.droid-ddk/mode`.

```bash
dddk doctor
dddk update
dddk list-all
dddk pull --target android15-6.6
dddk doctor --target android15-6.6
dddk list
dddk rmi --target android15-6.6
```

## Build a Kernel Module

The module directory must contain its source and a Kbuild-compatible Makefile. For example:

```makefile
obj-m += my_driver.o
```

Use the full image to build, clean, or open the build environment:

```bash
MODULE_DIR="$PWD/my-driver"
TARGET=android18-7.3

dddk pull --target "$TARGET"
dddk build --target "$TARGET" --module "$MODULE_DIR"
dddk build --target "$TARGET" --module "$MODULE_DIR" -- -j8 V=1
dddk clean --target "$TARGET" --module "$MODULE_DIR"
dddk shell --target "$TARGET" --module "$MODULE_DIR"
```

`--module` mounts the module directory at `/build` and runs the standard Kbuild command against the matching kernel build directory. The `.ko` file and intermediate outputs are written directly to the module directory.

Pin the default target in `.dddk-config`:

```bash
dddk pull
dddk build --module "$PWD/my-driver" -- -j8
dddk clean --module "$PWD/my-driver"
```

`--target` takes precedence over `version` in `.dddk-config`, and `--mode`, `--source`, `--slim`, and `--mem-mb` override settings for a single invocation. In `golinux` mode, `dddk` always uses `linux/arm64` OCI images inside the embedded Linux kernel to build AArch64 kernel modules with zero Docker daemon; customize cache and temporary directories via `DDDK_CACHE_DIR`, `DDDK_OCI_DIR`, and `DDDK_TMP_DIR` (`/tmp` is rejected). Local `docker` is invoked only when `mode=docker` is explicitly selected. Set `DDK_ROOT` to override the local DDK installation path.

## License Isolation

`golinux/` is an independent Go module (`golinux/go.mod`) that depends on `github.com/goccy/go-linux` (MIT) and `github.com/goccy/linuxwasm2go` (GPL-2.0-only). It is invoked strictly across a standalone subprocess boundary (`dddk-golinux`) and must not be added to an outer `go.work` or imported directly by non-GPL components.

## Build in GitHub Actions

`feicong/android-kernel-build-action@v2` uses `dddk` to build ARM64 external kernel modules. Upload the module source artifact, then invoke the action:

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

The module directory must contain a `Makefile` and a matching `.c` file. The output artifact is named `Image-TAG-ARCH` and contains `TAG_MODULE_NAME.ko`.

## Credits

Forked from Ylarod/ddk.
