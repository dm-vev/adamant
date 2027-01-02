// Package dtls implements DTLS 1.2 (RFC 6347) as WebRTC uses it: ECDHE
// with ECDSA certificates checked by fingerprint, AES-GCM records, the
// extended master secret of RFC 7627, both the client and the server role.
//
// A Conn is a state machine without goroutines or I/O: the owner feeds it
// received datagrams and timer expiries with the current time, and gets
// datagrams to send through a callback. It is not safe for concurrent use.
package dtls

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Config configures a Conn.
type Config struct {
	// Certificate is the certificate the Conn authenticates with.
	Certificate Certificate
	// VerifyPeer checks the certificate chain of the peer, leaf first.
	// WebRTC compares the fingerprint of the leaf with the one the signaling
	// carried. The handshake fails if it returns an error, or if it is nil.
	VerifyPeer func(chain [][]byte) error
	// MTU is the largest datagram the Conn sends. Zero means 1200.
	MTU int
	// HelloVerify makes a server answer the first ClientHello with a cookie
	// the client must echo, proving it receives at its address. It costs a
	// round trip; peers whose address ICE checked do not need it.
	HelloVerify bool
	// HandshakeTimeout bounds the handshake. Zero means 30 seconds.
	HandshakeTimeout time.Duration
}

// Alert descriptions.
const (
	alertCloseNotify       = 0
	alertUnexpectedMessage = 10
	alertHandshakeFailure  = 40
	alertBadCertificate    = 42
	alertIllegalParameter  = 47
	alertDecodeError       = 50
	alertDecryptError      = 51
	alertProtocolVersion   = 70
	alertInternalError     = 80
	alertNoRenegotiation   = 100
)

// AlertError is the error of a Conn that received or sent a fatal alert.
type AlertError struct {
	Description byte
	// Remote is set if the peer sent the alert.
	Remote bool
}

func (e *AlertError) Error() string {
	if e.Remote {
		return fmt.Sprintf("dtls: peer sent alert %d", e.Description)
	}
	return fmt.Sprintf("dtls: sent alert %d", e.Description)
}

// ErrClosed is returned once the Conn is closed, by either side.
var ErrClosed = errors.New("dtls: connection closed")

var errTimeout = errors.New("dtls: handshake timed out")

type state int

const (
	stateStart state = iota
	stateWaitServerHello
	stateWaitServerHelloDone
	stateWaitServerFinished
	stateWaitClientHello
	stateWaitClientFinished
	stateEstablished
	stateFailed
)

const (
	initialRetransmit = time.Second
	maxRetransmit     = 60 * time.Second
	// maxQueued bounds the records of the next epoch and the application
	// data held until the handshake reaches them; maxQueuedBytes bounds
	// their total bytes per queue.
	maxQueued      = 16
	maxQueuedBytes = 64 << 10
	// reorderWindow bounds how far ahead of the next message a fragment is
	// kept, and maxPartialBytes bounds total reassembly buffer bytes.
	reorderWindow   = 8
	maxPartialBytes = 64 << 10
	// maxTranscript bounds the accumulated handshake transcript bytes.
	maxTranscript = 64 << 10
	// maxHelloVerifyRetries bounds HelloVerifyRequest retries accepted by
	// a client in stateWaitServerHello.
	maxHelloVerifyRetries = 8
	// maxFragmentRanges bounds disjoint fragment ranges kept per partial
	// handshake message.
	maxFragmentRanges = 64
	// minMTU floors Config.MTU so handshake fragmentation always makes progress;
	// maxMTU caps it so records never exceed maxPlaintextLen.
	minMTU = 256
	maxMTU = maxPlaintextLen
)

// flightMessage is a message of the last flight sent, kept to send again.
type flightMessage struct {
	epoch uint16
	ccs   bool
	typ   byte
	seq   uint16
	body  []byte
}

// partial is a handshake message being reassembled from fragments.
type partial struct {
	seq    uint16
	typ    byte
	epoch  uint16
	length int
	body   []byte
	// have holds the received ranges, merged, as start and end pairs.
	have []int
}

func (p *partial) add(start, end int) bool {
	if start == end {
		return true
	}
	if len(p.have)/2 >= maxFragmentRanges {
		merges := false
		for i := 0; i < len(p.have); i += 2 {
			if start <= p.have[i+1] && end >= p.have[i] {
				merges = true
				break
			}
		}
		if !merges {
			return false
		}
	}
	p.have = append(p.have, start, end)
	// Merge: the lists are short, keep them sorted by start.
	for i := len(p.have) - 2; i >= 2 && p.have[i] < p.have[i-2]; i -= 2 {
		p.have[i], p.have[i-2] = p.have[i-2], p.have[i]
		p.have[i+1], p.have[i-1] = p.have[i-1], p.have[i+1]
	}
	merged := p.have[:2]
	for i := 2; i < len(p.have); i += 2 {
		last := len(merged) - 1
		if p.have[i] <= merged[last] {
			merged[last] = max(merged[last], p.have[i+1])
			continue
		}
		merged = append(merged, p.have[i], p.have[i+1])
	}
	p.have = merged
	return true
}

