// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	appName  = "dddk-golinux"
	appVer   = "0.1.0"
	minMemMB = 512
	maxMemMB = 3840
)

type pathSet struct {
	cacheDir string
	tmpDir   string
}

type strList []string

func (s *strList) String() string {
	return strings.Join(*s, ",")
}

func (s *strList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func clampMem(memMB int) uint64 {
	if memMB < minMemMB {
		memMB = minMemMB
	}
	if memMB > maxMemMB {
		memMB = maxMemMB
	}
	return uint64(memMB) << 20
}

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}
	switch args[0] {
	case "pull":
		return cmdPull(args[1:])
	case "list", "images":
		return cmdList(args[1:])
	case "rmi":
		return cmdRmi(args[1:])
	case "import":
		return cmdImport(args[1:])
	case "doctor":
		return cmdDoctor(args[1:])
	case "exec":
		return cmdExec(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("%s %s\n", appName, appVer)
		return 0
	case "-h", "--help", "help":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "%s: unknown subcommand %q\n", appName, args[0])
		printUsage(os.Stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s <pull|list|rmi|import|doctor|exec|version> [flags]\n", appName)
	fmt.Fprintln(w, "  pull    Pull a linux/arm64 Droid DDK OCI image into cache without Docker")
	fmt.Fprintln(w, "  list    List cached Droid DDK OCI images")
	fmt.Fprintln(w, "  rmi     Remove cached Droid DDK OCI images")
	fmt.Fprintln(w, "  import  Import an EROFS .img or OCI tar/layout into a standalone .img file")
	fmt.Fprintln(w, "  doctor  Verify zero-Docker go-linux boot and optional DDK image toolchain")
	fmt.Fprintln(w, "  exec    Run a command inside a Droid DDK image with host directory mounts")
	fmt.Fprintln(w, "  version Print version information")
}

func baseCacheDir() (string, error) {
	if env := strings.TrimSpace(os.Getenv("DDDK_CACHE_DIR")); env != "" {
		return filepath.Abs(env)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		abs, err := filepath.Abs(xdg)
		if err != nil {
			return "", err
		}
		return filepath.Join(abs, "droid-ddk"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot resolve user home directory (pass --cache-dir and --tmp-dir)")
	}
	return filepath.Join(home, ".cache", "droid-ddk"), nil
}

func resolvePaths(cacheArg, tmpArg string) (pathSet, error) {
	var ps pathSet
	var err error
	if s := strings.TrimSpace(cacheArg); s != "" {
		ps.cacheDir, err = filepath.Abs(s)
		if err != nil {
			return ps, err
		}
	} else if env := strings.TrimSpace(os.Getenv("DDDK_OCI_DIR")); env != "" {
		ps.cacheDir, err = filepath.Abs(env)
		if err != nil {
			return ps, err
		}
	} else {
		base, bErr := baseCacheDir()
		if bErr != nil {
			return ps, bErr
		}
		ps.cacheDir = filepath.Join(base, "golinux-oci")
	}

	if s := strings.TrimSpace(tmpArg); s != "" {
		ps.tmpDir, err = filepath.Abs(s)
		if err != nil {
			return ps, err
		}
	} else if env := strings.TrimSpace(os.Getenv("DDDK_TMP_DIR")); env != "" {
		ps.tmpDir, err = filepath.Abs(env)
		if err != nil {
			return ps, err
		}
	} else if env := strings.TrimSpace(os.Getenv("DROID_DDK_TMP_DIR")); env != "" {
		ps.tmpDir, err = filepath.Abs(env)
		if err != nil {
			return ps, err
		}
	} else {
		base, bErr := baseCacheDir()
		if bErr != nil {
			return ps, bErr
		}
		ps.tmpDir = filepath.Join(base, "tmp")
	}
	return ps, nil
}

func isSysTmp(p string) bool {
	return p == "/tmp" || strings.HasPrefix(p, "/tmp/") ||
		p == "/private/tmp" || strings.HasPrefix(p, "/private/tmp/")
}

// pinTmpDir pins TMPDIR/TMP/TEMP to a scoped directory outside /tmp before
// any oci/erofs call so internal builders never touch host /tmp.
func pinTmpDir(tmpDir string) error {
	if strings.TrimSpace(tmpDir) == "" {
		return errors.New("tmp-dir must not be empty")
	}
	clean := filepath.Clean(tmpDir)
	if isSysTmp(clean) {
		return fmt.Errorf("tmp-dir must not be under /tmp: %s", clean)
	}
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return fmt.Errorf("create tmp-dir %s: %w", clean, err)
	}
	if real, err := filepath.EvalSymlinks(clean); err == nil && isSysTmp(filepath.Clean(real)) {
		return fmt.Errorf("tmp-dir resolves under /tmp: %s -> %s", clean, real)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		if err := os.Setenv(key, clean); err != nil {
			return err
		}
	}
	return nil
}

func randHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func publishFile(src, dst string, perm os.FileMode) error {
	if err := checkLink1(src); err != nil {
		return err
	}
	if err := os.Chmod(src, perm); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	return checkLink1(dst)
}

func checkLink1(p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", p)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if uint64(st.Nlink) != 1 {
		return fmt.Errorf("file link count must be 1, got %d: %s", st.Nlink, p)
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
