// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	p9MaxMsg  = 128 << 10
	p9MinMsg  = 4096
	p9HdrLen  = 7
	p9MaxFid  = 1 << 16
	p9MaxOpen = 1024
	p9VerStr  = "9P2000.L"
	p9FsMagic = 0x01021997
)

const (
	p9Rlerr   = 7
	p9Tstatfs = 8
	p9Tlopen  = 12
	p9Tlcreat = 14
	p9Tsym    = 16
	p9Tmknod  = 18
	p9Tren    = 20
	p9Trdlnk  = 22
	p9Tgeta   = 24
	p9Tseta   = 26
	p9Txwalk  = 30
	p9Txcreat = 32
	p9Trdir   = 40
	p9Tfsync  = 50
	p9Tlock   = 52
	p9Tglock  = 54
	p9Tlink   = 70
	p9Tmkdir  = 72
	p9Trenat  = 74
	p9Tunlnk  = 76
	p9Tver    = 100
	p9Tauth   = 102
	p9Tatt    = 104
	p9Tflush  = 108
	p9Twalk   = 110
	p9Tread   = 116
	p9Twrite  = 118
	p9Tclunk  = 120
	p9Trem    = 122
)

const (
	p9QDir  = 0x80
	p9QSym  = 0x02
	p9QFile = 0

	p9MDir  = 0o040000
	p9MReg  = 0o100000
	p9MSym  = 0o120000
	p9DtDir = 4
	p9DtReg = 8
	p9DtSym = 10

	p9UnlDir  = 0x200
	p9AccMask = 3
	p9WrOnly  = 1
	p9OExcl   = 0o200
	p9OTrunc  = 0o1000
	p9GaBasic = 0x7ff

	p9SaMode  = 1
	p9SaSize  = 8
	p9SaATime = 16
	p9SaMTime = 32
	p9SaASet  = 128
	p9SaMSet  = 256

	p9LockUnl = 2
)

// Linux asm-generic errno values returned in Rlerror.
type p9Err uint32

func (e p9Err) Error() string { return "p9 errno" }

const (
	ePerm     p9Err = 1
	eNoEnt    p9Err = 2
	eIO       p9Err = 5
	eBadF     p9Err = 9
	eAcces    p9Err = 13
	eBusy     p9Err = 16
	eExist    p9Err = 17
	eXDev     p9Err = 18
	eNotDir   p9Err = 20
	eIsDir    p9Err = 21
	eInval    p9Err = 22
	eNFile    p9Err = 23
	eMFile    p9Err = 24
	eFBig     p9Err = 27
	eNoSpc    p9Err = 28
	eROFS     p9Err = 30
	eMLink    p9Err = 31
	eNameLong p9Err = 36
	eNotEmpty p9Err = 39
	eLoop     p9Err = 40
	eProto    p9Err = 71
	eOverfl   p9Err = 75
	eIlSeq    p9Err = 84
	eOpNotSup p9Err = 95
	eStale    p9Err = 116
	eDQuot    p9Err = 122
)

var hostErrMap = map[syscall.Errno]p9Err{
	syscall.EPERM:        ePerm,
	syscall.ENOENT:       eNoEnt,
	syscall.EIO:          eIO,
	syscall.EBADF:        eBadF,
	syscall.EACCES:       eAcces,
	syscall.EBUSY:        eBusy,
	syscall.EEXIST:       eExist,
	syscall.EXDEV:        eXDev,
	syscall.ENOTDIR:      eNotDir,
	syscall.EISDIR:       eIsDir,
	syscall.EINVAL:       eInval,
	syscall.ENFILE:       eNFile,
	syscall.EMFILE:       eMFile,
	syscall.EFBIG:        eFBig,
	syscall.ENOSPC:       eNoSpc,
	syscall.EROFS:        eROFS,
	syscall.EMLINK:       eMLink,
	syscall.ENAMETOOLONG: eNameLong,
	syscall.ENOTEMPTY:    eNotEmpty,
	syscall.ELOOP:        eLoop,
	syscall.EDQUOT:       eDQuot,
	syscall.EOPNOTSUPP:   eOpNotSup,
	syscall.ESTALE:       eStale,
	syscall.EOVERFLOW:    eOverfl,
}

