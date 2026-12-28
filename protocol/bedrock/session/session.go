package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	runtimedebug "runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/dm-vev/adamant/protocol/bedrock/netconn"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/debug"
	"github.com/dm-vev/adamant/server/player/form"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// Session handles incoming packets from connections and sends outgoing packets by providing a thin layer
// of abstraction over direct packets. A Session basically 'controls' an entity.
type Session struct {
	conf            Config
	teardownStarted atomic.Bool
	connOnce        sync.Once
	// unhandled paces the lines logged of packets with no handler.
	unhandled unhandledLog

	ent *world.EntityHandle
	// control is the Controllable the inventories of the session were last
	// handed with (ViewInventories): the player of ent in its current
	// world.
	control atomic.Pointer[Controllable]
	conn    Conn
	// connWriteMu serializes connection writes to avoid concurrent WritePacket/Flush calls.
	connWriteMu   sync.Mutex
	onPanic       func(proto.Packet, any)
	handlers      map[uint32]packetHandler
	bossBarMu     sync.Mutex
	bossBarIDs    map[string]int64
	nextBossBarID int64
	// packetsMu protects the packets queued for the connection. While the
	// world of the session ticks, packets are held in heldPackets and handed
	// to the flushers at once afterwards; others go to pendingPackets, which
	// a flusher takes while flushing is set. flushSpare is the array of the
	// batch flushed last, used again by the flusher alone.
	packetsMu      sync.Mutex
	pendingPackets []proto.Packet
	holdPackets    int
	heldPackets    []proto.Packet
	flushing       bool
	flushSpare     []proto.Packet
	// tickEnded is when the batch of the tick of the world of the session
	// that is waiting for a flusher ended, zero for none.
	tickEnded int64
	// abilityResend is the delayed ability update queued after a game mode change.
	abilityResendMu    sync.Mutex
	abilityResend      *world.Task
	abilityResendGen   uint64
	abilityResendDelay time.Duration
	closing            atomic.Bool

	// commandOrigin holds the last command origin so output can match request metadata.
	commandOrigin atomic.Pointer[mc.CommandOrigin]
	commandsDirty atomic.Bool
	// abilities is an immutable snapshot for clients joining the player list.
	abilities atomic.Pointer[mc.AbilityData]

	scoreboard   atomic.Pointer[scoreboardState]
	currentLines atomic.Pointer[[]string]

	chunkLoader *world.Loader
	// chunkRadius is updated by packet handlers while the background tick reads it.
	chunkRadius    atomic.Int32
	maxChunkRadius int32

	emoteChatMuted bool

	teleportPos atomic.Pointer[mgl64.Vec3]

	// congested is set while the connection holds more for the client than
	// it takes: see congestedAbove. stale holds the entities whose moves
	// were kept back meanwhile, under staleMu.
	congested atomic.Bool
	staleMu   sync.Mutex
	stale     map[*world.EntityHandle]struct{}

	entityMutex sync.RWMutex
	// entityRuntimeIDs holds the runtime IDs of entities shown to the session.
	entityRuntimeIDs map[*world.EntityHandle]uint64
	entities         map[uint64]*world.EntityHandle
	hiddenEntities   map[uuid.UUID]struct{}
	// hidesEntities is set while hiddenEntities holds any entity, so that
	// showing entities does not take entityMutex to find none hidden.
	hidesEntities atomic.Bool
	// farEntities holds the entities the world shows the session that are
	// farther from its player than their range, hidesFar is set while it
	// holds any, and viewPos is where the player was last tick: see
	// typeRange. interestTick counts the ticks to the next check, and
	// interestShown and interestFar are the buffers of a check.
	farEntities   map[*world.EntityHandle]struct{}
	hidesFar      atomic.Bool
	viewPos       atomic.Pointer[mgl64.Vec3]
	interestTick  int
	interestShown []rangedEntity
	interestFar   []*world.EntityHandle
	// moveThrottle holds per-entity throttling state for distant entities,
	// protected by moveThrottleMu. hasThrottled and hasPendingThrottled allow
	// lock-free fast paths when empty, and moveTick counts session ticks for
	// interval pacing and trailing-edge flushes: see move_throttle.go.
	moveThrottleMu      sync.Mutex
	moveThrottle        map[*world.EntityHandle]moveThrottleState
	moveThrottleFlush   []throttledFlushPacket
	hasThrottled        atomic.Bool
	hasPendingThrottled atomic.Bool
	moveTick            atomic.Uint64
	// deathAnimations records ordinary mobs whose death event lets the client
	// finish the animation and remove the actor itself. Protected by entityMutex.
	deathAnimations map[uint64]struct{}
	// justShown holds the entities shown whose equipment was not shown yet:
	// equipment they lack then goes unsent, as BDS sends none. Protected by
	// entityMutex.
	justShown map[*world.EntityHandle]struct{}

	// heldSlot points to the current hotbar slot index. It is stored in an atomic pointer so inventory callbacks can
	// safely access the pointer while the session is still wiring up inventory state.
	heldSlot                     atomic.Pointer[uint32]
	inv, offHand, enderChest, ui *inventory.Inventory
	armour                       *inventory.Armour

	// listEntry is the PlayerList packet adding the player of the session
	// with its current skin, encoded once for every session it goes to, as
	// the skin goes nowhere else when another player sees the player.
	listEntry atomic.Pointer[netconn.Shared]

	blockUpdatesMu     sync.Mutex
	blockUpdates       map[blockUpdateKey]blockUpdateData
	blockUpdateDrops   atomic.Uint64
	blockUpdateLastLog atomic.Int64

	breakingPos cube.Pos

	inTransaction atomic.Bool
	// menu is the menu the player has open as the client shows it, nil if
	// none; a lectern, which the client sends no close for, is never one.
	// openedWindowID is the ID of the window last opened and
	// openedContainerID the type of the window open, 0 if none.
	menu              atomic.Pointer[menu.Menu]
	openedWindowID    atomic.Uint32
	openedContainerID atomic.Uint32
	swingingArm       atomic.Bool
	changingSlot      atomic.Bool
	changingDimension atomic.Bool
	// moving is set while applying client-driven movement to avoid echoing it back to the same client.
	moving atomic.Bool
	// handlingInput is set while a packet of the client is handled: what
	// the player is asked then comes from its client. handlingArrived is
	// when the packet handled from the inbox arrived.
	handlingInput   atomic.Bool
	handlingArrived time.Time
	// noWindow is the inventory window returns while no menu with items of its own is open: none, a crafting
	// table, an anvil, a merchant and the like. Requests cannot name it.
	noWindow *inventory.Inventory

	lastChunkPos world.ChunkPos

	recipes       map[uint32]recipe.Recipe
	javaRecipeIDs map[string][]string

	blobMu                sync.Mutex
	blobs                 map[uint64][]byte
	openChunkTransactions []map[uint64]struct{}
	// windows is what the session keeps of the windows of the client that is
	// not a menu: see windows.
	windows windows

	// subChunkQueue holds the sub-chunk requests of the client not answered
	// yet, oldest first, and subChunkOffsets the offsets they ask for;
	// chunkBytes counts the bytes of chunks written this tick. The world of
	// the player reads and writes them: see loadChunks.
	subChunkQueue   []*mc.SubChunkRequestPacket
	subChunkOffsets int
	chunkBytes      int

	hudMu      sync.RWMutex
	hudUpdates map[hud.Element]bool
	hiddenHud  map[hud.Element]struct{}

	debugShapesMu     sync.RWMutex
	debugShapes       map[int]debug.Shape
	debugShapeUpdates []debugShapeUpdate

	viewLayer       *world.ViewLayer
	viewLayerOwned  bool
	viewLayerActive atomic.Bool

	// inbox holds what the client sent that the world of the player did not
	// take to handle yet, in order, and inboxCost the bytes of memory it
	// takes; inboxClosed is set once the connection closed. inboxSpare is
	// the array of the inbox handled last, used again.
	inboxMu     sync.Mutex
	inbox       []received
	inboxCost   int
	inboxClosed bool
	inboxSpare  []received
	// commandState is what the command updates Control sends start from.
	commandState commandUpdates

	lastActivity atomic.Int64

	inputLocksMu sync.RWMutex
	inputLocks   uint32

	br world.BlockRegistry
	// wire holds the tables of the protocol of the connection and of br,
	// by which the session encodes blocks, items, biomes and entities.
	wire *wireTables

	interceptorsMu     sync.Mutex
	nextInterceptorID  uint64
	interceptors       atomic.Pointer[[]interceptorEntry]
	hasInInterceptors  atomic.Bool
	hasOutInterceptors atomic.Bool
}

