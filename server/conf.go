package server

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	_ "unsafe"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/player/playerdb"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced"
	// The packages of the functions New calls through go:linkname must be
	// linked in, whether or not a listener imports them.
	_ "github.com/dm-vev/adamant/server/item/creative"
	_ "github.com/dm-vev/adamant/server/item/recipe"
)

// Config contains options for starting a Minecraft server.
type Config struct {
	// Log is the Logger to use for logging information. If nil, Log is set to
	// slog.Default(). Errors reported by the underlying network are only logged
	// if Log has at least debug level.
	Log *slog.Logger
	// Listeners is a list of functions to create a Listener using a Config, one
	// for each Listener to be added to the Server. Each is passed the Server
	// as the Host its listener shows to the clients that look it up. If left
	// empty, no players will be able to connect to the Server.
	Listeners []func(conf Config, host Host) (Listener, error)
	// Name is the name of the server. By default, it is shown to users in the
	// server list before joining the server and when opening the in-game menu.
	Name string
	// Allower may be used to specify what players can join the server and what
	// players cannot. By returning false in the Allow method, for example if
	// the player has been banned, will prevent the player from joining.
	Allower Allower
	// ReconnectPolicy controls what happens when a player tries to join while already connected.
	ReconnectPolicy ReconnectPolicy
	// SpawnTimeout bounds the time a client that logged in takes to spawn,
	// from the start of its game to the client telling it spawned, so that
	// one that never does holds no slot and no session: it is then
	// rejected with SpawnTimeoutMessage. By default, SpawnTimeout is
	// DefaultSpawnTimeout. Setting it to a negative number waits for ever.
	SpawnTimeout time.Duration
	// SpawnTimeoutMessage is the message of a client rejected for it did
	// not spawn within SpawnTimeout. It is DefaultSpawnTimeoutMessage if
	// empty.
	SpawnTimeoutMessage string
	// IdentityKey is what the server keys its players by: identity.XUID,
	// their Xbox accounts, for a server whose listeners admit only players
	// Xbox Live vouched for, or identity.Name, their names. identity.Auto,
	// the zero value, keys them by name: the program resolves it from the
	// AuthEnabled key of config.toml as it composes the Config.
	IdentityKey identity.Mode
	// MaxPlayers is the maximum amount of players allowed to join the server at
	// once.
	MaxPlayers int
	// MaxChunkRadius is the maximum view distance that each player may have,
	// measured in chunks. A chunk radius generally leads to more memory usage.
	MaxChunkRadius int
	// JoinMessage, QuitMessage and ShutdownMessage are the messages to send for
	// when a player joins or quits the server and when the server shuts down,
	// kicking all online players. If set, JoinMessage and QuitMessage must have
	// exactly 1 argument, which will be replaced with the name of the player
	// joining or quitting.
	// ShutdownMessage must have no arguments. It is set to
	// chat.MessageServerDisconnect if empty.
	JoinMessage, QuitMessage, ShutdownMessage chat.Translation
	// Chat is the chat that players on the server subscribe to and send
	// messages to. If nil, chat.Global is used.
	Chat *chat.Chat
	// StatusProvider provides the server status shown to players in the server
	// list. By default, StatusProvider will show the server name from the Name
	// field and the current player count and maximum players.
	StatusProvider StatusProvider
	// PlayerProvider is the player.Provider used for storing and loading player
	// data. If left as nil, player data will be newly created every time a
	// player joins the server and no data will be stored.
	PlayerProvider player.Provider
	// WorldProvider is the world.Provider used for storing and loading world
	// data. If left as nil, world data will be newly created every time and
	// chunks will always be newly generated when loaded. The world provider
	// will be used for storing/loading the default overworld, nether and end.
	WorldProvider world.Provider
	// ReadOnlyWorld specifies if the standard worlds should be read only. If
	// set to true, the WorldProvider won't be saved to at all.
	ReadOnlyWorld bool
	// SaveChunks selects which loaded chunks the worlds store when they save
	// and unload them: only those generated or changed since their last save,
	// the default, or all of them. See world.Config.SaveChunks.
	SaveChunks world.ChunkSaving
	// Generator constructs each dimension's generator using the resolved world
	// seed. Existing provider metadata takes precedence over OverworldSeed.
	// If nil, the built-in generators are used for all three dimensions.
	Generator func(dim world.Dimension, seed int64) world.Generator
	// GeneratorProfile selects how chunk generation uses the CPUs of the host.
	// The zero value picks a profile from the number of logical CPUs.
	GeneratorProfile world.GeneratorProfile
	// GeneratorWorkers controls the number of asynchronous workers dedicated
	// to generating chunks. If set to 0 or lower, GeneratorProfile selects the
	// worker count from the host's CPUs: one per physical core, or every
	// logical CPU but two for the many-cores profile. Consider raising this when
	// pre-generating terrain heavily, but profile if the generator is limited
	// by I/O (for example LevelDB operations).
	GeneratorWorkers int
	// GeneratorQueueSize is how many chunk generation jobs may wait for a
	// worker before a backlog warning is logged. Further jobs still queue:
	// chunk requests never wait for the workers. If set to 0 or lower, a size
	// proportional to the worker count will be chosen automatically. Raise
	// GeneratorWorkers if the logs report a sustained backlog.
	GeneratorQueueSize int
	// Regions lets the entities of parts of a world far apart, such as
	// around players far from each other, tick at the same time on all
	// cores. See world.Config.Regions.
	Regions bool
	// OverworldSeed is the seed for a new world in all dimensions. Existing
	// provider metadata takes precedence. Zero is a valid, deterministic seed.
	OverworldSeed int64
	// RandomTickSpeed specifies the rate at which blocks should be ticked in
	// the default worlds. Setting this value to -1 or lower will stop random
	// ticking altogether, while setting it higher results in faster ticking. If
	// left as 0, the RandomTickSpeed will default to a speed of 3 blocks per
	// sub chunk per tick (normal ticking speed).
	RandomTickSpeed int
	// SaveInterval is how often the server saves a checkpoint while saving is
	// on: its worlds, with their chunks, entities and level.dat, and the
	// players in them, captured at one instant. It runs from the end of the
	// last checkpoint. /save-all and closing the server save one too. The
	// worlds of a ReadOnlyWorld are not saved, but the players are. By
	// default, SaveInterval is DefaultSaveInterval, as Java's autosave. Setting
	// it to a negative number saves checkpoints only on /save-all and close.
	SaveInterval time.Duration
	// StagingLimit is how many bytes the chunks a world unloaded since the
	// last checkpoint may take, encoded, before the server saves one at
	// once, even with saving off. Unloaded chunks wait for the next
	// checkpoint in memory, so that the disk holds the worlds as they were
	// at a checkpoint. By default, it is world.DefaultStagingLimit; a
	// negative limit is none.
	StagingLimit int
	// ChunkUnloadInterval specifies how often unused chunks should be unloaded
	// from memory when no longer in use. By default, this is set to 2 minutes.
	// ChunkUnloadInterval should not be used to prevent chunks from unloading
	// altogether. This should be done using a Loader with a custom Viewer.
	ChunkUnloadInterval time.Duration
	// Entities is a world.EntityRegistry with all entity types registered that
	// may be added to the Server's worlds. If no entity types are registered,
	// Entities will be set to entity.DefaultRegistry.
	Entities world.EntityRegistry
	// DisableOverworld disables creation of the overworld entirely. Nether and End portals that
	// target the overworld will still form, but they won't teleport entities while it is disabled.
	DisableOverworld bool
	// DisableNether disables creation of the Nether world and prevents Nether portals
	// from transporting players. The portal blocks can still be lit.
	DisableNether bool
	// DisableEnd disables creation of the End world and prevents End portals from
	// transporting players. The portal blocks can still be lit.
	DisableEnd bool
	// DefaultDimension controls which dimension new players spawn in and which world acts as the
	// server's standard dimension. If set to nil, the overworld is used.
	DefaultDimension world.Dimension
	// PortalDisabledMessage controls the chat message players receive when they try to
	// enter a portal that leads to a disabled dimension. If the string contains a
	// formatting directive such as %s, the name of the target dimension is passed as the
	// first argument. Set this to an empty string to disable the notification entirely.
	PortalDisabledMessage string
	// CrashReports is the directory a crash report is written to when a
	// world fails, on a panic it could not blame on part of the game, before
	// the server stops in order. If empty, it is crash-reports in the
	// working directory, beside the config.toml the program reads.
	CrashReports string
	// Blocks is the BlockRegistry template used for newly created worlds. If nil, world.DefaultBlockRegistry is used.
	// For a non-default registry, set this to world.NewBlockRegistry(), register blocks on that instance, and ensure
	// it is finalized before use.
	Blocks world.BlockRegistry
	// AntiCheat is what the players of the server are checked by: the
	// checks the game runs on what their clients ask. If nil,
	// anticheat.Default() is used, every check with its defaults.
	AntiCheat *anticheat.Config
	// Backup is how the server backs up its world (Server.Backup). With no
	// Folder, it makes no backups.
	Backup BackupConfig
	// Permissions are the levels of the players and of the commands of the
	// server. If nil, DefaultPermissionConfig() is used: Java's levels.
	Permissions *PermissionConfig
	// Audit is how the server keeps its audit log of admin actions. If nil,
	// it keeps none.
	Audit *AuditConfig
	// Services run beside the game for as long as the server runs, as the
	// remote admin API (remoteadmin.UserConfig.Service) does: Server.Listen
	// starts them in order, and Server.Close closes them, the last first,
	// once the players left and the worlds closed. A program that closes a
	// Server and starts another in one process passes its services here
	// rather than start them itself, so that none outlives its Server.
	Services []Service
	// StrictConfig refuses, as config.toml's StrictConfig of [Server]
	// does, the problems of the config found only once the commands are
	// registered, as a name of Permissions.Commands that no command has:
	// Listen panics of them, rather than warn.
	StrictConfig bool
	// AntiCheatExempt, if not nil, is asked whether a player skips a check,
	// anticheat.All standing for every check. It is where a permission
	// system plugs in, with nodes such as adamant.anticheat.bypass and
	// adamant.anticheat.bypass.<check>.
	AntiCheatExempt func(p *player.Player, c anticheat.Check) bool
}

