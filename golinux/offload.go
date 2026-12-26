// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	linux "github.com/goccy/go-linux"
)

type shaOpt struct {
	binary  bool
	check   bool
	quiet   bool
	status  bool
	strict  bool
	warn    bool
	tag     bool
	ignMiss bool
	zero    bool
}

func hostProgs() []linux.Program {
	return []linux.Program{
		{Path: "/usr/bin/sha256sum", Run: runSha256},
	}
}

func runSha256(_ context.Context, p *linux.Process) int {
	args := p.Args()
	if len(args) > 0 {
		args = args[1:]
	}
	var opt shaOpt
	var files []string
	endFlags := false
	for _, a := range args {
		if endFlags || !strings.HasPrefix(a, "-") || a == "-" {
			files = append(files, a)
			continue
		}
		if a == "--" {
			endFlags = true
			continue
		}
		switch a {
		case "-b", "--binary":
			opt.binary = true
		case "-t", "--text":
			opt.binary = false
		case "-c", "--check":
			opt.check = true
		case "--quiet":
			opt.quiet = true
		case "--status":
			opt.status = true
		case "--strict":
			opt.strict = true
		case "-w", "--warn":
			opt.warn = true
		case "--tag":
			opt.tag = true
		case "--ignore-missing":
			opt.ignMiss = true
		case "-z", "--zero":
			opt.zero = true
		case "--version":
			if _, err := fmt.Fprintf(p.Stdout(), "sha256sum (%s host offload)\n", appName); err != nil {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: write error: %v\n", err)
				return 1
			}
			return 0
		case "--help":
			if _, err := fmt.Fprintln(p.Stdout(), "Usage: sha256sum [OPTION]... [FILE]..."); err != nil {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: write error: %v\n", err)
				return 1
			}
			return 0
		default:
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
				for _, ch := range a[1:] {
					switch ch {
					case 'b':
						opt.binary = true
					case 't':
						opt.binary = false
					case 'c':
						opt.check = true
					case 'w':
						opt.warn = true
					case 'z':
						opt.zero = true
					default:
						_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: invalid option -- '%c'\n", ch)
						return 1
					}
				}
			} else {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: unrecognized option '%s'\n", a)
				return 1
			}
		}
	}
	if opt.check {
		if opt.zero {
			_, _ = fmt.Fprintln(p.Stderr(), "sha256sum: the --zero option is meaningless when verifying checksums")
			return 1
		}
		return checkSums(p, files, opt)
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	modeChar := " "
	if opt.binary {
		modeChar = "*"
	}
	eol := "\n"
	if opt.zero {
		eol = "\x00"
	}
	code := 0
	for _, name := range files {
		var sum string
		var err error
		if name == "-" {
			sum, err = hashReader(p.Stdin())
		} else {
			sum, err = hashGuest(p, name)
		}
		if err != nil {
			_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: %v\n", name, err)
			code = 1
			continue
		}
		if opt.tag {
			_, err = fmt.Fprintf(p.Stdout(), "SHA256 (%s) = %s%s", name, sum, eol)
		} else {
			_, err = fmt.Fprintf(p.Stdout(), "%s %s%s%s", sum, modeChar, name, eol)
		}
		if err != nil {
			_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: write error: %v\n", err)
			return 1
		}
	}
	return code
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, r, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashGuest(p *linux.Process, name string) (string, error) {
	f, err := p.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return hashReader(f)
}

type checkStat struct {
	bad      int
	failed   int
	valid    int
	checked  int
	readErr  error
	writeErr error
}

func checkSums(p *linux.Process, files []string, opt shaOpt) int {
	if len(files) == 0 {
		files = []string{"-"}
	}
	code := 0
	for _, src := range files {
		var r io.Reader
		var closer io.Closer
		if src == "-" {
			r = p.Stdin()
		} else {
			f, err := p.Open(src)
			if err != nil {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: %v\n", src, err)
				code = 1
				continue
			}
			r, closer = f, f
		}
		st := checkLines(p, r, src, opt)
		if closer != nil {
			_ = closer.Close()
		}
		if st.writeErr != nil {
			_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: write error: %v\n", st.writeErr)
			return 1
		}
		if st.readErr != nil {
			_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: %v\n", src, st.readErr)
			code = 1
			continue
		}
		if st.valid == 0 {
			if !opt.status {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: no properly formatted checksum lines found\n", src)
			}
			code = 1
		} else if opt.ignMiss && st.checked == 0 {
			if !opt.status {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: no file was verified\n", src)
			}
			code = 1
		}
		if st.failed > 0 {
			if !opt.status {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: WARNING: %d computed checksum did NOT match\n", st.failed)
			}
			code = 1
		}
		if st.bad > 0 && opt.strict {
			code = 1
		}
	}
	return code
}

func checkLines(p *linux.Process, r io.Reader, src string, opt shaOpt) checkStat {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	lineNo := 0
	var st checkStat
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		want, target, ok := parseSumLine(line)
		if !ok {
			st.bad++
			if opt.warn && !opt.status {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: %d: improperly formatted SHA256 checksum line\n", src, lineNo)
			}
			continue
		}
		st.valid++
		got, err := hashGuest(p, target)
		if err != nil {
			if opt.ignMiss && (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT)) {
				continue
			}
			st.checked++
			st.failed++
			if !opt.status {
				_, _ = fmt.Fprintf(p.Stderr(), "sha256sum: %s: %v\n", target, err)
				if _, werr := fmt.Fprintf(p.Stdout(), "%s: FAILED open or read\n", target); werr != nil {
					st.writeErr = werr
					return st
				}
			}
			continue
		}
		st.checked++
		if strings.EqualFold(got, want) {
			if !opt.quiet && !opt.status {
				if _, werr := fmt.Fprintf(p.Stdout(), "%s: OK\n", target); werr != nil {
					st.writeErr = werr
					return st
				}
			}
		} else {
			st.failed++
			if !opt.status {
				if _, werr := fmt.Fprintf(p.Stdout(), "%s: FAILED\n", target); werr != nil {
					st.writeErr = werr
					return st
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		st.readErr = err
	}
	return st
}

func parseSumLine(line string) (string, string, bool) {
	if rest, ok := strings.CutPrefix(line, "SHA256 ("); ok {
		idx := strings.LastIndex(rest, ") = ")
		if idx <= 0 {
			return "", "", false
		}
		target := rest[:idx]
		hexPart := rest[idx+4:]
		if len(hexPart) != 64 {
			return "", "", false
		}
		if _, err := hex.DecodeString(hexPart); err != nil {
			return "", "", false
		}
		return hexPart, target, true
	}
	if len(line) < 67 {
		return "", "", false
	}
	hexPart := line[:64]
	if _, err := hex.DecodeString(hexPart); err != nil {
		return "", "", false
	}
	if line[64] != ' ' || (line[65] != ' ' && line[65] != '*') {
		return "", "", false
	}
	return hexPart, line[66:], true
}