// debugShapeUpdate represents a pending debug shape mutation. A nil shape removes the matching ID.
type debugShapeUpdate struct {
	id    int
	shape debug.Shape
}

// Conn represents a connection that packets are read from and written to by a Session. In addition, it holds some
// information on the identity of the Session.
type Conn interface {
	io.Closer
	// IdentityData returns the login.Identity of a Conn. It contains the UUID, XUID and username of the connection.
	IdentityData() login.Identity
	// ClientData returns the login.ClientData of a Conn. This includes less sensitive data of the player like its skin,
	// language code and other non-essential information.
	ClientData() login.ClientData
	// ClientCacheEnabled specifies if the Conn has the client cache, used for caching chunks client-side, enabled or
	// not. Some platforms, like the Nintendo Switch, have this disabled at all times.
	ClientCacheEnabled() bool
	// ChunkRadius returns the chunk radius as requested by the client at the other end of the Conn.
	ChunkRadius() int
	// Latency returns the current latency measured over the Conn.
	Latency() time.Duration
	// Flush flushes the packets buffered by the Conn, sending all of them out immediately.
	Flush() error
	// RemoteAddr returns the remote network address.
	RemoteAddr() net.Addr
	// ReadPacket reads a packet of the codecs of protocol 2193 from the Conn. An error is returned if a deadline
	// was set that was exceeded or if the Conn was closed while awaiting a packet.
	ReadPacket() (pk proto.Packet, err error)
	// WritePacket writes a packet of the codecs of protocol 2193 to the Conn. An error is returned if the Conn was
	// closed before sending the packet.
	WritePacket(pk proto.Packet) error
	// StartGameContext starts the game for the Conn with a context to cancel it.
	StartGameContext(ctx context.Context, data netconn.GameData) error
}

// nop represents a no-operation session. It does not do anything when sending a packet to it.
var nop = &Session{conf: Config{Log: slog.New(slog.DiscardHandler)}}

// selfEntityRuntimeID is the entity runtime (or unique) ID of the controllable that the session holds.
const selfEntityRuntimeID = 1

const defaultAbilityResendDelay = 50 * time.Millisecond

// errSelfRuntimeID is an error returned during packet handling for fields that refer to the player itself and
// must therefore always be 1.
var errSelfRuntimeID = errors.New("invalid entity runtime ID: runtime ID for self must always be 1")

type Config struct {
	Log *slog.Logger

	MaxChunkRadius int

	EmoteChatMuted bool
	// Permissions returns what a player online may do now, by its UUID: its
	// level, its role and the abilities of the role, which the client is
	// shown. If nil, players are shown the permissions of a member of level
	// 0.
	Permissions func(id uuid.UUID) client.Permissions
	// RequestRole is told of the roles the player asks for others from the
	// list of players of its client. If nil, every request is ignored.
	RequestRole func(from, target uuid.UUID, r client.RoleRequest)

	// BlockRegistry overrides the registry used for network serialization. If nil, world.DefaultBlockRegistry is used.
	BlockRegistry world.BlockRegistry
	// Protocol is the protocol the connection speaks, by whose names of the
	// content of the game the session encodes it. Nil is the default of
	// the build, which a connection that does not tell its protocol speaks.
	Protocol *versions.Protocol
	// Primary is the protocol the session speaks, whose packets and fields
	// it uses (see primary.go): one no newer than the model. Nil is the
	// default of the build.
	Primary *versions.Protocol
	// Roster is the list of the players of the server, on which Bind lists
	// the player of the Session and its close unlists it. If nil, New gives
	// the Session a Roster of its own, on which it lists only its own
	// player.
	Roster *client.Roster
	// Interceptors are installed on the Session created from this Config.
	Interceptors []PacketInterceptor
}

