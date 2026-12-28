package session

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

// Controllable is a client-controlled entity inside a server world.
type Controllable = client.Controllable

// selfEntityID is the Java entity ID used for the session's own player.
const selfEntityID int32 = 1

const (
	maxInboxPackets   = 2048
	maxInboxBytes     = 4 << 20
	maxPacketsPerTick = 256
	maxQueuedPackets  = 16 * 1024
	maxKeptBatch      = 1024
	c2sPacketRate     = 500.0
	c2sPacketBurst    = 2048.0
	c2sByteRate       = 2 << 20
	c2sByteBurst      = 8 << 20
	defaultRadius     = 10
)

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func (b *tokenBucket) refill(now time.Time, rate, burst float64) {
	if b.last.IsZero() {
		b.tokens = burst
		b.last = now
	} else if dt := now.Sub(b.last).Seconds(); dt > 0 {
		b.tokens = min(burst, b.tokens+dt*rate)
		b.last = now
	}
}

func (b *tokenBucket) canAllow(now time.Time, rate, burst float64) bool {
	b.refill(now, rate, burst)
	return b.tokens >= 1
}

func (b *tokenBucket) allow(now time.Time, rate, burst float64) bool {
	return b.allowN(now, rate, burst, 1)
}

func (b *tokenBucket) allowN(now time.Time, rate, burst, cost float64) bool {
	if cost < 0 {
		cost = 0
	}
	b.refill(now, rate, burst)
	if b.tokens < cost {
		return false
	}
	b.tokens -= cost
	return true
}

var (
	slotKeysMu sync.RWMutex
	slotKeys   = map[int32]*world.SlotKey{
		775: world.NewSlotKey("java:v775"),
		776: world.NewSlotKey("java:v776"),
		777: world.NewSlotKey("java:v777"),
		778: world.NewSlotKey("java:v778"),
		779: world.NewSlotKey("java:v779"),
	}
)

// javaSlotKey namespaces Java 26.3 full-chunk wire payloads on *world.Column.Cache.
var javaSlotKey = slotKeyFor(versions.Model())

func slotKeyFor(proto *versions.Protocol) *world.SlotKey {
	num := int32(777)
	if proto != nil {
		num = proto.Number
	}
	slotKeysMu.RLock()
	sk := slotKeys[num]
	slotKeysMu.RUnlock()
	if sk != nil {
		return sk
	}
	slotKeysMu.Lock()
	defer slotKeysMu.Unlock()
	if sk = slotKeys[num]; sk == nil {
		sk = world.NewSlotKey(fmt.Sprintf("java:v%d", num))
		slotKeys[num] = sk
	}
	return sk
}

// Compile-time checks verifying Session fulfills the server client contracts.
var (
	_ client.Joining      = (*Session)(nil)
	_ world.Controller    = (*Session)(nil)
	_ world.BatchViewer   = (*Session)(nil)
	_ world.FailingViewer = (*Session)(nil)
)

// ListenConfig configures the Java Edition TCP listener.
type ListenConfig struct {
	Log                  *slog.Logger
	AuthEnabled          bool
	CompressionThreshold int
	MaxPlayers           int
	MaxChunkRadius       int
	Allower              server.Allower
	StatusProvider       func() java.Status
	Blocks               world.BlockRegistry
	SessionServerURL     string
	SessionHTTPClient    *http.Client
	Primary              *versions.Protocol
	Allowed              []*versions.Protocol
}

// Config configures a single Java Edition Session.
type Config struct {
	Log            *slog.Logger
	MaxChunkRadius int
	BlockRegistry  world.BlockRegistry
	Roster         *client.Roster
	Permissions    func(id uuid.UUID) client.Permissions
	RequestRole    func(from, target uuid.UUID, r client.RoleRequest)
	Protocol       *versions.Protocol
}

// Options carries authenticated login and client settings into New.
type Options struct {
	Identity      client.Identity
	Profile       client.Profile
	Properties    []v777.ProfileProperty
	Skin          skin.Skin
	Locale        language.Tag
	ViewDistance  int32
	MainHand      int32
	SkinParts     uint8
	HasClientInfo bool
	Protocol      *versions.Protocol
}

