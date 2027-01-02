package server

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/config"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/world"
)

// maxChunkRadius is the largest Players.MaximumChunkRadius a UserConfig
// may set: the largest render distance of the game's clients. A larger one
// serves no client of the game, and lets a modified client have the server
// load and send an area of its choosing.
const maxChunkRadius = 96

// maxGeneratorWorkers is the largest World.GeneratorWorkers a UserConfig
// may set. The generators hold caches of a size proportional to the
// workers, which no host has the cores for beyond it.
const maxGeneratorWorkers = 1024

// Check adds the problems of the values of uc to p, as package
// server/config describes: the values Config refuses, those it falls back
// from, and those out of their bounds. A key of config.toml the server
// reads has its bounds declared here.
func (uc UserConfig) Check(p *config.Problems) {
	if v := strings.TrimSpace(uc.Server.IdentityKey); v != "" {
		_, err := identity.ParseMode(v)
		p.Add("Server.IdentityKey", err)
	}
	if v := strings.TrimSpace(uc.Server.ReconnectPolicy); v != "" {
		if _, ok := parseReconnectPolicy(v); !ok {
			p.Warnf("Server.ReconnectPolicy", `Server.ReconnectPolicy = %q: want "kick-joining" or "kick-existing"; the server kicks the existing player`, uc.Server.ReconnectPolicy)
		}
	}

	// "0s" or less waits for ever for a client to spawn.
	config.Duration(p, "Server.SpawnTimeout", uc.Server.SpawnTimeout)

	if uc.World.SaveData {
		config.Folder(p, "World.Folder", uc.World.Folder)
	}
	_, err := world.ParseChunkSaving(uc.World.SaveChunks)
	p.Add("World.SaveChunks", err)
	// Every save stops the worlds at one instant: more than one a second
	// would keep them stopped. Zero or less saves only on /save-all and at
	// stop.
	if d, ok := config.Duration(p, "World.SaveInterval", uc.World.SaveInterval); ok && d > 0 && d < time.Second {
		p.Errorf("World.SaveInterval", `World.SaveInterval = %q: want 1s or more, or "0s" to save only on /save-all and at stop`, uc.World.SaveInterval)
	}
	_, err = world.ParseGeneratorProfile(uc.World.GeneratorProfile)
	p.Add("World.GeneratorProfile", err)
	// Zero or less picks the workers from the CPUs. GeneratorQueueSize is
	// the backlog a warning is logged at, so that any value serves.
	config.AtMost(p, "World.GeneratorWorkers", uc.World.GeneratorWorkers, maxGeneratorWorkers)
	uc.checkDimensions(p)

	// Zero has no limit, and a chunk radius of zero is the default, 12.
	config.AtLeast(p, "Players.MaxCount", uc.Players.MaxCount, 0)
	config.Range(p, "Players.MaximumChunkRadius", uc.Players.MaximumChunkRadius, 0, maxChunkRadius)
	if uc.Players.SaveData {
		config.Folder(p, "Players.Folder", uc.Players.Folder)
	}

	// The operators and the bans are kept in the folder of the whitelist.
	config.File(p, "Whitelist.File", whitelistPath(uc.Whitelist.File))
	uc.checkBackup(p)
	uc.checkPermissions(p)
	uc.checkAudit(p)
	checkBanMessages(p, uc.banMessages())
	config.Range(p, "Bans.IPv6Prefix", uc.Bans.IPv6Prefix, 32, 128)
	if _, err := parseMaxBanDuration(uc.Bans.MaxDuration); err != nil {
		p.Errorf("Bans.MaxDuration", `Bans.MaxDuration = %q: want a duration such as "30d" or "720h", or "0s" for no cap`, uc.Bans.MaxDuration)
	}
}

func (uc UserConfig) checkDimensions(p *config.Problems) {
	dims := Config{DisableOverworld: uc.World.DisableOverworld, DisableNether: uc.World.DisableNether, DisableEnd: uc.World.DisableEnd}
	fallback, ok := dims.firstEnabledDimension()
	if !ok {
		p.Errorf("World.DisableOverworld", "World.DisableOverworld, World.DisableNether and World.DisableEnd: at least one dimension must remain enabled")
		return
	}
	if _, ok := parseDimension(uc.World.DefaultDimension); !ok {
		p.Warnf("World.DefaultDimension", `World.DefaultDimension = %q: want "overworld", "nether" or "end"; players spawn in the %s`, uc.World.DefaultDimension, strings.ToLower(fmt.Sprint(fallback)))
	}
}

// parseMaxBanDuration parses [Bans] MaxDuration: a duration of Go, or one
// of a ban, such as "30d"; "" and "0s" are no cap.
func parseMaxBanDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			return 0, fmt.Errorf("negative duration %q", s)
		}
		return d, nil
	}
	return ParseBanDuration(s)
}

