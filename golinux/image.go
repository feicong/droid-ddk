// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/goccy/go-linux/oci"
)

const pullTries = 3

type imgHandle struct {
	img  *oci.Image
	file *os.File
}

func (h *imgHandle) close() {
	if h == nil {
		return
	}
	if h.img != nil {
		_ = h.img.Close()
	}
	if h.file != nil {
		_ = h.file.Close()
	}
}

func cmdPull(args []string) int {
	fs := flag.NewFlagSet(appName+" pull", flag.ContinueOnError)
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	userFlag := fs.String("username", "", "optional registry username")
	passFlag := fs.String("password", "", "optional registry password")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "pull requires at least one image reference or archive path")
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pull: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "pull: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(ps.cacheDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "pull: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := oci.Options{
		CacheDir: ps.cacheDir,
		Username: *userFlag,
		Password: *passFlag,
	}
	for _, ref := range fs.Args() {
		fmt.Fprintf(os.Stderr, "==> pulling %s (linux/arm64) via go-linux OCI...\n", ref)
		t0 := time.Now()
		h, err := loadOrPull(ctx, ref, opts, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pull: %s: %v\n", ref, err)
			return 1
		}
		sz := h.img.Size()
		h.close()
		fmt.Printf("pulled %s (%s, %s)\n", ref, fmtSize(sz), time.Since(t0).Round(time.Millisecond))
	}
	return 0
}

func cmdList(args []string) int {
	fs := flag.NewFlagSet(appName+" list", flag.ContinueOnError)
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	filtFlag := fs.String("filter", "", "optional repository prefix filter")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "list takes no positional arguments")
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "list: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "list: %v\n", err)
		return 1
	}
	cached, err := oci.List(oci.Options{CacheDir: ps.cacheDir})
	if err != nil {
		fmt.Fprintf(os.Stderr, "list: %v\n", err)
		return 1
	}
	fmt.Printf("%-44s  %-18s  %-12s  %9s  %s\n", "REPOSITORY", "TAG", "IMAGE ID", "SIZE", "CONVERTED")
	shown := 0
	for _, item := range cached {
		shortID := item.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		ts := item.Converted.Format("2006-01-02 15:04")
		if len(item.References) == 0 {
			if *filtFlag != "" {
				continue
			}
			fmt.Printf("%-44s  %-18s  %-12s  %9s  %s\n", "<none>", "<none>", shortID, fmtSize(item.Size), ts)
			shown++
			continue
		}
		for _, ref := range item.References {
			repo, tag := splitRef(ref)
			if !matchFilter(repo, *filtFlag) {
				continue
			}
			fmt.Printf("%-44s  %-18s  %-12s  %9s  %s\n", repo, tag, shortID, fmtSize(item.Size), ts)
			shown++
		}
	}
	if shown == 0 {
		fmt.Fprintln(os.Stderr, "(no cached images matched)")
	}
	return 0
}

func cmdRmi(args []string) int {
	fs := flag.NewFlagSet(appName+" rmi", flag.ContinueOnError)
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "rmi requires at least one image reference or ID")
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rmi: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "rmi: %v\n", err)
		return 1
	}
	code := 0
	opts := oci.Options{CacheDir: ps.cacheDir}
	for _, name := range fs.Args() {
		if err := oci.Remove(name, opts); err != nil {
			fmt.Fprintf(os.Stderr, "rmi: %s: %v\n", name, err)
			code = 1
			continue
		}
		fmt.Printf("removed %s\n", name)
	}
	return code
}

func cmdImport(args []string) int {
	fs := flag.NewFlagSet(appName+" import", flag.ContinueOnError)
	inFlag := fs.String("input", "", "input EROFS .img or OCI .tar/layout path")
	outFlag := fs.String("output", "", "output standalone EROFS .img path")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if strings.TrimSpace(*inFlag) == "" || strings.TrimSpace(*outFlag) == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "import requires --input <path> and --output <img-path>")
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "import: %v\n", err)
		return 1
	}
	inPath, err := filepath.Abs(*inFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import: %v\n", err)
		return 1
	}
	outPath, err := filepath.Abs(*outFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import: %v\n", err)
		return 1
	}
	if err := importImg(inPath, outPath); err != nil {
		if err2 := importOCI(inPath, outPath, ps.tmpDir); err2 != nil {
			fmt.Fprintf(os.Stderr, "import: erofs read (%v); oci load (%v)\n", err, err2)
			return 1
		}
	}
	sum, err := fileSHA256(outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import: sha256: %v\n", err)
		return 1
	}
	fmt.Printf("imported %s (sha256=%s)\n", outPath, sum)
	return 0
}

