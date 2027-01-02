package server

import (
	"cmp"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/config"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/player/playerdb"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

// Config converts a UserConfig to a Config, so that it may be used for creating
// a Server. An error is returned if Check finds problems that keep the
// server from starting, all of them in one error, or if creating data
// providers or loading the whitelist, operators or bans failed. The values
// Check warns of are read as their defaults. The Config has no listener: the
// listeners of the protocol adapters, such as Config.Listener of package
// protocol/bedrock, are appended to its Listeners.
func (uc UserConfig) Config(log *slog.Logger) (Config, error) {
	var problems config.Problems
	uc.Check(&problems)
	if err := problems.Err(false); err != nil {
		return Config{}, err
	}
	parsed, err := uc.parseValues(log)
	if err != nil {
		return Config{}, err
	}

	conf := uc.baseConfig(log, parsed)
	whitelistFile := whitelistPath(uc.Whitelist.File)
	uc.setMessages(&conf)
	if err := uc.openWorldProvider(&conf, log); err != nil {
		return conf, err
	}
	if err := uc.attachAdmission(&conf, whitelistFile, log); err != nil {
		if conf.PlayerProvider != nil {
			_ = conf.PlayerProvider.Close()
			conf.PlayerProvider = nil
		}
		if conf.WorldProvider != nil {
			_ = conf.WorldProvider.Close()
			conf.WorldProvider = nil
		}
		return conf, err
	}
	return conf, nil
}

// parsedValues are the values of a UserConfig that are read from text.
type parsedValues struct {
	defaultDim       world.Dimension
	generatorProfile world.GeneratorProfile
	saveInterval     time.Duration
	saveChunks       world.ChunkSaving
	spawnTimeout     time.Duration
	antiCheat        *anticheat.Config
	identityKey      identity.Mode
}

// parseValues reads the values of the UserConfig that are text, in the order
// the file lists them, and returns the first error.
func (uc UserConfig) parseValues(log *slog.Logger) (parsedValues, error) {
	defaultDim := world.Dimension(world.Overworld)
	if parsed, ok := parseDimension(uc.World.DefaultDimension); ok {
		defaultDim = parsed
	}

	generatorProfile, err := world.ParseGeneratorProfile(uc.World.GeneratorProfile)
	if err != nil {
		return parsedValues{}, err
	}
	saveInterval, err := parseSaveInterval(uc.World.SaveInterval)
	if err != nil {
		return parsedValues{}, err
	}

	saveChunks, err := world.ParseChunkSaving(uc.World.SaveChunks)
	if err != nil {
		return parsedValues{}, err
	}

	spawnTimeout, err := parseSpawnTimeout(uc.Server.SpawnTimeout)
	if err != nil {
		return parsedValues{}, err
	}
	antiCheat, err := uc.AntiCheat.Config(log)
	if err != nil {
		return parsedValues{}, err
	}

	identityKey := identity.Auto
	if value := strings.TrimSpace(uc.Server.IdentityKey); value != "" {
		if identityKey, err = identity.ParseMode(value); err != nil {
			return parsedValues{}, err
		}
	}
	return parsedValues{
		defaultDim:       defaultDim,
		generatorProfile: generatorProfile,
		saveInterval:     saveInterval,
		saveChunks:       saveChunks,
		spawnTimeout:     spawnTimeout,
		antiCheat:        antiCheat,
		identityKey:      identityKey,
	}, nil
}

// baseConfig makes the Config of the fields of the UserConfig and the values
// read from it, before any provider is opened.
func (uc UserConfig) baseConfig(log *slog.Logger, p parsedValues) Config {
	return Config{
		Log:                   log,
		Name:                  uc.Server.Name,
		IdentityKey:           p.identityKey,
		ReconnectPolicy:       ReconnectKickExisting,
		SpawnTimeout:          p.spawnTimeout,
		SpawnTimeoutMessage:   uc.Server.SpawnTimeoutMessage,
		MaxPlayers:            uc.Players.MaxCount,
		MaxChunkRadius:        uc.Players.MaximumChunkRadius,
		OverworldSeed:         uc.World.Seed,
		SaveInterval:          p.saveInterval,
		GeneratorProfile:      p.generatorProfile,
		SaveChunks:            p.saveChunks,
		GeneratorWorkers:      uc.World.GeneratorWorkers,
		GeneratorQueueSize:    uc.World.GeneratorQueueSize,
		Regions:               uc.World.Regions,
		DisableOverworld:      uc.World.DisableOverworld,
		DisableNether:         uc.World.DisableNether,
		DisableEnd:            uc.World.DisableEnd,
		DefaultDimension:      p.defaultDim,
		PortalDisabledMessage: uc.World.PortalDisabledMessage,
		AntiCheat:             p.antiCheat,
		Backup:                uc.backupConfig(),
		Permissions:           uc.permissionConfig(),
		Audit:                 uc.auditConfig(),
	}
}

// setMessages sets the join and quit messages, unless the UserConfig turns
// them off, and the reconnect policy it names.
func (uc UserConfig) setMessages(conf *Config) {
	if !uc.Server.DisableJoinQuitMessages {
		conf.JoinMessage, conf.QuitMessage = chat.MessageJoin, chat.MessageQuit
	}
	if parsed, ok := parseReconnectPolicy(uc.Server.ReconnectPolicy); ok {
		conf.ReconnectPolicy = parsed
	}
}

// openWorldProvider opens the world provider of the UserConfig if it saves
// the world data.
func (uc UserConfig) openWorldProvider(conf *Config, log *slog.Logger) error {
	var err error
	if uc.World.SaveData {
		conf.WorldProvider, err = mcdb.Config{Log: log}.Open(uc.World.Folder)
		if err != nil {
			return fmt.Errorf("create world provider: %w", err)
		}
	}
	return nil
}

// attachAdmission loads the admin lists and the player provider of the
// UserConfig, moves the lists to Xbox accounts when the server is keyed by
// XUID, and sets the admission as the Allower of the Config.
func (uc UserConfig) attachAdmission(conf *Config, whitelistFile string, log *slog.Logger) error {
	a, err := uc.admission(whitelistFile, conf.IdentityKey, log)
	if err != nil {
		return err
	}
	baseDir := filepath.Dir(whitelistFile)
	if conf.PlayerProvider, err = uc.playerProvider(conf.WorldProvider, log); err != nil {
		return err
	}
	if conf.IdentityKey == identity.XUID {
		var existed bool
		if a.known, existed, err = loadKnownPlayers(filepath.Join(baseDir, "known-players.json"), log); err != nil {
			return fmt.Errorf("load known players: %w", err)
		}
		if !existed {
			lister, _ := conf.PlayerProvider.(player.Lister)
			if err := moveToAccounts(a, lister); err != nil {
				return fmt.Errorf("move the lists to Xbox accounts: %w", err)
			}
		}
	}
	a.warnHeld()
	conf.Allower = a
	return nil
}

// playerProvider returns the player provider of [Players]: none without
// SaveData, the records of players in the world database if the world is
// saved too, the players folder otherwise.
func (uc UserConfig) playerProvider(wp world.Provider, log *slog.Logger) (player.Provider, error) {
	log = logging.Sub(log, logging.Server)
	if !uc.Players.SaveData {
		return nil, nil
	}
	var p player.Provider
	var err error
	if db, ok := wp.(*mcdb.DB); ok {
		p, err = worldPlayers(db, uc.Players.Folder, log)
	} else {
		p, err = playerdb.NewProvider(uc.Players.Folder)
	}
	if err != nil {
		return nil, fmt.Errorf("create player provider: %w", err)
	}
	return p, nil
}

// admission returns the admission of the admin lists of a server keyed in
// the mode passed: the whitelist of the file passed, as [Whitelist] sets
// it, and the operators and the bans beside it.
func (uc UserConfig) admission(whitelistFile string, mode identity.Mode, log *slog.Logger) (admission, error) {
	log = logging.Sub(log, logging.Server)
	wl, err := LoadWhitelist(whitelistFile)
	if err != nil {
		return admission{}, fmt.Errorf("load whitelist: %w", err)
	}
	wl.SetEnabled(uc.Whitelist.Enabled)
	wl.SetEnforce(uc.Whitelist.Enforce)
	wl.SetKickMessage(uc.Whitelist.Reason)

	// Keep operator and ban data beside the configured whitelist.
	baseDir := filepath.Dir(whitelistFile)
	ops, err := loadOperators(filepath.Join(baseDir, "ops.json"))
	if err != nil {
		return admission{}, fmt.Errorf("load ops list: %w", err)
	}
	bans, err := loadBans(filepath.Join(baseDir, "banned-players.json"))
	if err != nil {
		return admission{}, fmt.Errorf("load bans: %w", err)
	}
	bans.log = log
	bans.messages = uc.banMessages()
	bans.maxDuration, _ = parseMaxBanDuration(uc.Bans.MaxDuration)
	bans.v6Prefix = uc.Bans.IPv6Prefix
	roles, moved, err := loadRoles(filepath.Join(baseDir, "permissions.json"))
	if err != nil {
		return admission{}, fmt.Errorf("load permissions: %w", err)
	}
	if err := moveOperatorRoles(roles, ops, moved, log); err != nil {
		return admission{}, fmt.Errorf("move the operators of permissions.json: %w", err)
	}
	return admission{mode: mode, log: log, whitelist: wl, operators: ops, bans: bans, roles: roles}, nil
}

// worldPlayers returns the player provider of a server saving both its
// world and its players: the records of players in the world database
// (playerdb.WorldProvider over mcdb.DB), so that a checkpoint saves the world and its players
// in one database, with the players folder of playerdb, if there is one, as
// the fallback for players without a record there. The folder is opened
// read-only: a player found only there moves into the world database at
// its next save, and the folder is never written again.
func worldPlayers(db *mcdb.DB, folder string, log *slog.Logger) (player.Provider, error) {
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return playerdb.NewWorldProvider(db, nil), nil
	}
	old, err := playerdb.OpenReadOnly(folder)
	if err != nil {
		return nil, fmt.Errorf("open the players folder %s: %w", folder, err)
	}
	if log != nil {
		log.Info("Players are saved in the world database. The players folder is read for those without a record there, who move at their next save; it is no longer written.", "folder", folder)
	}
	return playerdb.NewWorldProvider(db, old), nil
}