func (conf Config) New(conn Conn) *Session {
	r := conn.ChunkRadius()
	requestedRadius := r
	maxChunkRadius := conf.MaxChunkRadius
	if maxChunkRadius < 0 {
		maxChunkRadius = 0
	}
	if r < 0 {
		r = 0
	}
	if r > maxChunkRadius {
		r = maxChunkRadius
	}
	if r != requestedRadius {
		_ = conn.WritePacket(&mc.ChunkRadiusUpdatedPacket{ChunkRadius: int32(r)})
	}
	if conf.Log == nil {
		conf.Log = slog.Default()
	}
	if conf.Roster == nil {
		conf.Roster = new(client.Roster)
	}
	conf.Interceptors = slices.Clone(conf.Interceptors)
	var raddr string
	if addr := conn.RemoteAddr(); addr != nil {
		raddr = addr.String()
	}
	conf.Log = logging.Sub(conf.Log, logging.Session).With("name", conn.IdentityData().DisplayName, "uuid", conn.IdentityData().Identity, "raddr", raddr)

	s := &Session{}
	*s = Session{
		conf:                  conf,
		openChunkTransactions: make([]map[uint64]struct{}, 0, 8),
		handlers:              map[uint32]packetHandler{},
		entityRuntimeIDs:      map[*world.EntityHandle]uint64{},
		entities:              map[uint64]*world.EntityHandle{},
		hiddenEntities:        map[uuid.UUID]struct{}{},
		blobs:                 map[uint64][]byte{},
		maxChunkRadius:        int32(maxChunkRadius),
		emoteChatMuted:        conf.EmoteChatMuted,
		conn:                  conn,
		recipes:               make(map[uint32]recipe.Recipe),
		javaRecipeIDs:         make(map[string][]string),
		hudUpdates:            make(map[hud.Element]bool),
		hiddenHud:             make(map[hud.Element]struct{}),
		debugShapes:           make(map[int]debug.Shape),
		debugShapeUpdates:     make([]debugShapeUpdate, 0, 256),
		abilityResendDelay:    defaultAbilityResendDelay,
		lastActivity:          atomic.Int64{},
	}
	s.lastActivity.Store(time.Now().UnixNano())
	s.viewLayer = world.NewViewLayer(s)
	s.viewLayerOwned = true
	// Initialize heldSlot before any inventory callbacks can fire.
	s.heldSlot.Store(new(uint32))
	s.chunkRadius.Store(int32(r))
	s.noWindow = inventory.New(1, nil)

	s.scoreboard.Store(&emptyScoreboardState)
	var scoreboardLines []string
	s.currentLines.Store(&scoreboardLines)
	var origin mc.CommandOrigin
	s.commandOrigin.Store(&origin)

	if conf.BlockRegistry == nil {
		s.br = world.DefaultBlockRegistry
	} else {
		s.br = conf.BlockRegistry
	}
	s.wire = tablesOf(conf.Protocol, s.br)
	s.wire.hashes()

	s.registerHandlers()
	s.initInterceptors(conf.Interceptors)
	s.sendBiomes()
	s.writePacket(s.wire.creativePacket())
	s.sendRecipes()
	s.sendArmourTrimData()
	s.SendSpeed(0.1)
	return s
}

// Bind binds the Session to handle, the entity handle of its player, and
// attaches a skin to other players on join: it lists the player on the
// Roster of its Config.
func (s *Session) Bind(handle *world.EntityHandle, skin skin.Skin) {
	s.ent = handle
	s.entityRuntimeIDs[handle] = selfEntityRuntimeID
	s.entities[selfEntityRuntimeID] = handle

	s.listEntry.Store(s.newListEntry(skin))
	if s.conf.Roster == nil {
		// A session made without New lists its player on a Roster of its own.
		s.conf.Roster = new(client.Roster)
	}
	s.conf.Roster.List(client.Listed{Identity: identityOf(s.conn), Handle: handle, Client: s})
}

// ClearViewLayer removes c from the viewer's hidden/view layer when another
// session (Bedrock or Java) unlists from the shared Roster.
func (s *Session) ClearViewLayer(c client.Controllable) {
	if s != nil && s.viewLayer != nil && c != nil {
		s.viewLayer.Remove(c)
	}
}

// unlist unlists the player c of the Session from its Roster, last in its
// teardown, and then, outside the lock of the Roster, removes c from the
// view layers of the sessions still listed.
func (s *Session) unlist(c Controllable) {
	r := s.roster()
	r.Unlist(s)
	if c == nil {
		return
	}
	for _, p := range r.Players() {
		if other, ok := p.Client.(interface{ ClearViewLayer(client.Controllable) }); ok && p.Client != s {
			other.ClearViewLayer(c)
		}
	}
}

// ViewerEntity identifies the observer for source-defined particle range checks.
// The handle must be opened in the emitting world's transaction before use.
func (s *Session) ViewerEntity() *world.EntityHandle { return s.ent }

