package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/version"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

// partialPrefix prefixes the folder a backup is written into before it is
// published under its name.
const partialPrefix = ".partial-"

// sweep deletes what a crash or a kill left of backups unpublished, and of
// archives being verified: the files and folders of the backup folder whose
// names have one of the prefixes passed.
func (b *backups) sweep(prefixes ...string) {
	entries, err := os.ReadDir(b.srv.conf.Backup.Folder)
	if err != nil {
		return
	}
	for _, e := range entries {
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(e.Name(), p) }) {
			path := filepath.Join(b.srv.conf.Backup.Folder, e.Name())
			if err := os.RemoveAll(path); err != nil {
				b.log().Error("Delete an unfinished backup: "+err.Error(), "path", path)
			} else {
				b.log().Info("Deleted an unfinished backup.", "path", path)
			}
		}
	}
}

// backupReason returns reason as the name of a backup holds it: lower case
// letters, digits and dashes, "manual" if it has none.
func backupReason(reason string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(reason)) {
		if sb.Len() >= 32 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			sb.WriteRune(r)
		case sb.Len() > 0 && !strings.HasSuffix(sb.String(), "-"):
			sb.WriteByte('-')
		}
	}
	if s := strings.Trim(sb.String(), "-"); s != "" {
		return s
	}
	return "manual"
}

// verificationName returns the name of v in config.toml.
func verificationName(v mcdb.Verification) string {
	switch v {
	case mcdb.VerifyFull:
		return "full"
	case mcdb.VerifyOff:
		return "off"
	default:
		return "record"
	}
}