// parseSaveInterval parses the World.SaveInterval of a UserConfig into the
// SaveInterval of a Config: the default if it is empty, and a negative
// interval, which saves no periodic checkpoints, if it is zero or less.
func parseSaveInterval(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("World.SaveInterval: %w", err)
	}
	if d <= 0 {
		return -1, nil
	}
	return d, nil
}

// parseSpawnTimeout parses the Server.SpawnTimeout of a UserConfig into the
// SpawnTimeout of a Config: the default if it is empty, and a negative
// timeout, which waits for ever, if it is zero or less.
func parseSpawnTimeout(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("Server.SpawnTimeout: %w", err)
	}
	if d <= 0 {
		return -1, nil
	}
	return d, nil
}

func parseReconnectPolicy(value string) (ReconnectPolicy, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "kick-joining", "kick_joining", "kick-connecting", "kick-connection", "kick-new":
		return ReconnectKickJoining, true
	case "kick-existing", "kick_existing", "kick-old", "kick-previous":
		return ReconnectKickExisting, true
	default:
		return 0, false
	}
}

func parseDimension(name string) (world.Dimension, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "overworld", "world", "default":
		return world.Overworld, true
	case "nether", "hell":
		return world.Nether, true
	case "end", "the_end", "end_dimension":
		return world.End, true
	}
	return nil, false
}