type receivedPacket struct {
	id   int32
	body []byte
	at   time.Time
}

// Session bridges a Java 26.3 TCP connection to the neutral server/world and
// server/client contracts.
type Session struct {
	conf       Config
	conn       *java.Conn
	proto      *versions.Protocol
	wireCodec  *codec.Codec
	data       *javadata.Table
	slotKey    *world.SlotKey
	identity   client.Identity
	profile    client.Profile
	properties []v777.ProfileProperty
	skin       skin.Skin
	locale     language.Tag

	viewDistance   atomic.Int32
	mainHand       atomic.Int32
	skinParts      atomic.Uint32
	skinPartsSet   atomic.Bool
	cachedGameMode atomic.Int32

	teardownStarted atomic.Bool
	connOnce        sync.Once
	closing         atomic.Bool

	ent             *world.EntityHandle
	control         atomic.Pointer[Controllable]
	viewLayer       *world.ViewLayer
	viewLayerActive atomic.Bool

	packetsMu      sync.Mutex
	pendingPackets []v777.Packet
	holdPackets    int
	heldPackets    []v777.Packet
	flushCh        chan struct{}
	connWriteMu    sync.Mutex

	inboxMu       sync.Mutex
	inbox         []receivedPacket
	inboxSpare    []receivedPacket
	inboxBytes    int
	inboxClosed   bool
	inboxOverflow bool
	lastActivity  atomic.Int64

	blockReg              world.BlockRegistry
	chunkLoader           *world.Loader
	chunkRadius           atomic.Int32
	maxChunkRadius        int32
	chunksEvictDirty      atomic.Bool
	dimMu                 sync.RWMutex
	lastChunkPos          world.ChunkPos
	lastChunkRadius       int32
	dim                   world.Dimension
	spawnPos              cube.Pos
	spawnDim              world.Dimension
	loadedChunksMu        sync.Mutex
	loadedChunks          map[world.ChunkPos]struct{}
	chunksPerTick         atomic.Int32
	chunkBatchPending     atomic.Bool
	blockUpdatesMu        sync.Mutex
	blockUpdates          map[cube.Pos]int32
	blockUpdatesLayer0    map[cube.Pos]struct{}
	blockEntityUpdates    map[cube.Pos]world.Block
	blockAckSeq           atomic.Int32
	keepAliveMu           sync.Mutex
	keepAliveID           int64
	keepAliveSent         time.Time
	keepAlivePending      bool
	latency               atomic.Int64
	respawnedChunkReset   atomic.Bool
	lastWorldSeed         int64
	hasWorldSeed          bool
	worldAge              atomic.Int64
	dayTime               atomic.Int64
	timePaused            atomic.Bool
	knownWeatherRain      atomic.Bool
	knownWeatherThunder   atomic.Bool
	blockStatesCachedOnce sync.Once
	chunkBatch            atomic.Pointer[chunkBatchState]

	// Entity, inventory, menu, HUD, and input state owned by gameplay modules.
	entityMu         sync.RWMutex
	entityRuntimeIDs map[*world.EntityHandle]int32
	entities         map[int32]*world.EntityHandle
	entityUUIDs      map[*world.EntityHandle]uuid.UUID
	nextEntityID     atomic.Int32
	hiddenEntities   map[uuid.UUID]struct{}
	hidesEntities    atomic.Bool
	trackedPosMu     sync.Mutex
	trackedPos       map[int32]trackedEntityState

	extrasOnce  sync.Once
	extrasState sessionExtras

	inv, offHand, enderChest, ui *inventory.Inventory
	armour                       *inventory.Armour
	heldSlot                     atomic.Pointer[uint32]

	menu            atomic.Pointer[menu.Menu]
	menuMu          sync.Mutex
	menuContainerID int32
	menuStateID     atomic.Int32
	menuTypeID      int32
	cursorItem      item.Stack

	teleportMu       sync.Mutex
	teleportID       int32
	teleportPos      mgl64.Vec3
	teleportRot      cube.Rotation
	hasTeleportRot   bool
	awaitingTeleport bool

	moving          atomic.Bool
	handlingInput   atomic.Bool
	inDrain         atomic.Bool
	resyncDirty     atomic.Bool
	handlingArrived time.Time
	commandsDirty   atomic.Bool

	chatLimit         tokenBucket
	cmdLimit          tokenBucket
	suggestLimit      tokenBucket
	pingLimit         tokenBucket
	clientInfoLimit   tokenBucket
	bookEditLimit     tokenBucket
	creativeDropLimit tokenBucket

	bossBarMu       sync.Mutex
	bossBars        map[string]uuid.UUID
	scoreboardMu    sync.Mutex
	scoreboardName  string
	scoreboardLines []string

	titleFadeIn  atomic.Int32
	titleStay    atomic.Int32
	titleFadeOut atomic.Int32

	breaking          atomic.Pointer[breakingState]
	blockingShield    atomic.Bool
	blockingOffhand   atomic.Bool
	shieldForcedSneak atomic.Bool

	lastPos  mgl64.Vec3
	lastRot  cube.Rotation
	onGround bool
}

