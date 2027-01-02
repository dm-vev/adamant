package server

import (
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player/anticheat"
)

// UserConfig is the user configuration for a Dragonfly server. It holds
// settings that affect different aspects of the server, such as its name and
// maximum players: the keys of config.toml that the server owns, beside
// those the protocol adapters own in the same file. UserConfig may be
// serialised and can be converted to a Config by calling UserConfig.Config().
type UserConfig struct {
	Server struct {
		// Name is the name of the server as it shows up in the server list.
		Name string
		// DisableJoinQuitMessages specifies if default join and quit messages
		// for players should be disabled.
		DisableJoinQuitMessages bool
		// ReconnectPolicy controls what happens when a player connects while already online.
		// Valid values: "kick-joining" or "kick-existing".
		ReconnectPolicy string
		// IdentityKey is what the whitelist, the operators, the bans and
		// the data of players are keyed by: "xuid", the Xbox account;
		// "name", the name, which anyone can take without Xbox Live
		// sign-in; "auto", "xuid" if AuthEnabled is true and "name"
		// otherwise. The program resolves "auto" as it composes the file;
		// Config, given "auto" or "", keys by name.
		IdentityKey string
		// SpawnTimeout bounds the time a client that logged in takes to
		// spawn, as a duration such as "1m": one that has not by then is
		// disconnected with SpawnTimeoutMessage. "0s" waits for ever; an
		// empty value is a minute.
		SpawnTimeout string
		// SpawnTimeoutMessage is the message of a client disconnected for it
		// did not spawn within SpawnTimeout.
		SpawnTimeoutMessage string
	}
	World struct {
		// SaveData controls whether a world's data will be saved and loaded.
		// If true, the server will use the default LevelDB data provider and if
		// false, an empty provider will be used. To use your own provider, turn
		// this value to false, as you will still be able to pass your own
		// provider.
		SaveData bool
		// Folder is the folder that the data of the world resides in.
		Folder string
		// SaveChunks selects which loaded chunks a save or an unload stores:
		// "modified", the default, stores those generated or changed since
		// they were last saved and those whose entities or block entities
		// ticked or were used since, without their blocks;
		// "all" stores every chunk loaded, changed or not, as pregenerating
		// a world wants. Any other value stops the server at start.
		SaveChunks string
		// Seed selects the generation seed for a new world in all dimensions.
		// Existing level.dat metadata takes precedence, including seed zero.
		Seed int64
		// SaveInterval is how often the server saves its worlds and the
		// players in them, all at one instant, as a duration such as "5m"
		// or "90s". Set it to "0s" to save only on /save-all and when the
		// server stops.
		SaveInterval string
		// GeneratorProfile tunes chunk generation for the CPU of the host:
		// "fast-cores" for a few fast cores (desktop CPUs), "many-cores" for
		// many slower cores (multi-socket servers), or "auto" to pick one from
		// the number of logical CPUs.
		GeneratorProfile string
		// GeneratorWorkers is the number of background workers that should be
		// dedicated to generating chunks. Set to 0 to let GeneratorProfile
		// select it from the host's CPU count: one per physical core, or every
		// logical CPU but two for "many-cores".
		GeneratorWorkers int
		// GeneratorQueueSize is how many chunk generation jobs may wait for a
		// worker before a backlog warning is logged. Set to 0 to use an
		// automatically chosen size.
		GeneratorQueueSize int
		// Regions ticks the mobs around players far from each other at the
		// same time on all cores. Plugins must then expect the handlers of
		// players and other entities to be called from several goroutines
		// at once.
		Regions bool
		// DisableOverworld disables the overworld dimension entirely. Nether and End portals can still be activated,
		// but will not teleport entities to the overworld while it is disabled.
		DisableOverworld bool
		// DisableNether disables the Nether dimension entirely. Nether portals can still be activated
		// but will not teleport entities.
		DisableNether bool
		// DisableEnd disables the End dimension entirely. End portals can still be activated but will
		// not teleport entities.
		DisableEnd bool
		// DefaultDimension controls which dimension new players spawn in. Valid values are "overworld",
		// "nether" and "end". Defaults to "overworld".
		DefaultDimension string
		// PortalDisabledMessage controls the chat message that is sent when a player enters a portal
		// leading to a disabled dimension. The dimension name is passed as the first formatting argument.
		// Leave empty to suppress the notification entirely.
		PortalDisabledMessage string
	}
	Players struct {
		// MaxCount is the maximum amount of players allowed to join the server
		// at the same time. If set to 0, the amount of maximum players will
		// grow every time a player joins.
		MaxCount int
		// MaximumChunkRadius is the maximum chunk radius that players may set
		// in their settings. If they try to set it above this number, it will
		// be capped and set to the max.
		MaximumChunkRadius int
		// SaveData controls whether a player's data will be saved and loaded.
		// If true, the server will use the default LevelDB data provider and if
		// false, an empty provider will be used. To use your own provider, turn
		// this value to false, as you will still be able to pass your own
		// provider. With World.SaveData set too, the players are saved in the
		// world database (playerdb.WorldProvider).
		SaveData bool
		// Folder controls where the player data will be stored by the default
		// LevelDB player provider if it is enabled. A server saving its players
		// in the world database only reads it, for the players not yet moved
		// there.
		Folder string
	}
	Whitelist struct {
		// Enabled controls if the whitelist should be enforced for players attempting to join.
		Enabled bool
		// Enforce kicks the players online who are not on the whitelist,
		// nor operators, when it is turned on or reloaded, as Java's
		// enforce-whitelist.
		Enforce bool
		// File is the path to the whitelist file that stores player names.
		// Supported formats:
		//   - .txt/.list/.enum: line-separated list, one player name per line.
		//   - .toml: legacy TOML format with a "players" array.
		File string
		// Reason is the message sent to players that are rejected by the whitelist.
		// If empty, a safe default is used.
		Reason string
	}
	Backup struct {
		// Enabled makes a backup every Interval. /backup works either way.
		Enabled bool
		// Folder holds the backups. It must not lie inside the folder of
		// the world.
		Folder string
		// Format is how a backup is written: "folder", a copy of the world
		// that shares the files that did not change with the world and the
		// other backups on the same disk, or "zip", a .mcworld archive.
		Format string
		// Interval is the time between scheduled backups, from the end of
		// one, such as "6h". "0s" schedules none.
		Interval string
		// Keep is how many backups are kept.
		Keep int
		// MaxAge also deletes the backups older than it, but the newest.
		// "0s" deletes none for its age.
		MaxAge string
		// MinFreeSpace refuses a backup that would leave less free space
		// than this on the disk of Folder, such as "1GiB".
		MinFreeSpace string
		// SaveFirst saves a checkpoint before each backup, so that it holds
		// the world as of that moment.
		SaveFirst bool
		// Verify is how each backup is checked: "record" opens it and reads
		// its checkpoint, "full" also reads every key, "off" does not.
		Verify string
	}
	// AntiCheat is the anti-cheat: each check on or off, what it does, its
	// thresholds and exemptions. See docs/anticheat.md.
	AntiCheat anticheat.UserConfig
	// Permissions are the levels of players and commands, as Java Edition
	// numbers them: 0 anyone, 1 moderator, 2 game master, 3 admin, 4 owner.
	Permissions struct {
		// BroadcastConsoleToOps and BroadcastRemoteToOps show operators the
		// feedback of the commands of the console and of remote clients,
		// with the game rule log_admin_commands on.
		BroadcastConsoleToOps, BroadcastRemoteToOps bool
		// CommandBlockLevel is the level command blocks run commands at.
		CommandBlockLevel int
		// DefaultLevel is the level of the players who are not operators.
		DefaultLevel int
		// OperatorLevel is the level /op gives, and that of the operators
		// whose entry of ops.json sets none.
		OperatorLevel int
		// RoleLevel is the level an operator needs to change the roles of
		// players from the player list of the game.
		RoleLevel int
		// DefaultRole is what players who are neither operators nor on
		// permissions.json may do: "member", or "visitor", who walks and
		// looks around but builds, mines, opens and attacks nothing.
		DefaultRole string
		// Commands sets the level a command needs, by its name or one of its
		// aliases, such as kick = 2 or version = 0.
		Commands map[string]int
	}
	// Bans are the texts a banned player is refused and kicked with. Each
	// may hold {reason}, {source}, {created} and {expires}.
	Bans struct {
		// DefaultReason is the reason shown of a ban that has none, Java's
		// "Banned by an operator."; empty shows no reason.
		DefaultReason string
		// ExpiresMessage follows the text of a ban that expires.
		ExpiresMessage string
		// IPMessage is the text of a ban of the address of the player.
		IPMessage string
		// IPv6Prefix is how many leading bits of an IPv6 address a ban of
		// it covers: 64 bans the network of one subscriber, 128 the
		// address alone.
		IPv6Prefix int
		// MaxDuration caps how long a ban for a time lasts, such as "30d";
		// "0s" sets no cap.
		MaxDuration string
		// Message is the text of a ban of the player.
		Message string
		// ReasonMessage follows the text of a ban that has a reason.
		ReasonMessage string
		// TimeFormat is how {created} and {expires} are written, a layout
		// of Go's package time, in the time zone of the server.
		TimeFormat string
	}
	// Audit is the audit log of admin actions: who ran which admin
	// command, changed a list or made a backup, when and where.
	Audit struct {
		// Enabled writes the audit log.
		Enabled bool
		// File is the audit log, JSON Lines; a relative path is beside
		// ops.json.
		File string
		// Keep is how many rotated files are kept.
		Keep int
		// MaxSize rotates the file at this size, such as "64MiB".
		MaxSize string
		// MinLevel records the commands that need this level or more.
		MinLevel int
		// RecordAddresses records the addresses of players and remote
		// clients.
		RecordAddresses bool
	}
}

