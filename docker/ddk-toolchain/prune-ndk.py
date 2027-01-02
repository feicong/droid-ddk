#!/usr/bin/env python3
# Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
"""按宿主架构与 ELF DT_NEEDED 闭包精简 NDK llvm lib/lib64 目录。"""

import os
import re
import shutil
import struct
import subprocess
import sys

NEEDED_RE = re.compile(r"\(NEEDED\)\s+Shared library:\s+\[([^\]]+)\]")


def elf_mach(path):
    """读取 ELF 头中的 e_machine 字段；非 ELF 返回 None。"""
    try:
        with open(path, "rb") as f:
            hdr = f.read(20)
    except OSError:
        return None
    if len(hdr) < 20 or hdr[:4] != b"\x7fELF":
        return None
    end = "<" if hdr[5] == 1 else ">"
    return struct.unpack(end + "H", hdr[18:20])[0]


def dt_needed(path, want_mach, readelf="readelf"):
    """解析匹配宿主架构的 ELF 直接依赖库名列表。"""
    if elf_mach(path) != want_mach:
        return []
    res = subprocess.run(
        [readelf, "-d", path],
        capture_output=True,
        text=True,
    )
    if res.returncode != 0:
        return []
    return NEEDED_RE.findall(res.stdout)


def prune_libs(llvm_root, bin_dir, clang_parent, arch, rust_ver, readelf="readelf"):
    """仅保留工具链可执行文件与必要 libclang 的宿主架构依赖及活跃 clang 资源目录。"""
    want_mach = 183 if arch == "arm64" else 62
    lib_dirs = []
    seen_dirs = set()
    for sub in ("lib", "lib64"):
        d = os.path.join(llvm_root, sub)
        if not os.path.isdir(d):
            continue
        rp = os.path.realpath(d)
        if rp not in seen_dirs:
            seen_dirs.add(rp)
            lib_dirs.append(rp)

    keep = {os.path.realpath(clang_parent), os.path.abspath(clang_parent)}
    queue = []
    for name in os.listdir(bin_dir):
        p = os.path.join(bin_dir, name)
        if os.path.isfile(p) and not os.path.islink(p):
            queue.extend(dt_needed(p, want_mach, readelf))

    def mark_lib(path):
        cur = os.path.abspath(path)
        seen = set()
        while cur not in seen and os.path.lexists(cur):
            seen.add(cur)
            real = os.path.realpath(cur)
            if not os.path.isfile(real) or elf_mach(real) != want_mach:
                return
            keep.add(cur)
            keep.add(real)
            if not os.path.islink(cur):
                queue.extend(dt_needed(real, want_mach, readelf))
                break
            nxt = os.readlink(cur)
            cur = os.path.abspath(os.path.join(os.path.dirname(cur), nxt))

    if arch == "amd64" and rust_ver:
        for d in lib_dirs:
            for name in os.listdir(d):
                if name == "libclang.so" or name.startswith("libclang.so."):
                    mark_lib(os.path.join(d, name))

    visited = set()
    while queue:
        so = queue.pop(0)
        if so in visited:
            continue
        visited.add(so)
        for d in lib_dirs:
            cand = os.path.join(d, so)
            if os.path.lexists(cand):
                mark_lib(cand)

    for d in lib_dirs:
        for name in os.listdir(d):
            p = os.path.abspath(os.path.join(d, name))
            if p in keep or os.path.realpath(p) in keep:
                continue
            if os.path.isdir(p) and not os.path.islink(p):
                shutil.rmtree(p)
            else:
                os.unlink(p)


def main():
    if len(sys.argv) != 6:
        sys.stderr.write(
            "usage: prune-ndk.py <llvm_root> <bin_dir> <clang_parent> <arch> <rust_ver>\n"
        )
        sys.exit(2)
    prune_libs(*sys.argv[1:6])


if __name__ == "__main__":
    main()
