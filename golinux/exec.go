// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	linux "github.com/goccy/go-linux"
	lnet "github.com/goccy/go-linux/net"
	"github.com/goccy/go-linux/oci"
)

type mountSpec struct {
	host     string
	guest    string
	readOnly bool
}

type fileBind struct {
	dst      string
	src      string
	readOnly bool
}

type mountPlan struct {
	p9s   []p9Mount
	binds []fileBind
	conns []io.Closer
	wg    sync.WaitGroup
}

func (p *mountPlan) close() {
	if p == nil {
		return
	}
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.wg.Wait()
	for i := range p.p9s {
		p.p9s[i].close()
	}
}

type runCfg struct {
	imgRef   string
	cacheDir string
	mounts   []mountSpec
	workDir  string
	env      []string
	cmdArgs  []string
	memMB    int
	netMode  string
	timeout  time.Duration
	offload  bool
	tty      bool
	noPull   bool
	mntMode  string
	jit      linux.JIT
	user     string
	pass     string
}

func cmdExec(args []string) int {
	fs := flag.NewFlagSet(appName+" exec", flag.ContinueOnError)
	imgFlag := fs.String("image", "", "Droid DDK OCI image reference or EROFS .img path")
	cacheFlag := fs.String("cache-dir", "", "OCI image cache directory")
	tmpFlag := fs.String("tmp-dir", "", "scoped temporary directory")
	workFlag := fs.String("workdir", "", "guest working directory")
	memFlag := fs.Int("mem-mb", 3072, "guest RAM in MiB")
	netFlag := fs.String("net", "none", "network mode: none|all")
	timeFlag := fs.Duration("timeout", 0, "optional execution timeout")
	ttyFlag := fs.Bool("tty", false, "attach interactive terminal")
	tFlag := fs.Bool("t", false, "shorthand for --tty")
	noPullFlag := fs.Bool("no-pull", false, "fail instead of pulling if image is not cached")
	noOffFlag := fs.Bool("no-offload", false, "disable host sha256sum offload")
	mntFlag := fs.String("mount-mode", "p9", "host mount backend: p9|hostdir")
	jitFlag := fs.String("jit", "region", "CPU JIT mode: region|block|none")
	userFlag := fs.String("username", "", "optional registry username")
	passFlag := fs.String("password", "", "optional registry password")
	var rawMnts, envList strList
	fs.Var(&rawMnts, "mount", "host mount spec <host>:<guest>[:ro|rw] (repeatable)")
	fs.Var(&envList, "env", "guest environment K=V (repeatable)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if strings.TrimSpace(*imgFlag) == "" {
		fmt.Fprintln(os.Stderr, "exec requires --image <ref-or-path>")
		return 2
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "exec requires a command after --")
		return 2
	}
	jit, err := parseJIT(*jitFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "exec: %v\n", err)
		return 2
	}
	if *mntFlag != "p9" && *mntFlag != "hostdir" {
		fmt.Fprintf(os.Stderr, "exec: unsupported --mount-mode %q (expected p9 or hostdir)\n", *mntFlag)
		return 2
	}
	ps, err := resolvePaths(*cacheFlag, *tmpFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "exec: %v\n", err)
		return 1
	}
	if err := pinTmpDir(ps.tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "exec: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(ps.cacheDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "exec: %v\n", err)
		return 1
	}
	specs := make([]mountSpec, 0, len(rawMnts))
	for _, raw := range rawMnts {
		sp, err := parseMount(raw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "exec: %v\n", err)
			return 2
		}
		specs = append(specs, sp)
	}
	for _, kv := range envList {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			fmt.Fprintf(os.Stderr, "exec: invalid --env %q\n", kv)
			return 2
		}
	}
	cfg := runCfg{
		imgRef:   *imgFlag,
		cacheDir: ps.cacheDir,
		mounts:   specs,
		workDir:  *workFlag,
		env:      envList,
		cmdArgs:  cmdArgs,
		memMB:    *memFlag,
		netMode:  *netFlag,
		timeout:  *timeFlag,
		offload:  !*noOffFlag,
		tty:      *ttyFlag || *tFlag,
		noPull:   *noPullFlag,
		mntMode:  *mntFlag,
		jit:      jit,
		user:     *userFlag,
		pass:     *passFlag,
	}
	return runVM(context.Background(), cfg)
}