// DefaultSpawnTimeout is the SpawnTimeout of a Config that sets none: a
// minute, as long as a client may take to log in.
const DefaultSpawnTimeout = time.Minute

// DefaultSpawnTimeoutMessage is the SpawnTimeoutMessage of a Config that
// sets none.
const DefaultSpawnTimeoutMessage = "Timed out while joining the game."

// DefaultSaveInterval is the SaveInterval of a Config that sets none: five
// minutes, as Java's autosave.
const DefaultSaveInterval = 5 * time.Minute

// ReconnectPolicy controls how the server handles duplicate logins for the same player.
type ReconnectPolicy uint8

const (
	// ReconnectKickJoining disconnects the connecting player when a session already exists.
	ReconnectKickJoining ReconnectPolicy = iota
	// ReconnectKickExisting disconnects the existing player and allows the new connection.
	ReconnectKickExisting
)

// serverLogger returns l scoped to the server, slog.Default() if nil.
func serverLogger(l *slog.Logger) *slog.Logger {
	if l == nil {
		l = slog.Default()
	}
	return logging.Sub(l, logging.Server)
}

// New creates a Server using fields of conf. The Server's worlds are created
// and connections from the Server's listeners may be accepted by calling
// Server.Listen() and Server.Accept() afterwards.
func (conf Config) New() *Server {
	conf.defaultProviders()
	// Reject an impossible world configuration before opening any resources.
	defaultDim := conf.chooseDefaultDimension()
	conf.defaultLimits()
	conf.defaultRegistries()
	conf.defaultSecurity()
	conf.prepareContent()

	srv := &Server{
		conf:       conf,
		incoming:   make(chan incoming),
		dimensions: make(map[world.Dimension]*world.World),
		idleStop:   make(chan struct{}),
	}
	srv.initStorage()
	srv.initServices()
	registerVanillaContent()
	srv.createWorlds(defaultDim)
	return srv
}

