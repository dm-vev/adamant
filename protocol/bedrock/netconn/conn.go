// Package netconn runs the Bedrock connections of the server over
// NetherNet, and those of the players proxies open on links to it: it logs
// a client in, hands it the resource packs and starts its game, then
// carries the packets of its session. The session reads and writes the
// packets of the model, the generated codecs it is compiled against; a
// connection converts them to and from the protocol of its client, and
// they are batched by package bedrock of the net module. A connection has
// no goroutine of its own once it logged in: its session reads and writes
// on its own goroutines, and a batch goes out when the session flushes.
package netconn

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/net/bedrock"
	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/net/nethernet"
	"github.com/dm-vev/adamant/net/sctp"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/google/uuid"
)

// DisconnectError is returned by ReadPacket once the client disconnected,
// with the message it gave.
type DisconnectError string

func (e DisconnectError) Error() string { return "netconn: client disconnected: " + string(e) }

// transport carries the batches of a connection: a NetherNet connection,
// or a player a proxy opened on a link.
type transport interface {
	bedrock.MessageConn
	SetReadDeadline(t time.Time) error
	// SetReceiver has each message received from now on handed to recv
	// rather than queued for ReadMessage.
	SetReceiver(recv func(msg []byte))
	// OnClose has f called once the transport closed.
	OnClose(f func(error))
	RemoteAddr() net.Addr
}

// Conn is the connection of a client that logged in. It implements the
// connection a session of the server needs.
type Conn struct {
	l *Listener
	t transport
	// nn is the NetherNet connection of t, nil for a player of a proxy.
	nn *nethernet.Conn
	b  *bedrock.Conn
	// comp is the compression of b, set by the login before any Static
	// is written: that of the listener, none for a player of a proxy.
	comp bedrock.Compression
	// proto is the protocol the client speaks, set by the login before it
	// reads past RequestNetworkSettings, or past the token of a proxy.
	proto *versions.Protocol

	identity login.Identity
	// xboxLive reports that Xbox Live vouched for identity: it signed the
	// login, or the proxy that carries the client says it did.
	xboxLive     bool
	client       login.ClientData
	cacheEnabled atomic.Bool
	chunkRadius  atomic.Int32
	shieldID     atomic.Int32
	runtimeID    uint64

	// deferred holds packets read during the spawn that the session reads first.
	deferred      [][]byte
	deferredBytes int
	// converted holds the packets of the model past the first that a
	// packet ReadPacket read converted to, which it returns next.
	converted []proto.Packet
	// limits holds the buckets of packetLimits, used by the reader alone.
	limits [len(packetLimits)]limitBucket

	writeMu sync.Mutex
	// w encodes the packets written.
	w wire.Writer
	// bw, batchFn, writeBatchFn, pendingBatch and pendingPanic are guarded by writeMu during WriteBatch.
	bw           *bedrock.BatchWriter
	batchFn      func(*bedrock.BatchWriter) error
	writeBatchFn func(proto.Packet) error
	pendingBatch []proto.Packet
	pendingPanic func(proto.Packet, any)

	closeOnce sync.Once
	connected time.Time
	// source is the address the client counts against for MaxPerAddress,
	// the zero Prefix if none.
	source netip.Prefix
	// slot is set once the client holds a player slot, of the slots
	// MaximumPlayers bounds.
	slot bool
}

func newConn(l *Listener, t transport, nn *nethernet.Conn) *Conn {
	return &Conn{
		l:         l,
		t:         t,
		nn:        nn,
		b:         bedrock.NewConn(t, l.batches),
		connected: time.Now(),
	}
}

// Stats are the state of the connection of a client, as a netstat shows
// it.
type Stats struct {
	nethernet.Stats
	// Protocol is the protocol the client speaks.
	Protocol int32
	// Connected is when the connection opened.
	Connected time.Time
	// Proxied reports whether a proxy carries the connection, which then
	// has no state of NetherNet but the address of the client.
	Proxied bool
}

// Stats returns the state of the connection.
func (c *Conn) Stats() Stats {
	st := Stats{Protocol: c.proto.Number, Connected: c.connected}
	if c.nn == nil {
		st.Proxied = true
		if a, ok := c.t.RemoteAddr().(*net.UDPAddr); ok {
			ap := a.AddrPort()
			st.Remote = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
		}
		return st
	}
	st.Stats = c.nn.Stats()
	st.Relayed = c.l.nn.Relayed(st.Remote)
	return st
}