func mapP9Err(err error) p9Err {
	var pe p9Err
	if errors.As(err, &pe) {
		return pe
	}
	var se syscall.Errno
	if errors.As(err, &se) {
		if mapped, ok := hostErrMap[se]; ok {
			return mapped
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return eNoEnt
	case errors.Is(err, fs.ErrExist):
		return eExist
	case errors.Is(err, fs.ErrPermission):
		return eAcces
	case errors.Is(err, fs.ErrInvalid):
		return eInval
	}
	return eIO
}

type p9Kind uint8

const (
	kFile p9Kind = iota
	kDir
	kSym
)

type p9Attr struct {
	kind  p9Kind
	mode  uint32
	size  uint64
	nlink uint64
	ino   uint64
	dev   uint64
	mtime time.Time
}

type p9Ent struct {
	name string
	kind p9Kind
	ino  uint64
	dev  uint64
}

type p9Qid struct {
	typ uint8
	ver uint32
	pth uint64
}

type p9Mount struct {
	host  string
	guest string
	ro    bool
	root  *os.Root
}

func openP9Mount(sp mountSpec) (p9Mount, error) {
	r, err := os.OpenRoot(sp.host)
	if err != nil {
		return p9Mount{}, err
	}
	return p9Mount{
		host:  sp.host,
		guest: sp.guest,
		ro:    sp.readOnly,
		root:  r,
	}, nil
}

func (m *p9Mount) close() {
	if m.root != nil {
		_ = m.root.Close()
		m.root = nil
	}
}

func (m *p9Mount) local(p string) (string, error) {
	rel := strings.TrimPrefix(p, "/")
	if rel == "" {
		return ".", nil
	}
	loc, err := filepath.Localize(rel)
	if err != nil {
		return "", eInval
	}
	return loc, nil
}

func attrFromInfo(fi fs.FileInfo) p9Attr {
	a := p9Attr{
		mode:  uint32(fi.Mode().Perm()),
		size:  uint64(max(fi.Size(), 0)),
		nlink: 1,
		mtime: fi.ModTime(),
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		a.kind = kSym
	case fi.IsDir():
		a.kind = kDir
		a.nlink = 2
	default:
		a.kind = kFile
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		a.ino = uint64(st.Ino)
		a.dev = uint64(st.Dev)
		if st.Nlink > 0 {
			a.nlink = uint64(st.Nlink)
		}
	}
	return a
}

func (m *p9Mount) lstat(p string) (p9Attr, error) {
	loc, err := m.local(p)
	if err != nil {
		return p9Attr{}, err
	}
	fi, err := m.root.Lstat(loc)
	if err != nil {
		return p9Attr{}, err
	}
	return attrFromInfo(fi), nil
}

func (m *p9Mount) openReg(p string, flg int, perm fs.FileMode) (*os.File, error) {
	loc, err := m.local(p)
	if err != nil {
		return nil, err
	}
	f, err := m.root.OpenFile(loc, (flg&^os.O_TRUNC)|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		if fi.IsDir() {
			return nil, eIsDir
		}
		return nil, ePerm
	}
	named, err := m.lstat(p)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	opened := attrFromInfo(fi)
	if named.kind == kSym || named.ino != opened.ino || named.dev != opened.dev {
		_ = f.Close()
		return nil, eLoop
	}
	if flg&os.O_TRUNC != 0 {
		if err := f.Truncate(0); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return f, nil
}

func (m *p9Mount) readDir(p string) ([]p9Ent, error) {
	loc, err := m.local(p)
	if err != nil {
		return nil, err
	}
	f, err := m.root.Open(loc)
	if err != nil {
		return nil, err
	}
	list, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	out := make([]p9Ent, 0, len(list))
	for _, de := range list {
		name := de.Name()
		if !utf8.ValidString(name) {
			continue
		}
		a, err := m.lstat(p9Join(p, name))
		if err != nil {
			continue
		}
		out = append(out, p9Ent{name: name, kind: a.kind, ino: a.ino, dev: a.dev})
	}
	return out, nil
}

func (m *p9Mount) remove(p string, dir bool) error {
	loc, err := m.local(p)
	if err != nil {
		return err
	}
	fi, err := m.root.Lstat(loc)
	if err != nil {
		return err
	}
	if dir && !fi.IsDir() {
		return eNotDir
	}
	if !dir && fi.IsDir() {
		return eIsDir
	}
	return m.root.Remove(loc)
}

func (m *p9Mount) statFS() (syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(m.host, &st); err != nil {
		return st, err
	}
	return st, nil
}

// --- Wire codec ---

type p9Wr struct{ buf []byte }

func (w *p9Wr) reset()       { w.buf = append(w.buf[:0], 0, 0, 0, 0, 0, 0, 0) }
func (w *p9Wr) u8(v uint8)   { w.buf = append(w.buf, v) }
func (w *p9Wr) u16(v uint16) { w.buf = binary.LittleEndian.AppendUint16(w.buf, v) }
func (w *p9Wr) u32(v uint32) { w.buf = binary.LittleEndian.AppendUint32(w.buf, v) }
func (w *p9Wr) u64(v uint64) { w.buf = binary.LittleEndian.AppendUint64(w.buf, v) }
func (w *p9Wr) str(s string) { w.u16(uint16(len(s))); w.buf = append(w.buf, s...) }
func (w *p9Wr) qid(q p9Qid)  { w.u8(q.typ); w.u32(q.ver); w.u64(q.pth) }

func (w *p9Wr) ts(t time.Time) {
	w.u64(uint64(t.Unix()))
	w.u64(uint64(t.Nanosecond()))
}

func (w *p9Wr) grow(n int) []byte {
	at := len(w.buf)
	if cap(w.buf)-at < n {
		nb := make([]byte, at, at+n)
		copy(nb, w.buf)
		w.buf = nb
	}
	w.buf = w.buf[:at+n]
	return w.buf[at:]
}

func (w *p9Wr) finish(typ uint8, tag uint16) []byte {
	binary.LittleEndian.PutUint32(w.buf, uint32(len(w.buf)))
	w.buf[4] = typ
	binary.LittleEndian.PutUint16(w.buf[5:], tag)
	return w.buf
}

type p9Rd struct {
	buf []byte
	at  int
	err error
}

func (r *p9Rd) bytes(n int) []byte {
	if r.err != nil || n < 0 || r.at+n > len(r.buf) {
		if r.err == nil {
			r.err = eProto
		}
		return nil
	}
	b := r.buf[r.at : r.at+n]
	r.at += n
	return b
}

func (r *p9Rd) u8() uint8 {
	if b := r.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *p9Rd) u16() uint16 {
	if b := r.bytes(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *p9Rd) u32() uint32 {
	if b := r.bytes(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *p9Rd) u64() uint64 {
	if b := r.bytes(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (r *p9Rd) str() string { return string(r.bytes(int(r.u16()))) }

func (r *p9Rd) text() string {
	s := r.str()
	if r.err == nil && !utf8.ValidString(s) {
		r.err = eIlSeq
	}
	return s
}

func (r *p9Rd) name() string {
	s := r.text()
	if r.err == nil {
		if e := checkName(s); e != 0 {
			r.err = e
		}
	}
	return s
}

func checkName(s string) p9Err {
	switch {
	case s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\x00"):
		return eInval
	case len(s) > 255:
		return eNameLong
	}
	return 0
}

func p9Join(dir, name string) string {
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

func p9Parent(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return "/"
	}
	return p[:i]
}

func p9Under(p, pre string) bool {
	return pre == "/" || p == pre || (strings.HasPrefix(p, pre) && p[len(pre)] == '/')
}

func p9Ino(p string, ino, dev uint64) uint64 {
	if ino != 0 {
		return dev<<40 ^ ino
	}
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(p); i++ {
		h = (h ^ uint64(p[i])) * 0x100000001b3
	}
	return h | 1<<63
}

func p9QType(k p9Kind) uint8 {
	switch k {
	case kDir:
		return p9QDir
	case kSym:
		return p9QSym
	}
	return p9QFile
}

func makeQid(p string, a p9Attr) p9Qid {
	ver := uint32(a.mtime.UnixMicro()) ^ uint32(a.size)*0x9e3779b1
	if ver == 0 {
		ver = 1
	}
	return p9Qid{typ: p9QType(a.kind), ver: ver, pth: p9Ino(p, a.ino, a.dev)}
}

// --- Session ---

type p9Fid struct {
	path string
	kind p9Kind
	file *os.File
	ents []p9Ent
}

type p9Sess struct {
	mnt   *p9Mount
	msize uint32
	fids  map[uint32]*p9Fid
	open  int
}

func serveP9(conn io.ReadWriteCloser, mnt *p9Mount) {
	defer conn.Close()
	s := &p9Sess{
		mnt:   mnt,
		msize: p9MaxMsg,
		fids:  make(map[uint32]*p9Fid),
	}
	defer s.closeAll()
	req := make([]byte, p9MaxMsg)
	rep := &p9Wr{buf: make([]byte, 0, p9MinMsg)}
	for {
		if _, err := io.ReadFull(conn, req[:4]); err != nil {
			return
		}
		sz := binary.LittleEndian.Uint32(req)
		if sz < p9HdrLen || sz > p9MaxMsg {
			return
		}
		if _, err := io.ReadFull(conn, req[4:sz]); err != nil {
			return
		}
		typ := req[4]
		tag := binary.LittleEndian.Uint16(req[5:])
		r := &p9Rd{buf: req[:sz], at: p9HdrLen}
		rep.reset()
		err := s.handle(typ, r, rep)
		if err == nil {
			err = r.err
		}
		if err == nil && len(rep.buf) > int(s.msize) {
			err = eOverfl
		}
		if err != nil {
			rep.reset()
			rep.u32(uint32(mapP9Err(err)))
			typ = p9Rlerr - 1
		}
		if _, err := conn.Write(rep.finish(typ+1, tag)); err != nil {
			return
		}
	}
}

func (s *p9Sess) closeAll() {
	for id, f := range s.fids {
		_ = s.closeFile(f)
		delete(s.fids, id)
	}
}

func (s *p9Sess) closeFile(f *p9Fid) error {
	if f.file == nil {
		return nil
	}
	err := f.file.Close()
	f.file = nil
	s.open--
	return err
}

func (s *p9Sess) setFile(f *p9Fid, file *os.File) {
	_ = s.closeFile(f)
	f.file = file
	s.open++
}

func (s *p9Sess) bindFid(id uint32, p string, k p9Kind) error {
	if old := s.fids[id]; old != nil {
		_ = s.closeFile(old)
	} else if len(s.fids) >= p9MaxFid {
		return eNFile
	}
	s.fids[id] = &p9Fid{path: p, kind: k}
	return nil
}

func (s *p9Sess) getFid(id uint32) (*p9Fid, error) {
	f := s.fids[id]
	if f == nil {
		return nil, eBadF
	}
	return f, nil
}

func (s *p9Sess) getDir(id uint32) (*p9Fid, error) {
	f, err := s.getFid(id)
	if err != nil {
		return nil, err
	}
	if f.kind != kDir {
		return nil, eNotDir
	}
	return f, nil
}

func isWriteOp(typ uint8) bool {
	switch typ {
	case p9Tlcreat, p9Tsym, p9Tmknod, p9Tren, p9Tseta, p9Txcreat,
		p9Tlink, p9Tmkdir, p9Trenat, p9Tunlnk, p9Twrite:
		return true
	}
	return false
}

func (s *p9Sess) handle(typ uint8, r *p9Rd, w *p9Wr) error {
	if typ == p9Tflush {
		return nil
	}
	if typ == p9Tver {
		msz := r.u32()
		ver := r.str()
		if r.err != nil {
			return r.err
		}
		if msz < p9MinMsg {
			return eInval
		}
		s.msize = min(msz, p9MaxMsg)
		s.closeAll()
		w.u32(s.msize)
		if strings.HasPrefix(ver, p9VerStr) {
			w.str(p9VerStr)
		} else {
			w.str("unknown")
		}
		return nil
	}
	if typ == p9Tauth {
		return eOpNotSup
	}
	if typ == p9Tatt {
		fid := r.u32()
		r.u32()
		r.str()
		r.str()
		if r.err != nil {
			return r.err
		}
		a, err := s.mnt.lstat("/")
		if err != nil {
			return err
		}
		if a.kind != kDir {
			return eNotDir
		}
		if err := s.bindFid(fid, "/", kDir); err != nil {
			return err
		}
		w.qid(makeQid("/", a))
		return nil
	}
	if s.mnt.ro {
		switch {
		case isWriteOp(typ):
			return eROFS
		case typ == p9Tlopen:
			if len(r.buf) >= p9HdrLen+8 {
				fl := binary.LittleEndian.Uint32(r.buf[p9HdrLen+4:])
				if fl&p9AccMask != 0 || fl&p9OTrunc != 0 {
					return eROFS
				}
			}
		case typ == p9Trem:
			id := r.u32()
			if r.err != nil {
				return r.err
			}
			if f := s.fids[id]; f != nil {
				_ = s.closeFile(f)
				delete(s.fids, id)
			}
			return eROFS
		}
	}

	switch typ {
	case p9Twalk:
		return s.doWalk(r, w)
	case p9Tclunk, p9Trem:
		return s.doClunk(typ, r)
	case p9Tstatfs:
		return s.doStatFS(r, w)
	case p9Tlopen:
		return s.doLopen(r, w)
	case p9Tlcreat:
		return s.doLcreate(r, w)
	case p9Tmkdir, p9Tsym:
		return s.doMkSym(typ, r, w)
	case p9Tlink:
		return s.doLink(r)
	case p9Tunlnk:
		return s.doUnlink(r)
	case p9Tren, p9Trenat:
		return s.doRename(typ, r)
	case p9Trdlnk:
		return s.doReadlink(r, w)
	case p9Tgeta:
		return s.doGetattr(r, w)
	case p9Tseta:
		return s.doSetattr(r)
	case p9Trdir:
		return s.doReaddir(r, w)
	case p9Tread:
		return s.doRead(r, w)
	case p9Twrite:
		return s.doWrite(r, w)
	case p9Tfsync:
		id := r.u32()
		if r.err != nil {
			return r.err
		}
		f, err := s.getFid(id)
		if err != nil {
			return err
		}
		if f.file != nil {
			return f.file.Sync()
		}
		return nil
	case p9Tlock:
		id := r.u32()
		if r.err != nil {
			return r.err
		}
		if _, err := s.getFid(id); err != nil {
			return err
		}
		w.u8(0)
		return nil
	case p9Tglock:
		id := r.u32()
		r.u8()
		st, ln, pr := r.u64(), r.u64(), r.u32()
		cl := r.str()
		if r.err != nil {
			return r.err
		}
		if _, err := s.getFid(id); err != nil {
			return err
		}
		w.u8(p9LockUnl)
		w.u64(st)
		w.u64(ln)
		w.u32(pr)
		w.str(cl)
		return nil
	}
	return eOpNotSup
}

func (s *p9Sess) doWalk(r *p9Rd, w *p9Wr) error {
	id, nid, cnt := r.u32(), r.u32(), int(r.u16())
	if r.err != nil {
		return r.err
	}
	f, err := s.getFid(id)
	if err != nil {
		return err
	}
	cur, kind := f.path, f.kind
	qids := make([]p9Qid, 0, cnt)
	for i := 0; i < cnt; i++ {
		raw := r.text()
		if r.err != nil {
			return r.err
		}
		if kind != kDir {
			if i == 0 {
				return eNotDir
			}
			break
		}
		nxt := p9Parent(cur)
		if raw != ".." {
			if e := checkName(raw); e != 0 {
				if i == 0 {
					return e
				}
				break
			}
			nxt = p9Join(cur, raw)
		}
		a, err := s.mnt.lstat(nxt)
		if err != nil {
			if i == 0 {
				return err
			}
			break
		}
		cur, kind = nxt, a.kind
		qids = append(qids, makeQid(cur, a))
	}
	if len(qids) == cnt {
		if err := s.bindFid(nid, cur, kind); err != nil {
			return err
		}
	}
	w.u16(uint16(len(qids)))
	for _, q := range qids {
		w.qid(q)
	}
	return nil
}

func (s *p9Sess) doClunk(typ uint8, r *p9Rd) error {
	id := r.u32()
	if r.err != nil {
		return r.err
	}
	f, err := s.getFid(id)
	if err != nil {
		return err
	}
	delete(s.fids, id)
	cerr := s.closeFile(f)
	if typ == p9Trem {
		if f.path == "/" {
			return eBusy
		}
		return s.mnt.remove(f.path, f.kind == kDir)
	}
	return cerr
}

func (s *p9Sess) doStatFS(r *p9Rd, w *p9Wr) error {
	id := r.u32()
	if r.err != nil {
		return r.err
	}
	if _, err := s.getFid(id); err != nil {
		return err
	}
	st, err := s.mnt.statFS()
	if err != nil {
		return err
	}
	bsz := uint32(st.Bsize)
	if bsz == 0 {
		bsz = 4096
	}
	w.u32(p9FsMagic)
	w.u32(bsz)
	w.u64(uint64(st.Blocks))
	w.u64(uint64(st.Bfree))
	w.u64(uint64(st.Bavail))
	w.u64(uint64(st.Files))
	w.u64(uint64(st.Ffree))
	w.u64(0)
	w.u32(255)
	return nil
}

func p9OpenFlag(fl uint32) int {
	rd := fl&p9AccMask != p9WrOnly
	wr := fl&p9AccMask != 0
	out := os.O_RDONLY
	switch {
	case rd && wr:
		out = os.O_RDWR
	case wr:
		out = os.O_WRONLY
	}
	if fl&p9OTrunc != 0 {
		out |= os.O_TRUNC
	}
	return out
}

func (s *p9Sess) doLopen(r *p9Rd, w *p9Wr) error {
	f, err := s.getFid(r.u32())
	fl := r.u32()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	a, err := s.mnt.lstat(f.path)
	if err != nil {
		return err
	}
	if (a.kind == kDir) != (f.kind == kDir) {
		return eStale
	}
	f.kind = a.kind
	if a.kind == kFile {
		if s.open >= p9MaxOpen && f.file == nil {
			return eNFile
		}
		file, err := s.mnt.openReg(f.path, p9OpenFlag(fl), 0)
		if err != nil {
			return err
		}
		s.setFile(f, file)
		if fl&p9OTrunc != 0 {
			fi, err := file.Stat()
			if err != nil {
				return err
			}
			a = attrFromInfo(fi)
		}
	}
	f.ents = nil
	w.qid(makeQid(f.path, a))
	w.u32(0)
	return nil
}

func (s *p9Sess) doLcreate(r *p9Rd, w *p9Wr) error {
	f, err := s.getDir(r.u32())
	name := r.name()
	fl, mode := r.u32(), r.u32()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if s.open >= p9MaxOpen {
		return eNFile
	}
	p := p9Join(f.path, name)
	perm := fs.FileMode(mode & 0o7777).Perm()
	file, err := s.mnt.openReg(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		if fl&p9OExcl != 0 || mapP9Err(err) != eExist {
			return err
		}
		a, serr := s.mnt.lstat(p)
		if serr != nil {
			return serr
		}
		if a.kind == kDir {
			return eIsDir
		}
		if a.kind == kSym {
			return eExist
		}
		of := p9OpenFlag(fl)
		if of&os.O_RDWR == 0 && of&os.O_WRONLY == 0 {
			of |= os.O_WRONLY
		}
		file, err = s.mnt.openReg(p, of, 0)
		if err != nil {
			return err
		}
	}
	fi, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	a := attrFromInfo(fi)
	f.path, f.kind, f.ents = p, kFile, nil
	s.setFile(f, file)
	w.qid(makeQid(p, a))
	w.u32(0)
	return nil
}

func (s *p9Sess) doMkSym(typ uint8, r *p9Rd, w *p9Wr) error {
	id := r.u32()
	name := r.name()
	if r.err != nil {
		return r.err
	}
	f, err := s.getDir(id)
	if err != nil {
		return err
	}
	p := p9Join(f.path, name)
	loc, err := s.mnt.local(p)
	if err != nil {
		return err
	}
	if typ == p9Tmkdir {
		mode := r.u32()
		if r.err != nil {
			return r.err
		}
		err = s.mnt.root.Mkdir(loc, fs.FileMode(mode&0o7777).Perm())
	} else {
		tgt := r.text()
		if r.err != nil {
			return r.err
		}
		if strings.ContainsRune(tgt, 0) {
			return eInval
		}
		err = s.mnt.root.Symlink(tgt, loc)
	}
	if err != nil {
		return err
	}
	a, err := s.mnt.lstat(p)
	if err != nil {
		return err
	}
	w.qid(makeQid(p, a))
	return nil
}

func (s *p9Sess) doLink(r *p9Rd) error {
	d, err := s.getDir(r.u32())
	if err != nil {
		return err
	}
	f, err := s.getFid(r.u32())
	name := r.name()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if f.kind != kFile {
		return ePerm
	}
	oloc, err := s.mnt.local(f.path)
	if err != nil {
		return err
	}
	nloc, err := s.mnt.local(p9Join(d.path, name))
	if err != nil {
		return err
	}
	return s.mnt.root.Link(oloc, nloc)
}

func (s *p9Sess) doUnlink(r *p9Rd) error {
	f, err := s.getDir(r.u32())
	name := r.name()
	fl := r.u32()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	return s.mnt.remove(p9Join(f.path, name), fl&p9UnlDir != 0)
}

func (s *p9Sess) doRename(typ uint8, r *p9Rd) error {
	var from, to string
	if typ == p9Trenat {
		od, err := s.getDir(r.u32())
		oname := r.name()
		if err != nil {
			return err
		}
		nd, err := s.getDir(r.u32())
		nname := r.name()
		if err != nil {
			return err
		}
		from, to = p9Join(od.path, oname), p9Join(nd.path, nname)
	} else {
		f, err := s.getFid(r.u32())
		if err != nil {
			return err
		}
		d, err := s.getDir(r.u32())
		name := r.name()
		if err != nil {
			return err
		}
		from, to = f.path, p9Join(d.path, name)
	}
	if r.err != nil {
		return r.err
	}
	switch {
	case from == "/":
		return eBusy
	case from == to:
		_, err := s.mnt.lstat(from)
		return err
	case p9Under(to, from):
		return eInval
	}
	floc, err := s.mnt.local(from)
	if err != nil {
		return err
	}
	tloc, err := s.mnt.local(to)
	if err != nil {
		return err
	}
	if err := s.mnt.root.Rename(floc, tloc); err != nil {
		return err
	}
	for _, f := range s.fids {
		if p9Under(f.path, from) {
			f.path = to + f.path[len(from):]
		}
	}
	return nil
}

func (s *p9Sess) doReadlink(r *p9Rd, w *p9Wr) error {
	id := r.u32()
	if r.err != nil {
		return r.err
	}
	f, err := s.getFid(id)
	if err != nil {
		return err
	}
	loc, err := s.mnt.local(f.path)
	if err != nil {
		return err
	}
	tgt, err := s.mnt.root.Readlink(loc)
	if err != nil {
		return err
	}
	if len(tgt) > 0xffff || p9HdrLen+2+len(tgt) > int(s.msize) {
		return eNameLong
	}
	w.str(tgt)
	return nil
}

func (s *p9Sess) doGetattr(r *p9Rd, w *p9Wr) error {
	id := r.u32()
	if r.err != nil {
		return r.err
	}
	f, err := s.getFid(id)
	if err != nil {
		return err
	}
	var a p9Attr
	if f.file != nil {
		fi, err := f.file.Stat()
		if err != nil {
			return err
		}
		a = attrFromInfo(fi)
	} else {
		a, err = s.mnt.lstat(f.path)
		if err != nil {
			return err
		}
	}
	fmtBits := uint32(p9MReg)
	switch a.kind {
	case kDir:
		fmtBits = p9MDir
	case kSym:
		fmtBits = p9MSym
	}
	w.u64(p9GaBasic)
	w.qid(makeQid(f.path, a))
	w.u32(fmtBits | (a.mode & 0o7777))
	w.u32(0)
	w.u32(0)
	w.u64(a.nlink)
	w.u64(0)
	w.u64(a.size)
	w.u64(4096)
	w.u64((a.size + 511) / 512)
	w.ts(a.mtime)
	w.ts(a.mtime)
	w.ts(a.mtime)
	w.u64(0)
	w.u64(0)
	w.u64(0)
	w.u64(0)
	return nil
}

func (s *p9Sess) doSetattr(r *p9Rd) error {
	f, err := s.getFid(r.u32())
	val, mode := r.u32(), r.u32()
	r.u32() // uid
	r.u32() // gid
	sz := r.u64()
	as, ans, ms, mns := r.u64(), r.u64(), r.u64(), r.u64()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if f.file != nil {
		if val&p9SaSize != 0 {
			if err := f.file.Truncate(int64(sz)); err != nil {
				return err
			}
			val &^= p9SaSize
		}
		if val&p9SaMode != 0 {
			if err := f.file.Chmod(fs.FileMode(mode & 0o7777)); err != nil {
				return err
			}
			val &^= p9SaMode
		}
		if val&(p9SaSize|p9SaMode|p9SaATime|p9SaMTime) == 0 {
			return nil
		}
		// Unlinked-or-replaced open files cannot be Chtimes'd safely by path;
		// skip path Chtimes unless the path still refers to the same inode/dev.
		fi, serr := f.file.Stat()
		if serr != nil {
			return serr
		}
		opened := attrFromInfo(fi)
		named, lerr := s.mnt.lstat(f.path)
		if errors.Is(lerr, fs.ErrNotExist) {
			return nil
		}
		if lerr != nil {
			return lerr
		}
		if named.kind != kFile || named.ino != opened.ino || named.dev != opened.dev {
			return nil
		}
	}
	loc, err := s.mnt.local(f.path)
	if err != nil {
		return err
	}
	cur, err := s.mnt.lstat(f.path)
	if err != nil {
		return err
	}
	if cur.kind == kSym {
		if val&p9SaSize != 0 {
			return eInval
		}
		return nil
	}
	if val&p9SaSize != 0 {
		of, err := s.mnt.openReg(f.path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		terr := of.Truncate(int64(sz))
		cerr := of.Close()
		if terr != nil {
			return terr
		}
		if cerr != nil {
			return cerr
		}
	}
	if val&p9SaMode != 0 {
		if err := s.mnt.root.Chmod(loc, fs.FileMode(mode&0o7777)); err != nil {
			return err
		}
	}
	if val&(p9SaATime|p9SaMTime) != 0 {
		now := time.Now()
		at, mt := cur.mtime, cur.mtime
		if val&p9SaATime != 0 {
			at = now
			if val&p9SaASet != 0 {
				at = time.Unix(int64(as), int64(ans))
			}
		}
		if val&p9SaMTime != 0 {
			mt = now
			if val&p9SaMSet != 0 {
				mt = time.Unix(int64(ms), int64(mns))
			}
		}
		if err := s.mnt.root.Chtimes(loc, at, mt); err != nil {
			return err
		}
	}
	return nil
}

func (s *p9Sess) doReaddir(r *p9Rd, w *p9Wr) error {
	f, err := s.getFid(r.u32())
	off, cnt := r.u64(), r.u32()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if f.kind != kDir {
		return eNotDir
	}
	if off == 0 || f.ents == nil {
		list, err := s.mnt.readDir(f.path)
		if err != nil {
			return err
		}
		dot, err := s.mnt.lstat(f.path)
		if err != nil {
			return err
		}
		dotdot, err := s.mnt.lstat(p9Parent(f.path))
		if err != nil {
			return err
		}
		f.ents = append([]p9Ent{
			{name: ".", kind: kDir, ino: dot.ino, dev: dot.dev},
			{name: "..", kind: kDir, ino: dotdot.ino, dev: dotdot.dev},
		}, list...)
	}
	lim := int(min(cnt, s.msize-p9HdrLen-4))
	w.u32(0)
	start := len(w.buf)
	for i := off; i < uint64(len(f.ents)); i++ {
		e := f.ents[i]
		if len(w.buf)-start+24+len(e.name) > lim {
			break
		}
		ep := f.path
		switch e.name {
		case ".":
		case "..":
			ep = p9Parent(f.path)
		default:
			ep = p9Join(f.path, e.name)
		}
		dt := uint8(p9DtReg)
		switch e.kind {
		case kDir:
			dt = p9DtDir
		case kSym:
			dt = p9DtSym
		}
		w.qid(p9Qid{typ: p9QType(e.kind), pth: p9Ino(ep, e.ino, e.dev)})
		w.u64(i + 1)
		w.u8(dt)
		w.str(e.name)
	}
	binary.LittleEndian.PutUint32(w.buf[p9HdrLen:], uint32(len(w.buf)-start))
	return nil
}

func (s *p9Sess) doRead(r *p9Rd, w *p9Wr) error {
	f, err := s.getFid(r.u32())
	off, cnt := r.u64(), r.u32()
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if f.file == nil {
		if f.kind == kDir {
			return eIsDir
		}
		return eBadF
	}
	cnt = min(cnt, s.msize-p9HdrLen-4)
	w.u32(0)
	n, err := f.file.ReadAt(w.grow(int(cnt)), int64(off))
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	w.buf = w.buf[:p9HdrLen+4+n]
	binary.LittleEndian.PutUint32(w.buf[p9HdrLen:], uint32(n))
	return nil
}

func (s *p9Sess) doWrite(r *p9Rd, w *p9Wr) error {
	f, err := s.getFid(r.u32())
	off, cnt := r.u64(), r.u32()
	data := r.bytes(int(cnt))
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if f.file == nil {
		if f.kind == kDir {
			return eIsDir
		}
		return eBadF
	}
	n, err := f.file.WriteAt(data, int64(off))
	if err != nil {
		return err
	}
	w.u32(uint32(n))
	return nil
}
