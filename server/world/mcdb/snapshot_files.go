package mcdb

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
)

// mkdir makes the directory dir of the copy.
func (c *snapshotCopy) mkdir(dir string) error {
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	c.dirs = append(c.dirs, dir)
	return nil
}

// levelDat copies level.dat and level.dat_old. Being copied before the
// database, level.dat is never newer than the copy of the database, and
// Open restores one older than its last checkpoint from it. It returns the
// name of the world, from the level.dat copied, or "" if none could be read.
func (c *snapshotCopy) levelDat() (string, error) {
	src, dst := filepath.Join(c.src, "level.dat"), filepath.Join(c.dst, "level.dat")
	copied := false
	for i := 0; ; i++ {
		_, err := c.copyFile(src, dst)
		if err == nil {
			copied = true
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// level.dat is missing while being replaced, or the world has never written one.
		if _, err := os.Lstat(src + "_new"); errors.Is(err, fs.ErrNotExist) {
			// Re-check src in case level.dat_new was renamed into place between
			// copyFile and os.Lstat(src+"_new").
			if _, serr := os.Lstat(src); serr == nil {
				if i == 100 {
					return "", raced("level.dat stayed missing while being written")
				}
				continue
			} else if !errors.Is(serr, fs.ErrNotExist) {
				return "", serr
			}
			break
		} else if err != nil {
			return "", err
		} else if i == 100 {
			return "", raced("level.dat stayed missing while being written")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := c.copyFile(src+"_old", dst+"_old"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if !copied {
		return "", nil
	}
	var data leveldat.Data
	if err := decodeLevelDat(dst, "level.dat", &data); err != nil {
		return "", nil
	}
	return data.LevelName, nil
}

// worldFiles copies the files and folders of the world beside its
// database: levelname.txt, written with name if not "", world_icon.jpeg,
// the pack lists, behavior_packs and resource_packs, and any other. LOCK and
// LOG are LevelDB's own and stay out.
func (c *snapshotCopy) worldFiles(name string) error {
	entries, err := os.ReadDir(c.src)
	if err != nil {
		return err
	}
	dst, _ := filepath.Abs(c.dst)
	for _, e := range entries {
		switch e.Name() {
		case "db", "level.dat", "level.dat_old", "level.dat_old_new", "level.dat_new", "levelname.txt.tmp":
			continue
		case "levelname.txt":
			if name != "" {
				// mcdb writes it in place: a copy could catch it half
				// written. It holds the name in level.dat.
				if err := c.writeFile(filepath.Join(c.dst, e.Name()), []byte(name)); err != nil {
					return err
				}
				continue
			}
		}
		from := filepath.Join(c.src, e.Name())
		if abs, _ := filepath.Abs(from); abs == dst || strings.HasPrefix(dst, abs+string(filepath.Separator)) {
			// The copy itself, if made inside the world.
			continue
		}
		if err := c.copyTree(from, filepath.Join(c.dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies the file or folder src to dst. A symbolic link is copied
// as the file it links to; one to a folder is left out.
func (c *snapshotCopy) copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return c.mkdir(to)
		case d.Type()&fs.ModeSymlink != 0:
			fi, err := os.Stat(path)
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
		case !d.Type().IsRegular():
			return nil
		}
		_, err = c.copyFile(path, to)
		return err
	})
}

// copyChunk is how much a copy of a file copies between two checks that the
// context of the snapshot is not done.
const copyChunk = 8 << 20

// copyFile copies the file src to dst, which must not exist, and syncs it.
// It returns the bytes copied.
func (c *snapshotCopy) copyFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return 0, err
	}
	var n int64
	for {
		if err := c.ctx.Err(); err != nil {
			_ = out.Close()
			return n, err
		}
		k, err := io.CopyN(out, in, copyChunk)
		n += k
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			_ = out.Close()
			return n, err
		}
	}
	return n, c.closeFile(out, n)
}

// writeFile writes data to the file dst of the copy, which must not exist,
// and syncs it.
func (c *snapshotCopy) writeFile(dst string, data []byte) error {
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		_ = out.Close()
		return err
	}
	return c.closeFile(out, int64(len(data)))
}

// closeFile syncs and closes the file f of the copy, of n bytes written.
func (c *snapshotCopy) closeFile(f *os.File, n int64) error {
	err := f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	c.res.Files++
	c.res.Bytes += n
	c.res.Copied += n
	return nil
}

// copyLog copies the log src, a journal or a manifest of LevelDB, as long
// as it is when opened, to dst, which must not exist, up to the end of its
// last whole record: a record LevelDB was appending while it was copied is
// left out. f is called with the first keep bytes of each record copied,
// all of them if keep is negative. A chunk whose checksum does not match is
// an error: what LevelDB wrote is never changed.
func (c *snapshotCopy) copyLog(src, dst string, keep int, f func(rec []byte) error) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	n, err := scanLog(c.ctx, in, fi.Size(), out, keep, f)
	if err == nil && n < fi.Size() {
		err = out.Truncate(n)
	}
	if err != nil {
		_ = out.Close()
		return err
	}
	return c.closeFile(out, n)
}