// Protocol returns the protocol the client speaks.
func (c *Conn) Protocol() *versions.Protocol { return c.proto }

// protocol returns the protocol the client speaks, the one the listener
// advertises before the login told it.
func (c *Conn) protocol() *versions.Protocol {
	if c.proto == nil {
		if c.l == nil {
			return versions.Model()
		}
		return c.l.Advertised()
	}
	return c.proto
}

// IdentityData returns the identity the client logged in with.
func (c *Conn) IdentityData() login.Identity { return c.identity }

// Authenticated reports whether Xbox Live vouched for the identity the
// client logged in with: it signed the login, or the proxy that carries the
// client, holding the secret of the links, says it did. Otherwise the
// client named itself, its XUID included.
func (c *Conn) Authenticated() bool { return c.xboxLive }

// ClientData returns the client data of the login: skin, locale and such.
func (c *Conn) ClientData() login.ClientData { return c.client }

// ClientCacheEnabled reports whether the client caches chunks.
func (c *Conn) ClientCacheEnabled() bool { return c.cacheEnabled.Load() }

// ChunkRadius returns the chunk radius the client asked for.
func (c *Conn) ChunkRadius() int { return int(c.chunkRadius.Load()) }

// Latency returns half the round trip time of the transport, zero for a
// player of a proxy, whose link is not the way to the client.
func (c *Conn) Latency() time.Duration {
	if c.nn == nil {
		return 0
	}
	return c.nn.Latency()
}

// RemoteAddr returns the address of the client.
func (c *Conn) RemoteAddr() net.Addr { return c.t.RemoteAddr() }

// SetSendBatch has what the connection sends from now on gathered by b, to
// go out with what other connections send, until it is set to nil: see
// nethernet.SendBatch. A player of a proxy sends as before.
func (c *Conn) SetSendBatch(b *nethernet.SendBatch) {
	if c.nn != nil {
		c.nn.SetSendBatch(b)
	}
}

// Buffered returns the bytes sent to the client that it did not take yet,
// zero for a player of a proxy, which buffers for its clients itself.
func (c *Conn) Buffered() int {
	if c.nn == nil {
		return 0
	}
	return c.nn.Buffered()
}

// SendQueue returns the bytes sent to the client that wait behind those in
// flight, and the congestion window and round trip time of its path; all
// zero for a player of a proxy, which queues for its clients itself.
func (c *Conn) SendQueue() (queued, window int, rtt time.Duration) {
	if c.nn == nil {
		return 0, 0, 0
	}
	return sendQueue(c.nn.Stats().SCTP)
}

// sendQueue returns the bytes of an association that wait behind those in
// flight, and its congestion window and round trip time.
func sendQueue(st sctp.Stats) (queued, window int, rtt time.Duration) {
	// Flight counts the headers of its chunks: what is all in flight may
	// be more than Buffered.
	return max(0, st.Buffered-st.Flight), st.Cwnd, st.RTT
}

// WritePacket adds a packet of the model to the batch sent at the next
// Flush, as the packets of the protocol of the client that carry it. A
// Static goes in a batch of its own, encoded once for every connection of
// its protocol and compression, and a Shared is encoded once for every
// connection of its class of wire.
func (c *Conn) WritePacket(pk proto.Packet) error {
	if st, ok := pk.(Static); ok {
		if c.comp == nil {
			return errors.New("netconn: Static written before the login")
		}
		msg, err := c.l.static(st, c.proto, c.shieldID.Load(), c.comp)
		if err != nil || msg == nil {
			return err
		}
		return c.b.SendBatch(msg)
	}
	if sh, ok := pk.(*Shared); ok {
		for _, sp := range sh.encoded(c.proto) {
			if err := c.b.WritePacket(sp.raw); err != nil {
				return err
			}
		}
		return nil
	}
	if p := c.proto; p != nil {
		// A packet of the same layout in the protocol goes as it is, with
		// what wraps it, such as the bytes kept for every client.
		return p.Encode(pk, Unwrap(pk), c.write)
	}
	return c.write(pk)
}