type breakingState struct {
	pos  cube.Pos
	face cube.Face
}

func (s *Session) setBreaking(pos cube.Pos, face cube.Face) {
	s.breaking.Store(&breakingState{pos: pos, face: face})
}

func (s *Session) clearBreaking() {
	s.breaking.Store(nil)
}

func (s *Session) isBreaking() bool {
	return s.breaking.Load() != nil
}

func (s *Session) breakingAt() (cube.Pos, bool) {
	st := s.breaking.Load()
	if st == nil {
		return cube.Pos{}, false
	}
	return st.pos, true
}

// New constructs a Session for conn once Configuration completes.
func New(conn *java.Conn, conf Config, opts Options) *Session {
	if conf.Log == nil {
		conf.Log = slog.Default()
	}
	if conf.Roster == nil {
		conf.Roster = new(client.Roster)
	}
	if opts.Locale == language.Und {
		opts.Locale = language.English
	}
	maxR := int32(conf.MaxChunkRadius)
	if maxR <= 0 {
		maxR = defaultRadius
	}
	r := opts.ViewDistance
	if r <= 0 || r > maxR {
		r = maxR
	}
	proto := opts.Protocol
	if proto == nil {
		proto = conf.Protocol
	}
	if proto == nil {
		proto = versions.NewestPrimary()
	}
	wireCodec := proto.Wire
	if wireCodec == nil {
		wireCodec = codec.V777
	}
	data := proto.Table()
	if data == nil {
		data = javadata.Latest()
	}
	conf.Log = logging.Sub(conf.Log, logging.Session).With("name", opts.Identity.Name, "uuid", opts.Identity.UUID, "proto", proto.Number)
	s := &Session{
		conf:               conf,
		conn:               conn,
		proto:              proto,
		wireCodec:          wireCodec,
		data:               data,
		slotKey:            slotKeyFor(proto),
		blockReg:           conf.BlockRegistry,
		identity:           opts.Identity,
		profile:            opts.Profile,
		properties:         slices.Clone(opts.Properties),
		skin:               opts.Skin,
		locale:             opts.Locale,
		flushCh:            make(chan struct{}, 1),
		maxChunkRadius:     maxR,
		loadedChunks:       make(map[world.ChunkPos]struct{}),
		blockUpdates:       make(map[cube.Pos]int32),
		blockUpdatesLayer0: make(map[cube.Pos]struct{}),
		blockEntityUpdates: make(map[cube.Pos]world.Block),
		entityRuntimeIDs:   make(map[*world.EntityHandle]int32),
		entities:           make(map[int32]*world.EntityHandle),
		entityUUIDs:        make(map[*world.EntityHandle]uuid.UUID),
		hiddenEntities:     make(map[uuid.UUID]struct{}),
		bossBars:           make(map[string]uuid.UUID),
	}
	s.chunkRadius.Store(r)
	s.viewDistance.Store(opts.ViewDistance)
	s.mainHand.Store(opts.MainHand)
	s.skinParts.Store(uint32(opts.SkinParts))
	s.skinPartsSet.Store(opts.HasClientInfo || opts.SkinParts != 0)
	s.cachedGameMode.Store(v777.GameTypeSurvival)
	s.chunksPerTick.Store(10)
	s.nextEntityID.Store(selfEntityID)
	s.lastActivity.Store(time.Now().UnixNano())
	s.titleFadeIn.Store(10)
	s.titleStay.Store(70)
	s.titleFadeOut.Store(20)
	s.viewLayer = world.NewViewLayer(s)
	go s.flushLoop()
	return s
}

