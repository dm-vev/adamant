package leveldat

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// fileSystem holds the file operations WriteFile does, so that tests can make
// any one of them fail.
type fileSystem struct {
	open    func(name string) (io.ReadCloser, error)
	create  func(name string) (file, error)
	rename  func(oldpath, newpath string) error
	remove  func(name string) error
	syncDir func(dir string) error
}

// file is a file opened for writing by a fileSystem.
type file interface {
	io.Writer
	Sync() error
	Close() error
}

// osFS is the fileSystem of the operating system.
var osFS = fileSystem{
	open: func(name string) (io.ReadCloser, error) {
		return os.Open(name)
	},
	create: func(name string) (file, error) {
		return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	},
	rename:  os.Rename,
	remove:  os.Remove,
	syncDir: syncDir,
}

// syncDir syncs the directory at dir, so that the renames of files in it
// reach the disk.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		// A directory cannot be opened for syncing on Windows, where NTFS
		// journals renames itself.
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// writeFileAtomic replaces the file at name with data, keeping the file it
// replaces as name+"_old". The new file is written to name+"_new" and synced,
// the previous file at name (if any) is copied to name+"_old_new", synced, and
// atomically renamed to name+"_old", and finally name+"_new" is atomically
// renamed to name and the directory is synced. Thus name never disappears
// during the replacement.
func (fsys fileSystem) writeFileAtomic(name string, data []byte) error {
	tmp, old, oldTmp := name+"_new", name+"_old", name+"_old_new"
	f, err := fsys.create(tmp)
	if err != nil {
		return fmt.Errorf("level.dat: create %v: %w", filepath.Base(tmp), err)
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = fsys.remove(tmp)
		return fmt.Errorf("level.dat: write %v: %w", filepath.Base(tmp), err)
	}

	if prev, err := fsys.open(name); err == nil {
		backup, berr := fsys.create(oldTmp)
		if berr != nil {
			_ = prev.Close()
			_ = fsys.remove(tmp)
			return fmt.Errorf("level.dat: create %v: %w", filepath.Base(oldTmp), berr)
		}
		if _, berr = io.Copy(backup, prev); berr == nil {
			berr = backup.Sync()
		}
		if cerr := backup.Close(); berr == nil {
			berr = cerr
		}
		_ = prev.Close()
		if berr != nil {
			_ = fsys.remove(oldTmp)
			_ = fsys.remove(tmp)
			return fmt.Errorf("level.dat: write %v: %w", filepath.Base(oldTmp), berr)
		}
		if err := fsys.rename(oldTmp, old); err != nil {
			_ = fsys.remove(oldTmp)
			_ = fsys.remove(tmp)
			return fmt.Errorf("level.dat: keep previous file as %v: %w", filepath.Base(old), err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		_ = fsys.remove(tmp)
		return fmt.Errorf("level.dat: open previous file %v: %w", filepath.Base(name), err)
	}

	if err := fsys.rename(tmp, name); err != nil {
		_ = fsys.remove(tmp)
		return fmt.Errorf("level.dat: rename %v to %v: %w", filepath.Base(tmp), filepath.Base(name), err)
	}
	if err := fsys.syncDir(filepath.Dir(name)); err != nil {
		return fmt.Errorf("level.dat: sync directory: %w", err)
	}
	return nil
}