// WriteBatch writes batch and flushes it while holding c's write lock and the
// underlying bedrock.Conn write lock once. Pre-framed *Shared packets are
// written directly and split at deterministic shared-pointer hash boundaries,
// personal packet runs are bracketed by segment marks, Static packets go in
// their own batches, and encoding panics invoke onPanic and resume at i+1.
func (c *Conn) WriteBatch(batch []proto.Packet, onPanic func(pk proto.Packet, r any)) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeBatchFn == nil {
		c.writeBatchFn = c.writeInBatch
	}
	if c.batchFn == nil {
		c.batchFn = c.runBatch
	}
	c.pendingBatch = batch
	c.pendingPanic = onPanic
	defer func() {
		c.bw = nil
		c.pendingBatch = nil
		c.pendingPanic = nil
	}()
	return c.b.WriteBatch(c.batchFn)
}

func (c *Conn) runBatch(bw *bedrock.BatchWriter) error {
	c.bw = bw
	batch, onPanic := c.pendingBatch, c.pendingPanic
	inPersonal := false
	for i := 0; i < len(batch); {
		next, nextPersonal, err := c.writeBatchFrom(bw, batch, i, inPersonal, onPanic)
		if err != nil {
			return err
		}
		i, inPersonal = next, nextPersonal
	}
	return bw.Flush()
}

func (c *Conn) writeBatchFrom(bw *bedrock.BatchWriter, batch []proto.Packet, start int, inPersonal bool, onPanic func(pk proto.Packet, r any)) (next int, nextPersonal bool, err error) {
	i := start
	defer func() {
		if r := recover(); r != nil {
			if onPanic != nil {
				onPanic(batch[i], r)
			} else {
				faultcheck.Report("netconn packet encode", r)
			}
			next, nextPersonal, err = i+1, inPersonal, nil
		}
	}()
	for ; i < len(batch); i++ {
		if err = c.writeBatchPacket(bw, batch[i], &inPersonal); err != nil {
			return len(batch), inPersonal, err
		}
	}
	return len(batch), inPersonal, nil
}

func (c *Conn) writeBatchPacket(bw *bedrock.BatchWriter, pk proto.Packet, inPersonal *bool) error {
	if st, ok := pk.(Static); ok {
		if c.comp == nil {
			return errors.New("netconn: Static written before the login")
		}
		msg, err := c.l.static(st, c.proto, c.shieldID.Load(), c.comp)
		if err != nil || msg == nil {
			return err
		}
		*inPersonal = false
		return bw.SendBatch(msg)
	}
	if sh, ok := pk.(*Shared); ok {
		encoded := sh.encoded(c.proto)
		if *inPersonal {
			bw.MarkSegment()
			*inPersonal = false
		}
		for _, sp := range encoded {
			if err := bw.WriteFramed(sp.framed, sp.id, len(sp.raw)); err != nil {
				return err
			}
		}
		if ((uint64(uintptr(unsafe.Pointer(sh)))>>6)*0x9e3779b97f4a7c15)>>61 == 0 {
			bw.MarkSegment()
		}
		return nil
	}
	if !*inPersonal {
		bw.MarkSegment()
		*inPersonal = true
	}
	if p := c.proto; p != nil {
		return p.Encode(pk, Unwrap(pk), c.writeBatchFn)
	}
	return c.writeInBatch(pk)
}

func (c *Conn) writeInBatch(pk proto.Packet) error {
	err := c.bw.WritePacket(c.encodePacket(pk))
	c.trimWriteBuf()
	return err
}

func (c *Conn) encodePacket(pk proto.Packet) []byte {
	c.w.B = bedrock.AppendHeader(c.w.B[:0], bedrock.Header{ID: pk.ID()})
	pk.Encode(&c.w)
	return c.w.B
}

func (c *Conn) trimWriteBuf() {
	if cap(c.w.B) > keptBuffer {
		// Large packets are rare: the buffer is not kept for them.
		c.w.B = nil
	}
}

// Wrapper is a packet of the model that wraps another to be written in its
// stead, such as one that keeps its bytes once encoded for every client it
// goes to. A connection that converts packets converts the one wrapped.
type Wrapper interface {
	proto.Packet
	Unwrap() proto.Packet
}