// Spawn makes the Controllable passed spawn in the world.World.
// The function passed will be called when the session stops running.
func (s *Session) Spawn(c Controllable, tx *world.Tx) {
	s.SendHealth(c.Health(), c.MaxHealth(), c.Absorption())
	s.SendExperience(c.ExperienceLevel(), c.ExperienceProgress())
	s.SendFood(c.Food(), 0, 0)

	pos := c.Position()
	chunkRadius := s.chunkRadius.Load()
	s.chunkLoader = world.NewLoader(int(chunkRadius), tx.World(), s)
	s.chunkLoader.Move(tx, pos)
	s.writePacket(&mc.NetworkChunkPublisherUpdatePacket{
		Position: mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
		Radius:   uint32(chunkRadius) << 4,
	})

	s.sendAvailableEntities(tx.World())

	c.SetGameMode(c.GameMode())
	s.SendPermissions(c)
	for _, e := range c.Effects() {
		s.SendEffect(e)
	}
	s.ViewEntityState(c)

	s.sendInv(s.inv, mc.WindowIDInventory)
	s.sendInv(s.ui, mc.WindowIDUI)
	s.sendInv(s.offHand, mc.WindowIDOffHand)
	s.sendInv(s.armour.Inventory(), mc.WindowIDArmour)

	// What the client sends waits in the inbox for the next tick of the
	// world of the player, which hands it to Control.
	s.ent.SetController(s)
	if r, ok := s.conn.(receiver); ok {
		r.Receive(s.receive, s.connClosed)
	} else {
		go s.readPackets()
	}
}

// receiver is a Conn that hands what the client sends to a function on the
// goroutine of its transport rather than having it read.
type receiver interface {
	// Receive has handle called with each packet the client sends and the
	// bytes of memory it takes, and closed once the connection closed.
	Receive(handle func(pk proto.Packet, cost int), closed func(err error))
}

// received is a packet of the inbox and the bytes of memory it takes.
type received struct {
	pk   proto.Packet
	cost int
	// at is when the packet arrived.
	at time.Time
}

// maxInbox bounds the packets a client may send ahead of the world of its
// player: a client sends a few a tick, so one this far ahead floods it.
// maxInboxCost bounds the memory they take, which the NBT of a packet may
// make 4 MiB past its bytes, 2048 of them 8 GiB. The largest item a client
// sends, a shulker box of 27 full books, takes 1.41 MiB, three copies in
// an InventoryTransaction 4.24 MiB: seven of those fit, a tick of several
// items several times over.
const (
	maxInbox     = 2048
	maxInboxCost = 32 << 20
)

// receive puts a packet the client sent in the inbox, with the bytes of
// memory it takes.
func (s *Session) receive(pk proto.Packet, cost int) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if s.inboxClosed {
		return
	}
	if cost < 0 {
		cost = 0
	}
	if len(s.inbox) >= maxInbox || cost > maxInboxCost-s.inboxCost {
		inboxCut.Inc()
		s.conf.Log.Debug("client sends more than the world of its player handles", "packets", len(s.inbox), "bytes", s.inboxCost)
		s.inboxClosed = true
		go s.CloseConnection()
		return
	}
	s.inbox = append(s.inbox, received{pk: pk, cost: cost, at: time.Now()})
	s.inboxCost += cost
}

// connClosed marks the inbox closed once the connection closed: the next
// tick of the world of the player handles what is left and closes it.
func (s *Session) connClosed(err error) {
	if err != nil && !errors.Is(err, net.ErrClosed) {
		s.conf.Log.Debug("connection closed", "err", err)
	}
	s.inboxMu.Lock()
	s.inboxClosed = true
	s.inboxMu.Unlock()
}

// readPackets reads the packets of a Conn that hands them to nothing into
// the inbox. Such a Conn tells no cost of them: the count bounds them.
func (s *Session) readPackets() {
	defer func() {
		if v := recover(); v != nil {
			faultcheck.Report("session read packets", v)
			if s.conf.Log != nil {
				s.conf.Log.Error("panic reading session packets", "panic", v)
			}
			s.connClosed(fmt.Errorf("read packet panic: %v", v))
			s.CloseConnection()
		}
	}()
	for {
		pk, err := s.conn.ReadPacket()
		if err != nil {
			s.connClosed(err)
			return
		}
		s.receive(pk, 0)
	}
}

// Close ends the session after its player left, as client.Client says: it
// closes the view layer, the chunk loader, if tx is not nil, and then
// unlists the player and forgets the entities the client was shown. tx is
// the transaction of the world the player was in, nil if it was in none.
// Only the first call does anything, and later calls, such as those of
// callbacks of the teardown, return at once. Each step runs if an earlier
// one panics, after which the first panic propagates.
func (s *Session) Close(tx *world.Tx) {
	if !s.teardownStarted.CompareAndSwap(false, true) {
		return
	}
	// The player closed the connection before it left; this only makes
	// sure the workers and the writers stop.
	s.CloseConnection()

	var panicValue any
	run := func(f func()) {
		defer func() {
			if r := recover(); r != nil && panicValue == nil {
				panicValue = r
			}
		}()
		f()
	}
	if s.viewLayer != nil {
		run(func() { _ = s.viewLayer.Close() })
	}
	if tx != nil && s.chunkLoader != nil {
		run(func() { s.chunkLoader.Close(tx) })
	}
	// This should always be called last due to the timing of the removal of
	// entity runtime IDs.
	if s.ent != nil {
		run(func() { s.unlist(s.controlled()) })
	}
	s.clearState(run)
	if panicValue != nil {
		panic(panicValue)
	}
}

