// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
package main

import "syscall"

const (
	getTerm = syscall.TIOCGETA
	setTerm = syscall.TIOCSETA
)