// Unwrap returns the packet a packet wraps, through every Wrapper, or the
// packet itself.
func Unwrap(pk proto.Packet) proto.Packet {
	for {
		w, ok := pk.(Wrapper)
		if !ok {
			return pk
		}
		pk = w.Unwrap()
	}
}

// write adds a packet of the protocol of the client to the batch.
func (c *Conn) write(pk proto.Packet) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	err := c.b.WritePacket(c.encodePacket(pk))
	c.trimWriteBuf()
	return err
}

// keptBuffer bounds the buffer a Conn keeps to encode packets.
const keptBuffer = 64 << 10

// Flush sends the packets written since the last flush as one batch.
func (c *Conn) Flush() error { return c.b.Flush() }

// ReadPacket returns the next packet of the client. A packet over the
// bucket of its kind is dropped.
func (c *Conn) ReadPacket() (pk proto.Packet, err error) {
	defer c.recoverRead(&err)
	for {
		if len(c.converted) > 0 {
			pk, c.converted = c.converted[0], c.converted[1:]
			return pk, nil
		}
		raw, err := c.next()
		for err == nil && c.overLimit(raw) {
			raw, err = c.next()
		}
		if err != nil {
			return nil, err
		}
		if pk, _, err = c.decode(raw); err != nil {
			undecodable.Inc()
			_ = c.Close()
			return nil, err
		}
		if c.converts(pk) {
			if pk = c.convertIn(pk); pk == nil {
				continue
			}
		}
		if d, ok := pk.(*mc.DisconnectPacket); ok {
			_ = c.Close()
			return nil, DisconnectError(d.Message)
		}
		return pk, nil
	}
}

// converts reports whether a packet the client sent, as decode returned
// it, is one of its protocol that In converts to the model: the packets of
// the IDs whose layout the protocol changed. The others decode as the
// model.
func (c *Conn) converts(pk proto.Packet) bool {
	p := c.proto
	return p != nil && p.In != nil && !p.SameLayout(pk.ID())
}

// convertIn converts a packet the client sent to the packets of the model
// and returns the first; the rest wait in converted for ReadPacket. It
// returns nil if the model has no such packet.
func (c *Conn) convertIn(pk proto.Packet) proto.Packet {
	pks := c.proto.In(pk)
	if len(pks) == 0 {
		return nil
	}
	c.converted = append(c.converted, pks[1:]...)
	return pks[0]
}

// errStopped stops the reading of a batch once a packet of it ended the
// connection.
var errStopped = errors.New("netconn: stopped")

// Receive has each packet the client sends from now on handed to handle,
// in order, on the goroutine of the transport that received it, instead
// of being queued for ReadPacket, with the bytes of memory it takes; the
// packets read during the spawn go first. closed is called once the
// connection closed: the client left, sent too much or sent a packet that
// does not decode. Neither may block.
func (c *Conn) Receive(handle func(pk proto.Packet, cost int), closed func(err error)) {
	var once sync.Once
	end := func(err error) { once.Do(func() { closed(err) }) }
	deliver := func(raw []byte) error { return c.deliver(raw, handle, end) }
	read := c.deferred
	c.deferred = nil
	c.deferredBytes = 0
	read = append(read, c.b.TakePending()...)
	for _, raw := range read {
		if err := deliver(raw); err != nil {
			if err != errStopped {
				end(err)
			}
			return
		}
	}
	c.t.SetReceiver(func(msg []byte) {
		if err := c.b.HandleBatch(msg, deliver); err != nil {
			_ = c.Close()
			if err != errStopped {
				end(err)
			}
		}
	})
	c.t.OnClose(end)
}

// deliver decodes a packet the client sent and hands it to handle with the
// memory it takes, or ends the connection with why for a packet that does
// not decode or a Disconnect, returning errStopped. A packet over the
// bucket of its kind is dropped.
func (c *Conn) deliver(raw []byte, handle func(pk proto.Packet, cost int), end func(err error)) (err error) {
	defer c.recoverRead(&err)
	if c.overLimit(raw) {
		return nil
	}
	pk, cost, err := c.decode(raw)
	if err != nil {
		undecodable.Inc()
		_ = c.Close()
		end(err)
		return errStopped
	}
	if c.converts(pk) {
		// The memory of the packet is charged to the first packet of the
		// model that carries it.
		for _, pk := range c.proto.In(pk) {
			if d, ok := pk.(*mc.DisconnectPacket); ok {
				_ = c.Close()
				end(DisconnectError(d.Message))
				return errStopped
			}
			handle(pk, cost)
			cost = 0
		}
		return nil
	}
	if d, ok := pk.(*mc.DisconnectPacket); ok {
		_ = c.Close()
		end(DisconnectError(d.Message))
		return errStopped
	}
	handle(pk, cost)
	return nil
}

