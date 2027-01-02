// Package sctp implements the SCTP of WebRTC data channels (RFC 9260 over
// DTLS, RFC 8261): one path, partial reliability (RFC 3758), stream reset
// (RFC 6525) and the channel establishment protocol of RFC 8832.
//
// An Association is a state machine without goroutines or I/O, after the
// design of dcSCTP: the owner feeds it received packets and timer expiries
// with the current time and gets packets to send through a callback. It is
// not safe for concurrent use.
package sctp

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"maps"
	"math"
	"slices"
	"time"
)

// Config configures an Association.
type Config struct {
	// LocalPort and RemotePort are the SCTP ports, 5000 in WebRTC.
	LocalPort, RemotePort uint16
	// MaxPacketSize bounds the packets sent. Zero means 1163: a 1200 byte
	// datagram less the DTLS record overhead.
	MaxPacketSize int
	// ReceiveWindow is the receive window advertised. Zero means 1 MiB. A
	// message may be as large as the window; a peer that makes the
	// association hold more than twice the window, one of chunks out of
	// order and one of the message being reassembled, fails it. What is
	// held counts as the DATA chunks it came in, headers too.
	ReceiveWindow uint32
	// SendBuffer bounds the bytes queued or in flight. Zero means 1 MiB.
	SendBuffer int
	// MaxRetransmissions is how many retransmission timeouts in a row
	// fail the association. Zero means 10.
	MaxRetransmissions int
	// OnMessage is called with each message received. data is valid until
	// it returns.
	OnMessage func(stream uint16, ppid uint32, data []byte)
	// OnStreamReset is called when the peer reset streams it sends on, as
	// closing a data channel does.
	OnStreamReset func(streams []uint16)
	// OnResetDone is called when a reset of streams this side sends on,
	// asked for with ResetStreams, completed.
	OnResetDone func(streams []uint16)
}

// SendOptions are the options of a message.
type SendOptions struct {
	// Unordered delivers the message as soon as it arrives.
	Unordered bool
	// Partial makes the message partially reliable (RFC 3758): its chunks
	// are sent at most MaxRetransmits times again, and not again once
	// Lifetime has passed since Send if Lifetime is set. To a peer without
	// FORWARD TSN the message goes reliably.
	Partial        bool
	MaxRetransmits int
	Lifetime       time.Duration
}

type assocState int

const (
	stateClosed assocState = iota
	stateCookieWait
	stateCookieEchoed
	stateEstablished
	// The shutdown states of RFC 9260 section 9.2.
	stateShutdownPending
	stateShutdownReceived
	stateShutdownSent
	stateShutdownAckSent
	stateDone
)

const (
	rtoInitial      = 500 * time.Millisecond
	rtoMin          = 400 * time.Millisecond
	rtoMax          = 60 * time.Second
	sackDelay       = 200 * time.Millisecond
	maxInitRetrans  = 8
	maxGapBlocks    = 32
	maxDuplicates   = 16
	initialCwndMTUs = 10
	// maxOutOfOrder bounds the TSNs held above the cumulative TSN, and
	// tsnWindow how far above it a TSN may be, so that a peer cannot grow
	// the receive state without bound.
	maxOutOfOrder = 8192
	tsnWindow     = 1 << 20
	// maxInStreams bounds the per-stream receive state tracked by an association.
	maxInStreams = 1024
	// Bounded reuse limits for per-association scratch/fragment/message pools.
	maxMsgFree     = 64
	maxSendPool    = 64
	maxSendPoolCap = 16 << 10
	maxFragPool    = 64
	maxFragPoolCap = 2048
	maxReasmCap    = 64 << 10
)

var (
	// ErrBufferFull is returned by Send when the message does not fit the
	// send buffer.
	ErrBufferFull = errors.New("sctp: send buffer full")
	// ErrClosed is the error of an association closed by either side.
	ErrClosed = errors.New("sctp: association closed")
	// ErrAborted is the error of an association the peer aborted.
	ErrAborted = errors.New("sctp: association aborted by peer")
	// ErrTimeout is the error of an association whose peer stopped
	// answering.
	ErrTimeout = errors.New("sctp: peer stopped answering")
	// ErrStreamResetting is returned by Send for a stream being reset.
	ErrStreamResetting = errors.New("sctp: stream is being reset")
	errState           = errors.New("sctp: association not established")
	errEmpty           = errors.New("sctp: empty message")
	errOverrun         = errors.New("sctp: peer sent past the receive window")
	// errSkipRest stops the processing of a packet at an unknown chunk.
	errSkipRest = errors.New("sctp: skip the rest of the packet")
)

// outMessage is a message being sent.
type outMessage struct {
	stream uint16
	ssn    uint16
	ppid   uint32
	opts   SendOptions
	data   []byte
	// next is the offset of the first byte not yet cut into a chunk.
	next      int
	expires   time.Time
	abandoned bool
	queued    bool
	pooled    bool
	chunks    int
}

// expired reports whether a partially reliable message outlived its
// lifetime.
func (m *outMessage) expired(now time.Time) bool {
	return !m.expires.IsZero() && !now.Before(m.expires)
}

// outChunk is a DATA chunk sent and not yet acknowledged cumulatively.
type outChunk struct {
	tsn        uint32
	msg        *outMessage
	flags      byte
	data       []byte
	transmits  int
	acked      bool
	abandoned  bool
	retransmit bool
	fastDone   bool
	misses     int
	inFlight   bool
}

func (c *outChunk) size() int { return dataHeaderSize + len(c.data) }

// inFragment is a fragment of a message being reassembled.
type inFragment struct {
	tsn    uint32
	stream uint16
	ssn    uint16
	ppid   uint32
	flags  byte
	data   []byte
}

// size is the room a fragment takes in the receive window: that of the
// chunk it came in, so that fragments of a byte cannot make the association
// hold many times the window in memory.
func (f *inFragment) size() int { return dataHeaderSize + len(f.data) }

// inStream is the receiving side of a stream.
type inStream struct {
	nextSSN uint16
	touched bool
	held    fragStore
	ready   map[uint16]uint32
}

// fragStore holds reassembly fragments indexed by TSN with O(1) contiguous run
// endpoint merging so out-of-order fragments avoid quadratic memmoves and scans.
type fragStore struct {
	byTSN      map[uint32]inFragment
	startToEnd map[uint32]uint32
	endToStart map[uint32]uint32
}

func (s *fragStore) len() int { return len(s.byTSN) }

func (s *fragStore) add(f inFragment) (start, end uint32, complete bool) {
	if s.byTSN == nil {
		s.byTSN = make(map[uint32]inFragment)
		s.startToEnd = make(map[uint32]uint32)
		s.endToStart = make(map[uint32]uint32)
	}
	s.byTSN[f.tsn] = f
	start, end = f.tsn, f.tsn
	if f.flags&flagBegin == 0 {
		if prev, ok := s.byTSN[f.tsn-1]; ok && prev.flags&flagEnd == 0 && prev.stream == f.stream && (f.flags&flagUnordered != 0 || prev.ssn == f.ssn) {
			if st, ok := s.endToStart[f.tsn-1]; ok {
				start = st
				delete(s.endToStart, f.tsn-1)
			}
		}
	}
	if f.flags&flagEnd == 0 {
		if next, ok := s.byTSN[f.tsn+1]; ok && next.flags&flagBegin == 0 && next.stream == f.stream && (f.flags&flagUnordered != 0 || next.ssn == f.ssn) {
			if en, ok := s.startToEnd[f.tsn+1]; ok {
				end = en
				delete(s.startToEnd, f.tsn+1)
			}
		}
	}
	s.startToEnd[start] = end
	s.endToStart[end] = start
	sf, ef := s.byTSN[start], s.byTSN[end]
	return start, end, sf.flags&flagBegin != 0 && ef.flags&flagEnd != 0
}

func (s *fragStore) take(start uint32) (end uint32, ok bool) {
	end, ok = s.startToEnd[start]
	if !ok {
		return 0, false
	}
	delete(s.startToEnd, start)
	delete(s.endToStart, end)
	return end, true
}

func (s *fragStore) rebuildRuns() {
	clear(s.startToEnd)
	clear(s.endToStart)
	for tsn, f := range s.byTSN {
		start, end := tsn, tsn
		if f.flags&flagBegin == 0 {
			if prev, ok := s.byTSN[tsn-1]; ok && prev.flags&flagEnd == 0 && prev.stream == f.stream && (f.flags&flagUnordered != 0 || prev.ssn == f.ssn) {
				if st, ok := s.endToStart[tsn-1]; ok {
					start = st
					delete(s.endToStart, tsn-1)
				}
			}
		}
		if f.flags&flagEnd == 0 {
			if next, ok := s.byTSN[tsn+1]; ok && next.flags&flagBegin == 0 && next.stream == f.stream && (f.flags&flagUnordered != 0 || next.ssn == f.ssn) {
				if en, ok := s.startToEnd[tsn+1]; ok {
					end = en
					delete(s.startToEnd, tsn+1)
				}
			}
		}
		s.startToEnd[start] = end
		s.endToStart[end] = start
	}
}

