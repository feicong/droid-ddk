// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/goccy/go-linux/oci"
)

const (
	defReg    = "registry-1.docker.io"
	hubHost   = "docker.io"
	defNS     = "library"
	defTag    = "latest"
	maxDocSz  = 8 << 20
	blobTries = 6
)

var manAccept = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}

type ociRef struct {
	reg  string
	repo string
	tag  string
}

func (r ociRef) fullStr() string {
	sep := ":"
	if _, err := hexOf(r.tag); err == nil {
		sep = "@"
	}
	return r.reg + "/" + r.repo + sep + r.tag
}

type ociPlat struct {
	Arch string `json:"architecture"`
	OS   string `json:"os"`
}

type ociDesc struct {
	MediaType string   `json:"mediaType"`
	Digest    string   `json:"digest"`
	Size      int64    `json:"size"`
	Platform  *ociPlat `json:"platform,omitempty"`
}

type ociMan struct {
	SchemaVer int       `json:"schemaVersion,omitempty"`
	MediaType string    `json:"mediaType,omitempty"`
	Config    ociDesc   `json:"config"`
	Layers    []ociDesc `json:"layers"`
	Manifests []ociDesc `json:"manifests"`
}

type ociIdx struct {
	SchemaVer int       `json:"schemaVersion"`
	MediaType string    `json:"mediaType"`
	Manifests []ociDesc `json:"manifests"`
}

type refRec struct {
	Reference string `json:"reference"`
	Full      string `json:"full"`
	Image     string `json:"image"`
}

type regCli struct {
	ctx    context.Context
	client *http.Client
	ref    ociRef
	opts   oci.Options
	scheme string
	token  string
}

func hexOf(dig string) (string, error) {
	h, ok := strings.CutPrefix(dig, "sha256:")
	if raw, err := hex.DecodeString(h); !ok || err != nil || len(raw) != sha256.Size {
		return "", fmt.Errorf("invalid sha256 digest %q", dig)
	}
	return strings.ToLower(h), nil
}

func sha256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func parseRef(ref string) (ociRef, error) {
	bad := fmt.Errorf("invalid image reference %q", ref)
	r := ociRef{reg: defReg, tag: defTag}
	name := ref
	if at := strings.IndexByte(name, '@'); at >= 0 {
		if _, err := hexOf(name[at+1:]); err != nil {
			return r, bad
		}
		name, r.tag = name[:at], name[at+1:]
		if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
			tag := name[colon+1:]
			if tag == "" || strings.ContainsAny(tag, " \t\n?#") {
				return r, bad
			}
			name = name[:colon]
		}
	} else if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		name, r.tag = name[:colon], name[colon+1:]
	}
	first, rest, more := strings.Cut(name, "/")
	if more && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.reg, name = first, rest
		if first == hubHost {
			r.reg = defReg
		}
	}
	if r.reg == defReg && !strings.Contains(name, "/") {
		name = defNS + "/" + name
	}
	r.repo = name
	if name == "" || r.tag == "" || strings.ContainsAny(name+r.tag, " \t\n?#") {
		return r, bad
	}
	return r, nil
}

