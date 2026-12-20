package store

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Backup writes the stash in dir to a new .tgz file and returns the number of
// files in it. It changes nothing in the stash and may run beside the web UI:
// the database goes in as a copy made by SQLite. That copy comes first, so an
// image made meanwhile is at worst a file too many. The archive has one folder,
// a stash like any other. It appears under its name only when it is complete.
func Backup(ctx context.Context, dir, file string) (files int, err error) {
	dbPath := filepath.Join(dir, "database.sqlite")
	if _, err := os.Stat(dbPath); err != nil {
		return 0, fmt.Errorf("no stash to back up: %w", err)
	}
	if err := unused(file); err != nil {
		return 0, err
	}
	if in, err := inside(filepath.Dir(file), dir); err != nil {
		return 0, err
	} else if in {
		return 0, errors.New("the backup would be inside the stash, and in the next backup too: choose another folder")
	}
	tmp, err := os.MkdirTemp(filepath.Dir(file), ".sloppator-backup-") // 0700
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true, Path: dbPath}).String()+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	dbCopy := filepath.Join(tmp, "database.sqlite")
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, dbCopy); err != nil {
		return 0, fmt.Errorf("copy of the database: %w", err)
	}
	if err := os.Chmod(dbCopy, 0o600); err != nil {
		return 0, err
	}

	part := filepath.Join(tmp, "backup.tgz")
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // the password hash and API key are in it
	if err != nil {
		return 0, err
	}
	defer out.Close()
	gz, _ := gzip.NewWriterLevel(out, gzip.BestSpeed) // images do not get smaller anyway
	a := &archive{ctx: ctx, tw: tar.NewWriter(gz)}

	top := strings.TrimLeft(filepath.Base(dir), "./")
	if top == "" {
		top = "stash"
	}
	info, err := os.Stat(dir)
	if err != nil {
		return 0, err
	}
	if err := a.header(info, top); err != nil {
		return 0, err
	}
	if err := a.add(dbCopy, top+"/database.sqlite", nil); err != nil {
		return 0, err
	}
	if err := a.folder(dir, top, []fs.FileInfo{info}); err != nil {
		return 0, err
	}
	for _, finish := range []func() error{a.tw.Close, gz.Close, out.Sync, out.Close} {
		if err := finish(); err != nil {
			return 0, err
		}
	}
	if err := unused(file); err != nil {
		return 0, err
	}
	return a.files, os.Rename(part, file)
}

// unused is an error when there is something at path.
func unused(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("%s exists already: choose another name", path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// inside tells whether path is dir or somewhere below it, under any name.
func inside(path, dir string) (bool, error) {
	want, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(info, want) {
			return true, nil
		}
		up := filepath.Dir(path)
		if up == path {
			return false, nil
		}
		path = up
	}
}

type archive struct {
	ctx   context.Context
	tw    *tar.Writer
	files int
}

func (a *archive) header(info fs.FileInfo, name string) error {
	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	h.Name = name
	if info.IsDir() {
		h.Name += "/"
	}
	h.Uid, h.Gid, h.Uname, h.Gname = 0, 0, "", "" // nobody's business
	return a.tw.WriteHeader(h)
}

// folder adds what is in dir. above are the folders it is in, to notice a
// symlink that leads back to one of them.
func (a *archive) folder(dir, name string, above []fs.FileInfo) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if len(above) == 1 && strings.HasPrefix(e.Name(), "database.sqlite") {
			continue // the copy is in already
		}
		if err := a.add(filepath.Join(dir, e.Name()), name+"/"+e.Name(), above); err != nil {
			return err
		}
	}
	return nil
}

// add follows symlinks, as the images may be on another disk.
func (a *archive) add(path, name string, above []fs.FileInfo) error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); errors.Is(lerr, fs.ErrNotExist) {
			return nil // deleted meanwhile
		}
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		for _, up := range above {
			if os.SameFile(up, info) {
				return fmt.Errorf("%s leads back to a folder it is in", path)
			}
		}
		if err := a.header(info, name); err != nil {
			return err
		}
		return a.folder(path, name, append(above[:len(above):len(above)], info))
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil { // the size of the file that is read
		return err
	}
	if err := a.header(info, name); err != nil {
		return err
	}
	if _, err := io.CopyN(a.tw, f, info.Size()); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	a.files++
	return nil
}