// name returns the name of a backup created at t for reason: its time in
// UTC, then reason, as 2026-11-04T14-00-00Z-manual, with a number after
// if the folder holds one of that name already.
func (b *backups) name(ctx context.Context, t time.Time, reason string) (string, error) {
	base := t.UTC().Format("2006-01-02T15-04-05Z") + "-" + reason
	name := base
	for i := 2; ; i++ {
		if err := context.Cause(ctx); err != nil {
			return "", err
		}
		path := filepath.Join(b.srv.conf.Backup.Folder, name)
		_, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			_, err = os.Lstat(path + zipExtension)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return name, nil
		}
		// A lookup failure other than a collision may affect every suffix.
		if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// write writes the backup of info into the folder partial: the copy of the
// world in world/, the files of the admin lists in admin/, and backup.json.
func (b *backups) write(ctx context.Context, snap worldSnapshotter, partial string, info *BackupInfo) error {
	if err := os.Mkdir(partial, 0755); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	res, err := snap.Snapshot(ctx, filepath.Join(partial, backupWorld), mcdb.SnapshotOptions{Verify: b.srv.conf.Backup.Verify})
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	for _, r := range res.Raced {
		b.log().Debug("The copy of the world raced its database and was made again.", "reason", r)
	}
	info.Checkpoint, info.Files, info.Bytes, info.Linked = res.Checkpoint, res.Files, res.Bytes, res.Linked
	if info.Admin, err = b.copyAdmin(filepath.Join(partial, backupAdmin)); err != nil {
		return fmt.Errorf("backup: copy the admin lists: %w", err)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

// The folders of a backup: the copy of the world, and the files of the
// admin lists.
const (
	backupWorld = "world"
	backupAdmin = "admin"
	// backupJSON describes a backup in its folder.
	backupJSON = "backup.json"
)

// adminFiles returns the paths of the files of the admin lists of the
// server: the whitelist, the operators, the bans, the known players, and
// the permissions beside them if there are any.
func (b *backups) adminFiles() []string {
	srv := b.srv
	var paths []string
	if srv.whitelist != nil && srv.whitelist.filePath != "" {
		paths = append(paths, srv.whitelist.filePath)
	}
	if srv.operators != nil {
		paths = append(paths, srv.operators.filePath)
	}
	if srv.bans != nil {
		paths = append(paths, srv.bans.file)
	}
	if srv.known != nil {
		paths = append(paths, srv.known.path)
	}
	if srv.roles != nil && srv.roles.file != "" {
		paths = append(paths, srv.roles.file)
	}
	paths = slices.DeleteFunc(paths, func(p string) bool { return p == "" })
	if len(paths) > 0 {
		paths = append(paths, filepath.Join(filepath.Dir(paths[0]), "permissions.json"))
	}
	return paths
}

// copyAdmin copies the files of the admin lists into the folder dst and
// returns their names. Each is replaced whole when written (writeFileAtomic),
// so that a copy holds it whole, as it was before or after a write. Files
// missing are left out.
func (b *backups) copyAdmin(dst string) ([]string, error) {
	if err := os.Mkdir(dst, 0755); err != nil {
		return nil, err
	}
	var names []string
	seen := map[string]bool{}
	for _, path := range b.adminFiles() {
		name := filepath.Base(path)
		if seen[name] {
			continue
		}
		seen[name] = true
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := writeSynced(filepath.Join(dst, name), data); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, syncFolder(dst)
}

// writeSynced writes data to the new file path and syncs it.
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncFolder syncs the folder at path, so that the files made and renamed
// in it reach the disk. Not every file system syncs a folder: an error of
// it is not one of the files.
func syncFolder(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	_ = d.Sync()
	return d.Close()
}

// backupFile is backup.json, which describes a backup.
type backupFile struct {
	Name       string            `json:"name"`
	Created    time.Time         `json:"created"`
	Reason     string            `json:"reason"`
	By         string            `json:"by"`
	ByKind     string            `json:"byKind,omitempty"`
	Adamant    string            `json:"adamant"`
	Commit     string            `json:"commit,omitempty"`
	Minecraft  string            `json:"minecraft"`
	Format     string            `json:"format"`
	World      string            `json:"world"`
	Checkpoint *backupCheckpoint `json:"checkpoint,omitempty"`
	Files      int               `json:"files"`
	Bytes      int64             `json:"bytes"`
	Linked     int               `json:"linked"`
	Verified   string            `json:"verified"`
	Took       string            `json:"took"`
	Admin      []string          `json:"admin"`
}

// backupCheckpoint is the checkpoint a backup holds, in backup.json.
type backupCheckpoint struct {
	ID   uint64    `json:"id"`
	Time time.Time `json:"time"`
}

// fileOf returns the backup.json of info.
func fileOf(info BackupInfo) backupFile {
	f := backupFile{
		Name: info.Name, Created: info.Created, Reason: info.Reason, By: info.By.String(), ByKind: string(info.By.Kind),
		Minecraft: version.Minecraft, Format: info.Format.String(), World: backupWorld,
		Files: info.Files, Bytes: info.Bytes, Linked: info.Linked, Verified: info.Verified,
		Took: fmt.Sprintf("%.2fs", info.Took.Seconds()), Admin: info.Admin,
	}
	if f.Admin == nil {
		f.Admin = []string{}
	}
	f.Adamant, f.Commit = buildVersion()
	if info.Checkpoint.ID != 0 {
		f.Checkpoint = &backupCheckpoint{ID: info.Checkpoint.ID, Time: info.Checkpoint.Time}
	}
	return f
}

// infoOf returns the BackupInfo of the backup.json f of the backup at path.
func infoOf(f backupFile, path string) BackupInfo {
	info := BackupInfo{
		Name: f.Name, Path: path, Created: f.Created, Reason: f.Reason, By: Actor{Kind: ActorKind(f.ByKind), Name: f.By},
		Files: f.Files, Bytes: f.Bytes, Linked: f.Linked, Verified: f.Verified,
	}
	if f.Format == BackupZip.String() {
		info.Format = BackupZip
	}
	info.Took, _ = time.ParseDuration(f.Took)
	if f.Checkpoint != nil {
		info.Checkpoint = mcdb.CheckpointRecord{ID: f.Checkpoint.ID, Time: f.Checkpoint.Time}
	}
	info.Admin = f.Admin
	return info
}

// buildVersion returns the version of the module of the program and its
// commit, as the build records them.
func buildVersion() (ver, commit string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown", ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			commit = s.Value
		}
	}
	return info.Main.Version, commit
}

// publish writes backup.json into the folder partial and publishes the
// backup under its name.
func (b *backups) publish(ctx context.Context, partial string, info *BackupInfo) error {
	data, err := json.MarshalIndent(fileOf(*info), "", "  ")
	if err != nil {
		return err
	}
	if err := writeSynced(filepath.Join(partial, backupJSON), append(data, '\n')); err != nil {
		return fmt.Errorf("backup: write %s: %w", backupJSON, err)
	}
	if err := syncFolder(partial); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	folder := b.srv.conf.Backup.Folder
	info.Path = filepath.Join(folder, info.Name)
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := os.Rename(partial, info.Path); err != nil {
		return fmt.Errorf("backup: publish: %w", err)
	}
	if err := syncFolder(folder); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}
