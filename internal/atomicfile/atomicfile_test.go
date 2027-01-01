// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "token.json")
	var synced []string
	orig := syncDir
	syncDir = func(dir string) { synced = append(synced, dir); orig(dir) }
	t.Cleanup(func() { syncDir = orig })
	for _, text := range []string{"one", "two"} {
		if err := Write(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != text {
			t.Fatalf("read %q, %v, want %q", b, err, text)
		}
	}
	if len(synced) != 2 || synced[0] != filepath.Dir(path) {
		t.Errorf("directories synced: %v, want %s after each rename", synced, filepath.Dir(path))
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("%d files in the directory, want one", len(files))
	}
}

// What is there already needs no write, a symlink stays one.
func TestWriteKeepsWhatItCan(t *testing.T) {
	dir := t.TempDir()
	file, link := filepath.Join(dir, "token.json"), filepath.Join(dir, "link.json")
	if err := Write(file, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	before, _ := os.Stat(file)
	if err := Write(link, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(file); !os.SameFile(before, after) {
		t.Error("the same content was written again")
	}
	if err := Write(link, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if b, _ := os.ReadFile(file); string(b) != "two" {
		t.Errorf("the file holds %q", b)
	}
	// Keys written by an older release with a wider mode are tightened.
	if err := os.Chmod(file, 0o644); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	if err := Write(file, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

// Only old files of exactly this name are left behind by a killed process; a
// young one may be another process writing.
func TestRemoveLeftovers(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * leftoverAge)
	for name, at := range map[string]time.Time{
		".token-1.tmp": old, ".token-2.tmp": time.Now(), ".schedules-1.tmp": old, "token.json": old,
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	RemoveLeftovers(filepath.Join(dir, "token.json"))
	for name, want := range map[string]bool{
		".token-1.tmp": false, ".token-2.tmp": true, ".schedules-1.tmp": true, "token.json": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", name, err == nil, want)
		}
	}
}