// defaultProviders fills the log, the name and the providers of the
// configuration that were left unset, and warns if it has no listeners.
func (conf *Config) defaultProviders() {
	conf.Log = serverLogger(conf.Log)
	if len(conf.Listeners) == 0 {
		conf.Log.Warn("config: no listeners set, no connections will be accepted")
	}
	if conf.Name == "" {
		conf.Name = "Dragonfly Server"
	}
	if conf.StatusProvider == nil {
		conf.StatusProvider = statusProvider{name: conf.Name}
	}
	if conf.PlayerProvider == nil {
		conf.PlayerProvider = player.NopProvider{}
	}
	if conf.Allower == nil {
		conf.Allower = allower{}
	}
	if conf.WorldProvider == nil {
		conf.WorldProvider = world.NopProvider{}
	}
	if conf.Generator == nil {
		conf.Generator = defaultGenerator
	}
}

// defaultLimits fills the chunk radius, the intervals, the timeout and the
// messages of the configuration that were left unset.
func (conf *Config) defaultLimits() {
	if conf.MaxChunkRadius == 0 {
		conf.MaxChunkRadius = 12
	}
	if conf.SaveInterval == 0 {
		conf.SaveInterval = DefaultSaveInterval
	}
	if conf.SpawnTimeout == 0 {
		conf.SpawnTimeout = DefaultSpawnTimeout
	}
	if conf.SpawnTimeoutMessage == "" {
		conf.SpawnTimeoutMessage = DefaultSpawnTimeoutMessage
	}
	if conf.ShutdownMessage.Zero() {
		conf.ShutdownMessage = chat.MessageServerDisconnect
	}
	if conf.Chat == nil {
		conf.Chat = chat.Global
	}
}