// DefaultConfig returns a configuration with the default values filled out.
func DefaultConfig() UserConfig {
	c := UserConfig{}
	c.Server.Name = "Dragonfly Server"
	c.World.SaveData = true
	c.World.Folder = "world"
	c.World.SaveChunks = "modified"
	c.World.Seed = 0
	c.World.SaveInterval = "5m"
	c.World.GeneratorProfile = "auto"
	c.Server.ReconnectPolicy = "kick-existing"
	c.Server.IdentityKey = "auto"
	c.Server.SpawnTimeout = "1m"
	c.Server.SpawnTimeoutMessage = DefaultSpawnTimeoutMessage
	c.World.DisableOverworld = false
	c.World.DisableNether = false
	c.World.DisableEnd = false
	c.World.DefaultDimension = "overworld"
	c.World.PortalDisabledMessage = "The %s dimension is disabled on this server."
	c.Players.MaximumChunkRadius = 32
	c.Players.SaveData = true
	c.Players.Folder = "players"
	c.Whitelist.File = "white-list.txt"
	c.Whitelist.Reason = defaultWhitelistKickMessage
	c.AntiCheat = anticheat.DefaultUserConfig()
	c.Backup.Enabled, c.Backup.Folder, c.Backup.Format, c.Backup.Interval = true, "backups", "folder", "6h"
	c.Backup.Keep, c.Backup.MaxAge, c.Backup.MinFreeSpace = DefaultBackupKeep, "0s", "1GiB"
	c.Backup.SaveFirst, c.Backup.Verify = true, "record"
	c.Permissions.CommandBlockLevel = int(DefaultCommandBlockLevel)
	c.Permissions.OperatorLevel = int(DefaultOperatorLevel)
	c.Permissions.RoleLevel = int(DefaultRoleLevel)
	c.Permissions.DefaultRole = client.RoleMember.String()
	c.Permissions.BroadcastConsoleToOps, c.Permissions.BroadcastRemoteToOps = true, true
	c.Audit.Enabled, c.Audit.File, c.Audit.Keep, c.Audit.MaxSize = true, "audit.log", 10, "64MiB"
	c.Audit.MinLevel, c.Audit.RecordAddresses = int(cmd.LevelGameMaster), true
	m := DefaultBanMessages()
	c.Bans.DefaultReason, c.Bans.ExpiresMessage, c.Bans.IPMessage = m.DefaultReason, m.ExpiresMessage, m.IPMessage
	c.Bans.Message, c.Bans.ReasonMessage, c.Bans.TimeFormat = m.Message, m.ReasonMessage, m.TimeFormat
	c.Bans.MaxDuration, c.Bans.IPv6Prefix = "0s", DefaultIPv6Prefix
	c.Permissions.Commands = map[string]int{}
	return c
}