func pullResumable(ctx context.Context, ref string, opts oci.Options) (*oci.Image, error) {
	parsed, err := parseRef(ref)
	if err != nil {
		return nil, err
	}
	scheme := "https"
	if host, _, _ := strings.Cut(parsed.reg, ":"); host == "localhost" || host == "127.0.0.1" {
		scheme = "http"
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	tr.IdleConnTimeout = 30 * time.Second
	cli := &regCli{
		ctx:    ctx,
		client: &http.Client{Transport: tr},
		ref:    parsed,
		opts:   opts,
		scheme: scheme,
	}

	var man *ociMan
	var rawMan []byte
	var manHex string
	for try := 1; try <= pullTries; try++ {
		man, rawMan, manHex, err = cli.fetchMan(parsed.tag, 0)
		if err == nil {
			break
		}
		if ctx.Err() != nil || errors.Is(err, oci.ErrPlatform) {
			return nil, err
		}
		if try < pullTries {
			wait := time.Duration(try*2) * time.Second
			fmt.Fprintf(os.Stderr, "==> manifest attempt %d/%d failed (%v), retrying in %s...\n", try, pullTries, err, wait)
			cli.client.CloseIdleConnections()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	if err != nil {
		return nil, err
	}

	// Fast path: already converted in go-linux EROFS cache.
	if img, oErr := oci.Open(manHex, opts); oErr == nil {
		if rErr := writeRefRec(opts.CacheDir, parsed, ref, manHex); rErr != nil {
			_ = img.Close()
			return nil, rErr
		}
		return img, nil
	}

	unlock, err := lockStage(opts.CacheDir, manHex)
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Re-check after acquiring the per-manifest lock in case another process finished first.
	if img, oErr := oci.Open(manHex, opts); oErr == nil {
		if rErr := writeRefRec(opts.CacheDir, parsed, ref, manHex); rErr != nil {
			_ = img.Close()
			return nil, rErr
		}
		return img, nil
	}

	stageDir := filepath.Join(opts.CacheDir, "staging", manHex)
	blobDir := filepath.Join(stageDir, "blobs", "sha256")
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		return nil, err
	}

	cfgHex, err := hexOf(man.Config.Digest)
	if err != nil {
		return nil, err
	}
	if err := cli.dlBlob(blobDir, man.Config.Digest, cfgHex, man.Config.Size, "config"); err != nil {
		return nil, err
	}

	total := len(man.Layers)
	for i, lyr := range man.Layers {
		lHex, err := hexOf(lyr.Digest)
		if err != nil {
			return nil, err
		}
		label := fmt.Sprintf("layer %d/%d", i+1, total)
		if err := cli.dlBlob(blobDir, lyr.Digest, lHex, lyr.Size, label); err != nil {
			return nil, err
		}
	}

	manPath := filepath.Join(blobDir, manHex)
	if err := os.WriteFile(manPath, rawMan, 0o644); err != nil {
		return nil, err
	}
	manMT := man.MediaType
	if manMT == "" {
		manMT = "application/vnd.oci.image.manifest.v1+json"
	}
	idx := ociIdx{
		SchemaVer: 2,
		MediaType: "application/vnd.oci.image.index.v1+json",
		Manifests: []ociDesc{{
			MediaType: manMT,
			Digest:    "sha256:" + manHex,
			Size:      int64(len(rawMan)),
			Platform:  &ociPlat{Arch: "arm64", OS: "linux"},
		}},
	}
	idxRaw, err := json.Marshal(idx)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(stageDir, "index.json"), idxRaw, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(stageDir, "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o644); err != nil {
		return nil, err
	}

	fmt.Fprintf(os.Stderr, "==> converting %d layers into read-only EROFS cache...\n", total)
	img, err := oci.Load(stageDir, opts)
	if err != nil {
		return nil, err
	}
	if err := writeRefRec(opts.CacheDir, parsed, ref, manHex); err != nil {
		_ = img.Close()
		return nil, err
	}
	_ = os.RemoveAll(stageDir)
	return img, nil
}

func (c *regCli) fetchMan(tag string, depth int) (*ociMan, []byte, string, error) {
	if depth > 8 {
		return nil, nil, "", errors.New("manifest index nested too deeply")
	}
	resp, err := c.getReq("manifests/"+tag, manAccept, 0)
	if err != nil {
		return nil, nil, "", err
	}
	raw, rErr := io.ReadAll(io.LimitReader(resp.Body, maxDocSz+1))
	cErr := resp.Body.Close()
	if rErr != nil {
		return nil, nil, "", rErr
	}
	if cErr != nil {
		return nil, nil, "", cErr
	}
	if len(raw) > maxDocSz {
		return nil, nil, "", errors.New("manifest exceeds size limit")
	}
	gotHex := sha256Bytes(raw)
	if wantHex, err := hexOf(tag); err == nil && gotHex != wantHex {
		return nil, nil, "", fmt.Errorf("manifest digest mismatch: got %s want %s", gotHex, wantHex)
	}
	var m ociMan
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, "", fmt.Errorf("parse manifest: %w", err)
	}
	if len(m.Manifests) == 0 {
		return &m, raw, gotHex, nil
	}
	chosen, err := pickArm64(&m)
	if err != nil {
		return nil, nil, "", err
	}
	return c.fetchMan(chosen.Digest, depth+1)
}

func pickArm64(idx *ociMan) (ociDesc, error) {
	var unnamed []ociDesc
	for _, m := range idx.Manifests {
		switch {
		case m.Platform == nil:
			unnamed = append(unnamed, m)
		case m.Platform.OS == "linux" && m.Platform.Arch == "arm64":
			return m, nil
		}
	}
	if len(unnamed) == 1 {
		return unnamed[0], nil
	}
	return ociDesc{}, oci.ErrPlatform
}

func (c *regCli) dlBlob(blobDir, dig, wantHex string, wantSz int64, label string) error {
	dst := filepath.Join(blobDir, wantHex)
	if verifyBlob(dst, wantHex, wantSz) {
		fmt.Fprintf(os.Stderr, "==> [%s] cached %s (%s)\n", label, wantHex[:12], fmtSize(wantSz))
		return nil
	}
	part := dst + ".part"
	var lastErr error
	for try := 1; try <= blobTries; try++ {
		if try == 1 {
			fmt.Fprintf(os.Stderr, "==> [%s] downloading %s (%s)...\n", label, wantHex[:12], fmtSize(wantSz))
		}
		err := c.dlBlobOnce(part, dig, wantSz)
		if err == nil {
			if verifyBlob(part, wantHex, wantSz) {
				if err := publishFile(part, dst, 0o644); err != nil {
					return err
				}
				return nil
			}
			_ = os.Remove(part)
			err = fmt.Errorf("sha256 verification failed for %s", dig)
		}
		lastErr = err
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		if try < blobTries {
			wait := time.Duration(try*2) * time.Second
			fmt.Fprintf(os.Stderr, "==> [%s] attempt %d/%d interrupted (%v), resuming in %s...\n", label, try, blobTries, err, wait)
			c.token = ""
			c.client.CloseIdleConnections()
			select {
			case <-c.ctx.Done():
				return c.ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	return fmt.Errorf("%s (%s): %w", label, wantHex[:12], lastErr)
}

func (c *regCli) dlBlobOnce(part, dig string, wantSz int64) error {
	var offset int64
	if info, err := os.Stat(part); err == nil && info.Mode().IsRegular() {
		offset = info.Size()
		if wantSz > 0 && offset > wantSz {
			_ = os.Remove(part)
			offset = 0
		}
	}
	if wantSz > 0 && offset == wantSz {
		return nil
	}
	resp, err := c.getReq("blobs/"+dig, nil, offset)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	flags := os.O_WRONLY | os.O_CREATE
	resumed := offset > 0 && resp.StatusCode == http.StatusPartialContent
	if resumed {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	var src io.Reader = resp.Body
	var maxCopy int64
	if wantSz > 0 {
		maxCopy = wantSz
		if resumed {
			maxCopy = wantSz - offset
		}
		src = io.LimitReader(resp.Body, maxCopy+1)
	}
	buf := make([]byte, 1<<20)
	n, cpErr := io.CopyBuffer(f, src, buf)
	clErr := f.Close()
	if cpErr != nil {
		return cpErr
	}
	if clErr != nil {
		return clErr
	}
	if wantSz > 0 && n > maxCopy {
		_ = os.Remove(part)
		return fmt.Errorf("blob %s exceeded expected size %d", dig, wantSz)
	}
	return nil
}

func lockStage(cacheDir, manHex string) (func(), error) {
	dir := filepath.Join(cacheDir, "staging")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lp := filepath.Join(dir, manHex+".lock")
	f, err := os.OpenFile(lp, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func verifyBlob(p, wantHex string, wantSz int64) bool {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if wantSz > 0 && info.Size() != wantSz {
		return false
	}
	got, err := fileSHA256(p)
	return err == nil && got == wantHex
}

func (c *regCli) getReq(what string, accept []string, offset int64) (*http.Response, error) {
	addr := fmt.Sprintf("%s://%s/v2/%s/%s", c.scheme, c.ref.reg, c.ref.repo, what)
	authed := false
	for try := 0; try < 4; try++ {
		req, err := http.NewRequestWithContext(c.ctx, http.MethodGet, addr, nil)
		if err != nil {
			return nil, err
		}
		for _, mt := range accept {
			req.Header.Add("Accept", mt)
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
			return resp, nil
		}
		chal := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
			offset = 0
			continue
		}
		if resp.StatusCode != http.StatusUnauthorized || authed {
			return nil, fmt.Errorf("registry answered %s for %s", resp.Status, what)
		}
		if err := c.authBearer(chal); err != nil {
			return nil, err
		}
		authed = true
	}
	return nil, fmt.Errorf("registry retry limit exceeded for %s", what)
}

func (c *regCli) authBearer(chal string) error {
	scheme, params, _ := strings.Cut(chal, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return fmt.Errorf("unsupported auth challenge: %q", chal)
	}
	fields := parseAuth(params)
	realm, err := url.Parse(fields["realm"])
	if err != nil || (realm.Scheme != "https" && realm.Scheme != c.scheme) || realm.Host == "" {
		return fmt.Errorf("invalid token realm in %q", chal)
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if fields[k] != "" {
			q.Set(k, fields[k])
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(c.ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return err
	}
	if c.opts.Username != "" {
		req.SetBasicAuth(c.opts.Username, c.opts.Password)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("token service answered %s", resp.Status)
	}
	var ans struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDocSz)).Decode(&ans); err != nil {
		return fmt.Errorf("decode token: %w", err)
	}
	c.token = ans.Token
	if c.token == "" {
		c.token = ans.AccessToken
	}
	if c.token == "" {
		return errors.New("token service returned empty token")
	}
	return nil
}

func parseAuth(params string) map[string]string {
	out := map[string]string{}
	for params != "" {
		params = strings.TrimLeft(params, " \t,")
		name, rest, ok := strings.Cut(params, "=")
		if !ok {
			break
		}
		var val strings.Builder
		if strings.HasPrefix(rest, `"`) {
			i := 1
			for ; i < len(rest) && rest[i] != '"'; i++ {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
				}
				val.WriteByte(rest[i])
			}
			rest = rest[min(i+1, len(rest)):]
		} else {
			end := strings.IndexByte(rest, ',')
			if end < 0 {
				end = len(rest)
			}
			val.WriteString(strings.TrimSpace(rest[:end]))
			rest = rest[end:]
		}
		out[strings.ToLower(strings.TrimSpace(name))] = val.String()
		params = rest
	}
	return out
}

func writeRefRec(cacheDir string, parsed ociRef, given, imgHex string) error {
	refDir := filepath.Join(cacheDir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		return err
	}
	full := parsed.fullStr()
	raw, err := json.Marshal(refRec{
		Reference: given,
		Full:      full,
		Image:     imgHex,
	})
	if err != nil {
		return err
	}
	dst := filepath.Join(refDir, sha256Bytes([]byte(full))+".json")
	suffix, err := randHex(6)
	if err != nil {
		return err
	}
	tmp := dst + ".part-" + suffix
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := publishFile(tmp, dst, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
