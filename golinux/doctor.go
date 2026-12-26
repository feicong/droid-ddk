// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	linux "github.com/goccy/go-linux"
	"github.com/goccy/go-linux/oci"
)

var reqTools = []string{
	"bash",
	"make",
	"python3",
	"clang",
	"ld.lld",
	"llvm-ar",
	"llvm-nm",
	"llvm-objcopy",
	"llvm-strip",
	"bc",
	"bison",
	"flex",
	"file",
	"readelf",
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet(appName+" doctor", flag.ContinueOnError)
	imgFlag := fs.String("image", "", "optional Droid DDK OCI image reference or .img path")
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	memFlag := fs.Int("mem-mb", 2048, "guest RAM in MiB")
	noPullFlag := fs.Bool("no-pull", false, "fail instead of pulling if image is not cached")
	jitFlag := fs.String("jit", "region", "CPU JIT mode: region|block|none")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "doctor takes no positional arguments")
		return 2
	}
	jit, err := parseJIT(*jitFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(ps.cacheDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	if strings.TrimSpace(*imgFlag) == "" {
		return runBaseDoc(ps, *memFlag, jit)
	}
	return runImgDoc(ps, *imgFlag, *memFlag, jit, *noPullFlag)
}

func runBaseDoc(ps pathSet, memMB int, jit linux.JIT) int {
	t0 := time.Now()
	vm, err := linux.New(linux.Config{
		Network: linux.NetworkConfig{},
		CPU:     linux.CPUConfig{JIT: jit},
		Limits:  linux.Limits{MemoryBytes: clampMem(memMB)},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: boot base VM: %v\n", err)
		return 1
	}
	defer vm.Close()
	bootMs := time.Since(t0).Milliseconds()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := vm.Exec(ctx, "sh", "-c", "uname -srm")
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: probe guest: %v\n", err)
		return 1
	}
	cached, lErr := oci.List(oci.Options{CacheDir: ps.cacheDir})
	cacheCnt := 0
	if lErr == nil {
		cacheCnt = len(cached)
	}
	fmt.Printf("mode=golinux\n")
	fmt.Printf("host=%s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("docker_required=false\n")
	fmt.Printf("jit=%s\n", jitName(jit))
	fmt.Printf("cache_dir=%s\n", ps.cacheDir)
	fmt.Printf("tmp_dir=%s\n", ps.tmpDir)
	fmt.Printf("cached_images=%d\n", cacheCnt)
	fmt.Printf("boot_ms=%d\n", bootMs)
	fmt.Printf("guest_kernel=%s\n", strings.TrimSpace(res.Stdout))
	if res.ExitCode != 0 {
		fmt.Fprintf(os.Stderr, "doctor: guest uname exited %d\n", res.ExitCode)
		return res.ExitCode
	}
	return 0
}

func runImgDoc(ps pathSet, ref string, memMB int, jit linux.JIT, noPull bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	h, err := openImg(ctx, ref, oci.Options{CacheDir: ps.cacheDir}, noPull)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: open image %s: %v\n", ref, err)
		return 1
	}
	defer h.close()

	t0 := time.Now()
	vm, err := linux.New(linux.Config{
		Image:   h.img,
		Network: linux.NetworkConfig{},
		CPU:     linux.CPUConfig{JIT: jit},
		Limits:  linux.Limits{MemoryBytes: clampMem(memMB)},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: boot VM: %v\n", err)
		return 1
	}
	defer vm.Close()
	bootMs := time.Since(t0).Milliseconds()

	probeCtx, probeCancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer probeCancel()

	cmd := vm.Command("/bin/bash", "-c", docScript())
	out, err := cmd.CombinedOutput(probeCtx)

	fmt.Printf("mode=golinux\n")
	fmt.Printf("host=%s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("docker_required=false\n")
	fmt.Printf("golinux_image=%s\n", ref)
	fmt.Printf("image_size=%s\n", fmtSize(h.img.Size()))
	fmt.Printf("boot_ms=%d\n", bootMs)
	fmt.Print(string(out))
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: check failed: %v\n", err)
		return exitCodeOf(err)
	}
	return 0
}

func docScript() string {
	var b strings.Builder
	b.WriteString("set -u\n")
	b.WriteString("printf 'guest_kernel=%s\\n' \"$(uname -srm)\"\n")
	b.WriteString("printf 'env.KDIR=%s\\n' \"${KDIR:-}\"\n")
	b.WriteString("printf 'env.KERNEL_SRC=%s\\n' \"${KERNEL_SRC:-}\"\n")
	b.WriteString("printf 'env.CLANG_PATH=%s\\n' \"${CLANG_PATH:-}\"\n")
	b.WriteString("missing=0\n")
	b.WriteString("ver_of() {\n")
	b.WriteString("  case \"$1\" in\n")
	b.WriteString("    bash) bash --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    make) make --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    python3) python3 --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    clang) clang --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    ld.lld) ld.lld --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    llvm-ar) llvm-ar --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    llvm-nm) llvm-nm --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    llvm-objcopy) llvm-objcopy --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    llvm-strip) llvm-strip --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    bc) bc --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    bison) bison --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    flex) flex --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    file) file --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    readelf) readelf --version 2>&1 | head -n1 ;;\n")
	b.WriteString("    *) command -v \"$1\" ;;\n")
	b.WriteString("  esac\n")
	b.WriteString("}\n")
	fmt.Fprintf(&b, "for t in %s; do\n", strings.Join(reqTools, " "))
	b.WriteString("  if command -v \"$t\" >/dev/null 2>&1; then\n")
	b.WriteString("    v=\"$(ver_of \"$t\" || true)\"\n")
	b.WriteString("    printf 'tool.%s=ok (%s)\\n' \"$t\" \"$v\"\n")
	b.WriteString("  else\n")
	b.WriteString("    printf 'tool.%s=missing\\n' \"$t\"\n")
	b.WriteString("    missing=1\n")
	b.WriteString("  fi\n")
	b.WriteString("done\n")
	b.WriteString("if [ -d /kernel/src ] && [ -d /kernel/out ] && [ -f /kernel/out/Module.symvers ] && [ -x /kernel/out/scripts/mod/modpost ]; then\n")
	b.WriteString("  printf 'kdir=ok (/kernel/out -> %s)\\n' \"$(readlink -f /kernel/out)\"\n")
	b.WriteString("else\n")
	b.WriteString("  printf 'kdir=missing\\n'\n")
	b.WriteString("  missing=1\n")
	b.WriteString("fi\n")
	b.WriteString("exit $missing\n")
	return b.String()
}

func parseJIT(mode string) (linux.JIT, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "region":
		return linux.RegionJIT, nil
	case "block", "bb":
		return linux.BasicBlockJIT, nil
	case "none", "off":
		return linux.NoJIT, nil
	default:
		return 0, fmt.Errorf("unsupported --jit mode %q (expected region, block, or none)", mode)
	}
}

func jitName(j linux.JIT) string {
	switch j {
	case linux.RegionJIT:
		return "region"
	case linux.BasicBlockJIT:
		return "block"
	default:
		return "none"
	}
}
