# Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)

ARG BUILDER_IMAGE=docker.io/fsx199/droid-ddk-builder:latest
FROM ${BUILDER_IMAGE}

WORKDIR /opt/droid-ddk

ARG TARGETARCH
ARG CLANG_VER
ARG RUST_VER=""
ARG BINDGEN_VER=0.72.1
ARG NDK_VERSION=r29
ARG NDK_URL=https://github.com/SnowNF/ndk-aarch64-linux/releases/download/0.0.2/android-ndk-r29-linux-aarch64.tar.gz
ARG NDK_SHA256=48cb104c28e1ede5e1884b0b34d97d28c4df74cd4e8f7628202a4c2c8de78a50
ARG NDK_ROOT=r29
ARG NDK_ARCHIVE_TYPE=tar.gz
ARG KERNEL_HOSTCFLAGS=""

ENV DDK_ROOT=/opt/droid-ddk \
    RUSTUP_HOME=/opt/droid-ddk/.rustup \
    CARGO_HOME=/opt/droid-ddk/.cargo \
    RUSTUP_NO_SELF_UPDATE=1 \
    LIBCLANG_PATH=/usr/lib/llvm-22/lib \
    PATH=/opt/droid-ddk/toolchain/bin:/opt/droid-ddk/.cargo/bin:$PATH