type tsnNode struct {
	tsn   uint32
	prio  uint32
	left  *tsnNode
	right *tsnNode
}

// tsnTreap maintains out-of-order TSNs in sorted order with O(log n)
// insert/delete and O(k) ordered prefix walks for SACK gap blocks.
type tsnTreap struct {
	root *tsnNode
	seed uint32
}

func tsnHash(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return x
}

func (t *tsnTreap) reset() { t.root = nil }

func (t *tsnTreap) insert(tsn uint32) {
	t.root = tsnTreapInsert(t.root, &tsnNode{tsn: tsn, prio: tsnHash(tsn ^ t.seed)})
}

func tsnTreapInsert(root, n *tsnNode) *tsnNode {
	if root == nil {
		return n
	}
	if tsnLess(n.tsn, root.tsn) {
		root.left = tsnTreapInsert(root.left, n)
		if root.left.prio > root.prio {
			l := root.left
			root.left = l.right
			l.right = root
			return l
		}
		return root
	}
	root.right = tsnTreapInsert(root.right, n)
	if root.right.prio > root.prio {
		r := root.right
		root.right = r.left
		r.left = root
		return r
	}
	return root
}

func (t *tsnTreap) delete(tsn uint32) {
	t.root = tsnTreapDelete(t.root, tsn)
}

func tsnTreapDelete(root *tsnNode, tsn uint32) *tsnNode {
	if root == nil {
		return nil
	}
	if tsn == root.tsn {
		return tsnTreapMerge(root.left, root.right)
	}
	if tsnLess(tsn, root.tsn) {
		root.left = tsnTreapDelete(root.left, tsn)
	} else {
		root.right = tsnTreapDelete(root.right, tsn)
	}
	return root
}

func tsnTreapMerge(a, b *tsnNode) *tsnNode {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if a.prio > b.prio {
		a.right = tsnTreapMerge(a.right, b)
		return a
	}
	b.left = tsnTreapMerge(a, b.left)
	return b
}

func (t *tsnTreap) popMinUpTo(cum uint32) (uint32, bool) {
	if t.root == nil {
		return 0, false
	}
	n := t.root
	for n.left != nil {
		n = n.left
	}
	if !tsnLessEq(n.tsn, cum) {
		return 0, false
	}
	t.delete(n.tsn)
	return n.tsn, true
}

func (t *tsnTreap) walk(fn func(uint32) bool) {
	tsnTreapWalk(t.root, fn)
}

func tsnTreapWalk(n *tsnNode, fn func(uint32) bool) bool {
	if n == nil {
		return true
	}
	if !tsnTreapWalk(n.left, fn) {
		return false
	}
	if !fn(n.tsn) {
		return false
	}
	return tsnTreapWalk(n.right, fn)
}

// Association is one SCTP association.
type Association struct {
	cfg   Config
	send  func([]byte)
	state assocState
	err   error

	localTag, peerTag uint32
	cookie            []byte
	// peerInit holds the INIT of the peer an INIT ACK answered.
	peerInit    initChunk
	haveInit    bool
	initAck     []byte
	initPacket  []byte
	initialTSN  uint32
	t1          time.Time
	t1Retrans   int
	t1Interval  time.Duration
	forwardTSN  bool
	reconfig    bool
	maxPayload  int
	packet      packetBuilder
	chunks      []chunk
	gapScratch  []uint16
	control     [][]byte
	controlHead int
	cookieEcho  []byte
	t2          time.Time
	t2Retrans   int

	// peerFeatures is what the INIT of the peer offered, for Stats.
	peerFeatures PeerFeatures

	// Sending.
	nextTSN         uint32
	cumAck          uint32
	advancedAck     uint32
	ssn             map[uint16]uint16
	pending         []*outMessage
	pendingHead     int
	outstanding     []outChunk
	outstandingHead int
	msgFree         []*outMessage
	sendPool        [][]byte
	buffered        int
	flight          int
	cwnd            int
	// retransmits counts the chunks marked to go again, timeouts the
	// expiries of the retransmission timer.
	retransmits, timeouts uint64
	ssthresh              int
	partialAcked          int
	peerWindow            int
	fastRecovery          bool
	recoverTSN            uint32
	t3                    time.Time
	rto                   time.Duration
	srtt, rttvar          time.Duration
	rttTSN                uint32
	rttSent               time.Time
	rttActive             bool
	errorCount            int
	// fastRetransmit lets the next packet carry the chunks miss
	// indications marked without regard to cwnd (RFC 9260 section 7.2.4).
	fastRetransmit bool

	// Receiving.
	peerCum      uint32
	received     map[uint32]struct{}
	receivedTree tsnTreap
	dups         []uint32
	streams      map[uint16]*inStream
	unordered    fragStore
	fragPool     [][]byte
	reasmBuf     []byte
	held         int
	sackNow      bool
	sackAt       time.Time
	dataPackets  int

	reset resetState
}

// New returns an association waiting for the peer to open it. Connect
// opens it from this side.
func New(cfg Config, send func([]byte)) *Association {
	if cfg.LocalPort == 0 {
		cfg.LocalPort = 5000
	}
	if cfg.RemotePort == 0 {
		cfg.RemotePort = 5000
	}
	if cfg.MaxPacketSize == 0 {
		cfg.MaxPacketSize = 1163
	}
	if cfg.ReceiveWindow == 0 {
		cfg.ReceiveWindow = 1 << 20
	}
	if cfg.SendBuffer == 0 {
		cfg.SendBuffer = 1 << 20
	}
	if cfg.MaxRetransmissions == 0 {
		cfg.MaxRetransmissions = 10
	}
	a := &Association{
		cfg:     cfg,
		send:    send,
		packet:  packetBuilder{buf: make([]byte, 0, cfg.MaxPacketSize)},
		ssn:     make(map[uint16]uint16),
		streams: make(map[uint16]*inStream),
		rto:     rtoInitial,
		// A chunk is padded to four bytes: the largest one must still fit
		// a packet of its own.
		maxPayload: (cfg.MaxPacketSize-commonHeaderSize)&^3 - dataHeaderSize,
	}
	a.localTag = randomNonZero()
	a.received = make(map[uint32]struct{})
	a.receivedTree.seed = a.localTag
	a.initialTSN = randomUint32()
	a.nextTSN = a.initialTSN
	a.cumAck = a.nextTSN - 1
	a.advancedAck = a.cumAck
	a.reset.nextOut = a.initialTSN
	a.cwnd = initialCwndMTUs * cfg.MaxPacketSize
	a.ssthresh = 1 << 30
	return a
}

func randomUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}

func randomNonZero() uint32 {
	for {
		if v := randomUint32(); v != 0 {
			return v
		}
	}
}

// Established reports whether the association is open for new messages.
func (a *Association) Established() bool { return a.state == stateEstablished }

// Err returns the error the association closed with, if any.
func (a *Association) Err() error { return a.err }

// Buffered returns the bytes of the messages queued or in flight.
func (a *Association) Buffered() int { return a.buffered }

// Available returns how many more bytes of messages Send accepts.
func (a *Association) Available() int { return max(0, a.cfg.SendBuffer-a.buffered) }

// RTT returns the smoothed round trip time, zero before a measurement.
func (a *Association) RTT() time.Duration { return a.srtt }

// Stats are the state of an association, as a netstat shows it.
type Stats struct {
	// RTT and RTO are the smoothed round trip time and the retransmission
	// timeout.
	RTT, RTO time.Duration
	// Cwnd is the congestion window and Flight the bytes in flight.
	Cwnd, Flight int
	// Buffered is the bytes of the messages queued or in flight.
	Buffered int
	// Retransmits counts the chunks sent again, Timeouts the expiries of
	// the retransmission timer.
	Retransmits, Timeouts uint64
	// Peer is what the INIT or INIT ACK of the peer offered.
	Peer PeerFeatures
}

// PeerFeatures is what the INIT or INIT ACK of a peer offered: its window
// and streams, the chunk types of its Supported Extensions, such as 0x40
// for I-DATA, and the types of its parameters.
type PeerFeatures struct {
	Window                uint32
	OutStreams, InStreams uint16
	Extensions            []byte
	Params                []uint16
}

// Stats returns the state of the association.
func (a *Association) Stats() Stats {
	return Stats{RTT: a.srtt, RTO: a.rto, Cwnd: a.cwnd, Flight: a.flight, Buffered: a.buffered, Retransmits: a.retransmits, Timeouts: a.timeouts, Peer: a.peerFeatures}
}

// Connect opens the association from this side by sending an INIT.
func (a *Association) Connect(now time.Time) {
	if a.state != stateClosed {
		return
	}
	init := initChunk{
		tag:        a.localTag,
		window:     a.cfg.ReceiveWindow,
		outStreams: 65535,
		inStreams:  65535,
		tsn:        a.initialTSN,
	}
	a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort})
	a.packet.addChunk(chunkInit, 0, init.marshal())
	a.initPacket = bytes.Clone(a.packet.finish())
	a.state = stateCookieWait
	a.t1Interval = a.rto
	a.t1Retrans = 0
	a.t1 = now.Add(a.t1Interval)
	a.send(a.initPacket)
}

