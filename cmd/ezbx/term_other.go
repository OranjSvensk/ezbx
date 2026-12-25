// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "os"

// isTerminal reports whether f is a terminal. /dev/null is a character
// device too, so it is ruled out by name.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

// enableColor reports whether terminal f takes colour codes. Only a "dumb"
// terminal is known not to.
func enableColor(f *os.File) bool {
	return os.Getenv("TERM") != "dumb"
}