RUN --mount=type=bind,source=prebuilts,target=/mnt/prebuilts,readonly \
    --mount=type=bind,source=docker/ddk-toolchain/prune-ndk.py,target=/mnt/prune-ndk.py,readonly \
    set -eux; \
    curl -fsSL "$NDK_URL" -o /tmp/droid-ddk-ndk; \
    echo "$NDK_SHA256  /tmp/droid-ddk-ndk" | sha256sum -c -; \
    mkdir -p /opt/droid-ddk/ndk; \
    case "$NDK_ARCHIVE_TYPE" in \
      zip) unzip -q /tmp/droid-ddk-ndk -d /opt/droid-ddk/ndk ;; \
      tar.gz) tar -xzf /tmp/droid-ddk-ndk -C /opt/droid-ddk/ndk ;; \
      *) echo "Unsupported NDK_ARCHIVE_TYPE: $NDK_ARCHIVE_TYPE" >&2; exit 2 ;; \
    esac; \
    rm -f /tmp/droid-ddk-ndk; \
    ndk_dir="/opt/droid-ddk/ndk/${NDK_ROOT}"; \
    llvm_root="${ndk_dir}/toolchains/llvm/prebuilt/linux-x86_64"; \
    toolchain_bin="${llvm_root}/bin"; \
    case "$TARGETARCH" in \
      amd64) \
        if [ -n "$RUST_VER" ]; then \
          test -f "/mnt/prebuilts/rust/${RUST_VER}.tar.zst"; \
          mkdir -p /opt/droid-ddk/rust; \
          tar -I zstd -xf "/mnt/prebuilts/rust/${RUST_VER}.tar.zst" -C /opt/droid-ddk/rust; \
        fi; \
        libclang_dir="${llvm_root}/lib" ;; \
      arm64) \
        if [ -n "$RUST_VER" ]; then \
          rust_version="${RUST_VER#rust-}"; \
          curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs | sh -s -- -y --no-modify-path --default-toolchain none; \
          /opt/droid-ddk/.cargo/bin/rustup toolchain install "$rust_version" --profile minimal --component rust-src,rustfmt; \
          /opt/droid-ddk/.cargo/bin/rustup default "$rust_version"; \
          /opt/droid-ddk/.cargo/bin/cargo "+${rust_version}" install bindgen-cli --version "$BINDGEN_VER" --locked; \
        fi; \
        libclang_dir="/usr/lib/llvm-22/lib" ;; \
      *) echo "Unsupported TARGETARCH: $TARGETARCH" >&2; exit 2 ;; \
    esac; \
    test -x "$toolchain_bin/clang"; \
    clang_res_dir="$(readlink -f "$("$toolchain_bin/clang" --print-resource-dir)")"; \
    test -d "$clang_res_dir/include"; \
    find "$ndk_dir" -mindepth 1 -maxdepth 1 ! -name 'toolchains' ! -name 'source.properties' -exec rm -rf {} +; \
    find "$ndk_dir/toolchains" -mindepth 1 -maxdepth 1 ! -name 'llvm' -exec rm -rf {} +; \
    find "$llvm_root" -mindepth 1 -maxdepth 1 ! -name 'bin' ! -name 'lib' ! -name 'lib64' -exec rm -rf {} +; \
    keep_bins=" "; \
    for tool in \
      clang clang++ clang-cpp lld ld.lld \
      llvm-ar llvm-ranlib llvm-as llvm-cxxfilt llvm-dis llvm-link \
      llvm-nm llvm-objcopy llvm-strip llvm-objdump \
      llvm-readobj llvm-readelf llvm-size llvm-strings \
      llvm-symbolizer llvm-addr2line; do \
      if [ -e "$toolchain_bin/$tool" ]; then \
        real_tool="$(readlink -f "$toolchain_bin/$tool")"; \
        if [ "$(dirname "$real_tool")" = "$toolchain_bin" ]; then \
          keep_bins="${keep_bins}$(basename "$real_tool") "; \
        fi; \
        keep_bins="${keep_bins}${tool} "; \
      fi; \
    done; \
    for entry in "$toolchain_bin"/*; do \
      [ -e "$entry" ] || [ -L "$entry" ] || continue; \
      [ -L "$entry" ] && continue; \
      base="$(basename "$entry")"; \
      case "$keep_bins" in \
        *" $base "*) ;; \
        *) rm -rf "$entry" ;; \
      esac; \
    done; \
    find "$toolchain_bin" -maxdepth 1 -type l ! -exec test -e {} \; -delete; \
    clang_parent="$(dirname "$clang_res_dir")"; \
    clang_active_ver="$(basename "$clang_res_dir")"; \
    find "$clang_parent" -mindepth 1 -maxdepth 1 ! -name "$clang_active_ver" -exec rm -rf {} +; \
    find "$clang_res_dir" -mindepth 1 -maxdepth 1 ! -name 'include' ! -name 'lib' -exec rm -rf {} +; \
    if [ -d "$clang_res_dir/lib" ]; then \
      if [ "$TARGETARCH" = "arm64" ]; then \
        if [ -d "$clang_res_dir/lib/aarch64-unknown-linux-gnu" ]; then \
          find "$clang_res_dir/lib" -mindepth 1 -maxdepth 1 ! -name 'aarch64-unknown-linux-gnu' -exec rm -rf {} +; \
        else \
          find "$clang_res_dir/lib" -mindepth 1 -maxdepth 1 ! -name 'linux' -exec rm -rf {} +; \
          if [ -d "$clang_res_dir/lib/linux" ]; then \
            find "$clang_res_dir/lib/linux" -mindepth 1 -maxdepth 1 ! -name '*builtins*aarch64*' -exec rm -rf {} +; \
          fi; \
        fi; \
      else \
        if [ -d "$clang_res_dir/lib/aarch64-unknown-linux-gnu" ] || [ -d "$clang_res_dir/lib/x86_64-unknown-linux-gnu" ]; then \
          find "$clang_res_dir/lib" -mindepth 1 -maxdepth 1 \
            ! -name 'aarch64-unknown-linux-gnu' ! -name 'x86_64-unknown-linux-gnu' -exec rm -rf {} +; \
        else \
          find "$clang_res_dir/lib" -mindepth 1 -maxdepth 1 ! -name 'linux' -exec rm -rf {} +; \
          if [ -d "$clang_res_dir/lib/linux" ]; then \
            find "$clang_res_dir/lib/linux" -mindepth 1 -maxdepth 1 \
              ! -name '*builtins*aarch64*' ! -name '*builtins*x86_64*' -exec rm -rf {} +; \
          fi; \
        fi; \
      fi; \
    fi; \
    python3 /mnt/prune-ndk.py "$llvm_root" "$toolchain_bin" "$clang_parent" "$TARGETARCH" "$RUST_VER"; \
    mkdir -p "$libclang_dir" /opt/droid-ddk/toolchain; \
    ln -s "$toolchain_bin" /opt/droid-ddk/toolchain/bin; \
    ln -s "$libclang_dir" /opt/droid-ddk/toolchain/libclang; \
    if [ "$TARGETARCH" = "arm64" ] && [ -n "$RUST_VER" ]; then \
      mkdir -p /opt/droid-ddk/bin; \
      printf '%s\n' '#!/bin/sh' 'unset CLANG_PATH' 'exec /opt/droid-ddk/.cargo/bin/bindgen "$@"' > /opt/droid-ddk/bin/bindgen; \
      chmod 0755 /opt/droid-ddk/bin/bindgen; \
    fi; \
    mkdir -p /opt/droid-ddk/strip-work; \
    cp "$(readlink -f "$toolchain_bin/llvm-objcopy")" /opt/droid-ddk/strip-work/llvm-strip; \
    chmod 0755 /opt/droid-ddk/strip-work/llvm-strip; \
    for entry in "$toolchain_bin"/*; do \
      [ -f "$entry" ] && [ ! -L "$entry" ] || continue; \
      if file -b "$entry" | grep -q 'ELF'; then \
        LD_LIBRARY_PATH="${llvm_root}/lib:${llvm_root}/lib64:${LD_LIBRARY_PATH:-}" \
          /opt/droid-ddk/strip-work/llvm-strip --strip-unneeded "$entry"; \
      fi; \
    done; \
    if [ -n "$RUST_VER" ]; then \
      if [ "$TARGETARCH" = "arm64" ]; then \
        rm -rf /opt/droid-ddk/.cargo/registry /opt/droid-ddk/.cargo/git /opt/droid-ddk/.rustup/tmp /opt/droid-ddk/.rustup/downloads; \
        rust_sysroot="$(/opt/droid-ddk/.cargo/bin/rustc --print sysroot)"; \
        find "$rust_sysroot" -name 'rust-lld' -type f -exec ln -sf /opt/droid-ddk/toolchain/bin/lld {} \; ; \
        rm -f \
          "$rust_sysroot/bin/cargo" \
          "$rust_sysroot/bin/rustdoc" \
          "$rust_sysroot/bin/cargo-fmt" \
          /opt/droid-ddk/.cargo/bin/cargo \
          /opt/droid-ddk/.cargo/bin/rustdoc \
          /opt/droid-ddk/.cargo/bin/cargo-fmt; \
        for f in "$rust_sysroot"/lib/librustc_driver-*.so /opt/droid-ddk/.cargo/bin/bindgen "$rust_sysroot/bin/rustfmt"; do \
          [ -f "$f" ] && [ ! -L "$f" ] || continue; \
          LD_LIBRARY_PATH="${llvm_root}/lib:${llvm_root}/lib64:${LD_LIBRARY_PATH:-}" \
            /opt/droid-ddk/strip-work/llvm-strip --strip-unneeded "$f"; \
        done; \
      else \
        rust_root="/opt/droid-ddk/rust/${RUST_VER}"; \
        find "$rust_root" -name 'rust-lld' -type f -exec ln -sf /opt/droid-ddk/toolchain/bin/lld {} \; ; \
        rm -f \
          "$rust_root/bin/cargo" \
          "$rust_root/bin/rustdoc" \
          "$rust_root/bin/cargo-fmt"; \
        for f in "$rust_root"/lib/librustc_driver-*.so "$rust_root/bin/bindgen" "$rust_root/bin/rustfmt"; do \
          [ -f "$f" ] && [ ! -L "$f" ] || continue; \
          LD_LIBRARY_PATH="${llvm_root}/lib:${llvm_root}/lib64:${LD_LIBRARY_PATH:-}" \
            /opt/droid-ddk/strip-work/llvm-strip --strip-unneeded "$f"; \
        done; \
      fi; \
    fi; \
    rm -rf /opt/droid-ddk/strip-work; \
    /opt/droid-ddk/toolchain/bin/clang --version; \
    /opt/droid-ddk/toolchain/bin/ld.lld --version; \
    /opt/droid-ddk/toolchain/bin/llvm-strip --version; \
    test -d "$clang_res_dir/include"; \
    if [ -n "$RUST_VER" ]; then \
      printf 'int ddk_ok(void);\n' > /opt/droid-ddk/bindgen-probe.h; \
      if [ "$TARGETARCH" = "arm64" ]; then \
        /opt/droid-ddk/.cargo/bin/rustc --version; \
        /opt/droid-ddk/.cargo/bin/rustfmt --version; \
        LIBCLANG_PATH=/opt/droid-ddk/toolchain/libclang /opt/droid-ddk/bin/bindgen /opt/droid-ddk/bindgen-probe.h >/dev/null; \
        test -d "$rust_sysroot/lib/rustlib/src/rust/library"; \
        test -d "$rust_sysroot/lib/rustlib/aarch64-unknown-linux-gnu/lib"; \
      else \
        "/opt/droid-ddk/rust/${RUST_VER}/bin/rustc" --version; \
        "/opt/droid-ddk/rust/${RUST_VER}/bin/rustfmt" --version; \
        LIBCLANG_PATH=/opt/droid-ddk/toolchain/libclang "/opt/droid-ddk/rust/${RUST_VER}/bin/bindgen" /opt/droid-ddk/bindgen-probe.h >/dev/null; \
        test -d "/opt/droid-ddk/rust/${RUST_VER}/lib/rustlib/src/rust/library"; \
      fi; \
      rm -f /opt/droid-ddk/bindgen-probe.h; \
    fi

ENV CLANG_PATH=/opt/droid-ddk/toolchain/bin \
    CROSS_COMPILE=aarch64-linux-gnu- \
    ARCH=arm64 \
    LLVM=1 \
    LLVM_IAS=1 \
    HOSTCFLAGS="-I/usr/include/libdwarf ${KERNEL_HOSTCFLAGS}" \
    LIBCLANG_PATH=/opt/droid-ddk/toolchain/libclang \
    PATH=/opt/droid-ddk/bin:/opt/droid-ddk/toolchain/bin:/opt/droid-ddk/rust/${RUST_VER}/bin:/opt/droid-ddk/.cargo/bin:$PATH

LABEL org.opencontainers.image.title="Droid DDK toolchain ${CLANG_VER}" \
      org.opencontainers.image.description="Droid DDK toolchain base image" \
      org.opencontainers.image.source="https://github.com/feicong/droid-ddk" \
      org.opencontainers.image.documentation="https://github.com/feicong/droid-ddk#readme" \
      org.opencontainers.image.url="https://github.com/feicong/droid-ddk" \
      io.droid-ddk.project="droid-ddk" \
      io.droid-ddk.clang.reference="${CLANG_VER}" \
      io.droid-ddk.rust.version="${RUST_VER}" \
      io.droid-ddk.ndk.version="${NDK_VERSION}"

CMD ["/bin/bash"]