func (s *Session) clearState(run func(func())) {
	run(func() {
		s.entityMutex.Lock()
		clear(s.entityRuntimeIDs)
		clear(s.entities)
		clear(s.deathAnimations)
		clear(s.hiddenEntities)
		clear(s.farEntities)
		clear(s.justShown)
		s.hidesEntities.Store(false)
		s.hidesFar.Store(false)
		s.entityMutex.Unlock()
		clear(s.interestShown)
		s.interestShown = nil
		clear(s.interestFar)
		s.interestFar = nil
	})
	run(func() {
		s.staleMu.Lock()
		clear(s.stale)
		s.stale = nil
		s.staleMu.Unlock()
	})
	run(func() {
		s.blockUpdatesMu.Lock()
		clear(s.blockUpdates)
		s.blockUpdates = nil
		s.blockUpdatesMu.Unlock()
	})
	run(func() {
		s.blobMu.Lock()
		clear(s.blobs)
		clear(s.openChunkTransactions)
		s.openChunkTransactions = nil
		s.blobMu.Unlock()
	})
	run(func() {
		clear(s.subChunkQueue)
		s.subChunkQueue = nil
		s.subChunkOffsets = 0
	})
	run(func() {
		s.bossBarMu.Lock()
		clear(s.bossBarIDs)
		s.bossBarIDs = nil
		s.bossBarMu.Unlock()
	})
	run(func() {
		clear(s.recipes)
		s.recipes = nil
		clear(s.javaRecipeIDs)
		s.javaRecipeIDs = nil
	})
	run(func() {
		s.hudMu.Lock()
		clear(s.hudUpdates)
		clear(s.hiddenHud)
		s.hudMu.Unlock()
	})
	run(func() {
		s.debugShapesMu.Lock()
		clear(s.debugShapes)
		clear(s.debugShapeUpdates)
		s.debugShapeUpdates = nil
		s.debugShapesMu.Unlock()
	})
	run(func() {
		s.inboxMu.Lock()
		s.inboxClosed = true
		clear(s.inbox)
		s.inbox = nil
		s.inboxCost = 0
		clear(s.inboxSpare)
		s.inboxSpare = nil
		s.inboxMu.Unlock()
	})
	run(func() {
		s.clearPacketQueue()
	})
	run(s.clearHandlerState)
	run(s.clearMoveThrottle)
}

func (s *Session) clearHandlerState() {
	if s.handlers == nil {
		return
	}
	if h, ok := s.handlers[mc.IDItemStackRequest].(*ItemStackRequestHandler); ok && h != nil {
		for _, m := range h.changes {
			clear(m)
		}
		clear(h.changes)
		h.changes = nil
		clear(h.responseChanges)
		h.responseChanges = nil
		clear(h.pendingSlotReqs)
		h.pendingSlotReqs = nil
		clear(h.recordedResp)
		h.recordedResp = nil
	}
	if h, ok := s.handlers[mc.IDModalFormResponse].(*ModalFormResponseHandler); ok && h != nil {
		h.mu.Lock()
		clear(h.forms)
		h.forms = nil
		clear(h.order)
		h.order = nil
		h.mu.Unlock()
	}
	if h, ok := s.handlers[mc.IDNPCRequest].(*NPCRequestHandler); ok && h != nil {
		h.mu.Lock()
		h.dialogue = nil
		h.entityRuntimeID = 0
		h.entityUniqueID = 0
		h.mu.Unlock()
	}
	if h, ok := s.handlers[mc.IDMapInfoRequest].(*MapInfoRequestHandler); ok && h != nil {
		h.mu.Lock()
		clear(h.sent)
		h.sent = nil
		h.mu.Unlock()
	}
}

// controlled returns the Controllable the inventories of the session were
// last handed with, nil if none.
func (s *Session) controlled() Controllable {
	if c := s.control.Load(); c != nil {
		return *c
	}
	return nil
}

// CloseConnection closes the underlying connection of the session so that the session ends up being closed
// eventually.
func (s *Session) CloseConnection() {
	s.connOnce.Do(func() {
		s.closing.Store(true)
		s.clearPacketQueue()
		s.abilityResendMu.Lock()
		s.abilityResendGen++
		resend := s.abilityResend
		s.abilityResend = nil
		s.abilityResendMu.Unlock()
		if resend != nil {
			resend.Cancel()
		}
		_ = s.conn.Close()
	})
}

// ViewFailed closes the connection of the session, which panicked as it was
// shown a change of its world: its player leaves on the next tick.
func (s *Session) ViewFailed() {
	s.CloseConnection()
}

// A session viewing a world closes when it panics as it is shown a change.
var _ world.FailingViewer = (*Session)(nil)

// Addr returns the net.Addr of the client.
func (s *Session) Addr() net.Addr {
	return s.conn.RemoteAddr()
}

// Latency returns the latency of the connection.
func (s *Session) Latency() time.Duration {
	return s.conn.Latency()
}

// withControllable runs f with the current Controllable on its world owner.
// It is for off-owner session goroutines; callbacks that already have a
// *world.Tx should use it directly instead.
func (s *Session) withControllable(ctx context.Context, f func(tx *world.Tx, c Controllable) error) error {
	_, err := world.CallRef(ctx, world.NewEntityRef[Controllable](s.ent), func(tx *world.Tx, c Controllable) (struct{}, error) {
		return struct{}{}, f(tx, c)
	})
	return err
}

// callControllable isolates panics at the asynchronous session boundary.
func (s *Session) callControllable(ctx context.Context, f func(tx *world.Tx, c Controllable) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			faultcheck.Report("session controllable call", r)
			err = world.ErrTaskPanicked
		}
	}()
	return s.withControllable(ctx, f)
}

// sessionOwnerStopped reports whether err means the session's player can no
// longer run owner callbacks, so session goroutines should stop quietly.
func sessionOwnerStopped(err error) bool {
	return errors.Is(err, world.ErrEntityClosed) || errors.Is(err, world.ErrWorldClosed) || errors.Is(err, world.ErrTaskCancelled)
}

// ClientData returns the login.ClientData of the underlying *minecraft.Conn.
func (s *Session) ClientData() login.ClientData {
	return s.conn.ClientData()
}

// Profile returns what the client told of the device it runs on in the
// client data of its login; the zero Profile for nop.
func (s *Session) Profile() client.Profile {
	if s == nop {
		return client.Profile{}
	}
	return ProfileOf(s.conn.ClientData())
}

// LogError writes an error through the session's configured logger.
func (s *Session) LogError(message string, args ...any) {
	if s.conf.Log != nil {
		s.conf.Log.Error(message, args...)
	}
}