func parseMount(raw string) (mountSpec, error) {
	parts := strings.Split(raw, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return mountSpec{}, fmt.Errorf("invalid mount spec %q (expected <host>:<guest>[:ro|rw])", raw)
	}
	host, err := filepath.Abs(parts[0])
	if err != nil {
		return mountSpec{}, fmt.Errorf("mount host %q: %w", parts[0], err)
	}
	guest := path.Clean(parts[1])
	if !strings.HasPrefix(guest, "/") || guest == "/" {
		return mountSpec{}, fmt.Errorf("mount guest must be non-root absolute path: %q", parts[1])
	}
	ro := false
	if len(parts) == 3 {
		switch parts[2] {
		case "ro":
			ro = true
		case "rw":
			ro = false
		default:
			return mountSpec{}, fmt.Errorf("mount mode must be ro or rw, got %q", parts[2])
		}
	}
	return mountSpec{host: host, guest: guest, readOnly: ro}, nil
}

func planMounts(specs []mountSpec) (*mountPlan, error) {
	plan := &mountPlan{}
	dirMap := make(map[string]mountSpec)
	fileMap := make(map[string]mountSpec)

	for _, sp := range specs {
		info, err := os.Stat(sp.host)
		if err != nil {
			if os.IsNotExist(err) {
				if sp.readOnly {
					return nil, fmt.Errorf("mount host file not found: %s", sp.host)
				}
				hostDir := filepath.Dir(sp.host)
				pInfo, pErr := os.Stat(hostDir)
				if pErr != nil || !pInfo.IsDir() {
					return nil, fmt.Errorf("mount host path unavailable: %s", sp.host)
				}
				if realDir, rErr := filepath.EvalSymlinks(hostDir); rErr == nil {
					sp.host = filepath.Join(realDir, filepath.Base(sp.host))
				}
				if err := addMount(fileMap, sp, "file"); err != nil {
					return nil, err
				}
				continue
			}
			return nil, fmt.Errorf("stat mount host %s: %w", sp.host, err)
		}
		if info.IsDir() {
			if err := addMount(dirMap, sp, "dir"); err != nil {
				return nil, err
			}
		} else {
			if realHost, rErr := filepath.EvalSymlinks(sp.host); rErr == nil {
				sp.host = realHost
			}
			if err := addMount(fileMap, sp, "file"); err != nil {
				return nil, err
			}
		}
	}

	fileSpecs := sortMounts(fileMap)
	type privKey struct {
		host string
		ro   bool
	}
	privMap := make(map[privKey]string)
	privIdx := 0
	for _, sp := range fileSpecs {
		if cur, ok := dirMap[sp.guest]; ok {
			return nil, fmt.Errorf("guest mount %s conflicts: %s vs %s", sp.guest, cur.host, sp.host)
		}
		hostDir := filepath.Dir(sp.host)
		key := privKey{host: hostDir, ro: sp.readOnly}
		privGuest, ok := privMap[key]
		if !ok {
			privGuest = fmt.Sprintf("/ddk-fmnt/m%d", privIdx)
			privIdx++
			privMap[key] = privGuest
			cand := mountSpec{host: hostDir, guest: privGuest, readOnly: sp.readOnly}
			if err := addMount(dirMap, cand, "dir"); err != nil {
				return nil, err
			}
		}
		plan.binds = append(plan.binds, fileBind{
			dst:      sp.guest,
			src:      path.Join(privGuest, filepath.Base(sp.host)),
			readOnly: sp.readOnly,
		})
	}

	ordered := sortMounts(dirMap)
	for _, sp := range ordered {
		pm, err := openP9Mount(sp)
		if err != nil {
			plan.close()
			return nil, fmt.Errorf("open host dir %s: %w", sp.host, err)
		}
		plan.p9s = append(plan.p9s, pm)
	}
	return plan, nil
}

func addMount(m map[string]mountSpec, sp mountSpec, kind string) error {
	if cur, ok := m[sp.guest]; ok {
		if cur.host != sp.host {
			return fmt.Errorf("guest %s mount %s conflicts: %s vs %s", kind, sp.guest, cur.host, sp.host)
		}
		if !sp.readOnly {
			cur.readOnly = false
			m[sp.guest] = cur
		}
		return nil
	}
	m[sp.guest] = sp
	return nil
}