// backupConfig returns the BackupConfig of the [Backup] table of uc, which
// Check passed.
func (uc UserConfig) backupConfig() BackupConfig {
	b := uc.Backup
	conf := BackupConfig{Folder: uc.backupFolder(), Keep: b.Keep, SaveFirst: b.SaveFirst}
	if strings.EqualFold(strings.TrimSpace(b.Format), "zip") {
		conf.Format = BackupZip
	}
	if b.Enabled {
		conf.Interval, _ = time.ParseDuration(cmp.Or(strings.TrimSpace(b.Interval), "0s"))
	}
	conf.MaxAge, _ = time.ParseDuration(cmp.Or(strings.TrimSpace(b.MaxAge), "0s"))
	var p config.Problems
	conf.MinFreeSpace, _ = config.Size(&p, "", b.MinFreeSpace)
	switch strings.ToLower(strings.TrimSpace(b.Verify)) {
	case "full":
		conf.Verify = mcdb.VerifyFull
	case "off":
		conf.Verify = mcdb.VerifyOff
	}
	return conf
}

// auditConfig returns the AuditConfig of [Audit], nil if it is off.
func (uc UserConfig) auditConfig() *AuditConfig {
	if !uc.Audit.Enabled {
		return nil
	}
	var p config.Problems
	size, _ := config.Size(&p, "Audit.MaxSize", uc.Audit.MaxSize)
	return &AuditConfig{
		File: uc.auditPath(), MaxSize: size, Keep: uc.Audit.Keep,
		MinLevel: cmd.Level(uc.Audit.MinLevel), RecordAddresses: uc.Audit.RecordAddresses,
	}
}

// permissionConfig returns the PermissionConfig of [Permissions], whose
// values Check found in range.
func (uc UserConfig) permissionConfig() *PermissionConfig {
	conf := &PermissionConfig{
		DefaultLevel:      cmd.Level(uc.Permissions.DefaultLevel),
		OperatorLevel:     cmd.Level(uc.Permissions.OperatorLevel),
		CommandBlockLevel: cmd.Level(uc.Permissions.CommandBlockLevel),
		RoleLevel:         cmd.Level(uc.Permissions.RoleLevel),
	}
	if role, err := client.ParseRole(uc.Permissions.DefaultRole); err == nil {
		conf.DefaultRole = role
	}
	conf.BroadcastConsoleToOps, conf.BroadcastRemoteToOps = uc.Permissions.BroadcastConsoleToOps, uc.Permissions.BroadcastRemoteToOps
	if len(uc.Permissions.Commands) > 0 {
		conf.Commands = make(map[string]cmd.Level, len(uc.Permissions.Commands))
		for name, l := range uc.Permissions.Commands {
			conf.Commands[name] = cmd.Level(l)
		}
	}
	return conf
}