// Control handles what the client sent since the last tick of the world of
// the player, in that tick, then sends chunks and updates commands. Once
// the connection closed, it closes the player.
func (s *Session) Control(tx *world.Tx, e world.Entity) {
	if s.teardownStarted.Load() {
		return
	}
	c, ok := e.(Controllable)
	if !ok {
		return
	}
	s.windows.tick()
	packets, closed := s.takeInbox()
	failed, left := s.handleInbox(packets, tx, c)
	s.putInboxSpare(packets[:0])
	if left {
		return
	}
	if closed || failed {
		s.closeControllable(c)
		return
	}
	if err := s.updateSafely(tx, c); err != nil {
		s.conf.Log.Debug("update session: " + err.Error())
		s.closeControllable(c)
	}
}

// updateSafely sends the session what changed for it after the packets of a
// tick: its commands, the entities and the chunks around it. A panic of it,
// as of encoding a chunk or of a loader, is turned into an error that closes
// the session, as one handling a packet is, rather than taking down the tick
// of the world.
func (s *Session) updateSafely(tx *world.Tx, c Controllable) (err error) {
	defer func() {
		if v := recover(); v != nil {
			faultcheck.Report("session update", v)
			s.conf.Log.Error("panic updating a session", "panic", v, "stack", string(runtimedebug.Stack()))
			err = fmt.Errorf("panic: %v", v)
		}
	}()
	s.commandState.update(s, c)
	s.updateCongestion(tx)
	s.updateInterest(tx, c.Position())
	s.tickMoveThrottle()
	s.sendChunks(tx, c)
	return nil
}

// handleInbox handles the packets taken from the inbox, clearing them, and
// reports a packet that failed, which ends the session, or one that took
// the player to another world, whose ticks handle the rest. A single panic
// recovery frame wraps the batch so a panicking handler closes this session
// rather than taking down the tick of the world.
func (s *Session) handleInbox(packets []received, tx *world.Tx, c Controllable) (failed, left bool) {
	if len(packets) == 0 {
		return false, false
	}
	var curIdx int
	var curPk proto.Packet
	defer func() {
		if v := recover(); v != nil {
			s.handlingInput.Store(false)
			faultcheck.Report("session packet handler", v)
			s.conf.Log.Error("panic handling a packet", "packet", fmt.Sprintf("%T", curPk), "panic", v, "stack", string(runtimedebug.Stack()))
			s.conf.Log.Debug("process packet: " + fmt.Errorf("%T: panic: %v", curPk, v).Error())
			clear(packets[curIdx+1:])
			failed, left = true, false
		}
	}()
	for i, r := range packets {
		packets[i] = received{}
		curIdx, curPk = i, r.pk
		s.handlingArrived = r.at
		if err := s.handlePacket(r.pk, tx, c); err != nil {
			if errors.Is(err, errInputDeferred) {
				// The client is ahead of time, as the game judges it: its
				// input and what came after it wait for a later tick, in
				// their order.
				s.requeue(append([]received{r}, packets[i+1:]...))
				clear(packets[i+1:])
				return false, false
			}
			s.conf.Log.Debug("process packet: " + err.Error())
			clear(packets[i+1:])
			return true, false
		}
		if _, here := s.ent.Entity(tx); !here {
			s.requeue(packets[i+1:])
			clear(packets[i+1:])
			return false, true
		}
	}
	return false, false
}

const maxInboxDrainPerTick = 512

// takeInbox takes up to maxInboxDrainPerTick packets of the inbox for the world
// to handle, giving back the memory they took, and reports whether the
// connection closed.
func (s *Session) takeInbox() (packets []received, closed bool) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if len(s.inbox) > maxInboxDrainPerTick {
		packets = make([]received, maxInboxDrainPerTick)
		copy(packets, s.inbox[:maxInboxDrainPerTick])
		for i := range maxInboxDrainPerTick {
			s.inboxCost = max(0, s.inboxCost-max(packets[i].cost, 0))
		}
		rem := copy(s.inbox, s.inbox[maxInboxDrainPerTick:])
		clear(s.inbox[rem:])
		s.inbox = s.inbox[:rem]
		return packets, s.inboxClosed
	}
	packets, closed = s.inbox, s.inboxClosed
	s.inbox, s.inboxCost = s.inboxSpare, 0
	s.inboxSpare = nil
	return packets, closed
}

// putInboxSpare keeps a cleared inbox slice for reuse while the inbox stays open.
func (s *Session) putInboxSpare(spare []received) {
	s.inboxMu.Lock()
	if !s.inboxClosed {
		s.inboxSpare = spare
	}
	s.inboxMu.Unlock()
}

// requeue puts packets back at the front of the inbox.
func (s *Session) requeue(packets []received) {
	if len(packets) == 0 {
		return
	}
	addedCost := 0
	for _, r := range packets {
		c := r.cost
		if c < 0 {
			c = 0
		}
		if c > maxInboxCost-addedCost {
			addedCost = maxInboxCost + 1
			break
		}
		addedCost += c
	}
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if s.inboxClosed {
		return
	}
	if len(packets) > maxInbox-len(s.inbox) || addedCost > maxInboxCost-s.inboxCost {
		inboxCut.Inc()
		s.conf.Log.Debug("client requeue exceeds inbox limits", "packets", len(s.inbox)+len(packets), "bytes", s.inboxCost+addedCost)
		s.inboxClosed = true
		clear(s.inbox)
		s.inbox = nil
		s.inboxCost = 0
		go s.CloseConnection()
		return
	}
	requeued := make([]received, len(packets)+len(s.inbox))
	copy(requeued, packets)
	copy(requeued[len(packets):], s.inbox)
	s.inbox = requeued
	s.inboxCost += addedCost
}