// Deadline returns when HandleTimeout must next be called, or the zero time.
func (a *Association) Deadline() time.Time {
	if a.err != nil {
		return time.Time{}
	}
	var d time.Time
	for _, t := range [...]time.Time{a.t1, a.t2, a.t3, a.sackAt, a.reset.timer} {
		if !t.IsZero() && (d.IsZero() || t.Before(d)) {
			d = t
		}
	}
	return d
}

// HandleTimeout runs the timers that expired.
func (a *Association) HandleTimeout(now time.Time) error {
	if a.err != nil {
		return a.err
	}
	if err := a.initTimeout(now); err != nil {
		return err
	}
	if err := a.retransmitTimeout(now); err != nil {
		return err
	}
	if err := a.shutdownTimeout(now); err != nil {
		return err
	}
	if err := a.resetTimeout(now); err != nil {
		return err
	}
	a.sackTimeout(now)
	return a.err
}

// due reports whether a timer runs and expired by now.
func due(timer, now time.Time) bool { return !timer.IsZero() && !now.Before(timer) }

// initTimeout handles the expiry of T1-init: the INIT or the COOKIE ECHO
// goes again, the interval doubling, until the association fails after
// maxInitRetrans times. The timer runs in COOKIE-WAIT and COOKIE-ECHOED
// alone.
func (a *Association) initTimeout(now time.Time) error {
	if !due(a.t1, now) {
		return nil
	}
	if a.t1Retrans++; a.t1Retrans > maxInitRetrans {
		return a.fail(ErrTimeout)
	}
	a.t1Interval = min(2*a.t1Interval, rtoMax)
	a.t1 = now.Add(a.t1Interval)
	if a.state == stateCookieWait {
		a.send(a.initPacket)
	} else {
		a.sendCookieEcho()
	}
	return nil
}

// shutdownTimeout handles the expiry of T2-shutdown: the SHUTDOWN or the
// SHUTDOWN ACK goes again, until the association fails after
// MaxRetransmissions times. The timer runs in SHUTDOWN-SENT and
// SHUTDOWN-ACK-SENT alone.
func (a *Association) shutdownTimeout(now time.Time) error {
	if !due(a.t2, now) {
		return nil
	}
	if a.t2Retrans++; a.t2Retrans > a.cfg.MaxRetransmissions {
		return a.fail(ErrTimeout)
	}
	a.t2 = now.Add(a.rto)
	if a.state == stateShutdownSent {
		a.queueShutdown()
	} else {
		a.queueControl(chunkShutdownAck, 0, nil)
	}
	a.flush(now)
	return nil
}

// resetTimeout sends this side's stream reset request again when its
// timer expires. Each expiry counts toward failing the association and
// doubles the retransmission timeout, as one of T3-rtx does (RFC 6525
// section 5.1.1).
func (a *Association) resetTimeout(now time.Time) error {
	if !due(a.reset.timer, now) {
		return nil
	}
	if a.errorCount++; a.errorCount > a.cfg.MaxRetransmissions {
		return a.fail(ErrTimeout)
	}
	a.rto = min(2*a.rto, rtoMax)
	a.reset.timer = now.Add(a.rto)
	a.queueResetRequest()
	a.flush(now)
	return nil
}

// sackTimeout sends the SACK delayed once the delay passed.
func (a *Association) sackTimeout(now time.Time) {
	if !due(a.sackAt, now) {
		return
	}
	a.sackNow = true
	a.sackAt = time.Time{}
	a.flush(now)
}

// HandlePacket processes a received packet.
func (a *Association) HandlePacket(b []byte, now time.Time) error {
	if a.err != nil && !errors.Is(a.err, ErrClosed) {
		return a.err
	}
	h, chunks, err := parsePacket(b, a.chunks)
	a.chunks = chunks[:0]
	switch {
	case err != nil || !a.ours(h):
	case a.err != nil:
		a.handleOutOfTheBlue(h, chunks)
	case chunks[0].typ == chunkInit:
		a.handleInitPacket(h, chunks)
	default:
		return a.handleChunks(h.tag, chunks, now)
	}
	return a.err
}

// handleInitPacket answers an INIT, which travels alone with a zero tag
// (RFC 9260 section 8.5.1).
func (a *Association) handleInitPacket(h header, chunks []chunk) {
	if h.tag == 0 && len(chunks) == 1 {
		a.handleInit(chunks[0])
	}
}

// ours reports whether a packet goes between the ports of the association.
func (a *Association) ours(h header) bool {
	return h.dstPort == a.cfg.LocalPort && h.srcPort == a.cfg.RemotePort
}

// handleChunks processes the chunks of a packet in turn, then sends what
// they call for. A chunk with a tag not valid ends the packet unanswered.
func (a *Association) handleChunks(tag uint32, chunks []chunk, now time.Time) error {
	for i, c := range chunks {
		if !a.tagValid(tag, c, i) {
			return nil
		}
		err := a.handleChunk(c, now)
		if errors.Is(err, errSkipRest) {
			break
		}
		if err != nil {
			return a.fail(err)
		}
		if a.err != nil {
			return a.err
		}
	}
	a.afterPacket(now)
	return a.err
}

// handleOutOfTheBlue answers a packet that arrives after the association
// closed: a SHUTDOWN ACK repeated because our SHUTDOWN COMPLETE was lost
// gets another one, with the T bit (RFC 9260 section 8.4).
func (a *Association) handleOutOfTheBlue(h header, chunks []chunk) {
	for _, c := range chunks {
		if c.typ == chunkShutdownAck && h.tag == a.localTag {
			a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: h.tag})
			a.packet.addChunk(chunkShutdownComplete, 1)
			a.send(a.packet.finish())
			return
		}
	}
}

// tagValid checks the verification tag of a packet for one of its chunks.
func (a *Association) tagValid(tag uint32, c chunk, index int) bool {
	switch c.typ {
	case chunkAbort, chunkShutdownComplete:
		if c.flags&1 != 0 {
			// The T bit: the sender reflected its own tag, which is not
			// known before the INIT ACK or COOKIE ECHO (RFC 9260 section
			// 8.5.1, rule B).
			return a.peerTag != 0 && tag == a.peerTag
		}
	case chunkCookieEcho:
		// A COOKIE ECHO carries the tag of the INIT ACK it answers; the
		// cookie is checked on its own.
		return index == 0 && tag == a.localTag
	}
	return tag == a.localTag
}

func (a *Association) handleChunk(c chunk, now time.Time) error {
	switch c.typ {
	case chunkData:
		return a.handleData(c)
	case chunkSack:
		return a.handleSack(c, now)
	case chunkForwardTSN:
		a.handleForwardTSN(c)
	case chunkReconfig:
		a.handleReconfig(c)
	case chunkHeartbeat:
		a.handleHeartbeat(c)
	case chunkHeartbeatAck, chunkError:
	default:
		return a.handleControl(c, now)
	}
	return nil
}

// handleControl handles the chunks that open and close the association,
// and those of types not known.
func (a *Association) handleControl(c chunk, now time.Time) error {
	switch c.typ {
	case chunkInitAck:
		a.handleInitAck(c, now)
	case chunkCookieEcho:
		a.handleCookieEcho(c)
	case chunkCookieAck:
		a.handleCookieAck()
	case chunkAbort:
		a.state = stateDone
		a.err = ErrAborted
	case chunkShutdown:
		return a.handleShutdown(c, now)
	case chunkShutdownAck:
		a.handleShutdownAck()
	case chunkShutdownComplete:
		a.handleShutdownComplete()
	default:
		return unknownChunk(c.typ)
	}
	return nil
}

// unknownChunk returns what a chunk of a type not known calls for: one
// with the top bit clear stops the processing of the packet (RFC 9260
// section 3.2).
func unknownChunk(typ byte) error {
	if typ&0x80 == 0 {
		return errSkipRest
	}
	return nil
}

// handleHeartbeat echoes a HEARTBEAT once the association is open.
func (a *Association) handleHeartbeat(c chunk) {
	if a.state >= stateEstablished {
		a.queueControl(chunkHeartbeatAck, 0, c.value)
	}
}

func (a *Association) handleCookieAck() {
	if a.state == stateCookieEchoed {
		a.establish()
	}
}

// handleShutdownAck ends a shutdown with a SHUTDOWN COMPLETE.
func (a *Association) handleShutdownAck() {
	if a.state == stateShutdownSent || a.state == stateShutdownAckSent {
		a.queueControl(chunkShutdownComplete, 0, nil)
		a.flushControl()
		a.close(ErrClosed)
	}
}

func (a *Association) handleShutdownComplete() {
	if a.state == stateShutdownAckSent {
		a.close(ErrClosed)
	}
}

