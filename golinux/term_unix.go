// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

func rawTerm(fd int) (func(), error) {
	var saved syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), getTerm, uintptr(unsafe.Pointer(&saved))); errno != 0 {
		return nil, errno
	}
	raw := saved
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), setTerm, uintptr(unsafe.Pointer(&raw))); errno != 0 {
		return nil, errno
	}
	return func() {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), setTerm, uintptr(unsafe.Pointer(&saved))); errno != 0 {
			fmt.Fprintf(os.Stderr, "%s: restore terminal: %v\n", appName, errno)
		}
	}, nil
}

func termSize(fd int) (int, int, bool) {
	var sz [4]uint16
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&sz))); errno != 0 {
		return 0, 0, false
	}
	return int(sz[0]), int(sz[1]), sz[0] > 0 && sz[1] > 0
}

func onResize(changed func()) func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		for {
			select {
			case <-ch:
				changed()
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
		<-exited
	}
}
