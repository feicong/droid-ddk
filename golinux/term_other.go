// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
//go:build !darwin && !linux

package main

import "errors"

func rawTerm(int) (func(), error) {
	return nil, errors.New("raw terminal unsupported on this platform")
}

func termSize(int) (int, int, bool) {
	return 0, 0, false
}

func onResize(func()) func() {
	return func() {}
}