func (p *partial) complete() bool {
	return p.length == 0 || len(p.have) == 2 && p.have[0] == 0 && p.have[1] == p.length
}

// Conn is one end of a DTLS association.
type Conn struct {
	cfg    Config
	client bool
	send   func([]byte)
	mtu    int
	state  state
	err    error

	// peerOffers13 is set once a ClientHello of the peer offered DTLS 1.3.
	peerOffers13 bool

	// Handshake.
	msgSeqSend, msgSeqRecv uint16
	partials               []*partial
	transcript             []byte
	hello                  *clientHello
	clientRandom           [32]byte
	serverRandom           [32]byte
	suite                  *cipherSuite
	ecdhKey                *ecdh.PrivateKey
	premaster              []byte
	peerChain              [][]byte
	peerKey                any
	certRequested          bool
	requestedSignatures    []uint16
	extendedMaster         bool
	// srtpProfile is the SRTP protection profile settled on, if any.
	srtpProfile uint16
	master      [48]byte
	// verifyLen is the length of the transcript a CertificateVerify signs.
	verifyLen        int
	helloVerifyCount int
	cookieKey        [32]byte
	flight           []flightMessage
	retransmit       time.Time
	interval         time.Duration
	lastResend       time.Time
	deadline         time.Time
	ccsReceived      bool

	// Records.
	writeSeq         [2]uint64
	readEpoch        uint16
	writeCipher      *cipherState
	readCipher       *cipherState
	pendingRead      *cipherState
	replay           replayWindow
	queued           [][]byte
	queuedBytes      int
	queuedAppDat     [][]byte
	queuedAppDatByte int
	out              []byte
	// deliver is the callback of the HandleDatagram call in progress.
	deliver func([]byte)
	// accepted counts records authenticated or handshake messages accepted.
	accepted uint64
}

// Accepted returns how many authenticated records or valid handshake
// messages the Conn has accepted so far.
func (c *Conn) Accepted() uint64 { return c.accepted }

// Client returns a Conn in the client role. Start sends its first flight.
func Client(cfg Config, send func([]byte)) *Conn {
	return newConn(cfg, true, send)
}

// Server returns a Conn in the server role, waiting for a ClientHello.
func Server(cfg Config, send func([]byte)) *Conn {
	c := newConn(cfg, false, send)
	c.state = stateWaitClientHello
	_, _ = rand.Read(c.cookieKey[:])
	return c
}

func newConn(cfg Config, client bool, send func([]byte)) *Conn {
	c := &Conn{cfg: cfg, client: client, send: send, mtu: cfg.MTU}
	if c.mtu == 0 {
		c.mtu = 1200
	} else if c.mtu < minMTU {
		c.mtu = minMTU
	} else if c.mtu > maxMTU {
		c.mtu = maxMTU
	}
	if c.cfg.HandshakeTimeout == 0 {
		c.cfg.HandshakeTimeout = 30 * time.Second
	}
	return c
}

// Start begins the handshake: a client sends its ClientHello, a server
// starts the handshake timeout.
func (c *Conn) Start(now time.Time) {
	c.deadline = now.Add(c.cfg.HandshakeTimeout)
	if !c.client || c.state != stateStart {
		return
	}
	_, _ = rand.Read(c.clientRandom[:])
	suites := make([]uint16, len(cipherSuites))
	for i, s := range cipherSuites {
		suites[i] = s.id
	}
	c.hello = &clientHello{
		version:      version12,
		random:       c.clientRandom,
		cipherSuites: suites,
		compression:  []byte{0},
		ext:          extensions{groups: supportedGroups, signatures: supportedSignatures, srtpProfiles: srtpProfiles},
	}
	c.newFlight()
	_ = c.queueHandshake(0, typeClientHello, c.hello.marshal())
	c.state = stateWaitServerHello
	c.sendFlight(now, true)
}

// Established reports whether the handshake completed.
func (c *Conn) Established() bool { return c.state == stateEstablished }

// Err returns the error the Conn failed with, if any.
func (c *Conn) Err() error { return c.err }

// PeerChain returns the certificate chain of the peer once known.
func (c *Conn) PeerChain() [][]byte { return c.peerChain }

// Deadline returns when HandleTimeout must next be called, or the zero time.
func (c *Conn) Deadline() time.Time {
	if c.state == stateEstablished || c.state == stateFailed {
		return time.Time{}
	}
	switch {
	case c.retransmit.IsZero():
		return c.deadline
	case c.deadline.IsZero() || c.retransmit.Before(c.deadline):
		return c.retransmit
	}
	return c.deadline
}