func importImg(inPath, dstPath string) error {
	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer f.Close()
	img, err := oci.Read(f)
	if err != nil {
		return err
	}
	defer img.Close()
	return writeImgFile(img, dstPath)
}

func importOCI(inPath, dstPath, tmpDir string) error {
	runID, err := randHex(6)
	if err != nil {
		return err
	}
	loadCache := filepath.Join(tmpDir, "import-"+runID)
	if err := os.MkdirAll(loadCache, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(loadCache)
	img, err := oci.Load(inPath, oci.Options{CacheDir: loadCache})
	if err != nil {
		return err
	}
	defer img.Close()
	return writeImgFile(img, dstPath)
}

func writeImgFile(img *oci.Image, dstPath string) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	suffix, err := randHex(8)
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(dir, filepath.Base(dstPath)+"-tmp-"+suffix)
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := img.WriteTo(f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := publishFile(tmpPath, dstPath, 0o644); err != nil {
		return err
	}
	keep = true
	return nil
}

func openImg(ctx context.Context, ref string, opts oci.Options, noPull bool) (*imgHandle, error) {
	if info, err := os.Stat(ref); err == nil {
		if info.Mode().IsRegular() {
			if f, img, rErr := openImgFile(ref); rErr == nil {
				return &imgHandle{img: img, file: f}, nil
			}
		}
		img, lErr := oci.Load(ref, opts)
		if lErr != nil {
			return nil, lErr
		}
		return &imgHandle{img: img}, nil
	}
	if img, err := oci.Open(ref, opts); err == nil {
		return &imgHandle{img: img}, nil
	} else if !errors.Is(err, oci.ErrNotCached) {
		return nil, err
	}
	if noPull {
		return nil, fmt.Errorf("%w: %s (run pull first or omit --no-pull)", oci.ErrNotCached, ref)
	}
	fmt.Fprintf(os.Stderr, "==> image %s not cached; pulling linux/arm64 via go-linux OCI...\n", ref)
	img, err := pullRetry(ctx, ref, opts)
	if err != nil {
		return nil, err
	}
	return &imgHandle{img: img}, nil
}

func loadOrPull(ctx context.Context, ref string, opts oci.Options, noPull bool) (*imgHandle, error) {
	if _, err := os.Stat(ref); err == nil {
		return openImg(ctx, ref, opts, noPull)
	}
	if noPull {
		img, err := oci.Open(ref, opts)
		if err != nil {
			return nil, err
		}
		return &imgHandle{img: img}, nil
	}
	img, err := pullRetry(ctx, ref, opts)
	if err != nil {
		if cached, oErr := oci.Open(ref, opts); oErr == nil {
			fmt.Fprintf(os.Stderr, "==> registry unreachable (%v), reusing cached %s\n", err, ref)
			return &imgHandle{img: cached}, nil
		}
		return nil, err
	}
	return &imgHandle{img: img}, nil
}

func pullRetry(ctx context.Context, ref string, opts oci.Options) (*oci.Image, error) {
	return pullResumable(ctx, ref, opts)
}

func openImgFile(p string) (*os.File, *oci.Image, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, err
	}
	img, err := oci.Read(f)
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, img, nil
}

func splitRef(ref string) (string, string) {
	if at := strings.IndexByte(ref, '@'); at >= 0 {
		return ref[:at], ref[at:]
	}
	colon := strings.LastIndexByte(ref, ':')
	slash := strings.LastIndexByte(ref, '/')
	if colon > slash {
		return ref[:colon], ref[colon+1:]
	}
	return ref, "latest"
}

func matchFilter(repo, filt string) bool {
	if filt == "" {
		return true
	}
	return repo == filt || strings.HasPrefix(repo, filt+"/") || strings.Contains(repo, filt)
}

func fmtSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

var _ = io.EOF
