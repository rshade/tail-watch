package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLineLogLimits(t *testing.T) {
	t.Parallel()
	c, _, dir := changeFixture(t)
	c.files.maxBytes = 100
	for i := range 50 {
		if err := c.files.append("nas", fmt.Appendf(nil, `{"n":%d}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := c.files.read("nas")
	if err != nil || len(lines) < 10 || len(lines) > 22 || string(lines[len(lines)-1]) != `{"n":49}` {
		t.Fatalf("%d lines, %v", len(lines), err)
	}
	if err = os.WriteFile(filepath.Join(dir, "nas", changesFile), []byte("{\"at\":\"20\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.recent("nas", "", time.Time{}); len(got) != 0 {
		t.Fatalf("a torn line was read: %v", got)
	}
}

func TestLineLogStaysInItsFolder(t *testing.T) {
	t.Parallel()
	c, _, dir := changeFixture(t)
	outside := filepath.Join(filepath.Dir(dir), "targets.json")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "../x", "a/b", "/etc", strings.Repeat("a", 300)} {
		if err := c.files.append(name, []byte("x")); err == nil {
			t.Errorf("%q was accepted", name)
		}
		c.forget(name)
	}
	if err := os.Symlink(filepath.Dir(dir), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nas"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "nas", changesFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nas", filepath.Join(dir, "sibling")); err != nil {
		t.Fatal(err)
	}
	if err := c.files.append("other", []byte("theirs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "neighbor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../other/"+changesFile, filepath.Join(dir, "neighbor", changesFile)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"linked", "nas", "sibling", "neighbor"} {
		if err := c.files.append(name, []byte("x")); err == nil {
			t.Errorf("wrote through the symlink in %q", name)
		}
		if lines, _ := c.files.read(name); len(lines) != 0 {
			t.Errorf("read through the symlink in %q", name)
		}
	}
	c.prune()
	c.forget("linked")
	c.forget("nas")
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Fatalf("outside file: %q %v", data, err)
	}
}

func TestLineLogRotation(t *testing.T) {
	t.Parallel()
	c, _, dir := changeFixture(t)
	c.files.maxBytes = 100
	for range 1000 {
		if err := c.files.append("nas", []byte(`{"a":"0123456789"}`)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(filepath.Join(dir, "nas"))
	if err != nil || len(files) != 2 {
		t.Fatalf("files %v %v", files, err)
	}
	for _, file := range files {
		if fi, statErr := file.Info(); statErr != nil || fi.Mode().Perm() != 0o600 || fi.Size() > 100 {
			t.Errorf("%s: %v %v", file.Name(), fi, statErr)
		}
	}
}

// TestLineLogAfterACrash covers a line cut short by a crash: the next one must
// not be joined to it.
func TestLineLogAfterACrash(t *testing.T) {
	t.Parallel()
	c, clock, dir := changeFixture(t)
	c.write("nas", newChange(changeOffline, clock.Now(), "nas"))
	path := filepath.Join(dir, "nas", changesFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(data, data[:20]...), 0o600); err != nil {
		t.Fatal(err)
	}
	c.write("nas", newChange(changeOnline, clock.Now(), "nas"))
	if got := kinds(c.recent("nas", "", time.Time{})); got != "nas:offline nas:online" {
		t.Errorf("around a torn line: %q", got)
	}
}

// TestPruneKeepsTheSizeLimit prunes two nearly full files that each lose one line.
func TestPruneKeepsTheSizeLimit(t *testing.T) {
	t.Parallel()
	c, _, dir := changeFixture(t)
	c.files.maxBytes = 100
	for i := range 9 {
		if err := c.files.append("nas", fmt.Appendf(nil, `{"a":"012345678%d"}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	before, err := c.files.read("nas")
	if err != nil || len(before) != 9 {
		t.Fatalf("%d lines, %v", len(before), err)
	}
	if err = c.files.prune(func(line []byte) bool { return !bytes.Equal(line, before[0]) }); err != nil {
		t.Fatal(err)
	}
	after, err := c.files.read("nas")
	if err != nil || len(after) != 8 || !bytes.Equal(after[0], before[1]) || !bytes.Equal(after[7], before[8]) {
		t.Fatalf("kept %q, %v", after, err)
	}
	for _, name := range []string{changesFile, changesFile + lineLogOld} {
		if fi, statErr := os.Stat(filepath.Join(dir, "nas", name)); statErr != nil || fi.Size() > 100 {
			t.Errorf("%s: %v %v", name, fi, statErr)
		}
	}
}