func (a *Association) handleInit(c chunk) {
	peer, ok := parseInit(c.value)
	if !ok {
		return
	}
	switch a.state {
	case stateClosed, stateCookieWait, stateCookieEchoed:
		// RFC 9260 section 5.2.1: an INIT crossing ours is answered with
		// the tag and TSN of our own INIT, so that both handshakes agree.
	default:
		// The peer restarted: this package does not support restarts.
		return
	}
	if a.haveInit && peer.tag == a.peerInit.tag && a.initAck != nil {
		// The INIT ACK was lost: send it again.
		a.send(a.initAck)
		return
	}
	a.peerInit = peer
	a.haveInit = true
	a.cookie = make([]byte, 32)
	_, _ = rand.Read(a.cookie)
	ack := initChunk{
		tag:        a.localTag,
		window:     a.cfg.ReceiveWindow,
		outStreams: 65535,
		inStreams:  65535,
		tsn:        a.initialTSN,
		cookie:     a.cookie,
	}
	a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: peer.tag})
	a.packet.addChunk(chunkInitAck, 0, ack.marshal())
	a.initAck = bytes.Clone(a.packet.finish())
	a.send(a.initAck)
}

func (a *Association) handleInitAck(c chunk, now time.Time) {
	if a.state != stateCookieWait {
		return
	}
	peer, ok := parseInit(c.value)
	if !ok || peer.cookie == nil || commonHeaderSize+chunkSize(len(peer.cookie)) > a.cfg.MaxPacketSize {
		return
	}
	a.adopt(peer)
	a.cookieEcho = bytes.Clone(peer.cookie)
	a.state = stateCookieEchoed
	a.t1Retrans = 0
	a.t1Interval = a.rto
	a.t1 = now.Add(a.t1Interval)
	a.sendCookieEcho()
}

func (a *Association) sendCookieEcho() {
	a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: a.peerTag})
	a.packet.addChunk(chunkCookieEcho, 0, a.cookieEcho)
	a.send(a.packet.finish())
}

func (a *Association) handleCookieEcho(c chunk) {
	if a.cookie == nil || !bytes.Equal(c.value, a.cookie) {
		return
	}
	switch a.state {
	case stateClosed, stateCookieWait, stateCookieEchoed:
		// RFC 9260 section 5.2.4: in a collision the cookie of our INIT
		// ACK settles the peer's tag and TSN.
		a.adopt(a.peerInit)
		a.establish()
	}
	a.queueControl(chunkCookieAck, 0, nil)
}

// adopt takes the parameters of the peer's INIT or INIT ACK.
func (a *Association) adopt(peer initChunk) {
	a.peerFeatures = PeerFeatures{Window: peer.window, OutStreams: peer.outStreams, InStreams: peer.inStreams,
		Extensions: slices.Clone(peer.extensions), Params: slices.Clone(peer.params)}
	a.peerTag = peer.tag
	a.peerCum = peer.tsn - 1
	a.peerWindow = int(peer.window)
	a.forwardTSN = peer.forwardTSN
	a.reconfig = peer.reconfig
	a.reset.nextIn = peer.tsn
	clear(a.received)
	a.receivedTree.reset()
}

func (a *Association) establish() {
	if a.state == stateEstablished {
		return
	}
	a.state = stateEstablished
	a.t1 = time.Time{}
	a.cookieEcho = nil
	a.initPacket = nil
}

