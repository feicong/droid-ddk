// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testTmp(t *testing.T) string {
	t.Helper()
	var base string
	if env := strings.TrimSpace(os.Getenv("DDDK_TMP_DIR")); env != "" {
		base = env
	} else if env := strings.TrimSpace(os.Getenv("CDH_TMP_ROOT")); env != "" {
		base = env
	} else {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		hub := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
		if _, err := os.Stat(filepath.Join(hub, "go.work")); err == nil {
			base = filepath.Join(hub, "output", "target", "common", "tmp", "droid-ddk-golinux")
		} else {
			base = filepath.Join(wd, "test-tmp")
		}
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestPinTmpDir(t *testing.T) {
	if err := pinTmpDir("/tmp"); err == nil {
		t.Fatal("expected /tmp to be rejected")
	}
	if err := pinTmpDir("/tmp/sub"); err == nil {
		t.Fatal("expected /tmp/sub to be rejected")
	}
	if err := pinTmpDir("/private/tmp/sub"); err == nil {
		t.Fatal("expected /private/tmp/sub to be rejected")
	}
	dir := filepath.Join(testTmp(t), "pinned")
	if err := pinTmpDir(dir); err != nil {
		t.Fatalf("pinTmpDir(%s): %v", dir, err)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		if got := os.Getenv(key); got != dir {
			t.Fatalf("%s=%q, want %q", key, got, dir)
		}
	}
}

func TestParseMount(t *testing.T) {
	dir := testTmp(t)
	sp, err := parseMount(dir + ":/build:rw")
	if err != nil {
		t.Fatalf("parseMount rw: %v", err)
	}
	if sp.host != dir || sp.guest != "/build" || sp.readOnly {
		t.Fatalf("unexpected spec: %+v", sp)
	}
	spRO, err := parseMount(dir + ":/src:ro")
	if err != nil {
		t.Fatalf("parseMount ro: %v", err)
	}
	if !spRO.readOnly || spRO.guest != "/src" {
		t.Fatalf("unexpected ro spec: %+v", spRO)
	}
	for _, bad := range []string{
		dir,
		dir + ":/",
		dir + ":relative",
		dir + ":/build:badmode",
	} {
		if _, err := parseMount(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestClampMem(t *testing.T) {
	if got := clampMem(64); got != uint64(minMemMB)<<20 {
		t.Fatalf("clampMem(64)=%d", got)
	}
	if got := clampMem(2048); got != 2048<<20 {
		t.Fatalf("clampMem(2048)=%d", got)
	}
	if got := clampMem(16384); got != uint64(maxMemMB)<<20 {
		t.Fatalf("clampMem(16384)=%d", got)
	}
}

func TestSplitRef(t *testing.T) {
	cases := [][3]string{
		{"ghcr.io/feicong/droid-ddk-min:android15-6.6", "ghcr.io/feicong/droid-ddk-min", "android15-6.6"},
		{"localhost:5000/droid-ddk:android16-6.12", "localhost:5000/droid-ddk", "android16-6.12"},
		{"localhost:5000/droid-ddk", "localhost:5000/droid-ddk", "latest"},
		{"ghcr.io/feicong/droid-ddk@sha256:abcd", "ghcr.io/feicong/droid-ddk", "@sha256:abcd"},
	}
	for _, tc := range cases {
		repo, tag := splitRef(tc[0])
		if repo != tc[1] || tag != tc[2] {
			t.Fatalf("splitRef(%q)=(%q,%q), want (%q,%q)", tc[0], repo, tag, tc[1], tc[2])
		}
	}
}

func TestParseRef(t *testing.T) {
	r, err := parseRef("docker.io/fsx199/droid-ddk:android15-6.6")
	if err != nil {
		t.Fatal(err)
	}
	if r.fullStr() != "registry-1.docker.io/fsx199/droid-ddk:android15-6.6" {
		t.Fatalf("fullStr=%q", r.fullStr())
	}
	r2, err := parseRef("ghcr.io/feicong/droid-ddk-min:android15-6.6")
	if err != nil {
		t.Fatal(err)
	}
	if r2.fullStr() != "ghcr.io/feicong/droid-ddk-min:android15-6.6" {
		t.Fatalf("fullStr=%q", r2.fullStr())
	}
	f := parseAuth(`realm="https://ghcr.io/token",service="ghcr.io",scope="repository:feicong/droid-ddk-min:pull"`)
	if f["realm"] != "https://ghcr.io/token" || f["service"] != "ghcr.io" {
		t.Fatalf("parseAuth=%+v", f)
	}
}

func TestDoctorBase(t *testing.T) {
	root := testTmp(t)
	cacheDir := filepath.Join(root, "oci")
	tmpDir := filepath.Join(root, "tmp")

	oldOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := cmdDoctor([]string{"--cache-dir", cacheDir, "--tmp-dir", tmpDir, "--mem-mb", "512"})
	_ = w.Close()
	os.Stdout = oldOut

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	out := buf.String()
	if code != 0 {
		t.Fatalf("cmdDoctor exited %d, output:\n%s", code, out)
	}
	if !strings.Contains(out, "mode=golinux\n") ||
		!strings.Contains(out, "docker_required=false\n") ||
		!strings.Contains(out, "guest_kernel=Linux ") ||
		!strings.Contains(out, "aarch64") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
}

func p9Call(t *testing.T, c net.Conn, typ uint8, tag uint16, body []byte) (uint8, []byte) {
	t.Helper()
	hdr := make([]byte, p9HdrLen+len(body))
	binary.LittleEndian.PutUint32(hdr, uint32(len(hdr)))
	hdr[4] = typ
	binary.LittleEndian.PutUint16(hdr[5:], tag)
	copy(hdr[p9HdrLen:], body)
	if _, err := c.Write(hdr); err != nil {
		t.Fatalf("write 9p: %v", err)
	}
	var head [p9HdrLen]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		t.Fatalf("read 9p hdr: %v", err)
	}
	sz := binary.LittleEndian.Uint32(head[:4])
	if sz < p9HdrLen {
		t.Fatalf("short 9p reply: %d", sz)
	}
	rep := make([]byte, sz-p9HdrLen)
	if _, err := io.ReadFull(c, rep); err != nil {
		t.Fatalf("read 9p body: %v", err)
	}
	return head[4], rep
}

func TestP9Loop(t *testing.T) {
	dir := testTmp(t)
	pm, err := openP9Mount(mountSpec{host: dir, guest: "/build", readOnly: false})
	if err != nil {
		t.Fatalf("openP9Mount: %v", err)
	}
	defer pm.close()

	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveP9(c2, &pm)
	}()

	var w p9Wr
	w.reset()
	w.u32(65536)
	w.str(p9VerStr)
	rt, _ := p9Call(t, c1, p9Tver, 1, w.buf[p9HdrLen:])
	if rt != p9Tver+1 {
		t.Fatalf("Tversion reply type=%d", rt)
	}

	w.reset()
	w.u32(1)
	w.u32(^uint32(0))
	w.str("root")
	w.str("")
	rt, _ = p9Call(t, c1, p9Tatt, 2, w.buf[p9HdrLen:])
	if rt != p9Tatt+1 {
		t.Fatalf("Tattach reply type=%d", rt)
	}

	// Create hello.txt, write payload, verify on host.
	w.reset()
	w.u32(1)
	w.str("hello.txt")
	w.u32(2) // O_RDWR
	w.u32(0o644)
	w.u32(0)
	rt, _ = p9Call(t, c1, p9Tlcreat, 3, w.buf[p9HdrLen:])
	if rt != p9Tlcreat+1 {
		t.Fatalf("Tlcreate reply type=%d", rt)
	}

	payload := []byte("droid-ddk-golinux")
	w.reset()
	w.u32(1)
	w.u64(0)
	w.u32(uint32(len(payload)))
	w.buf = append(w.buf, payload...)
	rt, _ = p9Call(t, c1, p9Twrite, 4, w.buf[p9HdrLen:])
	if rt != p9Twrite+1 {
		t.Fatalf("Twrite reply type=%d", rt)
	}

	_ = c1.Close()
	<-done

	got, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil {
		t.Fatalf("read host file: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("host file=%q, want %q", got, payload)
	}
}

func TestP9SetattrRep(t *testing.T) {
	dir := testTmp(t)
	pm, err := openP9Mount(mountSpec{host: dir, guest: "/build", readOnly: false})
	if err != nil {
		t.Fatalf("openP9Mount: %v", err)
	}
	defer pm.close()

	oldPath := filepath.Join(dir, "swap.txt")
	if err := os.WriteFile(oldPath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &p9Sess{mnt: &pm, msize: p9MaxMsg, fids: make(map[uint32]*p9Fid)}
	defer s.closeAll()
	if err := s.bindFid(1, "/swap.txt", kFile); err != nil {
		t.Fatal(err)
	}
	f, err := pm.openReg("/swap.txt", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.setFile(s.fids[1], f)

	// Unlink and replace path with a brand new file carrying a fixed mtime.
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixedSec := int64(1700000000)
	var w p9Wr
	w.reset()
	w.u32(1)
	w.u32(p9SaMTime | p9SaMSet)
	w.u32(0)
	w.u32(0)
	w.u32(0)
	w.u64(0)
	w.u64(0)
	w.u64(0)
	w.u64(uint64(fixedSec))
	w.u64(0)
	r := &p9Rd{buf: w.buf, at: p9HdrLen}
	if err := s.doSetattr(r); err != nil {
		t.Fatalf("doSetattr on replaced open file: %v", err)
	}
	info, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().Unix() == fixedSec {
		t.Fatalf("doSetattr mutated mtime of replacement file instead of skipping")
	}
}
