// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"os"
	"sync"
)

// openFile opens the log file and renameFile moves it aside. Tests
// replace them.
var (
	openFile   = os.OpenFile
	renameFile = os.Rename
)

// LogMaxBytes is the size at which the gateway log is rotated. One older
// file is kept beside it, so the log takes at most about twice this.
const LogMaxBytes = 10 << 20

// RotatedSuffix names the one older log file kept after a rotation.
const RotatedSuffix = ".1"

// RotatingFile is an append-only log file that moves itself aside to
// path+".1" once it would grow past max bytes, replacing any older one.
// Each Write lands whole in one file, so a JSON line is never split.
//
// A failed rotation never loses the file: the host may briefly hold it
// open (Docker Desktop shares the folder with Windows), so the file keeps
// growing and rotation is tried again after another tenth of max.
type RotatingFile struct {
	path string
	max  int64

	mu      sync.Mutex
	f       *os.File // nil after a failed reopen; the next Write tries again
	size    int64
	retryAt int64 // rotate when a write would take size past this
}

// OpenRotating opens path for appending, creating it with mode 0600.
func OpenRotating(path string, max int64) (*RotatingFile, error) {
	r := &RotatingFile{path: path, max: max, retryAt: max}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *RotatingFile) open() error {
	f, err := openFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil && r.size > 0 && r.size+int64(len(p)) > r.retryAt {
		r.rotate()
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// rotate closes the file before moving it, because Windows refuses to
// rename a file Go holds open, then opens a new one at path. When the move
// fails, the reopen finds the same file and rotation waits a while.
func (r *RotatingFile) rotate() {
	r.f.Close()
	r.f = nil
	moved := renameFile(r.path, r.path+RotatedSuffix) == nil
	if r.open() != nil {
		r.retryAt = r.max
		return
	}
	if moved {
		r.retryAt = r.max
	} else {
		r.retryAt = r.size + r.max/10
	}
}

// Close closes the current file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
