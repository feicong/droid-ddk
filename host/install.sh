#!/usr/bin/env bash
# Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
set -euo pipefail

REPOSITORY="${DROID_DDK_REPOSITORY:-feicong/droid-ddk}"
REF="${DROID_DDK_REF:-main}"
RAW_BASE="${DROID_DDK_RAW_BASE:-https://raw.githubusercontent.com/$REPOSITORY/$REF}"

require_command() {
    command -v "$1" >/dev/null 2>&1 || {
        printf '缺少命令：%s\n' "$1" >&2
        exit 1
    }
}

install_bin() {
    local src="$1"
    local dst="$2"
    local dir
    dir="$(dirname "$dst")"
    if [[ "$EUID" -eq 0 ]] || (mkdir -p "$dir" 2>/dev/null && [[ -w "$dir" ]]); then
        install -d -m 0755 "$dir"
        install -m 0755 "$src" "$dst"
    else
        require_command sudo
        sudo install -d -m 0755 "$dir"
        sudo install -m 0755 "$src" "$dst"
    fi
}

install_dddk() {
    local bin_dir="${DROID_DDK_BIN_DIR:-/usr/local/bin}"
    local tmp_base="${DROID_DDK_TMP_DIR:-${XDG_CACHE_HOME:-${HOME:-/root}/.cache}/droid-ddk/tmp}"
    local temp_dir
    mkdir -p "$tmp_base"
    temp_dir=$(mktemp -d "$tmp_base/install.XXXXXX")
    trap 'rm -rf "$temp_dir"' EXIT

    local self_dir="" repo_dir=""
    if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
        self_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
        repo_dir="$(cd "$self_dir/.." && pwd -P)"
    fi

    if [[ -n "$repo_dir" && -f "$repo_dir/scripts/dddk" ]]; then
        cp "$repo_dir/scripts/dddk" "$temp_dir/dddk"
    else
        require_command curl
        curl --fail --silent --show-error --location --retry 3 --retry-all-errors \
            --output "$temp_dir/dddk" "$RAW_BASE/scripts/dddk"
    fi
    install_bin "$temp_dir/dddk" "$bin_dir/dddk"
    printf '[+] 已安装命令：%s/dddk\n' "$bin_dir"

    if [[ -n "$repo_dir" && -f "$repo_dir/golinux/go.mod" ]] && command -v go >/dev/null 2>&1; then
        printf '[+] 正在编译无 Docker 的 dddk-golinux...\n'
        (cd "$repo_dir/golinux" && GOWORK=off CGO_ENABLED=0 TMPDIR="$temp_dir" go build -buildvcs=false -trimpath -ldflags='-s -w' -o "$temp_dir/dddk-golinux" .)
        install_bin "$temp_dir/dddk-golinux" "$bin_dir/dddk-golinux"
        printf '[+] 已安装命令：%s/dddk-golinux\n' "$bin_dir"
    elif [[ ! -x "$bin_dir/dddk-golinux" ]]; then
        printf '[!] 未检测到本地 golinux/ 源码或 go 工具链；零 Docker 模式需构建安装 golinux/ 为 %s/dddk-golinux\n' "$bin_dir"
    fi

    rm -rf "$temp_dir"
    trap - EXIT
}

main() {
    case "$(uname -s)" in
        Linux|Darwin) ;;
        *)
            printf 'dddk仅支持Linux与macOS宿主机\n' >&2
            exit 2
            ;;
    esac
    require_command install
    require_command "mktemp"
    install_dddk
}

main "$@"