// HandleTimeout sends the last flight again if its retransmission timer
// expired, and fails the handshake past its timeout.
func (c *Conn) HandleTimeout(now time.Time) error {
	if c.err != nil {
		return c.err
	}
	if c.state == stateEstablished {
		return nil
	}
	if !c.deadline.IsZero() && !now.Before(c.deadline) {
		return c.fail(errTimeout)
	}
	if !c.retransmit.IsZero() && !now.Before(c.retransmit) {
		c.interval = min(2*c.interval, maxRetransmit)
		c.sendFlight(now, false)
		c.retransmit = now.Add(c.interval)
	}
	return nil
}

// HandleDatagram processes the records of a received datagram, decrypting
// in place. deliver is called with each application data record; its
// argument is valid until it returns.
func (c *Conn) HandleDatagram(b []byte, now time.Time, deliver func([]byte)) error {
	if c.err != nil {
		return c.err
	}
	c.deliver = deliver
	defer func() { c.deliver = nil }()
	for len(b) > 0 {
		h, err := parseRecordHeader(b)
		if err != nil {
			// Drop the rest of a malformed datagram.
			return nil
		}
		record := b[:recordHeaderSize+h.length]
		b = b[len(record):]
		if err := c.handleRecord(h, record, now); err != nil {
			return c.fail(err)
		}
		if c.err != nil {
			return c.err
		}
		if c.state == stateEstablished && len(c.queuedAppDat) > 0 {
			// Application data that came ahead of the end of the handshake.
			queued := c.queuedAppDat
			c.queuedAppDat = nil
			c.queuedAppDatByte = 0
			if deliver != nil {
				for _, data := range queued {
					deliver(data)
				}
			}
		}
	}
	return nil
}

func (c *Conn) handleRecord(h recordHeader, record []byte, now time.Time) error {
	payload := record[recordHeaderSize:]
	if h.version != version12 && h.version != version10 {
		return nil
	}
	switch h.epoch {
	case 0:
		switch h.typ {
		case contentHandshake:
			return c.handleHandshakeRecord(0, payload, now)
		case contentChangeCipherSpec:
			return c.handleChangeCipherSpec(payload, now)
		case contentAlert:
			if c.readCipher != nil || c.state == stateEstablished {
				// An unprotected alert after keys are in place may be forged.
				return nil
			}
			return c.handleAlert(payload)
		}
		return nil
	case 1:
		if c.readCipher == nil {
			if len(c.queued) < maxQueued && c.queuedBytes+len(record) <= maxQueuedBytes && c.state != stateStart && c.state != stateWaitClientHello {
				c.queued = append(c.queued, bytes.Clone(record))
				c.queuedBytes += len(record)
			}
			return nil
		}
		if !c.replay.fresh(h.seq) {
			return nil
		}
		plain, err := c.readCipher.open(h, payload)
		if err != nil {
			// RFC 6347 section 4.1.2.7: drop records that fail
			// authentication.
			return nil
		}
		c.replay.accept(h.seq)
		c.accepted++
		switch h.typ {
		case contentHandshake:
			return c.handleHandshakeRecord(1, plain, now)
		case contentAlert:
			return c.handleAlert(plain)
		case contentApplicationData:
			if c.state != stateEstablished {
				if len(c.queuedAppDat) < maxQueued && c.queuedAppDatByte+len(plain) <= maxQueuedBytes {
					c.queuedAppDat = append(c.queuedAppDat, bytes.Clone(plain))
					c.queuedAppDatByte += len(plain)
				}
				return nil
			}
			if c.deliver != nil {
				c.deliver(plain)
			}
		}
	}
	return nil
}

func (c *Conn) handleAlert(b []byte) error {
	if len(b) != 2 {
		return nil
	}
	if b[1] == alertCloseNotify {
		c.state = stateFailed
		c.err = ErrClosed
		c.clearHandshakeBuffers()
		return nil
	}
	if b[0] == 2 {
		c.state = stateFailed
		c.err = &AlertError{Description: b[1], Remote: true}
		c.clearHandshakeBuffers()
	}
	return nil
}

func (c *Conn) handleChangeCipherSpec(b []byte, now time.Time) error {
	if c.readCipher != nil || c.state == stateEstablished {
		return nil
	}
	if len(b) != 1 || b[0] != 1 {
		return &AlertError{Description: alertDecodeError}
	}
	// It may come ahead of the messages that bring the keys: the switch
	// then waits for them.
	c.ccsReceived = true
	c.accepted++
	return c.installReadCipher(now)
}

// installReadCipher switches reading to epoch 1 once both the keys and the
// peer's ChangeCipherSpec are there, then processes the records of epoch 1
// that came early.
func (c *Conn) installReadCipher(now time.Time) error {
	if !c.ccsReceived || c.pendingRead == nil || c.readCipher != nil {
		return nil
	}
	c.readCipher = c.pendingRead
	c.readEpoch = 1
	queued := c.queued
	c.queued = nil
	c.queuedBytes = 0
	for _, record := range queued {
		h, err := parseRecordHeader(record)
		if err != nil {
			continue
		}
		if err := c.handleRecord(h, record, now); err != nil {
			return err
		}
		if c.err != nil {
			return nil
		}
	}
	return nil
}

