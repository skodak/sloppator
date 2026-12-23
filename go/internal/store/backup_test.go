package store

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unpack extracts a backup and returns the folder it is in.
func unpack(t *testing.T, file string) string {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	to := t.TempDir()
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return to
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(to, h.Name)
		if h.Typeflag == tar.TypeDir {
			err = os.Mkdir(path, 0o700)
		} else {
			var b []byte
			if b, err = io.ReadAll(tr); err == nil {
				var out *os.File
				if out, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
					_, err = out.Write(b)
					out.Close()
				}
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".my stash")
	st, err := Open(dir) // stays open, with its last changes only in the -wal file
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateFolder(0, "Comic"); err != nil {
		t.Fatal(err)
	}
	disk := t.TempDir() // the images of a prompt on another disk
	for path, text := range map[string]string{
		filepath.Join(dir, "password"): "hash", filepath.Join(dir, "config.json"): "{}", filepath.Join(disk, "a.png"): "picture",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "prompts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(disk, filepath.Join(dir, "prompts", "12")); err != nil {
		t.Fatal(err)
	}
	ctx, outDir := context.Background(), t.TempDir()
	file := filepath.Join(outDir, "b.tgz")
	n, err := Backup(ctx, dir, file)
	if err != nil || n != 4 {
		t.Fatalf("%d files, %v", n, err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Errorf("others may read it: %v", info.Mode())
	}
	got := filepath.Join(unpack(t, file), "my stash")
	for path, want := range map[string]string{"password": "hash", "config.json": "{}", "prompts/12/a.png": "picture"} {
		if b, err := os.ReadFile(filepath.Join(got, path)); string(b) != want {
			t.Errorf("%s: %q, %v", path, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(got, "database.sqlite-wal")); err == nil {
		t.Error("the -wal file is in it")
	}
	back, err := Open(got)
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	if fs, err := back.AllFolders(); err != nil || len(fs) != 1 || fs[0].Name != "Comic" {
		t.Errorf("folders %v, %v", fs, err)
	}

	// What it refuses, leaving nothing behind.
	before, _ := os.ReadFile(file)
	if _, err := Backup(ctx, dir, file); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Errorf("overwrites: %v", err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Error("the old backup changed")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Backup(ctx, dir, filepath.Join(link, "prompts", "b.tgz")); err == nil || !strings.Contains(err.Error(), "inside") {
		t.Errorf("into the stash: %v", err)
	}
	none := filepath.Join(outDir, "none")
	if _, err := Backup(ctx, none, filepath.Join(outDir, "c.tgz")); err == nil {
		t.Error("backs up a stash that is not there")
	}
	if _, err := os.Stat(none); err == nil {
		t.Error("makes a stash")
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := Backup(stopped, dir, filepath.Join(outDir, "c.tgz")); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "prompts", "loop")); err != nil {
		t.Fatal(err)
	}
	if _, err := Backup(ctx, dir, filepath.Join(outDir, "c.tgz")); err == nil || !strings.Contains(err.Error(), "leads back") {
		t.Errorf("loop: %v", err)
	}
	if left, _ := os.ReadDir(outDir); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}