// defaultRegistries fills the entity and block registries of the
// configuration that were left unset.
func (conf *Config) defaultRegistries() {
	if len(conf.Entities.Types()) == 0 {
		conf.Entities = entity.DefaultRegistry
	}
	if conf.Blocks == nil {
		conf.Blocks = world.DefaultBlockRegistry
	}
}

// defaultSecurity fills the anti-cheat of the configuration, resolves the
// identity key Auto to the name, and makes the admission follow the mode of
// the server.
func (conf *Config) defaultSecurity() {
	if conf.AntiCheat == nil {
		conf.AntiCheat = anticheat.Default()
	}
	if conf.IdentityKey == identity.Auto {
		conf.Log.Info("Players are keyed by name: Config.IdentityKey is identity.Auto, which a Server keys by name.")
		conf.IdentityKey = identity.Name
	}
	if a, ok := conf.Allower.(admission); ok {
		// The lists UserConfig.Config made follow the mode of the Server.
		a.mode = conf.IdentityKey
		conf.Allower = a
	}
}

// The template lookup is process-wide. Another server may already be using it.
var registerStructureTemplates = sync.OnceFunc(func() {
	world.SetBuiltinStructureTemplates(advanced.VanillaStructureTemplate)
})

// prepareContent finalizes the block registries, sets the templates of the
// structure blocks and resolves the seed of the overworld.
func (conf *Config) prepareContent() {
	// Initialize the passed block registry and also initialize the default block registry which
	// is used in some vanilla paths.
	conf.Blocks.Finalize()
	world.DefaultBlockRegistry.Finalize()
	registerStructureTemplates()
	conf.OverworldSeed = conf.WorldProvider.Settings().ResolveSeed(conf.OverworldSeed)
}