func (c *Conn) handleHandshakeRecord(epoch uint16, b []byte, now time.Time) error {
	for len(b) > 0 {
		h, ok := parseHandshakeHeader(b)
		if !ok {
			if epoch == 0 && c.dropEpoch0Handshake() {
				// Ignore truncated/malformed unauthenticated epoch-0 handshake records.
				return nil
			}
			return &AlertError{Description: alertDecodeError}
		}
		fragment := b[handshakeHeaderSize : handshakeHeaderSize+h.fragmentLength]
		b = b[handshakeHeaderSize+h.fragmentLength:]
		if err := c.handleFragment(epoch, h, fragment, now); err != nil {
			return err
		}
		if c.err != nil {
			return nil
		}
	}
	return nil
}

func (c *Conn) dropEpoch0Handshake() bool {
	return c.state == stateEstablished || (c.readCipher != nil && (c.client || c.verifyLen == -1))
}

func (c *Conn) handleFragment(epoch uint16, h handshakeHeader, fragment []byte, now time.Time) error {
	if epoch == 0 && c.dropEpoch0Handshake() {
		// On established/keyed sessions, never let unauthenticated epoch-0
		// records tear down the connection or mutate reassembly state.
		if h.messageSeq < c.msgSeqRecv {
			c.peerRetransmitted(now)
		}
		return nil
	}
	if c.state == stateWaitClientHello && h.typ == typeClientHello && h.messageSeq < c.msgSeqRecv {
		// A server that sent a HelloVerifyRequest receives the first
		// ClientHello again if the request was lost.
		c.msgSeqRecv = h.messageSeq
	}
	if h.messageSeq < c.msgSeqRecv {
		c.peerRetransmitted(now)
		return nil
	}
	if h.messageSeq >= c.msgSeqRecv+reorderWindow {
		return nil
	}
	var p *partial
	for _, q := range c.partials {
		if q.seq == h.messageSeq {
			p = q
			break
		}
	}
	if p == nil {
		partialBytes := 0
		for _, q := range c.partials {
			partialBytes += q.length
		}
		if partialBytes+h.length > maxPartialBytes {
			return nil
		}
		p = &partial{seq: h.messageSeq, typ: h.typ, epoch: epoch, length: h.length, body: make([]byte, h.length)}
		c.partials = append(c.partials, p)
	} else if p.typ != h.typ || p.length != h.length || p.epoch != epoch {
		return &AlertError{Description: alertDecodeError}
	}
	if !p.add(h.fragmentOffset, h.fragmentOffset+h.fragmentLength) {
		return nil
	}
	copy(p.body[h.fragmentOffset:], fragment)

	for {
		var next *partial
		for i, q := range c.partials {
			if q.seq == c.msgSeqRecv && q.complete() {
				next = q
				c.partials = append(c.partials[:i], c.partials[i+1:]...)
				break
			}
		}
		if next == nil {
			return nil
		}
		c.msgSeqRecv++
		if next.epoch == 0 {
			c.accepted++
		}
		if err := c.handleMessage(next, now); err != nil {
			return err
		}
		if c.err != nil {
			return nil
		}
	}
}

// peerRetransmitted sends the last flight again when the peer repeats a
// flight already processed: it did not receive ours.
func (c *Conn) peerRetransmitted(now time.Time) {
	if len(c.flight) == 0 || now.Sub(c.lastResend) < 100*time.Millisecond {
		return
	}
	c.sendFlight(now, false)
}

// addTranscript appends a handshake message to the transcript as an
// unfragmented message.
func (c *Conn) addTranscript(typ byte, seq uint16, body []byte) error {
	if len(c.transcript)+handshakeHeaderSize+len(body) > maxTranscript {
		return &AlertError{Description: alertDecodeError}
	}
	c.transcript = appendHandshakeHeader(c.transcript, typ, len(body), seq, 0, len(body))
	c.transcript = append(c.transcript, body...)
	return nil
}

func (c *Conn) handleMessage(m *partial, now time.Time) error {
	if m.typ == typeFinished {
		if m.epoch != 1 {
			return &AlertError{Description: alertUnexpectedMessage}
		}
	} else if m.epoch != 0 && c.state != stateEstablished {
		return &AlertError{Description: alertUnexpectedMessage}
	}
	if c.client {
		return c.clientMessage(m, now)
	}
	return c.serverMessage(m, now)
}