// packetLimits are the buckets BDS keeps for packets a client has no need
// to send often (packetlimitconfig.json of BDS 1.26.52): each packet fills
// the bucket of its group by one, which drains at rate a second; a packet
// that would overfill it is dropped.
var packetLimits = [...]struct {
	ids        []uint32
	rate, size float64
}{
	{[]uint32{mc.IDRequestNetworkSettings, mc.IDClientToServerHandshake}, 0.0013, 1},
	{[]uint32{mc.IDText, mc.IDBookEdit}, 10, 50},
	{[]uint32{mc.IDPlayerSkin}, 1, 5},
	{[]uint32{mc.IDPositionTrackingDBClientRequest}, 20, 60},
	{[]uint32{mc.IDInventoryTransaction}, 50, 100},
	{[]uint32{mc.IDMobEquipment}, 60, 120},
	{[]uint32{mc.IDItemStackRequest}, 80, 256},
	{[]uint32{mc.IDMapInfoRequest}, 10, 64},
	{[]uint32{mc.IDRequestChunkRadius}, 1, 5},
	{[]uint32{mc.IDSubChunkRequest}, 120, 320},
}

// limitGroup maps a packet ID to its group in packetLimits plus one, zero
// for none.
var limitGroup = func() (m [1024]uint8) {
	for i, l := range packetLimits {
		for _, id := range l.ids {
			if id < uint32(len(m)) {
				m[id] = uint8(i + 1)
			}
		}
	}
	return m
}()

// limitBucket is the level of the bucket of a group.
type limitBucket struct {
	level float64
	last  time.Time
}

// overLimit reports a packet that would overfill the bucket of its group,
// filling it otherwise.
func (c *Conn) overLimit(raw []byte) bool {
	id, n := binary.Uvarint(raw)
	if n <= 0 {
		return false
	}
	id &= 0x3ff
	if id >= uint64(len(limitGroup)) {
		return false
	}
	g := limitGroup[id]
	if g == 0 {
		return false
	}
	l, b := &packetLimits[g-1], &c.limits[g-1]
	now := time.Now()
	if !b.last.IsZero() {
		b.level = max(0, b.level-now.Sub(b.last).Seconds()*l.rate)
	}
	b.last = now
	if b.level+1 > l.size {
		return true
	}
	b.level++
	return false
}

// next returns the next packet as read, the deferred ones first.
func (c *Conn) next() ([]byte, error) {
	if len(c.deferred) > 0 {
		raw := c.deferred[0]
		c.deferred = c.deferred[1:]
		c.deferredBytes = max(0, c.deferredBytes-len(raw))
		return raw, nil
	}
	return c.b.ReadPacket()
}

// errUnknownPacket is returned for a packet the codecs do not know or a
// client does not send: the client is dropped, as gophertunnel drops it.
type errUnknownPacket uint32

func (e errUnknownPacket) Error() string { return fmt.Sprintf("netconn: unknown packet %d", uint32(e)) }

// fromClient reports whether a client of a protocol sends packets of an
// ID: those the schema marks, from the pool of gophertunnel's listener,
// and the Disconnect a client may send as it leaves, which that pool
// lacks. The fields of others, such as a SubChunk, are never read: they
// could hold dozens of times their bytes.
func fromClient(p *versions.Protocol, id uint32) bool {
	return p.FromClient(id) || id == mc.IDDisconnect
}

// maxList bounds the elements of a list a client sends, as gophertunnel
// bounds them for a server. A string or a byte slice takes the bytes of
// its packet and no more, so the packet alone bounds it: a login carries a
// skin of any size the game makes. maxAlloc bounds the memory past its
// bytes the values of a packet take: a byte of NBT may take dozens to hold.
// The offsets of a sub-chunk request take the three bytes they take in the
// packet and no more, and a client that sees far asks for thousands at
// once, so the packet and maxAlloc alone bound them.
const (
	maxList   = 1024
	maxString = math.MaxInt32
	maxAlloc  = 4 << 20
)