// queueControl queues a control chunk for the next packet. A chunk too
// large for a packet of its own, as the echo of an oversized HEARTBEAT, is
// dropped: it could never go out, and would hold up the chunks after it.
func (a *Association) queueControl(typ, flags byte, value []byte) {
	if commonHeaderSize+chunkSize(len(value)) > a.cfg.MaxPacketSize {
		return
	}
	b := make([]byte, 0, chunkSize(len(value)))
	b = append(b, typ, flags)
	b = binary.BigEndian.AppendUint16(b, uint16(chunkHeaderSize+len(value)))
	b = append(b, value...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	a.control = append(a.control, b)
}

// Send queues a message on a stream. The message must not be empty: data
// channels send empty messages as a single byte with an empty PPID.
func (a *Association) Send(stream uint16, ppid uint32, data []byte, opts SendOptions, now time.Time) error {
	return a.queueMessage(stream, ppid, data, opts, now, false)
}

// SendOwned is Send for a message the association keeps without copying
// it: the caller must not change data afterwards.
func (a *Association) SendOwned(stream uint16, ppid uint32, data []byte, opts SendOptions, now time.Time) error {
	return a.queueMessage(stream, ppid, data, opts, now, true)
}

// SendPrefixed is Send for a message formed by prefix followed by data.
// The association copies prefix and data directly into an internal pooled
// buffer, avoiding a per-message allocation at the caller.
func (a *Association) SendPrefixed(stream uint16, ppid uint32, prefix byte, data []byte, opts SendOptions, now time.Time) error {
	if err := a.refuse(stream, 1+len(data)); err != nil {
		return err
	}
	buf := a.allocSendBuf(1 + len(data))
	buf[0] = prefix
	copy(buf[1:], data)
	return a.enqueueMessage(stream, ppid, buf, opts, now, true)
}

func (a *Association) allocSendBuf(n int) []byte {
	if n <= maxSendPoolCap && len(a.sendPool) > 0 {
		k := len(a.sendPool) - 1
		if cap(a.sendPool[k]) >= n {
			buf := a.sendPool[k]
			a.sendPool[k] = nil
			a.sendPool = a.sendPool[:k]
			return buf[:n]
		}
		for i := k - 1; i >= 0 && k-i <= 4; i-- {
			if cap(a.sendPool[i]) >= n {
				buf := a.sendPool[i]
				a.sendPool[i] = a.sendPool[k]
				a.sendPool[k] = nil
				a.sendPool = a.sendPool[:k]
				return buf[:n]
			}
		}
		a.sendPool[k] = nil
		a.sendPool = a.sendPool[:k]
	}
	return make([]byte, n)
}

func (a *Association) freeSendBuf(data []byte) {
	if cap(data) > 0 && cap(data) <= maxSendPoolCap && len(a.sendPool) < maxSendPool {
		a.sendPool = append(a.sendPool, data[:0])
	}
}

func (a *Association) allocMsg() *outMessage {
	if n := len(a.msgFree); n > 0 {
		m := a.msgFree[n-1]
		a.msgFree[n-1] = nil
		a.msgFree = a.msgFree[:n-1]
		return m
	}
	return new(outMessage)
}

func (a *Association) maybeFreeMsg(m *outMessage) {
	if m.queued || m.chunks != 0 {
		return
	}
	if m.pooled {
		a.freeSendBuf(m.data)
	}
	*m = outMessage{}
	if len(a.msgFree) < maxMsgFree {
		a.msgFree = append(a.msgFree, m)
	}
}

func (a *Association) popPending() {
	m := a.pending[a.pendingHead]
	a.pending[a.pendingHead] = nil
	a.pendingHead++
	if a.pendingHead == len(a.pending) {
		a.pending, a.pendingHead = a.pending[:0], 0
	} else if a.pendingHead >= 64 && a.pendingHead >= len(a.pending)/2 {
		n := copy(a.pending, a.pending[a.pendingHead:])
		clear(a.pending[n:])
		a.pending, a.pendingHead = a.pending[:n], 0
	}
	m.queued = false
	a.maybeFreeMsg(m)
}

func (a *Association) queueMessage(stream uint16, ppid uint32, data []byte, opts SendOptions, now time.Time, owned bool) error {
	if err := a.refuse(stream, len(data)); err != nil {
		return err
	}
	pooled := false
	if !owned {
		buf := a.allocSendBuf(len(data))
		copy(buf, data)
		data = buf
		pooled = true
	}
	return a.enqueueMessage(stream, ppid, data, opts, now, pooled)
}

func (a *Association) enqueueMessage(stream uint16, ppid uint32, data []byte, opts SendOptions, now time.Time, pooled bool) error {
	// A peer without FORWARD TSN could not be told to skip a message given
	// up (RFC 3758 section 3.3.3).
	opts.Partial = opts.Partial && a.forwardTSN
	m := a.allocMsg()
	*m = outMessage{stream: stream, ppid: ppid, opts: opts, data: data, queued: true, pooled: pooled}
	if opts.Partial && opts.Lifetime > 0 {
		m.expires = now.Add(opts.Lifetime)
	}
	if !opts.Unordered {
		m.ssn = a.ssn[stream]
		a.ssn[stream] = m.ssn + 1
	}
	a.pending = append(a.pending, m)
	a.buffered += len(data)
	a.flush(now)
	return nil
}

// refuse returns why a message of size bytes cannot be sent on a stream,
// if it cannot.
func (a *Association) refuse(stream uint16, size int) error {
	switch {
	case a.err != nil:
		return a.err
	case a.state != stateEstablished:
		return errState
	case size == 0:
		return errEmpty
	case a.reset.resetting(stream):
		return ErrStreamResetting
	case a.buffered+size > a.cfg.SendBuffer:
		return ErrBufferFull
	}
	return nil
}

func (a *Association) handleData(c chunk) error {
	switch a.state {
	case stateEstablished, stateShutdownPending, stateShutdownSent:
	default:
		return nil
	}
	f, err := parseData(c)
	if err != nil {
		return err
	}
	a.dataPackets++
	if c.flags&flagImmediate != 0 {
		a.sackNow = true
	}
	if take, err := a.track(f); !take {
		return err
	}
	a.receive(f)
	a.performPendingReset()
	return nil
}

// parseData reads the fragment of a DATA chunk, which carries at least a
// byte.
func parseData(c chunk) (inFragment, error) {
	if len(c.value) < 13 {
		return inFragment{}, errPacket
	}
	return inFragment{
		tsn:    binary.BigEndian.Uint32(c.value),
		stream: binary.BigEndian.Uint16(c.value[4:]),
		ssn:    binary.BigEndian.Uint16(c.value[6:]),
		ppid:   binary.BigEndian.Uint32(c.value[8:]),
		flags:  c.flags,
		data:   c.value[12:],
	}, nil
}

// track records the TSN of a fragment received and reports whether to take
// the fragment: a duplicate is dropped, and so is one out of order without
// room, which the peer sends again. A fragment in order must be taken, but
// no peer that keeps to the window makes the association hold more than
// twice it: that one fails the association.
func (a *Association) track(f inFragment) (bool, error) {
	if tsnLessEq(f.tsn, a.peerCum) {
		a.duplicate(f.tsn)
		return false, nil
	}
	if _, found := a.received[f.tsn]; found {
		a.duplicate(f.tsn)
		return false, nil
	}
	if f.tsn != a.peerCum+1 {
		return a.trackOutOfOrder(f), nil
	}
	if a.held+f.size() > 2*int(a.cfg.ReceiveWindow) {
		return false, errOverrun
	}
	// RFC 9260 section 6.7: while gaps remain, and when one closes, every
	// packet is acknowledged at once, or the sender's loss recovery waits
	// for the delayed SACK on each retransmission.
	if len(a.received) > 0 {
		a.sackNow = true
	}
	a.peerCum = f.tsn
	a.absorbReceived()
	return true, nil
}

// trackOutOfOrder keeps the TSN of a fragment above a gap if there is room
// for it, and has the gap reported at once.
func (a *Association) trackOutOfOrder(f inFragment) bool {
	if f.tsn-a.peerCum > math.MaxUint16 || len(a.received) >= maxOutOfOrder || a.held+f.size() > int(a.cfg.ReceiveWindow) {
		return false
	}
	a.received[f.tsn] = struct{}{}
	a.receivedTree.insert(f.tsn)
	a.sackNow = true
	return true
}

// absorbReceived moves the cumulative TSN over the TSNs received above it.
func (a *Association) absorbReceived() {
	for {
		tsn, ok := a.receivedTree.popMinUpTo(a.peerCum + 1)
		if !ok {
			return
		}
		delete(a.received, tsn)
		if tsn == a.peerCum+1 {
			a.peerCum = tsn
		}
	}
}

func (a *Association) duplicate(tsn uint32) {
	if len(a.dups) < maxDuplicates {
		a.dups = append(a.dups, tsn)
	}
	a.sackNow = true
}

// receive delivers a fragment or holds it until its message completes and,
// for an ordered stream, its turn comes. Only the message of the fragment
// can complete, and only the message after one delivered can take its
// turn: the work is that of the messages delivered, however many
// fragments are held.
func (a *Association) getInStream(stream uint16) *inStream {
	return a.getInStreamFor(stream, true)
}

func (a *Association) getInStreamFor(stream uint16, allowEvictTouched bool) *inStream {
	if s := a.streams[stream]; s != nil {
		return s
	}
	if len(a.streams) >= maxInStreams {
		for id, existing := range a.streams {
			if existing.held.len() == 0 && len(existing.ready) == 0 && !existing.touched && existing.nextSSN == 0 {
				delete(a.streams, id)
				break
			}
		}
		if len(a.streams) >= maxInStreams {
			for id, existing := range a.streams {
				if existing.held.len() == 0 && len(existing.ready) == 0 && !existing.touched {
					delete(a.streams, id)
					break
				}
			}
		}
		if len(a.streams) >= maxInStreams && allowEvictTouched {
			for id, existing := range a.streams {
				if existing.held.len() == 0 && len(existing.ready) == 0 {
					delete(a.streams, id)
					break
				}
			}
		}
		if len(a.streams) >= maxInStreams {
			return nil
		}
	}
	s := &inStream{}
	a.streams[stream] = s
	return s
}

func (a *Association) receive(f inFragment) {
	whole := f.flags&(flagBegin|flagEnd) == flagBegin|flagEnd
	if f.flags&flagUnordered != 0 {
		if whole {
			a.deliver(f.stream, f.ppid, f.data)
			return
		}
		f.data = a.cloneFrag(f.data)
		a.held += f.size()
		if start, _, ok := a.unordered.add(f); ok {
			a.deliverFragRun(f.stream, &a.unordered, start)
		}
		return
	}
	s := a.getInStream(f.stream)
	if s == nil {
		return
	}
	s.touched = true
	if whole && f.ssn == s.nextSSN {
		s.nextSSN++
		a.deliver(f.stream, f.ppid, f.data)
		a.assembleOrdered(f.stream, s)
		return
	}
	if ssnLess(f.ssn, s.nextSSN) {
		return
	}
	f.data = a.cloneFrag(f.data)
	a.held += f.size()
	start, _, ok := s.held.add(f)
	if !ok {
		return
	}
	if s.ready == nil {
		s.ready = make(map[uint16]uint32)
	}
	if _, exists := s.ready[f.ssn]; exists {
		a.dropFragRun(&s.held, start)
		return
	}
	s.ready[f.ssn] = start
	if f.ssn == s.nextSSN {
		a.assembleOrdered(f.stream, s)
	}
}

func (a *Association) dropFragRun(store *fragStore, start uint32) {
	end, ok := store.take(start)
	if !ok {
		return
	}
	for t := start; ; t++ {
		f := store.byTSN[t]
		delete(store.byTSN, t)
		a.held -= f.size()
		a.freeFrag(f.data)
		if t == end {
			break
		}
	}
}

func (a *Association) cloneFrag(data []byte) []byte {
	if len(data) <= maxFragPoolCap {
		if n := len(a.fragPool); n > 0 {
			buf := a.fragPool[n-1]
			a.fragPool[n-1] = nil
			a.fragPool = a.fragPool[:n-1]
			return append(buf[:0], data...)
		}
	}
	return bytes.Clone(data)
}

func (a *Association) freeFrag(data []byte) {
	if cap(data) > 0 && cap(data) <= maxFragPoolCap && len(a.fragPool) < maxFragPool {
		a.fragPool = append(a.fragPool, data[:0])
	}
}

// assembleOrdered delivers complete held messages of a stream whose turn came.
func (a *Association) assembleOrdered(stream uint16, s *inStream) {
	for {
		start, ok := s.ready[s.nextSSN]
		if !ok {
			return
		}
		delete(s.ready, s.nextSSN)
		a.deliverFragRun(stream, &s.held, start)
		s.nextSSN++
	}
}

func (a *Association) deliverFragRun(stream uint16, store *fragStore, start uint32) {
	end, ok := store.take(start)
	if !ok {
		return
	}
	size := 0
	for t := start; ; t++ {
		f := store.byTSN[t]
		size += len(f.data)
		a.held -= f.size()
		if t == end {
			break
		}
	}
	ppid := store.byTSN[start].ppid
	data := a.reasmBuf[:0]
	if cap(data) < size {
		data = make([]byte, 0, size)
	}
	for t := start; ; t++ {
		f := store.byTSN[t]
		delete(store.byTSN, t)
		data = append(data, f.data...)
		a.freeFrag(f.data)
		if t == end {
			break
		}
	}
	if cap(data) <= maxReasmCap {
		a.reasmBuf = data[:0]
	} else {
		a.reasmBuf = nil
	}
	a.deliver(stream, ppid, data)
}

func (a *Association) deliver(stream uint16, ppid uint32, data []byte) {
	if a.cfg.OnMessage != nil {
		a.cfg.OnMessage(stream, ppid, data)
	}
}

func (a *Association) handleForwardTSN(c chunk) {
	if len(c.value) < 4 || len(c.value)%4 != 0 {
		return
	}
	newCum := binary.BigEndian.Uint32(c.value)
	a.sackNow = true
	if !tsnLess(a.peerCum, newCum) || newCum-a.peerCum > tsnWindow {
		return
	}
	a.peerCum = newCum
	a.absorbReceived()
	// Drop the fragments the peer gave up on.
	a.dropFragments(&a.unordered, newCum)
	for off := 4; off+4 <= len(c.value); off += 4 {
		stream := binary.BigEndian.Uint16(c.value[off:])
		ssn := binary.BigEndian.Uint16(c.value[off+2:])
		s := a.getInStreamFor(stream, false)
		if s == nil {
			continue
		}
		a.skip(stream, s, newCum, ssn)
		if !ssnLess(ssn, s.nextSSN) {
			s.nextSSN = ssn + 1
		}
		a.assembleOrdered(stream, s)
	}
	a.performPendingReset()
}

// skip applies to an ordered stream a FORWARD TSN that skips its messages
// up to SSN ssn: those held whole are stranded data, delivered in turn
// (RFC 3758 section 3.6), and the fragments of the others up to TSN cum
// are dropped.
func (a *Association) skip(stream uint16, s *inStream, cum uint32, ssn uint16) {
	var readySSNs []uint16
	for k := range s.ready {
		if !ssnLess(k, s.nextSSN) && !ssnLess(ssn, k) {
			readySSNs = append(readySSNs, k)
		}
	}
	if len(readySSNs) > 1 {
		slices.SortFunc(readySSNs, func(x, y uint16) int {
			if x == y {
				return 0
			}
			if ssnLess(x, y) {
				return -1
			}
			return 1
		})
	}
	for _, k := range readySSNs {
		start := s.ready[k]
		delete(s.ready, k)
		a.deliverFragRun(stream, &s.held, start)
	}
	a.dropFragments(&s.held, cum)
	for k, start := range s.ready {
		if _, ok := s.held.byTSN[start]; !ok {
			delete(s.ready, k)
		}
	}
}

func (a *Association) dropFragments(s *fragStore, cum uint32) {
	dropped := false
	for tsn, f := range s.byTSN {
		if tsnLessEq(tsn, cum) {
			a.held -= f.size()
			a.freeFrag(f.data)
			delete(s.byTSN, tsn)
			dropped = true
		}
	}
	if dropped {
		s.rebuildRuns()
	}
}

func (a *Association) handleSack(c chunk, now time.Time) error {
	if a.state < stateEstablished {
		return nil
	}
	s, ok, err := a.readSack(c)
	if !ok {
		return err
	}
	fullyUsed := a.flight >= a.cwnd-a.cfg.MaxPacketSize
	advanced := tsnLess(a.cumAck, s.cumTSN)
	newly := a.ackCumulative(s.cumTSN, now)
	gaps := a.ackGaps(s, now)
	newly += gaps.newly
	// Any DATA chunk acknowledged starts the count of timeouts over (RFC
	// 9260 section 8.1), one given up too.
	if advanced || gaps.acked {
		a.errorCount = 0
	}
	a.countSackMisses(advanced, gaps)
	a.growWindow(advanced, fullyUsed, newly)
	a.peerWindow = max(0, int(s.window)-a.flight)
	a.advanceForwardTSN(false)
	a.updateT3(now, advanced || gaps.reneged)
	a.maybeShutdown(now)
	return nil
}

// readSack parses a SACK, and reports whether to act on it: an old one,
// reordered, is ignored, and one that acknowledges data never sent fails
// the association.
func (a *Association) readSack(c chunk) (sackChunk, bool, error) {
	s, ok := parseSack(c.value, a.gapScratch)
	if !ok {
		return s, false, errPacket
	}
	a.gapScratch = s.gaps[:0]
	if tsnLess(s.cumTSN, a.cumAck) {
		return s, false, nil
	}
	if !tsnLess(s.cumTSN, a.nextTSN) {
		return s, false, errPacket
	}
	return s, true, nil
}

// gapAcks is what the gap ack blocks of a SACK acknowledged: whether any
// chunk anew and its bytes not given up, the highest TSN newly
// acknowledged and the highest reported, each the cumulative TSN if none,
// and whether the peer reneged.
type gapAcks struct {
	acked               bool
	newly               int
	highest, highestGap uint32
	reneged             bool
}

// ackGaps marks the chunks the gap ack blocks of a SACK cover; a chunk
// acknowledged by an earlier SACK and not by this one was reneged on and
// is unacknowledged again (RFC 9260 section 6.2.1). The chunks are in TSN
// order, so the last one met is the highest.
func (a *Association) ackGaps(s sackChunk, now time.Time) gapAcks {
	g := gapAcks{highest: s.cumTSN, highestGap: s.cumTSN}
	j := 0
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		for j+1 < len(s.gaps) && tsnLess(s.cumTSN+uint32(s.gaps[j+1]), ch.tsn) {
			j += 2
		}
		covered := j+1 < len(s.gaps) && tsnLessEq(s.cumTSN+uint32(s.gaps[j]), ch.tsn)
		switch {
		case covered && !ch.acked:
			g.acked = true
			g.newly += a.ackGap(ch, now)
			g.highest = ch.tsn
		case !covered && ch.acked:
			ch.acked = false
			ch.misses = 0
			g.reneged = true
		}
		if covered {
			g.highestGap = ch.tsn
		}
	}
	return g
}