func sortMounts(m map[string]mountSpec) []mountSpec {
	ordered := make([]mountSpec, 0, len(m))
	for _, sp := range m {
		ordered = append(ordered, sp)
	}
	sort.Slice(ordered, func(i, j int) bool {
		di, dj := pathDepth(ordered[i].guest), pathDepth(ordered[j].guest)
		if di != dj {
			return di < dj
		}
		return ordered[i].guest < ordered[j].guest
	})
	return ordered
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func pathDepth(p string) int {
	clean := path.Clean(p)
	if clean == "/" {
		return 0
	}
	return strings.Count(clean, "/")
}

func netConfig(mode string) (linux.NetworkConfig, error) {
	switch mode {
	case "", "none":
		return linux.NetworkConfig{}, nil
	case "all":
		return linux.NetworkConfig{
			Allow: []*lnet.AllowPolicy{lnet.AllowAll()},
		}, nil
	default:
		return linux.NetworkConfig{}, fmt.Errorf("unsupported --net mode %q (expected none or all)", mode)
	}
}

func runVM(parent context.Context, cfg runCfg) int {
	netCfg, err := netConfig(cfg.netMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", appName, err)
		return 2
	}

	var plan *mountPlan
	var hostMounts []linux.Mount
	var hostDirs []*linux.HostDir
	defer func() {
		for _, hd := range hostDirs {
			_ = hd.Close()
		}
	}()

	if cfg.mntMode == "hostdir" {
		for _, sp := range cfg.mounts {
			hd, hErr := linux.OpenHostDir(sp.host)
			if hErr != nil {
				fmt.Fprintf(os.Stderr, "%s: open host dir %s: %v\n", appName, sp.host, hErr)
				return 1
			}
			hostDirs = append(hostDirs, hd)
			hostMounts = append(hostMounts, linux.Mount{
				Path:     sp.guest,
				FS:       hd,
				ReadOnly: sp.readOnly,
			})
		}
	} else {
		plan, err = planMounts(cfg.mounts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: mounts: %v\n", appName, err)
			return 1
		}
		defer plan.close()
	}

	pullCtx, stopPull := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	h, err := openImg(pullCtx, cfg.imgRef, oci.Options{
		CacheDir: cfg.cacheDir,
		Username: cfg.user,
		Password: cfg.pass,
	}, cfg.noPull)
	stopPull()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: open image %s: %v\n", appName, cfg.imgRef, err)
		return 1
	}
	defer h.close()

	memBytes := clampMem(cfg.memMB)
	var progs []linux.Program
	if cfg.offload {
		progs = hostProgs()
	}

	vm, err := linux.New(linux.Config{
		Image:    h.img,
		Mounts:   hostMounts,
		Programs: progs,
		Network:  netCfg,
		CPU:      linux.CPUConfig{JIT: cfg.jit},
		Limits: linux.Limits{
			MemoryBytes: memBytes,
			ExecTimeout: cfg.timeout,
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: boot VM: %v\n", appName, err)
		return 1
	}
	defer vm.Close()

	ctx := parent
	var cancel context.CancelFunc
	if cfg.timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, cfg.timeout)
		defer cancel()
	}

	if err := initGuestVM(ctx, vm, memBytes, plan); err != nil {
		fmt.Fprintf(os.Stderr, "%s: init guest VM: %v\n", appName, err)
		return 1
	}
	return execCmd(ctx, vm, cfg)
}

func vmTuneCmd(memBytes uint64) string {
	memKB := memBytes >> 10
	minFreeKB := min(uint64(65536), memKB/8)
	if minFreeKB < 16384 {
		minFreeKB = 16384
	}
	return fmt.Sprintf(
		"if [ -w /proc/sys/vm/min_free_kbytes ]; then printf '%d\\n' > /proc/sys/vm/min_free_kbytes; fi\n"+
			"if [ -w /proc/sys/vm/watermark_boost_factor ]; then printf '0\\n' > /proc/sys/vm/watermark_boost_factor; fi\n"+
			"if [ -w /proc/sys/vm/dirty_ratio ]; then printf '10\\n' > /proc/sys/vm/dirty_ratio; fi\n"+
			"if [ -w /proc/sys/vm/dirty_background_ratio ]; then printf '5\\n' > /proc/sys/vm/dirty_background_ratio; fi\n",
		minFreeKB,
	)
}