// DecodePacket decodes a packet a client sent, header first, with the
// codecs of the model and the limits a server keeps against a client.
func DecodePacket(raw []byte) (proto.Packet, error) {
	pk, _, err := decodePacket(versions.Model(), raw)
	return pk, err
}

// decode decodes a packet the client sent with the codecs of its protocol,
// those of the model before the protocol is known, as decodePacket does.
// A packet of the model's layout in the protocol decodes as the model; one
// whose layout the protocol changed decodes as the protocol, for In to
// convert.
func (c *Conn) decode(raw []byte) (proto.Packet, int, error) {
	p := c.proto
	if p == nil {
		p = versions.Model()
	}
	return decodePacket(p, raw)
}

// decodePacket decodes a packet a client of a protocol sent as
// DecodePacket does and returns the bytes of memory it takes: those of its
// fields, which its strings copy and its byte slices share, and those its
// values take past them, as MaxAlloc charged them. A packet of an ID of the
// same layout in the protocol and the model is decoded as the model.
func decodePacket(p *versions.Protocol, raw []byte) (pk proto.Packet, cost int, err error) {
	h, fields, err := bedrock.ReadHeader(raw)
	if err != nil {
		return nil, 0, err
	}
	if pk = p.Decoder(h.ID).New(h.ID); pk == nil || !fromClient(p, h.ID) {
		return nil, 0, errUnknownPacket(h.ID)
	}
	defer func() {
		// The codecs fail softly; a panic is a bug of a hand-written one,
		// which must not take the server down.
		if v := recover(); v != nil {
			faultcheck.Report("netconn packet decode", v)
			pk, cost, err = nil, 0, fmt.Errorf("netconn: decode %T: %v", pk, v)
		}
	}()
	r := wire.NewReader(fields)
	r.MaxList, r.MaxString, r.MaxAlloc = maxList, maxString, maxAlloc
	if h.ID == mc.IDSubChunkRequest {
		r.MaxList = 0
	}
	pk.Decode(r)
	if err := r.Err(); err != nil {
		return nil, 0, fmt.Errorf("netconn: decode %T: %w", pk, err)
	}
	if r.Len() != 0 {
		return nil, 0, fmt.Errorf("netconn: decode %T: %d bytes left", pk, r.Len())
	}
	return pk, len(fields) + r.Allocated(), nil
}

// recoverRead turns a panic reading what the client sent, a bug no client
// may use to take the server down, into an error that closes the
// connection.
func (c *Conn) recoverRead(err *error) {
	if v := recover(); v != nil {
		faultcheck.Report("netconn read", v)
		_ = c.Close()
		*err = fmt.Errorf("netconn: read: panic: %v", v)
	}
}

// read returns the next packet with one of the IDs passed during pre-spawn
// login stages. Unexpected packets are rejected rather than deferred.
func (c *Conn) read(ids ...uint32) (proto.Packet, error) {
	return c.readExpected(false, ids...)
}

// readDefer returns the next packet with one of the IDs passed during spawn.
// Other valid client packets are deferred for the session within strict count
// and byte bounds.
func (c *Conn) readDefer(ids ...uint32) (proto.Packet, error) {
	return c.readExpected(true, ids...)
}

func (c *Conn) readExpected(allowDefer bool, ids ...uint32) (pk proto.Packet, err error) {
	defer c.recoverRead(&err)
	for {
		raw, err := c.b.ReadPacket()
		if err != nil {
			return nil, err
		}
		h, _, err := bedrock.ReadHeader(raw)
		if err != nil {
			return nil, err
		}
		if h.ID == mc.IDDisconnect {
			return c.decodeDisconnect(raw)
		}
		if slices.Contains(ids, h.ID) {
			return c.decodeExpected(h.ID, raw)
		}
		if !allowDefer {
			return nil, fmt.Errorf("netconn: unexpected packet %d before spawn", h.ID)
		}
		if c.overLimit(raw) {
			continue
		}
		if err := c.deferPacket(h.ID, raw); err != nil {
			return nil, err
		}
	}
}