// ackGap marks a chunk acknowledged by a gap ack block, and returns its
// bytes newly acknowledged: none if it was given up.
func (a *Association) ackGap(ch *outChunk, now time.Time) int {
	ch.acked = true
	ch.retransmit = false
	a.leaveFlight(ch)
	a.sample(ch, now)
	if ch.abandoned {
		return 0
	}
	return len(ch.data)
}

// countSackMisses counts the miss indications of a SACK: below the highest
// TSN newly acknowledged, so that a SACK repeating the same gaps adds
// nothing; in fast recovery, below the highest reported when the
// cumulative TSN moved, every gap counting (RFC 9260 section 7.2.4).
// Fast recovery ends once the TSNs outstanding when it began are
// acknowledged.
func (a *Association) countSackMisses(advanced bool, g gapAcks) {
	if a.fastRecovery && advanced {
		a.countMisses(g.highestGap)
	} else {
		a.countMisses(g.highest)
	}
	if a.fastRecovery && !tsnLess(a.cumAck, a.recoverTSN) {
		a.fastRecovery = false
	}
}

// growWindow grows the congestion window by the bytes newly acknowledged
// by a SACK that moved the cumulative TSN, outside fast recovery and with
// the window fully used: by slow start up to the threshold, by congestion
// avoidance past it (RFC 9260 sections 7.2.1 and 7.2.2).
func (a *Association) growWindow(advanced, fullyUsed bool, newly int) {
	if !advanced || a.fastRecovery || !fullyUsed {
		return
	}
	if a.cwnd <= a.ssthresh {
		a.cwnd += min(newly, a.cfg.MaxPacketSize)
		return
	}
	a.partialAcked += newly
	if a.partialAcked >= a.cwnd {
		a.partialAcked -= a.cwnd
		a.cwnd += a.cfg.MaxPacketSize
	}
}

// ackCumulative releases the chunks up to cum, and returns the bytes newly
// acknowledged.
func (a *Association) ackCumulative(cum uint32, now time.Time) (newly int) {
	drop := 0
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if !tsnLessEq(ch.tsn, cum) {
			break
		}
		if !ch.acked && !ch.abandoned {
			newly += len(ch.data)
			a.sample(ch, now)
		}
		a.release(ch)
		*ch = outChunk{}
		drop++
	}
	a.outstandingHead += drop
	if a.outstandingHead == len(a.outstanding) {
		a.outstanding, a.outstandingHead = a.outstanding[:0], 0
	} else if a.outstandingHead >= 64 && a.outstandingHead >= len(a.outstanding)/2 {
		n := copy(a.outstanding, a.outstanding[a.outstandingHead:])
		clear(a.outstanding[n:])
		a.outstanding, a.outstandingHead = a.outstanding[:n], 0
	}
	if tsnLess(a.cumAck, cum) {
		a.cumAck = cum
	}
	if tsnLess(a.advancedAck, a.cumAck) {
		a.advancedAck = a.cumAck
	}
	return newly
}

// sample measures the round trip by a chunk acknowledged, if it is the
// one timed and went once.
func (a *Association) sample(ch *outChunk, now time.Time) {
	if ch.transmits == 1 && a.rttActive && ch.tsn == a.rttTSN {
		a.measure(now.Sub(a.rttSent))
	}
}

// leaveFlight takes a chunk out of the bytes in flight.
func (a *Association) leaveFlight(ch *outChunk) {
	if ch.inFlight {
		a.flight -= ch.size()
		ch.inFlight = false
	}
}

// updateT3 keeps the retransmission timer running while data is in flight
// or unacknowledged, or a FORWARD TSN waits for its acknowledgement, and
// restarts it when the acknowledgement advanced.
func (a *Association) updateT3(now time.Time, restart bool) {
	switch {
	case a.flight == 0 && !a.anyUnacked() && !tsnLess(a.cumAck, a.advancedAck):
		a.t3 = time.Time{}
	case restart || a.t3.IsZero():
		a.t3 = now.Add(a.rto)
	}
}