func (s *Session) controlled() Controllable {
	if c := s.control.Load(); c != nil {
		return *c
	}
	return nil
}

func (s *Session) roster() *client.Roster {
	if s.conf.Roster == nil {
		s.conf.Roster = new(client.Roster)
	}
	return s.conf.Roster
}

func (s *Session) currentDim() world.Dimension {
	if s == nil {
		return nil
	}
	s.dimMu.RLock()
	dim := s.dim
	s.dimMu.RUnlock()
	return dim
}

func (s *Session) blockRegistry() world.BlockRegistry {
	if s == nil {
		return nil
	}
	s.dimMu.RLock()
	reg := s.blockReg
	s.dimMu.RUnlock()
	if reg != nil {
		return reg
	}
	return s.conf.BlockRegistry
}

func (s *Session) entityID(h *world.EntityHandle) (int32, bool) {
	s.entityMu.RLock()
	id, ok := s.entityRuntimeIDs[h]
	s.entityMu.RUnlock()
	return id, ok
}

// writePacket queues pk for asynchronous writing on the session flush goroutine.
func (s *Session) writePacket(pk v777.Packet) {
	if s == nil || pk == nil || s.closing.Load() {
		return
	}
	s.packetsMu.Lock()
	if s.closing.Load() {
		s.packetsMu.Unlock()
		return
	}
	if len(s.pendingPackets)+len(s.heldPackets) >= maxQueuedPackets {
		s.packetsMu.Unlock()
		if s.closing.CompareAndSwap(false, true) {
			s.closeConnectionAsync()
		}
		return
	}
	if s.holdPackets > 0 {
		s.heldPackets = append(s.heldPackets, pk)
		s.packetsMu.Unlock()
		return
	}
	s.pendingPackets = append(s.pendingPackets, pk)
	s.packetsMu.Unlock()
	s.signalFlush()
}

func (s *Session) signalFlush() {
	select {
	case s.flushCh <- struct{}{}:
	default:
	}
}

// BeginBatch holds packets queued during a world tick until EndBatch.
func (s *Session) BeginBatch() {
	if s == nil {
		return
	}
	s.packetsMu.Lock()
	s.holdPackets++
	s.packetsMu.Unlock()
}

func (s *Session) isBatching() bool {
	if s == nil {
		return false
	}
	s.packetsMu.Lock()
	batching := s.holdPackets > 0
	s.packetsMu.Unlock()
	return batching
}

// EndBatch flushes packets accumulated since BeginBatch to the socket writer.
func (s *Session) EndBatch() {
	if s == nil {
		return
	}
	s.flushBlockUpdates()
	s.packetsMu.Lock()
	if s.holdPackets <= 0 {
		s.packetsMu.Unlock()
		return
	}
	s.holdPackets--
	if s.holdPackets > 0 || len(s.heldPackets) == 0 {
		s.packetsMu.Unlock()
		return
	}
	if s.closing.Load() {
		clear(s.heldPackets)
		s.heldPackets = nil
		s.packetsMu.Unlock()
		return
	}
	s.pendingPackets = append(s.pendingPackets, s.heldPackets...)
	if cap(s.heldPackets) > maxKeptBatch {
		s.heldPackets = nil
	} else {
		clear(s.heldPackets)
		s.heldPackets = s.heldPackets[:0]
	}
	s.packetsMu.Unlock()
	s.signalFlush()
}

func (s *Session) clearPacketQueue() {
	s.packetsMu.Lock()
	clear(s.pendingPackets)
	clear(s.heldPackets)
	s.pendingPackets = nil
	s.heldPackets = nil
	s.packetsMu.Unlock()
	s.signalFlush()
}