func (c *Conn) decodeDisconnect(raw []byte) (proto.Packet, error) {
	pk, _, err := c.decode(raw)
	if err != nil {
		return nil, err
	}
	if c.converts(pk) {
		pks := c.proto.In(pk)
		if len(pks) != 1 {
			return nil, fmt.Errorf("netconn: disconnect of protocol %d is %d packets of the model", c.proto.Number, len(pks))
		}
		pk = pks[0]
	}
	return nil, DisconnectError(pk.(*mc.DisconnectPacket).Message)
}

func (c *Conn) decodeExpected(id uint32, raw []byte) (proto.Packet, error) {
	pk, _, err := c.decode(raw)
	if err == nil && c.converts(pk) {
		pks := c.proto.In(pk)
		if len(pks) != 1 {
			return nil, fmt.Errorf("netconn: packet %d of protocol %d is %d packets of the model", id, c.proto.Number, len(pks))
		}
		pk = pks[0]
	}
	return pk, err
}

func (c *Conn) deferPacket(id uint32, raw []byte) error {
	if !fromClient(c.protocol(), id) {
		return errUnknownPacket(id)
	}
	if len(c.deferred) >= maxDeferred || len(raw) > maxDeferredBytes-c.deferredBytes {
		return errors.New("netconn: client sends too much before it spawned")
	}
	if cap(raw) > len(raw)*2 {
		raw = bytes.Clone(raw)
	}
	c.deferred = append(c.deferred, raw)
	c.deferredBytes += len(raw)
	return nil
}

// maxDeferred and maxDeferredBytes bound packets kept for the session during spawn.
const (
	maxDeferred      = 256
	maxDeferredBytes = 1 << 20
)

// StartGameContext starts the game of the client: the world it spawns in,
// the items of the server, and its spawn once it asked for a chunk radius.
// It returns once the client is in the world.
func (c *Conn) StartGameContext(ctx context.Context, data GameData) error {
	if data.WorldName == "" {
		data.WorldName = c.l.status().ServerName
	}
	for _, item := range data.Items {
		if item.Name == "minecraft:shield" {
			c.shieldID.Store(int32(item.RuntimeID))
			// Items of the generated codecs find the shield by a process-wide
			// ID per protocol; set each protocol's own codec once without
			// overwriting newer protocols on every login.
			setProtocolShieldIDOnce(c.protocol(), int32(item.RuntimeID))
		}
	}
	c.runtimeID = data.EntityRuntimeID
	if len(data.Dimensions) > 0 {
		_ = c.WritePacket(&mc.DimensionDataPacket{Definitions: data.Dimensions})
	}
	_ = c.WritePacket(&mc.JigsawStructureDataPacket{StructureData: map[string]any{
		"processors":     make([]map[string]any, 0),
		"template_pools": make([]map[string]any, 0),
		"jigsaws":        make([]map[string]any, 0),
		"structure_sets": make([]map[string]any, 0),
	}})
	_ = c.WritePacket(&mc.VoxelShapesPacket{})
	_ = c.WritePacket(startGame(data, c.proto))
	_ = c.WritePacket(&mc.ItemRegistryPacket{Items: data.Items})
	if err := c.Flush(); err != nil {
		return err
	}

	// A cancelled context ends the wait for the client.
	stop := context.AfterFunc(ctx, func() { _ = c.t.SetReadDeadline(time.Now()) })
	stopped := false
	defer func() {
		if !stopped {
			stop()
			_ = c.t.SetReadDeadline(time.Time{})
		}
	}()
	radiusRequested := false
	for {
		pk, err := c.readDefer(mc.IDRequestChunkRadius, mc.IDSetLocalPlayerAsInitialised)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		switch pk := pk.(type) {
		case *mc.RequestChunkRadiusPacket:
			if radiusRequested {
				continue
			}
			if pk.ChunkRadius < 1 {
				return fmt.Errorf("netconn: chunk radius %d", pk.ChunkRadius)
			}
			radiusRequested = true
			radius := pk.ChunkRadius
			if data.ChunkRadius != 0 {
				radius = data.ChunkRadius
			}
			c.chunkRadius.Store(pk.ChunkRadius)
			_ = c.WritePacket(&mc.ChunkRadiusUpdatedPacket{ChunkRadius: radius})
			_ = c.WritePacket(&mc.PlayStatusPacket{Status: mc.PlayStatusPlayerSpawn})
			_ = c.WritePacket(&mc.CreativeContentPacket{})
			if err := c.Flush(); err != nil {
				return err
			}
		case *mc.SetLocalPlayerAsInitialisedPacket:
			if pk.EntityRuntimeID != c.runtimeID {
				return fmt.Errorf("netconn: client initialised runtime ID %d, not %d", pk.EntityRuntimeID, c.runtimeID)
			}
			stopped = true
			if !stop() {
				_ = c.Close()
				return ctx.Err()
			}
			_ = c.t.SetReadDeadline(time.Time{})
			return nil
		}
	}
}