// countMisses counts a miss for the chunks below highest that are still
// unacknowledged and marks those missed three times for fast retransmit.
func (a *Association) countMisses(highest uint32) {
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if !tsnLess(ch.tsn, highest) {
			break
		}
		if ch.acked || ch.abandoned || ch.fastDone || ch.retransmit {
			continue
		}
		if ch.misses++; ch.misses < 3 {
			continue
		}
		ch.fastDone = true
		a.fastRetransmit = true
		if !a.fastRecovery {
			a.fastRecovery = true
			a.recoverTSN = a.nextTSN - 1
			a.ssthresh = max(a.cwnd/2, 4*a.cfg.MaxPacketSize)
			a.cwnd = a.ssthresh
			a.partialAcked = 0
		}
		a.markRetransmit(ch, time.Time{})
	}
}

// markRetransmit marks a chunk lost: it leaves the flight and is sent
// again, unless its message ran out of retransmissions or of time.
func (a *Association) markRetransmit(ch *outChunk, now time.Time) {
	// Karn's rule: a chunk sent twice gives no sample.
	a.untime(ch)
	a.leaveFlight(ch)
	m := ch.msg
	if m.opts.Partial && (ch.transmits > m.opts.MaxRetransmits || !now.IsZero() && m.expired(now)) {
		a.abandon(m)
		return
	}
	if !ch.retransmit {
		a.retransmits++
	}
	ch.retransmit = true
}

// untime ends the timing of a chunk that gives no sample, so that the next
// chunk sent is timed.
func (a *Association) untime(ch *outChunk) {
	if a.rttActive && ch.tsn == a.rttTSN {
		a.rttActive = false
	}
}

// abandon gives up a message of partial reliability: its chunks are not
// sent again and FORWARD TSN tells the peer to skip them.
func (a *Association) abandon(m *outMessage) {
	if m.abandoned {
		return
	}
	m.abandoned = true
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if ch.msg != m || ch.abandoned {
			continue
		}
		ch.abandoned = true
		ch.retransmit = false
		a.untime(ch)
		a.leaveFlight(ch)
	}
	// The part never cut into chunks is dropped from the queue. If the rest
	// went out, the peer may hold it: an empty last chunk, given up at once,
	// takes the next TSN, so that a FORWARD TSN covers the whole message
	// (RFC 3758 sections 3.5 and 3.6).
	if m.next < len(m.data) {
		a.buffered -= len(m.data) - m.next
		if m.next > 0 {
			m.chunks++
			a.outstanding = append(a.outstanding, outChunk{tsn: a.nextTSN, msg: m, abandoned: true})
			a.nextTSN++
		}
		m.next = len(m.data)
	}
}

// advanceForwardTSN moves the advanced peer ack point over the abandoned
// chunks that follow the cumulative ack and queues a FORWARD TSN if it
// moved, or, again, if one is still unacknowledged.
func (a *Association) advanceForwardTSN(again bool) {
	if !a.forwardTSN {
		return
	}
	moved := false
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if tsnLessEq(ch.tsn, a.advancedAck) {
			continue
		}
		if ch.tsn != a.advancedAck+1 || !ch.abandoned {
			break
		}
		a.advancedAck = ch.tsn
		moved = true
	}
	if moved || (again && tsnLess(a.cumAck, a.advancedAck)) {
		a.queueForwardTSN()
	}
}

func (a *Association) queueForwardTSN() {
	last := a.forwardStreams()
	v := binary.BigEndian.AppendUint32(nil, a.advancedAck)
	for _, stream := range slices.Sorted(maps.Keys(last)) {
		v = binary.BigEndian.AppendUint16(v, stream)
		v = binary.BigEndian.AppendUint16(v, last[stream])
	}
	a.queueControl(chunkForwardTSN, 0, v)
}

// forwardStreams returns the last SSN given up on each ordered stream up to
// the advanced peer ack point. A FORWARD TSN naming more streams than a
// packet takes could not go: the point is lowered to the TSN before the
// first stream without room (RFC 3758 section 3.5, rule C4), and the SACK
// of it moves the point on again.
func (a *Association) forwardStreams() map[uint16]uint16 {
	room := (a.cfg.MaxPacketSize - commonHeaderSize - chunkHeaderSize - 4) / 4
	last := map[uint16]uint16{}
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if tsnLess(a.advancedAck, ch.tsn) {
			break
		}
		if !ch.abandoned || ch.msg.opts.Unordered {
			continue
		}
		ssn, ok := last[ch.msg.stream]
		if !ok && len(last) == room {
			a.advancedAck = ch.tsn - 1
			break
		}
		if !ok || ssnLess(ssn, ch.msg.ssn) {
			last[ch.msg.stream] = ch.msg.ssn
		}
	}
	return last
}

func (a *Association) anyUnacked() bool {
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if !ch.acked && !ch.abandoned {
			return true
		}
	}
	return false
}

// release frees the send buffer space of an acknowledged chunk.
func (a *Association) release(ch *outChunk) {
	a.leaveFlight(ch)
	a.buffered -= len(ch.data)
	ch.data = nil
	if m := ch.msg; m != nil {
		ch.msg = nil
		m.chunks--
		a.maybeFreeMsg(m)
	}
}

// measure updates the round trip estimate of RFC 6298.
func (a *Association) measure(r time.Duration) {
	a.rttActive = false
	if a.srtt == 0 {
		a.srtt, a.rttvar = r, r/2
	} else {
		diff := a.srtt - r
		if diff < 0 {
			diff = -diff
		}
		a.rttvar = (3*a.rttvar + diff) / 4
		a.srtt = (7*a.srtt + r) / 8
	}
	a.rto = min(max(a.srtt+4*a.rttvar, rtoMin), rtoMax)
}

// retransmitTimeout handles the expiry of the retransmission timer: the
// window collapses to one packet and everything in flight is sent again.
// The chunk timed, if any, is among it, and gives no sample.
func (a *Association) retransmitTimeout(now time.Time) error {
	if !due(a.t3, now) {
		return nil
	}
	if a.errorCount++; a.errorCount > a.cfg.MaxRetransmissions {
		return a.fail(ErrTimeout)
	}
	a.timeouts++
	a.ssthresh = max(a.cwnd/2, 4*a.cfg.MaxPacketSize)
	a.cwnd = a.cfg.MaxPacketSize
	a.partialAcked = 0
	a.fastRecovery = false
	a.rto = min(2*a.rto, rtoMax)
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if !ch.acked && !ch.abandoned {
			a.markRetransmit(ch, now)
		}
	}
	// A FORWARD TSN the peer has not acted on goes again.
	a.advanceForwardTSN(true)
	a.flush(now)
	a.updateT3(now, true)
	a.maybeShutdown(now)
	return nil
}

// afterPacket sends what processing a packet called for: a SACK, control
// chunks, data the acknowledgements made room for.
func (a *Association) afterPacket(now time.Time) {
	if a.dataPackets > 0 {
		if a.dataPackets >= 2 {
			a.sackNow = true
		}
		if !a.sackNow && a.sackAt.IsZero() {
			a.sackAt = now.Add(sackDelay)
		}
		if a.state == stateShutdownSent {
			// RFC 9260 section 9.2: DATA in SHUTDOWN-SENT is answered with
			// a SHUTDOWN alongside the SACK.
			a.sackNow = true
			a.queueShutdown()
			a.t2 = now.Add(a.rto)
		}
	}
	a.flush(now)
}

// sending reports whether the association still sends data.
func (a *Association) sending() bool {
	return a.state == stateEstablished || a.state == stateShutdownPending || a.state == stateShutdownReceived
}

// flush sends packets of control chunks, a SACK, retransmissions and new
// data, as much as the windows allow.
func (a *Association) flush(now time.Time) {
	if a.state < stateEstablished {
		// Nothing is queued before the association is established.
		return
	}
	for a.flushPacket(now) {
	}
	a.sendResetRequestWhenReady(now)
}

// flushPacket sends a packet of what is due, if anything is, and reports
// whether more may follow.
func (a *Association) flushPacket(now time.Time) bool {
	a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: a.peerTag})
	a.addControl()
	if a.sackDue() {
		a.addSack()
	}
	if a.sending() {
		a.addData(now, a.cfg.MaxPacketSize)
	}
	if a.packet.empty() {
		return false
	}
	a.send(a.packet.finish())
	return a.controlHead < len(a.control) || a.moreToSend()
}

// addControl adds the control chunks queued that fit the packet.
func (a *Association) addControl() {
	for a.controlHead < len(a.control) && a.packet.size()+len(a.control[a.controlHead]) <= a.cfg.MaxPacketSize {
		a.packet.buf = append(a.packet.buf, a.control[a.controlHead]...)
		a.control[a.controlHead] = nil
		a.controlHead++
	}
	if a.controlHead == len(a.control) {
		a.control, a.controlHead = a.control[:0], 0
	}
}

// sackDue reports whether the packet carries a SACK: one due now, or one
// delayed riding along with data.
func (a *Association) sackDue() bool {
	return a.sackNow || !a.sackAt.IsZero() && (a.pendingHead < len(a.pending) || a.retransmitting())
}

