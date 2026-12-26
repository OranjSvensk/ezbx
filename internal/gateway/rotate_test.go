// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func readOr(t *testing.T, f string) string {
	t.Helper()
	b, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) {
		return "<none>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func line(i int) []byte { return []byte(fmt.Sprintf("line-%04d\n", i)) } // 10 bytes

func TestRotatingFileKeepsOneOlderFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gateway.log")
	r, err := OpenRotating(f, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 1; i <= 7; i++ {
		if n, err := r.Write(line(i)); n != 10 || err != nil {
			t.Fatalf("write %d: %d %v", i, n, err)
		}
	}
	// Three lines fill 30 bytes exactly; the fourth starts a new file, and
	// the seventh replaces the first rotated file with lines 4 to 6.
	if got := readOr(t, f+".1"); got != "line-0004\nline-0005\nline-0006\n" {
		t.Errorf("rotated: %q", got)
	}
	if got := readOr(t, f); got != "line-0007\n" {
		t.Errorf("current: %q", got)
	}
	if got := readOr(t, f+".2"); got != "<none>" {
		t.Errorf("a second older file: %q", got)
	}
}

func TestRotatingFileCountsWhatIsThere(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gateway.log")
	if err := os.WriteFile(f, []byte("from-before-the-restart\n"), 0o600); err != nil { // 24 bytes
		t.Fatal(err)
	}
	r, err := OpenRotating(f, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Write(line(1))
	if got := readOr(t, f+".1"); got != "from-before-the-restart\n" {
		t.Errorf("rotated: %q", got)
	}
	if got := readOr(t, f); got != "line-0001\n" {
		t.Errorf("current: %q", got)
	}
}

func TestRotatingFileOneLongLineStaysWhole(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gateway.log")
	r, err := OpenRotating(f, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// An empty file never rotates, so it can't replace the older file kept
	// from before a restart.
	if err := os.WriteFile(f+".1", []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	long := []byte("a line longer than the whole limit of thirty bytes\n")
	r.Write(long)
	if got := readOr(t, f+".1"); got != "kept\n" {
		t.Errorf("an empty file was rotated over the older one: %q", got)
	}
	r.Write(line(1))
	if got := readOr(t, f+".1"); got != string(long) {
		t.Errorf("rotated: %q", got)
	}
	if got := readOr(t, f); got != "line-0001\n" {
		t.Errorf("current: %q", got)
	}
}

func TestRotatingFileRetriesAfterAFailedMove(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "gateway.log")
	// A folder that isn't empty can't be replaced by a file on any system.
	if err := os.MkdirAll(filepath.Join(f+".1", "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := OpenRotating(f, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := ""
	for i := 1; i <= 12; i++ {
		if _, err := r.Write(line(i)); err != nil {
			t.Fatalf("write %d failed with the move blocked: %v", i, err)
		}
		want += string(line(i))
	}
	if got := readOr(t, f); got != want {
		t.Fatalf("lines lost while the move was blocked:\n%q", got)
	}
	if err := os.RemoveAll(f + ".1"); err != nil {
		t.Fatal(err)
	}
	// 120 bytes now, and the retry point is 110 + 10 after the second
	// failure, so the next write passes it and the move is tried again.
	r.Write(line(13))
	if got := readOr(t, f+".1"); got != want {
		t.Errorf("rotated after the retry: %q", got)
	}
	if got := readOr(t, f); got != "line-0013\n" {
		t.Errorf("current: %q", got)
	}
}

// After a failed move the gateway waits for another tenth of the limit
// before trying again, rather than trying at every line.
func TestRotatingFileSpacesOutRetries(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gateway.log")
	r, err := OpenRotating(f, 200)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	tries := 0
	renameFile = func(string, string) error { tries++; return errors.New("in use") }
	defer func() { renameFile = os.Rename }()
	for i := 1; i <= 20; i++ { // 200 bytes: full, no move yet
		r.Write(line(i))
	}
	if tries != 0 {
		t.Fatalf("%d moves before the limit", tries)
	}
	for i := 21; i <= 22; i++ { // the first fails; the next waits until 220
		r.Write(line(i))
	}
	if tries != 1 {
		t.Errorf("%d moves for two lines past the limit, want 1", tries)
	}
	r.Write(line(23)) // 230 > 220: one more try
	if tries != 2 {
		t.Errorf("%d moves after another tenth of the limit, want 2", tries)
	}
	if got := readOr(t, f); len(got) != 230 {
		t.Errorf("lines lost: %d bytes", len(got))
	}
}

func TestRotatingFileReopensAfterAFailedOpen(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gateway.log")
	r, err := OpenRotating(f, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Write(line(1))
	r.Write(line(2))
	fails := 1
	openFile = func(name string, flag int, perm os.FileMode) (*os.File, error) {
		if fails > 0 {
			fails--
			return nil, errors.New("no file handles left")
		}
		return os.OpenFile(name, flag, perm)
	}
	defer func() { openFile = os.OpenFile }()
	// The rotation moves the file, its reopen fails, and the same write
	// opens a new file on its second try.
	if n, err := r.Write(line(3)); n != 10 || err != nil {
		t.Fatalf("write after a failed reopen: %d %v", n, err)
	}
	if got := readOr(t, f+".1"); got != "line-0001\nline-0002\n" {
		t.Errorf("rotated: %q", got)
	}
	if got := readOr(t, f); got != "line-0003\n" {
		t.Errorf("current: %q", got)
	}
}