const (
	shieldIDUnset uint8 = iota
	shieldIDFallback
	shieldIDExact
)

// shieldIDMu guards shieldIDState (0=unset, 1=fallback, 2=exact) and
// versions.SetShieldID calls so concurrent older+newer logins cannot lock a
// newer protocol to a fallback shield ID.
var (
	shieldIDMu    sync.Mutex
	shieldIDState = make(map[int32]uint8)
)

func setProtocolShieldIDOnce(p *versions.Protocol, id int32) {
	if p == nil {
		return
	}
	shieldIDMu.Lock()
	defer shieldIDMu.Unlock()
	if shieldIDState[p.Number] == shieldIDExact {
		return
	}
	shieldIDState[p.Number] = shieldIDExact
	versions.SetShieldID(p, id)
	for _, other := range versions.All() {
		if other.Number <= p.Number {
			continue
		}
		if shieldIDState[other.Number] == shieldIDUnset {
			shieldIDState[other.Number] = shieldIDFallback
			versions.SetShieldID(other, id)
		}
	}
}

// startGame returns the StartGame packet of the game data for a client of
// a protocol, filled as gophertunnel fills it and naming the version of the
// game the protocol tells its clients.
func startGame(data GameData, p *versions.Protocol) *mc.StartGamePacket {
	if p == nil {
		p = versions.Model()
	}
	return &mc.StartGamePacket{
		Difficulty:                   data.Difficulty,
		EntityUniqueID:               data.EntityUniqueID,
		EntityRuntimeID:              data.EntityRuntimeID,
		PlayerGameMode:               data.PlayerGameMode,
		PlayerPosition:               data.PlayerPosition,
		Pitch:                        data.Pitch,
		Yaw:                          data.Yaw,
		WorldSeed:                    data.WorldSeed,
		Dimension:                    data.Dimension,
		WorldSpawn:                   data.WorldSpawn,
		EditorWorldType:              data.EditorWorldType,
		CreatedInEditor:              data.CreatedInEditor,
		ExportedFromEditor:           data.ExportedFromEditor,
		PersonaDisabled:              data.PersonaDisabled,
		CustomSkinsDisabled:          data.CustomSkinsDisabled,
		EmoteChatMuted:               data.EmoteChatMuted,
		GameRules:                    data.GameRules,
		Time:                         data.Time,
		DayCycleLockTime:             data.DayCycleLockTime,
		Blocks:                       data.Blocks,
		AchievementsDisabled:         true,
		Generator:                    1,
		EducationFeaturesEnabled:     true,
		MultiPlayerGame:              true,
		MultiPlayerCorrelationID:     uuid.NewString(),
		CommandsEnabled:              true,
		WorldName:                    data.WorldName,
		LANBroadcastEnabled:          true,
		PlayerMovementSettings:       data.PlayerMovementSettings,
		WorldGameMode:                data.WorldGameMode,
		Hardcore:                     data.Hardcore,
		XBLBroadcastMode:             data.XBLBroadcastMode,
		ServerAuthoritativeInventory: data.ServerAuthoritativeInventory,
		PlayerPermissions:            data.PlayerPermissions,
		Experiments:                  data.Experiments,
		ClientSideGeneration:         data.ClientSideGeneration,
		ChatRestrictionLevel:         data.ChatRestrictionLevel,
		DisablePlayerInteractions:    data.DisablePlayerInteractions,
		BaseGameVersion:              data.BaseGameVersion,
		GameVersion:                  p.Version,
		UseBlockNetworkIDHashes:      data.UseBlockNetworkIDHashes,
		PropertyData:                 data.PropertyData,
	}
}

// Close closes the connection. Packets flushed before still reach the
// client.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		_ = c.t.Close()
		c.l.left(c)
	})
	return nil
}