// banMessages returns the BanMessages of [Bans].
func (uc UserConfig) banMessages() BanMessages {
	b := uc.Bans
	return BanMessages{Message: b.Message, IPMessage: b.IPMessage, ReasonMessage: b.ReasonMessage,
		ExpiresMessage: b.ExpiresMessage, DefaultReason: b.DefaultReason, TimeFormat: b.TimeFormat}
}

// checkBackup adds the problems of the [Backup] table of uc to p.
func (uc UserConfig) checkBackup(p *config.Problems) {
	b := uc.Backup
	folder := uc.backupFolder()
	if config.Folder(p, "Backup.Folder", folder) && uc.World.SaveData && inside(folder, uc.World.Folder) {
		p.Errorf("Backup.Folder", "Backup.Folder = %q: it lies inside World.Folder %q, whose copies would hold the backups", folder, uc.World.Folder)
	}
	config.OneOf(p, "Backup.Format", b.Format, backupFormats...)
	// More than one a minute would back up all the time.
	if d, ok := config.Duration(p, "Backup.Interval", b.Interval); ok && d != 0 && d < time.Minute {
		p.Errorf("Backup.Interval", `Backup.Interval = %q: want 1m or more, or "0s" to schedule none`, b.Interval)
	}
	config.AtLeast(p, "Backup.Keep", b.Keep, 1)
	if d, ok := config.Duration(p, "Backup.MaxAge", b.MaxAge); ok {
		config.AtLeast(p, "Backup.MaxAge", d, 0)
	}
	if n, ok := config.Size(p, "Backup.MinFreeSpace", b.MinFreeSpace); ok {
		config.AtLeast(p, "Backup.MinFreeSpace", n, 0)
	}
	config.OneOf(p, "Backup.Verify", b.Verify, "record", "full", "off")
}

// backupFormats are the values of Backup.Format.
var backupFormats = []string{"folder", "zip"}

func (uc UserConfig) backupFolder() string {
	return cmp.Or(strings.TrimSpace(uc.Backup.Folder), "backups")
}

// inside reports whether the path sub is dir or lies inside it.
func inside(sub, dir string) bool {
	s, errS := filepath.Abs(cmp.Or(sub, "."))
	d, errD := filepath.Abs(cmp.Or(dir, "."))
	if errS != nil || errD != nil {
		return false
	}
	within := func(base, path string) bool {
		rel, err := filepath.Rel(base, path)
		return err == nil && filepath.IsLocal(rel)
	}
	return within(d, s) || within(resolveFolder(d), resolveFolder(s))
}

// resolveFolder follows symlinks in the part of an absolute path that
// exists. The world and backup folders may both be created after Check.
func resolveFolder(path string) string {
	for parent := path; ; parent = filepath.Dir(parent) {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			suffix, _ := filepath.Rel(parent, path)
			return filepath.Join(resolved, suffix)
		}
		if !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			return path
		}
	}
}

// checkPermissions adds the problems of [Permissions] to p: every level is
// one of Java's, 0 to 4. A name of Commands no command has is found once
// the commands are registered, by Server.Listen.
func (uc UserConfig) checkPermissions(p *config.Problems) {
	top := int(cmd.MaxLevel)
	config.Range(p, "Permissions.CommandBlockLevel", uc.Permissions.CommandBlockLevel, 0, top)
	config.Range(p, "Permissions.DefaultLevel", uc.Permissions.DefaultLevel, 0, top)
	config.Range(p, "Permissions.OperatorLevel", uc.Permissions.OperatorLevel, 0, top)
	config.Range(p, "Permissions.RoleLevel", uc.Permissions.RoleLevel, 0, top)
	config.OneOf(p, "Permissions.DefaultRole", uc.Permissions.DefaultRole, "member", "visitor")
	for _, name := range slices.Sorted(maps.Keys(uc.Permissions.Commands)) {
		config.Range(p, "Permissions.Commands."+name, uc.Permissions.Commands[name], 0, top)
	}
}

// checkAudit adds the problems of [Audit] to p.
func (uc UserConfig) checkAudit(p *config.Problems) {
	if uc.Audit.Enabled {
		config.File(p, "Audit.File", uc.auditPath())
	}
	config.AtLeast(p, "Audit.Keep", uc.Audit.Keep, 0)
	config.Size(p, "Audit.MaxSize", uc.Audit.MaxSize)
	config.Range(p, "Audit.MinLevel", uc.Audit.MinLevel, 0, int(cmd.MaxLevel))
}

// auditPath returns the path of the audit log of [Audit] File: beside
// ops.json, in the folder of the whitelist, if relative.
func (uc UserConfig) auditPath() string {
	file := strings.TrimSpace(uc.Audit.File)
	if file == "" {
		file = "audit.log"
	}
	if filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(filepath.Dir(whitelistPath(uc.Whitelist.File)), file)
}

// whitelistPath returns the path of the whitelist of the Whitelist.File
// of a UserConfig: "white-list.txt" if it is empty.
func whitelistPath(file string) string {
	if file = strings.TrimSpace(file); file != "" {
		return file
	}
	return "white-list.txt"
}