// closeControllable closes the Controllable of a session whose connection
// closed. A player leaves and closes the session itself, possibly after it
// respawned in another world; if it did not, such as when its quit handler
// panicked, it is made to leave once that is done.
func (s *Session) closeControllable(c Controllable) {
	s.CloseConnection()
	func() {
		// A panic of code closing the player, a handler of the user for
		// one, must not take down the tick: the session still closes.
		defer func() {
			if v := recover(); v != nil {
				faultcheck.Report("session close player", v)
				s.conf.Log.Error("panic closing the player of a session", "panic", v, "stack", string(runtimedebug.Stack()))
			}
		}()
		_ = c.Close()
	}()
	if s.teardownStarted.Load() {
		return
	}
	go func() {
		// The Controllable might no longer be in the same world after
		// closing, so it leaves in a transaction of its own.
		if err := s.callControllable(context.Background(), func(tx *world.Tx, c Controllable) error {
			c.Leave(tx)
			return nil
		}); err != nil && !sessionOwnerStopped(err) {
			s.conf.Log.Debug("close session: " + err.Error())
		}
	}()
}

// commandUpdates is what the command updates of a session start from: the
// commands, enums and soft enums the client was sent last.
type commandUpdates struct {
	ready      bool
	ticks      int
	runnables  map[string]map[int]cmd.Runnable
	enums      map[string]cmd.Enum
	enumValues map[string][]string
	softEnums  map[string]struct{}
}

// update sends the commands of the player first, then updates them: enums
// every second, commands once they may have changed and every five
// seconds otherwise.
func (u *commandUpdates) update(s *Session, c Controllable) {
	if !u.ready {
		u.softEnums = make(map[string]struct{})
		u.runnables = s.sendAvailableCommands(c, u.softEnums)
		u.enums, u.enumValues = s.enums(c)
		s.commandsDirty.Store(false)
		u.ready = true
		return
	}
	if u.ticks++; u.ticks%20 == 0 {
		// Enum resending happens relatively often and frequent updates are more important than with full
		// command changes. Those are generally only related to permission changes, which doesn't happen often.
		u.runnables = s.resendEnums(u.enums, u.enumValues, u.softEnums, u.runnables, c)
	}
	if dirty := s.commandsDirty.Swap(false); dirty || u.ticks%100 == 0 {
		// Permission changes refresh commands on the next tick; otherwise
		// check for command changes every five seconds.
		if r, ok := s.resendCommands(u.runnables, c, u.softEnums); ok {
			u.runnables = r
			u.enums, u.enumValues = s.enums(c)
		}
	}
}

// sendChunks sends the next up to 4 chunks to the connection. What chunks are loaded depends on the connection of
// the chunk loader and the chunks that were previously loaded.
func (s *Session) sendChunks(tx *world.Tx, c Controllable) {
	var worldSwitched bool
	if w := tx.World(); s.chunkLoader.World() != w && w != nil {
		worldSwitched = true
		s.handleWorldSwitch(w, tx, c)
	}
	pos := c.Position()
	chunkRadius := s.chunkRadius.Load()
	s.chunkLoader.Move(tx, pos)

	blockPos := cube.PosFromVec3(pos)
	chunkPos := world.ChunkPos{int32(blockPos[0] >> 4), int32(blockPos[2] >> 4)}
	if s.lastChunkPos != chunkPos || worldSwitched {
		s.lastChunkPos = chunkPos
		s.writePacket(&mc.NetworkChunkPublisherUpdatePacket{
			Position: mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
			Radius:   uint32(chunkRadius) << 4,
		})
	}
	s.loadChunks(tx)
}

// loadChunks answers the sub-chunk requests of the client and loads the
// next up to 4 chunks, as far as the connection has room for chunks this
// tick: see connRoom. Chunks wait while requests do, as the client asks
// for the sub-chunks of each: room is left only once none are queued.
func (s *Session) loadChunks(tx *world.Tx) {
	room := s.connRoom()
	s.sendSubChunks(tx, room)
	if s.chunkRoom(room) > 0 {
		s.blobMu.Lock()
		toLoad := maxChunkTransactions - len(s.openChunkTransactions)
		s.blobMu.Unlock()
		if toLoad > 4 {
			toLoad = 4
		}
		if toLoad > 0 {
			s.chunkLoader.Load(tx, toLoad)
		}
	}
	s.chunkBytes = 0
}

// handleWorldSwitch handles the player of the Session switching worlds.
func (s *Session) handleWorldSwitch(w *world.World, tx *world.Tx, c Controllable) {
	if s.conn.ClientCacheEnabled() {
		s.blobMu.Lock()
		s.blobs = map[uint64][]byte{}
		s.openChunkTransactions = nil
		s.blobMu.Unlock()
	}

	dim, _ := world.DimensionID(w.Dimension())
	same := w.Dimension() == s.chunkLoader.World().Dimension()
	if !same {
		s.changeDimension(int32(dim), false, c)
	}
	s.ViewEntityTeleport(c, c.Position())
	s.chunkLoader.ChangeWorld(tx, w)
}

// changeDimension changes the dimension of the client. If silent is set to true, the portal noise will be stopped
// immediately.
func (s *Session) changeDimension(dim int32, silent bool, c Controllable) {
	s.changingDimension.Store(true)
	s.resetInventory("dimension change")
	var loadingScreenID proto.Optional[uint32]
	if h, ok := s.handlers[mc.IDServerBoundLoadingScreen].(*ServerBoundLoadingScreenHandler); ok && h != nil {
		id := h.currentID.Add(1)
		h.expectedID.Store(id)
		loadingScreenID = proto.Some(id)
	}

	s.writePacket(&mc.ChangeDimensionPacket{
		Dimension:       dim,
		Position:        vec64To32(entityNetworkPosition(c, c.Position())),
		LoadingScreenID: loadingScreenID,
	})
	s.writePacket(&mc.StopSoundPacket{StopAll: silent})
	s.writePacket(&mc.PlayStatusPacket{Status: mc.PlayStatusPlayerSpawn})

	// As of v1.19.50, the dimension ack that is meant to be sent by the client is now sent by the server. The client
	// still sends the ack, but after the server has sent it. Thanks to Mojang for another groundbreaking change.
	s.writePacket(&mc.PlayerActionPacket{
		EntityRuntimeID: selfEntityRuntimeID,
		ActionType:      mc.PlayerActionDimensionChangeDone,
	})
}