func (a *Association) retransmitting() bool {
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		if a.outstanding[i].retransmit {
			return true
		}
	}
	return false
}

func (a *Association) moreToSend() bool {
	if !a.sending() {
		return false
	}
	if a.retransmitting() {
		return a.flight < a.cwnd
	}
	return a.pendingHead < len(a.pending) && a.flight < a.cwnd && (a.peerWindow > 0 || a.flight == 0)
}

func (a *Association) addSack() {
	gaps := a.gapScratch[:0]
	var runStart, runEnd uint32
	inRun := false
	a.receivedTree.walk(func(tsn uint32) bool {
		if tsn-a.peerCum > math.MaxUint16 {
			return false
		}
		if !inRun {
			runStart, runEnd, inRun = tsn, tsn, true
			return true
		}
		if tsn == runEnd+1 {
			runEnd = tsn
			return true
		}
		gaps = append(gaps, uint16(runStart-a.peerCum), uint16(runEnd-a.peerCum))
		if len(gaps) >= 2*maxGapBlocks {
			inRun = false
			return false
		}
		runStart, runEnd = tsn, tsn
		return true
	})
	if inRun && len(gaps) < 2*maxGapBlocks {
		gaps = append(gaps, uint16(runStart-a.peerCum), uint16(runEnd-a.peerCum))
	}
	window := uint32(max(0, int(a.cfg.ReceiveWindow)-a.held))
	a.packet.addSack(a.peerCum, window, gaps, a.dups)
	a.gapScratch = gaps[:0]
	a.dups = a.dups[:0]
	a.sackNow = false
	a.sackAt = time.Time{}
	a.dataPackets = 0
}

// addData adds retransmissions and new DATA chunks to the packet being
// built, within the congestion and receive windows. New data waits for
// every retransmission.
func (a *Association) addData(now time.Time, limit int) {
	free := a.fastRetransmit
	a.fastRetransmit = false
	if a.addRetransmissions(now, limit, free) {
		a.addNewData(now, limit)
	}
}

// addRetransmissions adds the chunks marked to go again, within cwnd
// unless free, and reports whether all went.
func (a *Association) addRetransmissions(now time.Time, limit int, free bool) bool {
	for i := a.outstandingHead; i < len(a.outstanding); i++ {
		ch := &a.outstanding[i]
		if !ch.retransmit {
			continue
		}
		if a.flight >= a.cwnd && !free || a.packet.size()+chunkSize(12+len(ch.data)) > limit {
			return false
		}
		a.writeData(ch, now)
		ch.retransmit = false
	}
	return true
}

// addNewData cuts the messages queued into new chunks while the windows
// and the packet have room. A message whose lifetime ran out is given up:
// the peer is told to skip the chunks of it that went out.
func (a *Association) addNewData(now time.Time, limit int) {
	for a.pendingHead < len(a.pending) {
		m := a.pending[a.pendingHead]
		if m.expired(now) {
			a.abandon(m)
		}
		if m.abandoned {
			a.popPending()
			continue
		}
		if a.flight >= a.cwnd || (a.peerWindow <= 0 && a.flight > 0) {
			return
		}
		n := a.chunkLen(m, (limit-a.packet.size())&^3-dataHeaderSize)
		if n == 0 {
			return
		}
		a.writeNew(m, n, now)
	}
}

// chunkLen returns how many bytes of m the next chunk takes with room
// bytes left in the packet: none if the rest of m does not fit and the
// room is too small to be worth a fragment.
func (a *Association) chunkLen(m *outMessage, room int) int {
	rest := len(m.data) - m.next
	if room < 64 && rest > room {
		return 0
	}
	return min(rest, a.maxPayload, room)
}

// writeNew cuts the next n bytes of m, the message first in the queue,
// into a new chunk and writes it into the packet.
func (a *Association) writeNew(m *outMessage, n int, now time.Time) {
	m.chunks++
	a.outstanding = append(a.outstanding, outChunk{tsn: a.nextTSN, msg: m, flags: m.chunkFlags(n), data: m.data[m.next : m.next+n]})
	ch := &a.outstanding[len(a.outstanding)-1]
	a.nextTSN++
	m.next += n
	if m.next == len(m.data) {
		a.popPending()
	}
	if !a.rttActive {
		a.rttActive, a.rttTSN, a.rttSent = true, ch.tsn, now
	}
	a.writeData(ch, now)
	a.peerWindow -= ch.size()
}

// chunkFlags returns the flags of a chunk of the next n bytes of m.
func (m *outMessage) chunkFlags(n int) byte {
	var flags byte
	if m.next == 0 {
		flags |= flagBegin
	}
	if m.next+n == len(m.data) {
		flags |= flagEnd
	}
	if m.opts.Unordered {
		flags |= flagUnordered
	}
	return flags
}

func (a *Association) writeData(ch *outChunk, now time.Time) {
	a.packet.addDataChunk(ch.flags, ch.tsn, ch.msg.stream, ch.msg.ssn, ch.msg.ppid, ch.data)
	ch.transmits++
	if !ch.inFlight {
		ch.inFlight = true
		a.flight += ch.size()
	}
	if a.t3.IsZero() {
		a.t3 = now.Add(a.rto)
	}
}

// Shutdown closes the association gracefully: the messages queued and in
// flight are delivered first, then the SHUTDOWN exchange of RFC 9260
// section 9.2 runs.
func (a *Association) Shutdown(now time.Time) {
	switch a.state {
	case stateEstablished:
		a.state = stateShutdownPending
		a.maybeShutdown(now)
	case stateShutdownPending, stateShutdownReceived, stateShutdownSent, stateShutdownAckSent, stateDone:
	default:
		a.Abort()
	}
}

// drained reports whether every message sent was acknowledged.
func (a *Association) drained() bool {
	return a.pendingHead == len(a.pending) && a.outstandingHead == len(a.outstanding)
}

// maybeShutdown moves a shutdown along once the data is acknowledged.
func (a *Association) maybeShutdown(now time.Time) {
	if !a.drained() {
		return
	}
	switch a.state {
	case stateShutdownPending:
		a.state = stateShutdownSent
		a.t2Retrans = 0
		a.t2 = now.Add(a.rto)
		a.queueShutdown()
		a.flush(now)
	case stateShutdownReceived:
		a.state = stateShutdownAckSent
		a.t2Retrans = 0
		a.t2 = now.Add(a.rto)
		a.queueControl(chunkShutdownAck, 0, nil)
		a.flush(now)
	}
}

func (a *Association) queueShutdown() {
	a.queueControl(chunkShutdown, 0, binary.BigEndian.AppendUint32(nil, a.peerCum))
}

// handleShutdown answers a SHUTDOWN: its cumulative TSN acknowledges like
// a SACK, and once this side's data is acknowledged a SHUTDOWN ACK follows.
func (a *Association) handleShutdown(c chunk, now time.Time) error {
	if len(c.value) != 4 {
		return errPacket
	}
	switch a.state {
	case stateEstablished, stateShutdownPending:
		a.state = stateShutdownReceived
	case stateShutdownReceived, stateShutdownAckSent:
	case stateShutdownSent:
		// Both sides shut down at once.
		a.state = stateShutdownAckSent
		a.t2Retrans = 0
		a.t2 = now.Add(a.rto)
		a.queueControl(chunkShutdownAck, 0, nil)
		return nil
	default:
		return nil
	}
	cum := binary.BigEndian.Uint32(c.value)
	if !tsnLess(cum, a.cumAck) && tsnLess(cum, a.nextTSN) {
		a.ackCumulative(cum, now)
		a.updateT3(now, true)
	}
	if a.state == stateShutdownAckSent {
		a.queueControl(chunkShutdownAck, 0, nil)
	}
	a.maybeShutdown(now)
	return nil
}

// flushControl sends the queued control chunks alone.
func (a *Association) flushControl() {
	for a.controlHead < len(a.control) {
		a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: a.peerTag})
		a.addControl()
		a.send(a.packet.finish())
	}
}

// Abort closes the association at once with an ABORT chunk.
func (a *Association) Abort() {
	if a.state == stateDone {
		return
	}
	if a.peerTag != 0 {
		a.packet.start(header{srcPort: a.cfg.LocalPort, dstPort: a.cfg.RemotePort, tag: a.peerTag})
		a.packet.addChunk(chunkAbort, 0)
		a.send(a.packet.finish())
	}
	a.close(ErrClosed)
}

// close ends the association with err and stops its timers.
func (a *Association) close(err error) {
	a.state = stateDone
	if a.err == nil {
		a.err = err
	}
	a.t1, a.t2, a.t3, a.sackAt, a.reset.timer = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	a.msgFree = nil
	a.sendPool = nil
	a.fragPool = nil
	a.reasmBuf = nil
}

func (a *Association) fail(err error) error {
	if a.err != nil {
		return a.err
	}
	a.Abort()
	a.err = err
	return err
}