const p9MntPy = `import ctypes, json, os, socket, sys
cache = sys.argv[1]
specs = json.loads(sys.argv[2])
libc = ctypes.CDLL("libc.so.6", use_errno=True)
libc.mount.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_char_p, ctypes.c_ulong, ctypes.c_char_p]
libc.mount.restype = ctypes.c_int
srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.settimeout(30)
srv.bind(("127.0.0.1", 0))
srv.listen(max(8, len(specs)))
port = srv.getsockname()[1]
print(f"PORT={port}", flush=True)
for idx, sp in enumerate(specs):
    conn, _ = srv.accept()
    conn.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
    tgt = sp["p"]
    ro = sp["r"]
    os.makedirs(tgt, exist_ok=True)
    fd = conn.fileno()
    flg = 1 if ro else 0
    opt = f"version=9p2000.L,trans=fd,rfdno={fd},wfdno={fd},aname=m{idx},cache={cache},access=client,noxattr,msize=131072"
    rc = libc.mount(f"ddk9p:m{idx}".encode(), tgt.encode(), b"9p", flg, opt.encode())
    err = ctypes.get_errno()
    conn.close()
    if rc != 0:
        sys.stderr.write(f"mount 9p {tgt}: errno={err} ({os.strerror(err)})\n")
        sys.exit(1)
    print(f"OK={idx}", flush=True)
srv.close()
`

// p9Cache selects Linux 9P cache=mmap so compilers and linkers (ld.lld)
// get coherent MAP_SHARED and O_APPEND writes on host-mounted module trees.
const p9Cache = "mmap"

type p9Arg struct {
	Path string `json:"p"`
	RO   bool   `json:"r"`
}

