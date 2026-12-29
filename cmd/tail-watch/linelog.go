package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const (
	lineLogMaxBytes = 256 << 10
	lineLogOld      = ".1"
	lineLogNameMax  = 255
)

// lineLog keeps small append-only files of one-line records, one folder per
// monitor. A file that reaches maxBytes replaces its older half, so a pair
// never holds much more than twice that. Every path goes through an [os.Root],
// which refuses one that leaves the folder, by name or by symlink.
type lineLog struct {
	file     string
	maxBytes int64

	mu   sync.Mutex
	root *os.Root
}

// openLineLog opens stateDir/sub, creating both when missing. It stays open
// until the process ends, because a delete or an alert can come while stopping.
func openLineLog(stateDir, sub, file string) (*lineLog, error) {
	if err := os.MkdirAll(stateDir, stateDirMode); err != nil {
		return nil, err
	}
	state, err := os.OpenRoot(stateDir)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	if mkErr := state.Mkdir(sub, stateDirMode); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
		return nil, mkErr
	}
	if fi, statErr := state.Lstat(sub); statErr != nil || !fi.IsDir() {
		return nil, errors.Join(statErr, fmt.Errorf("%s is not a folder", sub))
	}
	root, err := state.OpenRoot(sub)
	if err != nil {
		return nil, err
	}
	return &lineLog{file: file, maxBytes: lineLogMaxBytes, mu: sync.Mutex{}, root: root}, nil
}

// folderOK refuses a monitor name that means another folder, or is longer than a
// file name can be. An [os.Root] refuses "..", but "." is the root itself.
func folderOK(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= lineLogNameMax && filepath.Base(name) == name
}

// regular reports whether path is a plain file in a real folder, or missing.
func (l *lineLog) regular(path string) error {
	if fi, err := l.root.Lstat(filepath.Dir(path)); err == nil && !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", filepath.Dir(path))
	}
	fi, err := l.root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

// append adds one line to folder's file, without an fsync: losing the last
// lines in a power cut is fine.
func (l *lineLog) append(folder string, line []byte) error {
	if !folderOK(folder) {
		return fmt.Errorf("%q cannot be a folder name", folder)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.root.Mkdir(folder, stateDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	path := filepath.Join(folder, l.file)
	if err := l.regular(path); err != nil {
		return err
	}
	if fi, err := l.root.Lstat(path); err == nil && fi.Size()+int64(len(line)) >= l.maxBytes {
		if renameErr := l.root.Rename(path, path+lineLogOld); renameErr != nil {
			return renameErr
		}
	}
	f, err := l.root.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, stateFileMode)
	if err != nil {
		return err
	}
	record := append(slices.Clone(line), '\n')
	if tornEnd(f) {
		record = append([]byte{'\n'}, record...)
	}
	_, err = f.Write(record)
	return errors.Join(err, f.Close())
}

// tornEnd reports whether a crash left f without its last newline, which would
// join the next line to the broken one.
func tornEnd(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false
	}
	last := make([]byte, 1)
	_, err = f.ReadAt(last, fi.Size()-1)
	return err == nil && last[0] != '\n'
}

// read returns folder's lines, oldest first.
func (l *lineLog) read(folder string) ([][]byte, error) {
	if !folderOK(folder) {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readLocked(folder)
}

func (l *lineLog) readLocked(folder string) ([][]byte, error) {
	var out [][]byte
	path := filepath.Join(folder, l.file)
	for _, name := range []string{path + lineLogOld, path} {
		lines, err := l.readFile(name)
		if err != nil {
			return nil, err
		}
		out = append(out, lines...)
	}
	return out, nil
}

// readFile returns the lines of one file, or none when it is missing.
func (l *lineLog) readFile(name string) ([][]byte, error) {
	if err := l.regular(name); err != nil {
		return nil, err
	}
	data, err := l.root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for line := range bytes.Lines(data) {
		if line = bytes.TrimSpace(line); len(line) > 0 {
			out = append(out, line)
		}
	}
	return out, nil
}

// remove deletes folder and everything in it.
func (l *lineLog) remove(folder string) error {
	if !folderOK(folder) {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.root.RemoveAll(folder)
}

// prune drops every line keep refuses, and a folder that has none left. It
// takes the lock for one folder at a time, so an alert that reads another waits
// for that one only.
func (l *lineLog) prune(keep func([]byte) bool) error {
	entries, err := fs.ReadDir(l.root.FS(), ".")
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if entry.IsDir() {
			errs = append(errs, l.pruneFolder(entry.Name(), keep))
		}
	}
	return errors.Join(errs...)
}

func (l *lineLog) pruneFolder(folder string, keep func([]byte) bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Each file is rewritten in place, so neither outgrows its limit.
	path := filepath.Join(folder, l.file)
	left := 0
	for _, name := range []string{path + lineLogOld, path} {
		n, err := l.pruneFile(name, keep)
		if err != nil {
			return err
		}
		left += n
	}
	if left == 0 {
		// Remove refuses a folder that still holds another file.
		_ = l.root.Remove(folder)
	}
	return nil
}

// pruneFile returns how many lines are left. A file without any is removed.
func (l *lineLog) pruneFile(name string, keep func([]byte) bool) (int, error) {
	lines, err := l.readFile(name)
	if err != nil {
		return 0, err
	}
	kept := slices.DeleteFunc(slices.Clone(lines), func(line []byte) bool { return !keep(line) })
	if len(kept) == 0 {
		if rmErr := l.root.Remove(name); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			return 0, rmErr
		}
		return 0, nil
	}
	if len(kept) == len(lines) {
		return len(kept), nil
	}
	tmp := name + ".tmp"
	_ = l.root.Remove(tmp)
	if writeErr := l.root.WriteFile(tmp, append(bytes.Join(kept, []byte("\n")), '\n'), stateFileMode); writeErr != nil {
		return 0, writeErr
	}
	return len(kept), l.root.Rename(tmp, name)
}