// initStorage opens the saves of the server and works out where its players
// are saved.
func (srv *Server) initStorage() {
	conf := srv.conf
	srv.initSaves()
	if wp, ok := conf.PlayerProvider.(interface{ Records() playerdb.Records }); ok {
		srv.playersInWorld = any(wp.Records()) == any(conf.WorldProvider)
	}
	if _, ok := conf.WorldProvider.(world.Committer); ok && !srv.playersInWorld {
		if _, nop := conf.PlayerProvider.(player.NopProvider); !nop {
			conf.Log.Info("Players are saved apart from the world: each checkpoint commits the worlds at once, then saves the players.")
		}
	}
}

// initServices opens the audit log of the server, adopts the admin lists,
// creates the listeners and registers the metrics.
func (srv *Server) initServices() {
	srv.openAudit()
	srv.adoptLists()
	srv.createListeners(srv.conf)
	srv.listening = make([]atomic.Bool, len(srv.listeners))
	srv.registerMetrics()
}

// registerVanillaContent registers the vanilla content once per process: a
// second server keeps the creative items and recipes, and their network IDs,
// of the first.
func registerVanillaContent() {
	creative_registerCreativeItems()
	recipe_registerVanilla()
}

// adoptLists takes the admin lists of the Allower of the Config, as
// UserConfig.Config made them, for the admin API of the server. It runs
// once the audit log is open.
func (srv *Server) adoptLists() {
	conf := srv.conf
	if wl, ok := conf.Allower.(*Whitelist); ok {
		srv.whitelist = wl
	} else if holder, ok := conf.Allower.(interface{ underlyingWhitelist() *Whitelist }); ok {
		srv.whitelist = holder.underlyingWhitelist()
	}
	if access, ok := conf.Allower.(interface {
		adminAccess() (*operatorsList, *banList, *roleList)
	}); ok {
		srv.operators, srv.bans, srv.roles = access.adminAccess()
	}
	if access, ok := conf.Allower.(interface{ knownAccess() *knownPlayers }); ok && conf.IdentityKey == identity.XUID {
		srv.known = access.knownAccess()
	}
	if srv.bans != nil {
		// A list of bans an embedder made has the clock and the texts of
		// the server.
		if srv.bans.now == nil {
			srv.bans.now = time.Now
		}
		if srv.bans.messages == (BanMessages{}) {
			srv.bans.messages = DefaultBanMessages()
		}
		// The bans that expired while the server was off are taken off,
		// and recorded, as those that expire later are.
		srv.bans.expired = srv.recordBanExpiry
		srv.bans.prune()
	}
}

// defaultGenerator constructs a dimension generator using the resolved seed.
// Every dimension generates with its Java 26.3 generator of generator/advanced.
func defaultGenerator(dim world.Dimension, seed int64) world.Generator {
	switch dim {
	case world.Overworld:
		return advanced.NewOverworld(seed)
	case world.Nether:
		return advanced.NewNether(seed)
	case world.End:
		return advanced.NewEnd(seed)
	}
	panic("should never happen")
}

// noinspection ALL
//
//go:linkname creative_registerCreativeItems github.com/dm-vev/adamant/server/item/creative.registerCreativeItems
func creative_registerCreativeItems()

// noinspection ALL
//
//go:linkname recipe_registerVanilla github.com/dm-vev/adamant/server/item/recipe.registerVanilla
func recipe_registerVanilla()

// createListeners creates the listeners of the Config and adds them to the
// server. A listener asked for GameVersions meanwhile sees the default.
func (srv *Server) createListeners(conf Config) {
	srv.listenersPending.Store(true)
	defer srv.listenersPending.Store(false)
	for _, lf := range conf.Listeners {
		l, err := lf(conf, srv)
		if err != nil {
			conf.Log.Error("create listener: " + err.Error())
			continue
		}
		if l == nil {
			conf.Log.Error("create listener: returned nil listener")
			continue
		}
		srv.listeners = append(srv.listeners, l)
	}
}
