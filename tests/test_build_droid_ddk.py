# Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
import importlib.util
import json
import os
from pathlib import Path
import stat
import tarfile
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location(
    "build_droid_ddk", ROOT / "build" / "build-droid-ddk.py"
)
BUILD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BUILD)


def test_tmp_base() -> Path:
    env_root = os.environ.get("CDH_TMP_ROOT")
    if env_root:
        base = Path(env_root)
    else:
        hub_root = ROOT.parents[1] if len(ROOT.parents) > 1 else ROOT
        if (hub_root / "go.work").is_file():
            base = hub_root / "output" / "target" / "common" / "tmp" / "droid-ddk"
        else:
            base = ROOT / "build" / "test-tmp"
    base.mkdir(parents=True, exist_ok=True)
    return base


class BuildDdkTest(unittest.TestCase):
    def setUp(self):
        self.mapping = json.loads((ROOT / "mapping.json").read_text())
        self.temp_dir = tempfile.TemporaryDirectory(dir=str(test_tmp_base()))
        self.original_root = BUILD.DDK_ROOT
        BUILD.DDK_ROOT = Path(self.temp_dir.name)

    def tearDown(self):
        BUILD.DDK_ROOT = self.original_root
        self.temp_dir.cleanup()

    def test_arm64_alias(self):
        self.assertEqual(BUILD.host_platform("aarch64"), "linux-arm64")
        self.assertEqual(BUILD.host_platform("arm64"), "linux-arm64")

    def test_bad_machine(self):
        with self.assertRaises(ValueError):
            BUILD.host_platform("riscv64")

    def test_arm64_ndk29(self):
        expected = (
            BUILD.DDK_ROOT
            / "ndk"
            / "r29"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-arm64", "clang-r584948c", "r29"
            ),
            expected,
        )

    def test_arm64_r25c(self):
        expected = (
            BUILD.DDK_ROOT
            / "ndk"
            / "25.2.9519653"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-arm64", "clang-r510928", "r25c"
            ),
            expected,
        )

    def test_amd64_ndk29(self):
        expected = (
            BUILD.DDK_ROOT
            / "ndk"
            / "android-ndk-r29"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-amd64", "clang-r584948c", "r29"
            ),
            expected,
        )

    def test_amd64_r25c(self):
        expected = (
            BUILD.DDK_ROOT
            / "ndk"
            / "android-ndk-r25c"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-amd64", "clang-r510928", "r25c"
            ),
            expected,
        )

    def test_a15_cflags(self):
        ndk_bin = (
            BUILD.DDK_ROOT
            / "ndk"
            / "25.2.9519653"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        ndk_bin.mkdir(parents=True)
        target = next(
            item
            for item in self.mapping["matrix"]
            if item["android"] == "android15-6.6"
        )
        with patch.dict(os.environ, {"HOSTCFLAGS": ""}):
            env = BUILD._make_kernel_env(
                self.mapping,
                "linux-arm64",
                target["clang"],
                ndk_version=target["ndk"],
                khost_cflags=target["hostCFlags"],
            )
        self.assertEqual(
            env["HOSTCFLAGS"],
            "-I/usr/include/libdwarf -DUSE_PKCS11_ENGINE",
        )

    def test_a14_cflags(self):
        ndk_bin = (
            BUILD.DDK_ROOT
            / "ndk"
            / "25.2.9519653"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        ndk_bin.mkdir(parents=True)
        target = next(
            item
            for item in self.mapping["matrix"]
            if item["android"] == "android14-6.1"
        )
        with patch.dict(os.environ, {"HOSTCFLAGS": ""}):
            env = BUILD._make_kernel_env(
                self.mapping,
                "linux-arm64",
                target["clang"],
                ndk_version=target["ndk"],
                khost_cflags=target["hostCFlags"],
            )
        self.assertEqual(
            env["HOSTCFLAGS"],
            "-I/usr/include/libdwarf "
            "-Wno-error=incompatible-pointer-types-discards-qualifiers "
            "-DUSE_PKCS11_ENGINE",
        )

    def test_unzip_ndk(self):
        root = Path(self.temp_dir.name)
        archive = root / "ndk.zip"
        destination = root / "extract"
        destination.mkdir()
        with zipfile.ZipFile(archive, "w") as package:
            clang_binary = zipfile.ZipInfo(
                "android-ndk-r29/toolchains/llvm/bin/clang-14"
            )
            clang_binary.create_system = 3
            clang_binary.external_attr = (stat.S_IFREG | 0o755) << 16
            package.writestr(clang_binary, "#!/bin/sh\n")
            clang_link = zipfile.ZipInfo(
                "android-ndk-r29/toolchains/llvm/bin/clang"
            )
            clang_link.create_system = 3
            clang_link.external_attr = (stat.S_IFLNK | 0o777) << 16
            package.writestr(clang_link, "clang-14")
        BUILD.extract_archive(archive, destination, "zip")
        extracted = destination / "android-ndk-r29/toolchains/llvm/bin/clang"
        self.assertTrue(extracted.is_symlink())
        self.assertEqual(extracted.readlink(), Path("clang-14"))
        self.assertEqual(extracted.stat().st_mode & 0o111, 0o111)

    def test_tar_abslink(self):
        root = Path(self.temp_dir.name)
        archive = root / "ndk.tar.gz"
        destination = root / "extract"
        destination.mkdir()
        with tarfile.open(archive, "w:gz") as package:
            link = tarfile.TarInfo("ndk/sysroot/usr/include/c++/12")
            link.type = tarfile.SYMTYPE
            link.linkname = "/usr/include/c++/12"
            package.addfile(link)
        BUILD.extract_archive(archive, destination, "tar.gz")
        extracted = destination / "ndk/sysroot/usr/include/c++/12"
        self.assertTrue(extracted.is_symlink())
        self.assertEqual(extracted.readlink(), Path("/usr/include/c++/12"))

    def test_arm64_mat(self):
        targets = {
            item["android"]
            for item in BUILD.plat_matrix(self.mapping, "linux-arm64")
        }
        self.assertEqual(
            targets,
            {
                "android13-5.15",
                "android14-5.15",
                "android14-6.1",
                "android15-6.1",
                "android15-6.6",
                "android16-6.6",
                "android16-6.12",
                "android17-6.12",
                "android17-6.18",
                "android18-6.18",
                "android18-7.3",
            },
        )

    def test_src_targets(self):
        args = SimpleNamespace(
            map_file=ROOT / "mapping.json",
            host_platform="linux-arm64",
            android=None,
            source="download",
        )
        with (
            patch.object(BUILD, "ensure_ddk_root"),
            patch.object(BUILD, "dl_source") as setup_source,
        ):
            BUILD.cmd_setup_src(args)

        targets = [call.args[0] for call in setup_source.call_args_list]
        self.assertEqual(
            targets,
            [
                "android13-5.15",
                "android14-5.15",
                "android14-6.1",
                "android15-6.1",
                "android15-6.6",
                "android16-6.6",
                "android16-6.12",
                "android17-6.12",
                "android17-6.18",
                "android18-6.18",
                "android18-7.3",
            ],
        )
        branches = {
            call.args[0]: call.args[1]
            for call in setup_source.call_args_list
        }
        self.assertEqual(branches["android15-6.1"], "android14-6.1-lts")
        self.assertEqual(branches["android16-6.6"], "android15-6.6-lts")
        self.assertEqual(branches["android17-6.12"], "android16-6.12-lts")
        self.assertEqual(branches["android18-6.18"], "android17-6.18-lts")
        self.assertEqual(branches["android18-7.3"], "android18-7.3-lts")

    def test_dl_source(self):
        with patch.object(BUILD, "run") as run:
            BUILD.dl_source("android17-6.18")

        run.assert_called_once_with(
            "git clone https://android.googlesource.com/kernel/common "
            "-b android17-6.18 --depth 1 "
            f"{BUILD.DDK_ROOT / 'src/android17-6.18'}"
        )

    def test_amd64_mat(self):
        targets = {
            item["android"]
            for item in BUILD.plat_matrix(self.mapping, "linux-amd64")
        }
        self.assertEqual(
            targets,
            {
                "android13-5.15",
                "android14-5.15",
                "android14-6.1",
                "android15-6.1",
                "android15-6.6",
                "android16-6.6",
                "android16-6.12",
                "android17-6.12",
                "android17-6.18",
                "android18-6.18",
                "android18-7.3",
            },
        )

    def test_def_lto(self):
        target = next(
            item
            for item in self.mapping["matrix"]
            if item["android"] == "android13-5.15"
        )
        with patch.object(BUILD, "start_kbuild", return_value=None) as start:
            BUILD.build_kernels(self.mapping, "linux-arm64", [target])
        self.assertEqual(start.call_args.kwargs["lto"], "thin")

    def test_cli_lto(self):
        target = next(
            item
            for item in self.mapping["matrix"]
            if item["android"] == "android14-5.15"
        )
        with patch.object(BUILD, "start_kbuild", return_value=None) as start:
            BUILD.build_kernels(
                self.mapping,
                "linux-arm64",
                [target],
                lto="none",
            )
        self.assertEqual(start.call_args.kwargs["lto"], "none")

    def test_kdir_path(self):
        self.assertEqual(
            BUILD.kdir_path(BUILD.DDK_ROOT, "linux-arm64", "android17-6.18"),
            BUILD.DDK_ROOT / "kdir/linux-arm64/android17-6.18",
        )

    def test_arm64_rust(self):
        rust = BUILD.arm64_rust_spec(
            self.mapping, "linux-arm64", "rust-1.82.0"
        )
        self.assertEqual(rust["version"], "1.82.0")
        self.assertEqual(rust["bindgenVersion"], "0.72.1")

    def test_a17_rust(self):
        spec = next(
            item
            for item in self.mapping["rust"]
            if item["version"] == "rust-1.91.1"
        )
        with patch.object(BUILD, "run") as run_mock, patch.object(
            BUILD.os, "remove"
        ), patch.object(BUILD, "_inst_bg") as install_bindgen:
            BUILD.dl_rust(
                spec["version"],
                spec["branch"],
                spec["repo"],
                spec.get("archivePath"),
                self.mapping["platforms"]["linux-amd64"]["rust"][
                    "bindgenVersion"
                ],
            )
        self.assertIn(
            "/main-kernel-2026/1.91.1.p3.tar.gz",
            run_mock.call_args_list[0].args[0],
        )
        install_bindgen.assert_called_once_with(
            BUILD.DDK_ROOT / "rust" / "rust-1.91.1", "0.72.1"
        )

    def test_pre_bindgen(self):
        rust_root = BUILD.DDK_ROOT / "rust/rust-1.82.0"
        rust_bin = rust_root / "bin"
        rust_bin.mkdir(parents=True)
        (rust_bin / "cargo").touch()

        def install_bindgen(_command, env=None):
            self.assertEqual(env["PATH"].split(":", 1)[0], str(rust_bin))
            (rust_bin / "bindgen").touch()

        with patch.object(BUILD, "run", side_effect=install_bindgen) as run_mock:
            BUILD._inst_bg(rust_root, "0.72.1")

        self.assertIn("bindgen-cli --version 0.72.1 --locked", run_mock.call_args.args[0])

    def test_amd64_rust(self):
        ndk_bin = (
            BUILD.DDK_ROOT
            / "ndk/android-ndk-r29/toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        ndk_bin.mkdir(parents=True)
        rust_root = BUILD.DDK_ROOT / "rust/rust-1.82.0"
        for relative in ("bin/rustc", "bin/rustfmt", "bin/bindgen"):
            path = rust_root / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.touch()
        rust_src = rust_root / "lib/rustlib/src/rust/library"
        rust_src.mkdir(parents=True)

        env = BUILD._make_kernel_env(
            self.mapping,
            "linux-amd64",
            "clang-r536225",
            rust_version="rust-1.82.0",
            ndk_version="r29",
        )

        self.assertEqual(env["RUSTC"], str(rust_root / "bin/rustc"))
        self.assertEqual(env["BINDGEN"], str(rust_root / "bin/bindgen"))
        self.assertEqual(env["RUST_LIB_SRC"], str(rust_src))

    def test_kmake_cmd(self):
        command = BUILD.kmake_cmd(
            {
                "RUSTC": "/toolchain/rustc",
                "RUSTFMT": "/toolchain/rustfmt",
                "BINDGEN": "/toolchain/bindgen",
                "RUST_LIB_SRC": "/toolchain/rust library",
                "HOSTCFLAGS": "-I/usr/include/libdwarf",
            },
            "O=/output modules_prepare",
        )
        self.assertIn("RUSTC=/toolchain/rustc", command)
        self.assertIn("RUSTFMT=/toolchain/rustfmt", command)
        self.assertIn("BINDGEN=/toolchain/bindgen", command)
        self.assertIn("RUST_LIB_SRC='/toolchain/rust library'", command)
        self.assertIn("HOSTCFLAGS=-I/usr/include/libdwarf", command)

    def test_612_cfi(self):
        for target in ("android16-6.12", "android17-6.12"):
            with self.subTest(target=target), patch.object(BUILD, "run") as run:
                BUILD._config_kernel(
                    Path("/kernel/src"),
                    Path("/kernel/out"),
                    {},
                    android_branch=target,
                )
            commands = "\n".join(call.args[0] for call in run.call_args_list)
            self.assertIn("-e CFI_ICALL_NORMALIZE_INTEGERS", commands)
            self.assertNotIn("-e CONFIG_CFI_ICALL_NORMALIZE_INTEGERS", commands)

    def test_bg_wrapper(self):
        cargo_bin = BUILD.DDK_ROOT / ".cargo/bin"
        cargo_bin.mkdir(parents=True)
        (cargo_bin / "bindgen").write_text("#!/bin/sh\n")
        wrapper = BUILD.arm64_bg_wrap()
        self.assertTrue(wrapper.stat().st_mode & 0o111)
        self.assertIn("unset CLANG_PATH", wrapper.read_text())

    def test_a18_rust(self):
        rust = BUILD.arm64_rust_spec(
            self.mapping, "linux-arm64", "rust-1.98.1"
        )
        self.assertEqual(rust["version"], "1.98.1")
        self.assertEqual(rust["bindgenVersion"], "0.72.1")

        spec = next(
            item
            for item in self.mapping["rust"]
            if item["version"] == "rust-1.98.1"
        )
        with patch.object(BUILD, "run") as run_mock, patch.object(
            BUILD.os, "remove"
        ), patch.object(BUILD, "_inst_bg") as inst_bg:
            BUILD.dl_rust(
                spec["version"],
                spec["branch"],
                spec["repo"],
                spec.get("archivePath"),
                self.mapping["platforms"]["linux-amd64"]["rust"][
                    "bindgenVersion"
                ],
            )
        self.assertIn(
            "/main-kernel-2027/1.98.1.p1.tar.gz",
            run_mock.call_args_list[0].args[0],
        )
        inst_bg.assert_called_once_with(
            BUILD.DDK_ROOT / "rust" / "rust-1.98.1", "0.72.1"
        )

    def test_a18_inline(self):
        for target in ("android18-6.18", "android18-7.3"):
            with self.subTest(target=target), patch.object(BUILD, "run") as run:
                BUILD._config_kernel(
                    Path("/kernel/src"),
                    Path("/kernel/out"),
                    {},
                    android_branch=target,
                )
            commands = "\n".join(call.args[0] for call in run.call_args_list)
            self.assertIn("-d RUST_INLINE_HELPERS", commands)

        with patch.object(BUILD, "run") as run:
            BUILD._config_kernel(
                Path("/kernel/src"),
                Path("/kernel/out"),
                {},
                android_branch="android17-6.18",
            )
        commands = "\n".join(call.args[0] for call in run.call_args_list)
        self.assertNotIn("RUST_INLINE_HELPERS", commands)

    def test_a18_ndk29(self):
        arm_bin = (
            BUILD.DDK_ROOT
            / "ndk"
            / "r29"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        amd_bin = (
            BUILD.DDK_ROOT
            / "ndk"
            / "android-ndk-r29"
            / "toolchains/llvm/prebuilt/linux-x86_64/bin"
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-arm64", "clang-r596125", "r29"
            ),
            arm_bin,
        )
        self.assertEqual(
            BUILD.toolchain_bin(
                self.mapping, "linux-amd64", "clang-r596125", "r29"
            ),
            amd_bin,
        )
        self.assertEqual(
            BUILD.kdir_path(BUILD.DDK_ROOT, "linux-arm64", "android18-7.3"),
            BUILD.DDK_ROOT / "kdir/linux-arm64/android18-7.3",
        )


if __name__ == "__main__":
    unittest.main()