func (s *Session) flushLoop() {
	defer func() {
		if r := recover(); r != nil {
			if s.conf.Log != nil {
				s.conf.Log.Error("Java flushLoop panicked", "panic", r)
			}
			s.CloseConnection()
		}
	}()
	var batch []v777.Packet
	for range s.flushCh {
		for {
			s.packetsMu.Lock()
			if len(s.pendingPackets) == 0 {
				closed := s.closing.Load()
				s.packetsMu.Unlock()
				if closed {
					return
				}
				break
			}
			batch, s.pendingPackets = s.pendingPackets, batch[:0]
			if cap(s.pendingPackets) > maxKeptBatch {
				s.pendingPackets = nil
			}
			s.packetsMu.Unlock()

			s.writeBatch(batch)
			if cap(batch) > maxKeptBatch {
				batch = nil
			} else {
				clear(batch)
			}
		}
	}
}

func (s *Session) table() *javadata.Table {
	if s != nil && s.data != nil {
		return s.data
	}
	return javadata.Latest()
}

func (s *Session) codec() *codec.Codec {
	if s != nil && s.wireCodec != nil {
		return s.wireCodec
	}
	return codec.V777
}

func (s *Session) cacheSlotKey() *world.SlotKey {
	if s != nil && s.slotKey != nil {
		return s.slotKey
	}
	return slotKeyFor(nil)
}

func (s *Session) writeBatch(batch []v777.Packet) {
	if s.conn == nil {
		return
	}
	wc := s.codec()
	s.connWriteMu.Lock()
	defer s.connWriteMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()
	_ = s.conn.SetBuffered(true)
	defer func() {
		err := s.conn.Flush()
		if setErr := s.conn.SetBuffered(false); err == nil {
			err = setErr
		}
		if err != nil && !s.closing.Load() {
			s.conf.Log.Debug("flush packet batch failed", "err", err)
			if s.closing.CompareAndSwap(false, true) {
				s.closeConnectionAsync()
			}
		}
	}()
	for _, pk := range batch {
		if s.closing.Load() {
			return
		}
		if err := wc.WritePacket(s.conn, codec.StatePlay, pk); err != nil {
			s.conf.Log.Debug("write packet failed", "err", err)
			if s.closing.CompareAndSwap(false, true) {
				s.closeConnectionAsync()
			}
			return
		}
	}
}

func (s *Session) closeConnectionAsync() {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if s.conf.Log != nil {
					s.conf.Log.Error("Java CloseConnection panicked", "panic", r)
				}
			}
		}()
		s.CloseConnection()
	}()
}

func (s *Session) receivePacket(id int32, body []byte) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if s.inboxClosed {
		return
	}
	if len(s.inbox) >= maxInboxPackets || len(body) > maxInboxBytes || s.inboxBytes+len(body) > maxInboxBytes {
		s.inboxClosed = true
		s.inboxOverflow = true
		if s.closing.CompareAndSwap(false, true) {
			s.closeConnectionAsync()
		}
		return
	}
	now := time.Now()
	s.lastActivity.Store(now.UnixNano())
	s.inboxBytes += len(body)
	s.inbox = append(s.inbox, receivedPacket{id: id, body: body, at: now})
}

func (s *Session) connClosed(err error) {
	s.inboxMu.Lock()
	s.inboxClosed = true
	s.inboxMu.Unlock()
}

func (s *Session) readPackets() {
	defer func() {
		if r := recover(); r != nil {
			if s.conf.Log != nil {
				s.conf.Log.Error("Java readPackets panicked", "panic", r)
			}
			s.connClosed(fmt.Errorf("panic: %v", r))
			s.CloseConnection()
		}
	}()
	s.conn.SetMaxUncompressedPacket(maxC2SPlayPacket)
	var pktLimit tokenBucket
	var byteLimit tokenBucket
	for {
		id, body, err := s.conn.ReadPacketMax(maxC2SPlayPacket)
		if err != nil {
			s.connClosed(err)
			return
		}
		now := time.Now()
		if !pktLimit.allow(now, c2sPacketRate, c2sPacketBurst) {
			s.connClosed(fmt.Errorf("java: C2S packet rate limit exceeded"))
			s.CloseConnection()
			return
		}
		if !byteLimit.allowN(now, c2sByteRate, c2sByteBurst, float64(len(body))) {
			s.connClosed(fmt.Errorf("java: C2S byte budget exceeded"))
			s.CloseConnection()
			return
		}
		s.receivePacket(id, body)
	}
}