func mountP9Guest(ctx context.Context, vm *linux.Machine, plan *mountPlan) error {
	if plan == nil || len(plan.p9s) == 0 {
		return nil
	}
	items := make([]p9Arg, len(plan.p9s))
	for i, m := range plan.p9s {
		items[i] = p9Arg{Path: m.guest, RO: m.ro}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	cmd := vm.Command("python3", "-c", p9MntPy, p9Cache, string(raw))
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(ctx); err != nil {
		return err
	}
	killWait := func() error {
		_ = cmd.Signal(linux.SIGKILL)
		return cmd.Wait()
	}
	sc := bufio.NewScanner(outPipe)
	if !sc.Scan() {
		werr := killWait()
		return fmt.Errorf("9p mount helper failed (%v): %s", werr, strings.TrimSpace(errBuf.String()))
	}
	line := strings.TrimSpace(sc.Text())
	port, ok := strings.CutPrefix(line, "PORT=")
	if !ok || port == "" {
		_ = killWait()
		return fmt.Errorf("9p mount helper unexpected output %q: %s", line, strings.TrimSpace(errBuf.String()))
	}
	addr := "127.0.0.1:" + port
	for i := range plan.p9s {
		conn, err := vm.Dial(ctx, "tcp", addr)
		if err != nil {
			_ = killWait()
			return fmt.Errorf("dial 9p mount %s: %w (%s)", plan.p9s[i].guest, err, strings.TrimSpace(errBuf.String()))
		}
		plan.conns = append(plan.conns, conn)
		plan.wg.Add(1)
		go func(c io.ReadWriteCloser, m *p9Mount) {
			defer plan.wg.Done()
			serveP9(c, m)
		}(conn, &plan.p9s[i])
		if !sc.Scan() {
			werr := killWait()
			return fmt.Errorf("mount 9p %s failed (%v): %s", plan.p9s[i].guest, werr, strings.TrimSpace(errBuf.String()))
		}
		want := fmt.Sprintf("OK=%d", i)
		if got := strings.TrimSpace(sc.Text()); got != want {
			_ = killWait()
			return fmt.Errorf("mount 9p %s got %q, want %q: %s", plan.p9s[i].guest, got, want, strings.TrimSpace(errBuf.String()))
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("9p mount helper exit: %v: %s", err, strings.TrimSpace(errBuf.String()))
	}
	return nil
}

func initGuestVM(ctx context.Context, vm *linux.Machine, memBytes uint64, plan *mountPlan) error {
	if err := mountP9Guest(ctx, vm, plan); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("set -e\n")
	b.WriteString(vmTuneCmd(memBytes))
	if plan != nil {
		for _, fb := range plan.binds {
			dirQ := shQuote(path.Dir(fb.dst))
			srcQ := shQuote(fb.src)
			dstQ := shQuote(fb.dst)
			fmt.Fprintf(&b, "if [ ! -d %s ]; then mkdir -p -- %s; fi\n", dirQ, dirQ)
			if !fb.readOnly {
				fmt.Fprintf(&b, "if [ ! -e %s ]; then : > %s; fi\n", srcQ, srcQ)
			}
			fmt.Fprintf(&b, "if [ -L %s ]; then rm -f -- %s; fi\n", dstQ, dstQ)
			fmt.Fprintf(&b, "if [ ! -e %s ]; then : > %s; fi\n", dstQ, dstQ)
			fmt.Fprintf(&b, "mount --bind -- %s %s\n", srcQ, dstQ)
			if fb.readOnly {
				fmt.Fprintf(&b, "mount -o remount,ro,bind -- %s\n", dstQ)
			}
		}
	}
	cmd := vm.Command("/bin/sh", "-c", b.String())
	out, err := cmd.CombinedOutput(ctx)
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func execCmd(ctx context.Context, vm *linux.Machine, cfg runCfg) int {
	if len(cfg.cmdArgs) == 0 {
		fmt.Fprintf(os.Stderr, "%s: empty command\n", appName)
		return 2
	}
	cmd := vm.Command(cfg.cmdArgs[0], cfg.cmdArgs[1:]...)
	if cfg.workDir != "" {
		cmd.Dir = cfg.workDir
	}
	if len(cfg.env) > 0 {
		cmd.Env = cfg.env
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	followWin := false
	if cfg.tty {
		cmd.Terminal = &linux.Terminal{Term: os.Getenv("TERM")}
		fd := int(os.Stdin.Fd())
		if rows, cols, ok := termSize(fd); ok {
			cmd.Terminal.Rows, cmd.Terminal.Cols = rows, cols
		}
		if restore, rErr := rawTerm(fd); rErr == nil {
			defer restore()
			followWin = true
		}
	}

	sigCh := make(chan os.Signal, 2)
	if followWin {
		signal.Notify(sigCh, syscall.SIGTERM)
	} else {
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	}
	defer signal.Stop(sigCh)

	if err := cmd.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "%s: start %q: %v\n", appName, cfg.cmdArgs[0], err)
		return 1
	}

	if followWin {
		fd := int(os.Stdin.Fd())
		resize := func() {
			if rows, cols, ok := termSize(fd); ok {
				_ = cmd.Resize(rows, cols)
			}
		}
		stopWin := onResize(resize)
		defer stopWin()
		resize()
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	var waitErr error
	gotSig := false
	for {
		select {
		case waitErr = <-waitDone:
			return exitCodeOf(waitErr)
		case sig := <-sigCh:
			gsig := linux.SIGTERM
			if sig == os.Interrupt {
				gsig = linux.SIGINT
			}
			if gotSig {
				gsig = linux.SIGKILL
			}
			gotSig = true
			_ = cmd.Signal(gsig)
		case <-ctx.Done():
			_ = cmd.Signal(linux.SIGTERM)
			select {
			case waitErr = <-waitDone:
			case <-time.After(3 * time.Second):
				_ = cmd.Signal(linux.SIGKILL)
				waitErr = <-waitDone
			}
			fmt.Fprintf(os.Stderr, "%s: %v\n", appName, ctx.Err())
			if code := exitCodeOf(waitErr); code != 0 {
				return code
			}
			return 124
		}
	}
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ex *linux.ExitError
	if errors.As(err, &ex) {
		if ex.Signal() != 0 {
			return 128 + int(ex.Signal())
		}
		return ex.ExitCode()
	}
	return 1
}