// ChangingDimension returns whether the session is currently changing dimension or not.
func (s *Session) ChangingDimension() bool {
	return s.changingDimension.Load()
}

// ChunkRadius returns the chunk radius of the session.
func (s *Session) ChunkRadius() int32 {
	return s.chunkRadius.Load()
}

// handlePacket handles an incoming packet, processing it accordingly. If the packet had invalid data or was
// otherwise not valid in its context, an error is returned.
func (s *Session) handlePacket(pk proto.Packet, tx *world.Tx, c Controllable) (err error) {
	s.lastActivity.Store(time.Now().UnixNano())
	if s.hasInInterceptors.Load() {
		var ok bool
		if pk, ok = s.runInInterceptors(pk); !ok || pk == nil {
			return nil
		}
	}
	handler, ok := s.handlers[pk.ID()]
	if !ok {
		s.logUnhandled(pk)
		return nil
	}
	if handler == nil {
		// A nil handler means it was explicitly unhandled.
		return nil
	}
	s.handlingInput.Store(true)
	defer s.handlingInput.Store(false)
	if err := handler.Handle(pk, s, tx, c); err != nil {
		return fmt.Errorf("%T: %w", pk, err)
	}
	return nil
}

// registerHandlers registers all packet handlers found in the packetHandler package.
func (s *Session) registerHandlers() {
	s.handlers = map[uint32]packetHandler{
		mc.IDActorEvent:                     nil,
		mc.IDAdventureSettings:              nil, // Deprecated, the client still sends this though.
		mc.IDAnimate:                        nil,
		mc.IDAnvilDamage:                    nil,
		mc.IDBlockActorData:                 &BlockActorDataHandler{},
		mc.IDBlockPickRequest:               &BlockPickRequestHandler{},
		mc.IDBookEdit:                       &BookEditHandler{},
		mc.IDBossEvent:                      nil,
		mc.IDClientCacheBlobStatus:          &ClientCacheBlobStatusHandler{},
		mc.IDCommandRequest:                 &CommandRequestHandler{},
		mc.IDCommandBlockUpdate:             &CommandBlockUpdateHandler{},
		mc.IDContainerClose:                 &ContainerCloseHandler{},
		mc.IDEmote:                          &EmoteHandler{},
		mc.IDEmoteList:                      nil,
		mc.IDFilterText:                     nil,
		mc.IDInteract:                       &InteractHandler{},
		mc.IDInventoryTransaction:           &InventoryTransactionHandler{},
		mc.IDItemStackRequest:               &ItemStackRequestHandler{changes: map[byte]map[byte]changeInfo{}, responseChanges: map[int32]map[*inventory.Inventory]map[byte]responseChange{}},
		mc.IDLecternUpdate:                  &LecternUpdateHandler{},
		mc.IDMobEquipment:                   &MobEquipmentHandler{},
		mc.IDModalFormResponse:              &ModalFormResponseHandler{forms: make(map[uint32]form.Form)},
		mc.IDMovePlayer:                     nil,
		mc.IDNPCRequest:                     &NPCRequestHandler{},
		mc.IDPlayerAction:                   &PlayerActionHandler{},
		mc.IDPlayerAuthInput:                &PlayerAuthInputHandler{},
		mc.IDPlayerSkin:                     &PlayerSkinHandler{},
		mc.IDMapInfoRequest:                 &MapInfoRequestHandler{},
		mc.IDPlayerToggleCrafterSlotRequest: &CrafterSlotToggleHandler{},
		mc.IDRequestAbility:                 &RequestAbilityHandler{},
		mc.IDRequestChunkRadius:             &RequestChunkRadiusHandler{},
		mc.IDRequestPermissions:             &RequestPermissionsHandler{},
		mc.IDRespawn:                        &RespawnHandler{},
		mc.IDSetPlayerInventoryOptions:      nil,
		mc.IDSubChunkRequest:                &SubChunkRequestHandler{},
		mc.IDStructureBlockUpdate:           &StructureBlockUpdateHandler{},
		mc.IDStructureTemplateDataRequest:   &StructureTemplateDataRequestHandler{},
		mc.IDText:                           &TextHandler{},
		mc.IDServerBoundLoadingScreen:       &ServerBoundLoadingScreenHandler{},
		mc.IDServerBoundDiagnostics:         &ServerBoundDiagnosticsHandler{},
	}
	s.handlers[mc.IDPositionTrackingDBClientRequest] = &PositionTrackingDBHandler{}
	s.registerPrimaryHandlers()
}

// actorIdentifier represents the structure of an actor identifier sent over the network.
type actorIdentifier struct {
	// ID is a unique namespaced identifier for the entity.
	ID string `nbt:"id"`
}

// sendAvailableEntities sends all registered entities to the player, in the
// order BDS lists them (see actorTypesInOrder).
func (s *Session) sendAvailableEntities(w *world.World) {
	var identifiers []actorIdentifier
	for _, id := range s.tables().entities(actorTypesInOrder(w.EntityRegistry(), bdsActorIdentifierRank)) {
		identifiers = append(identifiers, actorIdentifier{ID: id})
	}
	serialisedEntityData, err := nbt.Marshal(map[string]any{"idlist": identifiers})
	if err != nil {
		// Avoid crashing the session if serialization fails; log and skip the packet.
		s.conf.Log.Error("failed to marshal entity identifiers", "err", err)
		return
	}
	s.writePacket(&mc.AvailableActorIdentifiersPacket{SerialisedEntityIdentifiers: serialisedEntityData})
	s.sendActorProperties(w)
}