func (s *Session) takeInbox() ([]receivedPacket, bool) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if len(s.inbox) <= maxPacketsPerTick {
		packets := s.inbox
		closed := s.inboxClosed
		s.inbox = s.inboxSpare[:0]
		s.inboxSpare = nil
		s.inboxBytes = 0
		return packets, closed
	}
	packets := s.inboxSpare[:0]
	if cap(packets) < maxPacketsPerTick {
		packets = make([]receivedPacket, maxPacketsPerTick)
	} else {
		packets = packets[:maxPacketsPerTick]
	}
	s.inboxSpare = nil
	copy(packets, s.inbox[:maxPacketsPerTick])
	takenBytes := 0
	for _, p := range packets {
		takenBytes += len(p.body)
	}
	rem := copy(s.inbox, s.inbox[maxPacketsPerTick:])
	clear(s.inbox[rem:])
	s.inbox = s.inbox[:rem]
	s.inboxBytes -= takenBytes
	if s.inboxBytes < 0 {
		s.inboxBytes = 0
	}
	return packets, s.inboxOverflow
}

// Control drains queued client packets on the entity's world goroutine and
// drives world and gameplay tick updates.
func (s *Session) Control(tx *world.Tx, e world.Entity) {
	if s.teardownStarted.Load() {
		return
	}
	c, ok := e.(Controllable)
	if !ok {
		return
	}
	packets, closed := s.takeInbox()
	failed, left := s.drainInbox(packets, tx, c)
	clear(packets)
	s.returnInboxSpare(packets[:0])
	if left {
		return
	}
	if closed || failed {
		s.closePlayerOnDisconnect(c)
		return
	}
	s.tickDyingEntities()
	if err := s.tickWorld(tx, c); err != nil {
		s.closePlayerOnDisconnect(c)
		return
	}
	if err := s.tickGameplay(tx, c); err != nil {
		s.closePlayerOnDisconnect(c)
	}
}

func (s *Session) returnInboxSpare(spare []receivedPacket) {
	s.inboxMu.Lock()
	if !s.inboxClosed && cap(spare) <= maxKeptBatch {
		s.inboxSpare = spare
	}
	s.inboxMu.Unlock()
}

func (s *Session) requeueInboxFront(tail []receivedPacket) {
	if len(tail) == 0 {
		return
	}
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if s.inboxClosed {
		return
	}
	tailBytes := 0
	for _, p := range tail {
		tailBytes += len(p.body)
	}
	merged := make([]receivedPacket, len(tail)+len(s.inbox))
	copy(merged, tail)
	copy(merged[len(tail):], s.inbox)
	s.inbox = merged
	s.inboxBytes += tailBytes
}

func (s *Session) drainInbox(packets []receivedPacket, tx *world.Tx, c Controllable) (failed, left bool) {
	s.inDrain.Store(true)
	defer func() {
		s.inDrain.Store(false)
		if s.resyncDirty.Swap(false) && !s.teardownStarted.Load() && !s.closing.Load() {
			s.flushResyncInventory()
		}
	}()
	for i, pkt := range packets {
		s.handlingInput.Store(true)
		s.handlingArrived = pkt.at
		err := s.handleRawPacket(pkt.id, pkt.body, tx, c)
		s.handlingInput.Store(false)
		if err != nil {
			if errors.Is(err, errMoveDeferred) {
				s.requeueInboxFront(packets[i:])
				return false, false
			}
			s.conf.Log.Debug("handle packet failed", "id", pkt.id, "err", err)
			return true, false
		}
		if s.teardownStarted.Load() {
			return false, true
		}
	}
	return false, false
}

func (s *Session) closePlayerOnDisconnect(c Controllable) {
	s.CloseConnection()
	if c != nil {
		_ = c.Close()
	}
}