func (c *Conn) clientMessage(m *partial, now time.Time) error {
	switch {
	case c.state == stateWaitServerHello && m.typ == typeHelloVerifyRequest:
		if c.helloVerifyCount >= maxHelloVerifyRetries {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		cookie, ok := parseHelloVerifyRequest(m.body)
		if !ok || len(cookie) > 255 {
			return &AlertError{Description: alertDecodeError}
		}
		c.helloVerifyCount++
		// RFC 6347 section 4.2.1: the first ClientHello and the request
		// are left out of the transcript.
		c.transcript = c.transcript[:0]
		c.hello.cookie = bytes.Clone(cookie)
		c.newFlight()
		if err := c.queueHandshake(0, typeClientHello, c.hello.marshal()); err != nil {
			return err
		}
		c.sendFlight(now, true)
		return nil
	case c.state == stateWaitServerHello && m.typ == typeServerHello:
		hello, ok := parseServerHello(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		if hello.version != version12 {
			return &AlertError{Description: alertProtocolVersion}
		}
		if c.suite = suiteByID(hello.cipherSuite); c.suite == nil || hello.compression != 0 {
			return &AlertError{Description: alertIllegalParameter}
		}
		if p := hello.ext.srtpProfiles; len(p) > 1 || len(p) == 1 && !slices.Contains(srtpProfiles, p[0]) {
			// The server takes one of the profiles offered, or none.
			return &AlertError{Description: alertIllegalParameter}
		}
		if len(hello.ext.srtpProfiles) == 1 {
			c.srtpProfile = hello.ext.srtpProfiles[0]
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		c.serverRandom = hello.random
		c.extendedMaster = hello.ext.extendedMasterSecret
		c.state = stateWaitServerHelloDone
		return nil
	case c.state == stateWaitServerHelloDone && m.typ == typeCertificate:
		if c.peerKey != nil || c.premaster != nil || c.certRequested {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		chain, ok := parseCertificate(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		return c.acceptPeerChain(chain)
	case c.state == stateWaitServerHelloDone && m.typ == typeServerKeyExchange:
		if c.peerKey == nil || c.premaster != nil || c.certRequested {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		ske, ok := parseServerKeyExchange(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		signed := make([]byte, 0, 64+len(ske.params))
		signed = append(append(append(signed, c.clientRandom[:]...), c.serverRandom[:]...), ske.params...)
		if verify(c.peerKey, ske.signature, signed, ske.sig) != nil {
			return &AlertError{Description: alertDecryptError}
		}
		curve, ok := curveFor(ske.group)
		if !ok {
			return &AlertError{Description: alertIllegalParameter}
		}
		peer, err := curve.NewPublicKey(ske.public)
		if err != nil {
			return &AlertError{Description: alertIllegalParameter}
		}
		if c.ecdhKey, err = curve.GenerateKey(rand.Reader); err != nil {
			return &AlertError{Description: alertInternalError}
		}
		if c.premaster, err = c.ecdhKey.ECDH(peer); err != nil {
			return &AlertError{Description: alertIllegalParameter}
		}
		return c.addTranscript(m.typ, m.seq, m.body)
	case c.state == stateWaitServerHelloDone && m.typ == typeCertificateRequest:
		if c.premaster == nil || c.certRequested {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		req, ok := parseCertificateRequest(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		c.certRequested = true
		c.requestedSignatures = req.signatures
		return c.addTranscript(m.typ, m.seq, m.body)
	case c.state == stateWaitServerHelloDone && m.typ == typeServerHelloDone:
		if len(m.body) != 0 || c.premaster == nil {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		return c.sendClientFinished(now)
	case c.state == stateWaitServerFinished && m.typ == typeFinished:
		want := verifyData(c.suite, c.master[:], false, c.transcript)
		if !hmac.Equal(want, m.body) {
			return &AlertError{Description: alertDecryptError}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		c.established()
		return nil
	case c.state == stateEstablished:
		// Renegotiation is not supported; a repeated server flight was
		// handled as a retransmission already.
		return nil
	}
	return &AlertError{Description: alertUnexpectedMessage}
}

// sendClientFinished sends the second client flight: the certificate if
// asked for, the key exchange, the certificate verification, the switch to
// epoch 1 and the Finished message.
func (c *Conn) sendClientFinished(now time.Time) error {
	c.newFlight()
	if c.certRequested {
		if err := c.queueHandshake(0, typeCertificate, marshalCertificate(c.cfg.Certificate.Chain)); err != nil {
			return err
		}
	}
	if err := c.queueHandshake(0, typeClientKeyExchange, appendVec8(nil, c.ecdhKey.PublicKey().Bytes())); err != nil {
		return err
	}
	if err := c.deriveKeys(now); err != nil {
		return err
	}
	if c.err != nil {
		return nil
	}
	if c.certRequested {
		scheme, ok := chooseScheme(c.requestedSignatures)
		if !ok {
			return &AlertError{Description: alertHandshakeFailure}
		}
		sig, err := sign(c.cfg.Certificate.Key, scheme, c.transcript)
		if err != nil {
			return &AlertError{Description: alertInternalError}
		}
		if err := c.queueHandshake(0, typeCertificateVerify, digitallySigned{scheme: scheme, sig: sig}.marshal()); err != nil {
			return err
		}
	}
	c.flight = append(c.flight, flightMessage{ccs: true})
	if err := c.queueHandshake(1, typeFinished, verifyData(c.suite, c.master[:], true, c.transcript)); err != nil {
		return err
	}
	c.state = stateWaitServerFinished
	c.sendFlight(now, true)
	return nil
}

func (c *Conn) serverMessage(m *partial, now time.Time) error {
	switch {
	case c.state == stateWaitClientHello && m.typ == typeClientHello:
		return c.handleClientHello(m, now)
	case c.state == stateWaitClientFinished && m.typ == typeCertificate:
		if c.peerKey != nil || c.premaster != nil {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		chain, ok := parseCertificate(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		return c.acceptPeerChain(chain)
	case c.state == stateWaitClientFinished && m.typ == typeClientKeyExchange:
		if c.peerKey == nil {
			// WebRTC requires the client certificate.
			return &AlertError{Description: alertHandshakeFailure}
		}
		if c.premaster != nil {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		r := newReader(m.body)
		public := r.vec8()
		if !r.done() {
			return &AlertError{Description: alertDecodeError}
		}
		peer, err := c.ecdhKey.Curve().NewPublicKey(public)
		if err != nil {
			return &AlertError{Description: alertIllegalParameter}
		}
		if c.premaster, err = c.ecdhKey.ECDH(peer); err != nil {
			return &AlertError{Description: alertIllegalParameter}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		c.verifyLen = len(c.transcript)
		return c.deriveKeys(now)
	case c.state == stateWaitClientFinished && m.typ == typeCertificateVerify:
		if c.premaster == nil || c.peerKey == nil || c.verifyLen < 0 || c.verifyLen > len(c.transcript) {
			return &AlertError{Description: alertUnexpectedMessage}
		}
		d, ok := parseDigitallySigned(m.body)
		if !ok {
			return &AlertError{Description: alertDecodeError}
		}
		if verify(c.peerKey, d.scheme, c.transcript[:c.verifyLen], d.sig) != nil {
			return &AlertError{Description: alertDecryptError}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		c.verifyLen = -1
		return nil
	case c.state == stateWaitClientFinished && m.typ == typeFinished:
		if c.verifyLen != -1 {
			// The certificate was never proven.
			return &AlertError{Description: alertHandshakeFailure}
		}
		want := verifyData(c.suite, c.master[:], true, c.transcript)
		if !hmac.Equal(want, m.body) {
			return &AlertError{Description: alertDecryptError}
		}
		if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
			return err
		}
		c.newFlight()
		c.flight = append(c.flight, flightMessage{ccs: true})
		if err := c.queueHandshake(1, typeFinished, verifyData(c.suite, c.master[:], false, c.transcript)); err != nil {
			return err
		}
		c.sendFlight(now, false)
		c.established()
		return nil
	case c.state == stateEstablished:
		if m.typ == typeClientHello {
			c.sendAlert(1, alertNoRenegotiation)
		}
		return nil
	}
	return &AlertError{Description: alertUnexpectedMessage}
}

// PeerOffers13 reports whether the ClientHello of the peer offered DTLS
// 1.3 beside 1.2, which the handshake speaks.
func (c *Conn) PeerOffers13() bool { return c.peerOffers13 }

func (c *Conn) handleClientHello(m *partial, now time.Time) error {
	hello, ok := parseClientHello(m.body)
	if !ok {
		return &AlertError{Description: alertDecodeError}
	}
	c.peerOffers13 = c.peerOffers13 || hello.ext.offers13
	// DTLS versions count down: anything above 1.2 is older.
	if hello.version > version12 {
		return &AlertError{Description: alertProtocolVersion}
	}
	if c.cfg.HelloVerify {
		cookie := c.cookie(hello)
		if !hmac.Equal(cookie, hello.cookie) {
			// Stateless: nothing of this ClientHello is kept, and the
			// request is not part of any flight.
			var rec []byte
			body := marshalHelloVerifyRequest(cookie)
			rec = appendHandshakeHeader(rec, typeHelloVerifyRequest, len(body), m.seq, 0, len(body))
			rec = append(rec, body...)
			c.writeRecord(0, contentHandshake, rec)
			c.flushDatagram()
			return nil
		}
	}
	for _, id := range hello.cipherSuites {
		if c.suite = suiteByID(id); c.suite != nil {
			break
		}
	}
	if c.suite == nil || !bytes.Contains(hello.compression, []byte{0}) {
		return &AlertError{Description: alertHandshakeFailure}
	}
	group, ok := chooseGroup(hello.ext.groups)
	if !ok {
		return &AlertError{Description: alertHandshakeFailure}
	}
	signatures := hello.ext.signatures
	if len(signatures) == 0 {
		signatures = []uint16{sigECDSAP256SHA256}
	}
	scheme, ok := chooseScheme(signatures)
	if !ok {
		return &AlertError{Description: alertHandshakeFailure}
	}
	curve, _ := curveFor(group)
	var err error
	if c.ecdhKey, err = curve.GenerateKey(rand.Reader); err != nil {
		return &AlertError{Description: alertInternalError}
	}
	c.clientRandom = hello.random
	_, _ = rand.Read(c.serverRandom[:])
	c.extendedMaster = hello.ext.extendedMasterSecret
	if err := c.addTranscript(m.typ, m.seq, m.body); err != nil {
		return err
	}

	renegotiation := hello.ext.renegotiationInfo
	for _, id := range hello.cipherSuites {
		renegotiation = renegotiation || id == scsvRenegotiation
	}
	reply := &serverHello{
		version:     version12,
		random:      c.serverRandom,
		cipherSuite: c.suite.id,
		ext: extensions{
			extendedMasterSecret: c.extendedMaster,
			renegotiationInfo:    renegotiation,
		},
	}
	if len(hello.ext.pointFormats) > 0 {
		reply.ext.pointFormats = []byte{0}
	}
	for _, p := range srtpProfiles {
		if slices.Contains(hello.ext.srtpProfiles, p) {
			reply.ext.srtpProfiles = []uint16{p}
			c.srtpProfile = p
			break
		}
	}
	params := marshalECDHEParams(group, c.ecdhKey.PublicKey().Bytes())
	signed := make([]byte, 0, 64+len(params))
	signed = append(append(append(signed, c.clientRandom[:]...), c.serverRandom[:]...), params...)
	sig, err := sign(c.cfg.Certificate.Key, scheme, signed)
	if err != nil {
		return &AlertError{Description: alertInternalError}
	}

	// The server numbers its messages from the ClientHello it answers.
	c.msgSeqSend = m.seq
	c.newFlight()
	if err := c.queueHandshake(0, typeServerHello, reply.marshal()); err != nil {
		return err
	}
	if err := c.queueHandshake(0, typeCertificate, marshalCertificate(c.cfg.Certificate.Chain)); err != nil {
		return err
	}
	if err := c.queueHandshake(0, typeServerKeyExchange, append(params, digitallySigned{scheme: scheme, sig: sig}.marshal()...)); err != nil {
		return err
	}
	if err := c.queueHandshake(0, typeCertificateRequest, marshalCertificateRequest()); err != nil {
		return err
	}
	if err := c.queueHandshake(0, typeServerHelloDone, nil); err != nil {
		return err
	}
	c.state = stateWaitClientFinished
	c.sendFlight(now, true)
	return nil
}

// cookie computes the HelloVerifyRequest cookie of a ClientHello.
func (c *Conn) cookie(hello *clientHello) []byte {
	mac := hmac.New(sha256.New, c.cookieKey[:])
	mac.Write(hello.random[:])
	mac.Write(hello.sessionID)
	for _, s := range hello.cipherSuites {
		mac.Write(binary.BigEndian.AppendUint16(nil, s))
	}
	mac.Write(hello.compression)
	return mac.Sum(nil)[:20]
}

func (c *Conn) acceptPeerChain(chain [][]byte) error {
	if c.cfg.VerifyPeer == nil || c.cfg.VerifyPeer(chain) != nil {
		return &AlertError{Description: alertBadCertificate}
	}
	key, err := peerPublicKey(chain)
	if err != nil {
		return &AlertError{Description: alertBadCertificate}
	}
	c.peerChain = chain
	c.peerKey = key
	return nil
}

// deriveKeys computes the master secret and the record keys of epoch 1
// after the ClientKeyExchange.
func (c *Conn) deriveKeys(now time.Time) error {
	h := c.suite.hash()
	h.Write(c.transcript)
	c.master = masterSecret(c.suite, c.premaster, h.Sum(nil), c.clientRandom[:], c.serverRandom[:], c.extendedMaster)
	k := expandKeys(c.suite, c.master[:], c.clientRandom[:], c.serverRandom[:])
	writeKey, writeIV, readKey, readIV := k.serverKey, k.serverIV, k.clientKey, k.clientIV
	if c.client {
		writeKey, writeIV, readKey, readIV = k.clientKey, k.clientIV, k.serverKey, k.serverIV
	}
	var err error
	if c.writeCipher, err = newCipherState(writeKey, writeIV); err != nil {
		return &AlertError{Description: alertInternalError}
	}
	if c.pendingRead, err = newCipherState(readKey, readIV); err != nil {
		return &AlertError{Description: alertInternalError}
	}
	return c.installReadCipher(now)
}

func (c *Conn) clearHandshakeBuffers() {
	c.premaster = nil
	c.partials = nil
	c.transcript = nil
	c.hello = nil
	c.queued = nil
	c.queuedBytes = 0
	c.queuedAppDat = nil
	c.queuedAppDatByte = 0
}

func (c *Conn) established() {
	c.state = stateEstablished
	c.retransmit = time.Time{}
	c.deadline = time.Time{}
	queuedAppDat := c.queuedAppDat
	queuedAppDatByte := c.queuedAppDatByte
	c.clearHandshakeBuffers()
	c.queuedAppDat = queuedAppDat
	c.queuedAppDatByte = queuedAppDatByte
	if c.client {
		// The server sent the last flight: nothing of ours is resent.
		c.flight = nil
	}
}

func (c *Conn) newFlight() {
	c.flight = c.flight[:0]
}

func (c *Conn) queueHandshake(epoch uint16, typ byte, body []byte) error {
	seq := c.msgSeqSend
	c.msgSeqSend++
	c.flight = append(c.flight, flightMessage{epoch: epoch, typ: typ, seq: seq, body: body})
	return c.addTranscript(typ, seq, body)
}

// sendFlight sends the last flight, fragmenting messages to the MTU, with
// fresh record sequence numbers. A new flight restarts the retransmission
// timer when it expects an answer.
func (c *Conn) sendFlight(now time.Time, first bool) {
	for _, m := range c.flight {
		if m.ccs {
			c.writeRecord(0, contentChangeCipherSpec, []byte{1})
			continue
		}
		room := c.mtu - recordHeaderSize - handshakeHeaderSize
		if m.epoch == 1 {
			room -= sealOverhead
		}
		for off := 0; ; {
			n := min(room, len(m.body)-off)
			payload := appendHandshakeHeader(make([]byte, 0, handshakeHeaderSize+n), m.typ, len(m.body), m.seq, off, n)
			payload = append(payload, m.body[off:off+n]...)
			c.writeRecord(m.epoch, contentHandshake, payload)
			if off += n; off >= len(m.body) {
				break
			}
		}
	}
	c.flushDatagram()
	c.lastResend = now
	if first {
		c.interval = initialRetransmit
		if c.state == stateEstablished {
			c.retransmit = time.Time{}
		} else {
			c.retransmit = now.Add(c.interval)
		}
	}
}

// writeRecord appends a record to the datagram being built, sending the
// datagram first if the record does not fit.
func (c *Conn) writeRecord(epoch uint16, typ byte, payload []byte) {
	size := recordHeaderSize + len(payload)
	if epoch == 1 {
		size += sealOverhead
	}
	if len(c.out) > 0 && len(c.out)+size > c.mtu {
		c.flushDatagram()
	}
	seq := c.writeSeq[epoch]
	c.writeSeq[epoch]++
	if epoch == 0 {
		c.out = appendRecordHeader(c.out, typ, 0, seq, len(payload))
		c.out = append(c.out, payload...)
		return
	}
	c.out = c.writeCipher.seal(c.out, typ, 1, seq, payload)
}

func (c *Conn) flushDatagram() {
	if len(c.out) == 0 {
		return
	}
	c.send(c.out)
	c.out = c.out[:0]
}

// Write sends data as an application data record in a datagram of its own.
func (c *Conn) Write(data []byte) error {
	if c.err != nil {
		return c.err
	}
	if c.state != stateEstablished {
		return errors.New("dtls: handshake not complete")
	}
	if c.writeSeq[1] >= maxSequence {
		return c.fail(errors.New("dtls: sequence numbers exhausted"))
	}
	if len(data) > maxPlaintextLen {
		return errRecordTooLong
	}
	c.writeRecord(1, contentApplicationData, data)
	c.flushDatagram()
	return nil
}

// Overhead returns how many bytes a record adds to the data it carries.
func Overhead() int { return recordHeaderSize + sealOverhead }

// Close sends a close_notify alert and closes the Conn.
func (c *Conn) Close() {
	if c.err != nil {
		return
	}
	c.sendAlert(1, alertCloseNotify)
	c.state = stateFailed
	c.err = ErrClosed
	c.clearHandshakeBuffers()
}

func (c *Conn) sendAlert(level, description byte) {
	epoch := uint16(0)
	if c.writeCipher != nil && c.state == stateEstablished {
		epoch = 1
	}
	c.writeRecord(epoch, contentAlert, []byte{level, description})
	c.flushDatagram()
}

// fail records err as the error of the Conn, sending a fatal alert for
// errors it raised itself.
func (c *Conn) fail(err error) error {
	if c.err != nil {
		return c.err
	}
	var alert *AlertError
	if errors.As(err, &alert) && !alert.Remote {
		c.sendAlert(2, alert.Description)
	}
	c.state = stateFailed
	c.err = err
	c.clearHandshakeBuffers()
	return err
}

func chooseGroup(offered []uint16) (uint16, bool) {
	if len(offered) == 0 {
		return groupP256, true
	}
	for _, g := range supportedGroups {
		for _, o := range offered {
			if o == g {
				return g, true
			}
		}
	}
	return 0, false
}

func curveFor(group uint16) (ecdh.Curve, bool) {
	switch group {
	case groupX25519:
		return ecdh.X25519(), true
	case groupP256:
		return ecdh.P256(), true
	case groupP384:
		return ecdh.P384(), true
	}
	return nil, false
}
