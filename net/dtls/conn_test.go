package dtls

import (
	"bytes"
	"crypto/ecdh"
	crand "crypto/rand"
	"errors"
	"math/rand/v2"
	"testing"
	"time"
)

// network carries datagrams between two Conns on a virtual clock, losing,
// duplicating and reordering them as its knobs say.
type network struct {
	t       *testing.T
	now     time.Time
	rng     *rand.Rand
	loss    float64
	dup     float64
	shuffle bool
	ends    [2]*end
}

type end struct {
	conn     *Conn
	inbox    [][]byte
	received [][]byte
	err      error
}

func newNetwork(t *testing.T, seed uint64, client, server Config) *network {
	n := &network{t: t, now: time.Unix(1_700_000_000, 0), rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	n.ends[0] = &end{}
	n.ends[1] = &end{}
	n.ends[0].conn = Client(client, func(b []byte) { n.carry(1, b) })
	n.ends[1].conn = Server(server, func(b []byte) { n.carry(0, b) })
	return n
}

func (n *network) carry(to int, b []byte) {
	if n.rng.Float64() < n.loss {
		return
	}
	copies := 1
	if n.rng.Float64() < n.dup {
		copies = 2
	}
	for range copies {
		n.ends[to].inbox = append(n.ends[to].inbox, bytes.Clone(b))
	}
}

// run delivers datagrams and fires timers until both ends are established
// or failed, or until the virtual deadline.
func (n *network) run(limit time.Duration, done func() bool) {
	end := n.now.Add(limit)
	for n.now.Before(end) && !done() {
		moved := false
		for i, e := range n.ends {
			inbox := e.inbox
			e.inbox = nil
			if n.shuffle {
				n.rng.Shuffle(len(inbox), func(a, b int) { inbox[a], inbox[b] = inbox[b], inbox[a] })
			}
			for _, b := range inbox {
				moved = true
				if err := e.conn.HandleDatagram(b, n.now, func(p []byte) {
					e.received = append(e.received, bytes.Clone(p))
				}); err != nil && e.err == nil {
					e.err = err
				}
			}
			_ = i
		}
		if moved {
			n.now = n.now.Add(5 * time.Millisecond)
			continue
		}
		// Nothing in flight: jump to the earliest timer.
		next := time.Time{}
		for _, e := range n.ends {
			if d := e.conn.Deadline(); !d.IsZero() && (next.IsZero() || d.Before(next)) {
				next = d
			}
		}
		if next.IsZero() {
			return
		}
		if next.After(n.now) {
			n.now = next
		}
		for _, e := range n.ends {
			if d := e.conn.Deadline(); !d.IsZero() && !n.now.Before(d) {
				if err := e.conn.HandleTimeout(n.now); err != nil && e.err == nil {
					e.err = err
				}
			}
		}
	}
}

func (n *network) established() bool {
	return n.ends[0].conn.Established() && n.ends[1].conn.Established()
}

// pairConfigs returns configurations whose peers accept each other's
// certificate by fingerprint, as the signaling of WebRTC arranges.
func pairConfigs(t *testing.T) (Config, Config) {
	t.Helper()
	clientCert, err := GenerateCertificate()
	if err != nil {
		t.Fatal(err)
	}
	serverCert, err := GenerateCertificate()
	if err != nil {
		t.Fatal(err)
	}
	expect := func(fp string) func([][]byte) error {
		return func(chain [][]byte) error {
			if len(chain) == 0 || !MatchFingerprint(chain[0], "sha-256", fp) {
				return errors.New("fingerprint mismatch")
			}
			return nil
		}
	}
	client := Config{Certificate: clientCert, VerifyPeer: expect(Fingerprint(serverCert.Chain[0]))}
	server := Config{Certificate: serverCert, VerifyPeer: expect(Fingerprint(clientCert.Chain[0]))}
	return client, server
}

func (n *network) start() {
	n.ends[1].conn.Start(n.now)
	n.ends[0].conn.Start(n.now)
}

func (n *network) exchange(t *testing.T) {
	t.Helper()
	if err := n.ends[0].conn.Write([]byte("from client")); err != nil {
		t.Fatal(err)
	}
	if err := n.ends[1].conn.Write([]byte("from server")); err != nil {
		t.Fatal(err)
	}
	n.run(time.Second, func() bool { return len(n.ends[0].received) > 0 && len(n.ends[1].received) > 0 })
	if len(n.ends[1].received) != 1 || string(n.ends[1].received[0]) != "from client" {
		t.Fatalf("server received %q", n.ends[1].received)
	}
	if len(n.ends[0].received) != 1 || string(n.ends[0].received[0]) != "from server" {
		t.Fatalf("client received %q", n.ends[0].received)
	}
}

func TestHandshake(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 1, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatalf("not established: client %v, server %v", n.ends[0].err, n.ends[1].err)
	}
	n.exchange(t)
}

func TestHandshakeHelloVerify(t *testing.T) {
	client, server := pairConfigs(t)
	server.HelloVerify = true
	n := newNetwork(t, 2, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatalf("not established: client %v, server %v", n.ends[0].err, n.ends[1].err)
	}
	n.exchange(t)
}

func TestHandshakeFragmented(t *testing.T) {
	client, server := pairConfigs(t)
	client.MTU, server.MTU = 120, 150
	n := newNetwork(t, 3, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatalf("not established: client %v, server %v", n.ends[0].err, n.ends[1].err)
	}
	n.exchange(t)
}

func TestHandshakeLossyNetwork(t *testing.T) {
	for seed := range uint64(40) {
		client, server := pairConfigs(t)
		client.MTU, server.MTU = 300, 300
		server.HelloVerify = seed%2 == 0
		n := newNetwork(t, seed, client, server)
		n.loss, n.dup, n.shuffle = 0.25, 0.2, true
		n.start()
		n.run(10*time.Minute, func() bool {
			return n.established() || n.ends[0].err != nil || n.ends[1].err != nil
		})
		if !n.established() {
			t.Fatalf("seed %d: not established: client %v, server %v", seed, n.ends[0].err, n.ends[1].err)
		}
		// The server may still be waiting to learn that its last flight
		// arrived; data from the client confirms it.
		n.loss = 0
		n.exchange(t)
	}
}

func TestHandshakeRejectsWrongFingerprint(t *testing.T) {
	client, server := pairConfigs(t)
	other, _ := pairConfigs(t)
	server.VerifyPeer = other.VerifyPeer
	n := newNetwork(t, 4, client, server)
	n.start()
	n.run(time.Minute, func() bool { return n.ends[0].err != nil && n.ends[1].err != nil })
	if n.established() {
		t.Fatal("established with a certificate the server does not expect")
	}
	var alert *AlertError
	if !errors.As(n.ends[1].err, &alert) || alert.Description != alertBadCertificate {
		t.Fatalf("server error %v", n.ends[1].err)
	}
	if !errors.As(n.ends[0].err, &alert) || !alert.Remote {
		t.Fatalf("client error %v", n.ends[0].err)
	}
}

func TestHandshakeTimesOut(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 5, client, server)
	n.loss = 1
	n.start()
	n.run(time.Hour, func() bool { return n.ends[0].err != nil })
	if !errors.Is(n.ends[0].err, errTimeout) {
		t.Fatalf("client error %v, want a timeout", n.ends[0].err)
	}
}

func TestReplayedRecordDeliveredOnce(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 6, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatal("not established")
	}
	n.dup = 1
	n.exchange(t)
}

func TestCloseNotify(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 7, client, server)
	n.start()
	n.run(time.Minute, n.established)
	n.ends[0].conn.Close()
	n.run(time.Second, func() bool { return n.ends[1].err != nil })
	if !errors.Is(n.ends[1].err, ErrClosed) {
		t.Fatalf("server error %v, want ErrClosed", n.ends[1].err)
	}
	if err := n.ends[0].conn.Write([]byte("late")); !errors.Is(err, ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
}

func TestReplayWindow(t *testing.T) {
	var w replayWindow
	for _, seq := range []uint64{5, 3, 66, 7, 6} {
		if !w.fresh(seq) {
			t.Fatalf("%d rejected", seq)
		}
		w.accept(seq)
	}
	for _, seq := range []uint64{5, 66, 3, 6, 2} {
		if w.fresh(seq) {
			t.Fatalf("%d accepted twice or too old", seq)
		}
	}
	if !w.fresh(65) || !w.fresh(67) || !w.fresh(4) {
		t.Fatal("fresh sequence numbers rejected")
	}
}

func FuzzHandleDatagram(f *testing.F) {
	f.Add([]byte{22, 0xfe, 0xfd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	clientCert, _ := GenerateCertificate()
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, client := range []bool{false, true} {
			cfg := Config{Certificate: clientCert, VerifyPeer: func([][]byte) error { return nil }}
			var c *Conn
			if client {
				c = Client(cfg, func([]byte) {})
			} else {
				c = Server(cfg, func([]byte) {})
			}
			now := time.Unix(1, 0)
			c.Start(now)
			_ = c.HandleDatagram(bytes.Clone(b), now, func([]byte) {})
		}
	})
}

// TestHandshakeSettlesSRTPProfile negotiates use_srtp: WebRTC peers fail
// a handshake without a profile even when no SRTP runs.
func TestHandshakeSettlesSRTPProfile(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 9, client, server)
	n.start()
	n.run(time.Minute, n.established)
	c, s := n.ends[0].conn, n.ends[1].conn
	if c.srtpProfile != srtpAEADAES128GCM || s.srtpProfile != srtpAEADAES128GCM {
		t.Fatalf("profiles %#x and %#x", c.srtpProfile, s.srtpProfile)
	}
}

func TestEstablishedIgnoresEpoch0BadRecordsAndDoubleCertVerify(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 10, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatal("not established")
	}
	srv := n.ends[1].conn
	// Bad epoch-0 ChangeCipherSpec (wrong length/value).
	badCCS := appendRecordHeader(nil, contentChangeCipherSpec, 0, 99, 2)
	badCCS = append(badCCS, 0x00, 0x02)
	if err := srv.HandleDatagram(badCCS, n.now, func([]byte) {}); err != nil {
		t.Fatalf("bad epoch-0 CCS tore down established session: %v", err)
	}
	// Truncated epoch-0 Handshake record.
	truncHS := appendRecordHeader(nil, contentHandshake, 0, 100, 3)
	truncHS = append(truncHS, typeClientHello, 0, 1)
	if err := srv.HandleDatagram(truncHS, n.now, func([]byte) {}); err != nil {
		t.Fatalf("truncated epoch-0 handshake tore down established session: %v", err)
	}
	if !srv.Established() || srv.Err() != nil {
		t.Fatalf("established session corrupted: state=%v err=%v", srv.state, srv.err)
	}
	n.exchange(t)

	// Mismatched epoch on existing partial fragment returns alertDecodeError.
	c2 := Server(server, func([]byte) {})
	c2.partials = append(c2.partials, &partial{seq: 0, typ: typeClientHello, epoch: 0, length: 10, body: make([]byte, 10)})
	err := c2.handleFragment(1, handshakeHeader{typ: typeClientHello, length: 10, messageSeq: 0, fragmentLength: 1}, []byte{0}, n.now)
	var ae *AlertError
	if !errors.As(err, &ae) || ae.Description != alertDecodeError {
		t.Fatalf("mismatched epoch fragment err = %v, want alertDecodeError", err)
	}

	// Double CertificateVerify does not panic with c.transcript[:-1].
	c3 := Server(server, func([]byte) {})
	c3.state = stateWaitClientFinished
	c3.premaster = []byte{1}
	c3.peerKey = struct{}{}
	c3.verifyLen = -1
	err = c3.serverMessage(&partial{typ: typeCertificateVerify, body: []byte{0}}, n.now)
	if !errors.As(err, &ae) || ae.Description != alertUnexpectedMessage {
		t.Fatalf("double CertificateVerify err = %v, want alertUnexpectedMessage", err)
	}
}

func TestReorderedCCSAheadOfCertificateVerify(t *testing.T) {
	_, server := pairConfigs(t)
	srv := Server(server, func([]byte) {})
	srv.state = stateWaitClientFinished
	srv.readCipher = &cipherState{}
	srv.verifyLen = 12
	if srv.dropEpoch0Handshake() {
		t.Fatal("server dropped epoch-0 handshake before CertificateVerify with readCipher set")
	}
	srv.verifyLen = -1
	if !srv.dropEpoch0Handshake() {
		t.Fatal("server kept accepting epoch-0 handshake after CertificateVerify with readCipher set")
	}
}

func TestDuplicateAndOutOfOrderHandshakeMessages(t *testing.T) {
	client, server := pairConfigs(t)
	now := time.Unix(1_700_000_000, 0)
	check := func(name string, fn func() error) {
		t.Helper()
		err := fn()
		var ae *AlertError
		if !errors.As(err, &ae) || ae.Description != alertUnexpectedMessage {
			t.Fatalf("%s: err = %v, want alertUnexpectedMessage", name, err)
		}
	}

	check("client duplicate Certificate (peerKey set)", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.peerKey = struct{}{}
		return c.clientMessage(&partial{typ: typeCertificate}, now)
	})
	check("client Certificate after premaster", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.premaster = []byte{1}
		return c.clientMessage(&partial{typ: typeCertificate}, now)
	})
	check("client Certificate after certRequested", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.certRequested = true
		return c.clientMessage(&partial{typ: typeCertificate}, now)
	})
	check("client SKE without peerKey", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		return c.clientMessage(&partial{typ: typeServerKeyExchange}, now)
	})
	check("client duplicate SKE (premaster set)", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.peerKey = struct{}{}
		c.premaster = []byte{1}
		return c.clientMessage(&partial{typ: typeServerKeyExchange}, now)
	})
	check("client SKE after certRequested", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.peerKey = struct{}{}
		c.certRequested = true
		return c.clientMessage(&partial{typ: typeServerKeyExchange}, now)
	})
	check("client CertificateRequest before premaster", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		return c.clientMessage(&partial{typ: typeCertificateRequest}, now)
	})
	check("client duplicate CertificateRequest", func() error {
		c := Client(client, func([]byte) {})
		c.state = stateWaitServerHelloDone
		c.premaster = []byte{1}
		c.certRequested = true
		return c.clientMessage(&partial{typ: typeCertificateRequest}, now)
	})
	check("server duplicate Certificate (peerKey set)", func() error {
		s := Server(server, func([]byte) {})
		s.state = stateWaitClientFinished
		s.peerKey = struct{}{}
		return s.serverMessage(&partial{typ: typeCertificate}, now)
	})
	check("server Certificate after premaster", func() error {
		s := Server(server, func([]byte) {})
		s.state = stateWaitClientFinished
		s.premaster = []byte{1}
		return s.serverMessage(&partial{typ: typeCertificate}, now)
	})
	check("server duplicate ClientKeyExchange", func() error {
		s := Server(server, func([]byte) {})
		s.state = stateWaitClientFinished
		s.peerKey = struct{}{}
		s.premaster = []byte{1}
		return s.serverMessage(&partial{typ: typeClientKeyExchange}, now)
	})
}

func TestTranscriptCapAndHelloVerifyLimit(t *testing.T) {
	client, _ := pairConfigs(t)
	now := time.Unix(1_700_000_000, 0)

	c := Client(client, func([]byte) {})
	err := c.addTranscript(typeCertificate, 1, make([]byte, maxTranscript))
	var ae *AlertError
	if !errors.As(err, &ae) || ae.Description != alertDecodeError {
		t.Fatalf("oversized transcript err = %v, want alertDecodeError", err)
	}
	if len(c.transcript) != 0 {
		t.Fatalf("transcript grew to %d bytes after rejection", len(c.transcript))
	}

	c2 := Client(client, func([]byte) {})
	c2.Start(now)
	hvr := marshalHelloVerifyRequest([]byte("cookie"))
	for i := range maxHelloVerifyRetries {
		if err := c2.clientMessage(&partial{typ: typeHelloVerifyRequest, body: hvr}, now); err != nil {
			t.Fatalf("HVR retry %d failed unexpectedly: %v", i, err)
		}
	}
	err = c2.clientMessage(&partial{typ: typeHelloVerifyRequest, body: hvr}, now)
	if !errors.As(err, &ae) || ae.Description != alertUnexpectedMessage {
		t.Fatalf("HVR past limit err = %v, want alertUnexpectedMessage", err)
	}
}

func TestEstablishedAndFailClearHandshakeBuffers(t *testing.T) {
	client, server := pairConfigs(t)
	n := newNetwork(t, 11, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatal("not established")
	}
	for name, c := range map[string]*Conn{"client": n.ends[0].conn, "server": n.ends[1].conn} {
		if c.transcript != nil || c.hello != nil || c.queued != nil {
			t.Fatalf("%s retained handshake buffers after established(): transcript=%v hello=%v queued=%v",
				name, c.transcript != nil, c.hello != nil, c.queued != nil)
		}
	}

	f := Client(client, func([]byte) {})
	f.transcript = []byte{1, 2, 3}
	f.hello = &clientHello{}
	f.queued = [][]byte{{1}}
	f.partials = []*partial{{}}
	f.premaster = []byte{4}
	_ = f.fail(&AlertError{Description: alertDecodeError, Remote: true})
	if f.transcript != nil || f.hello != nil || f.queued != nil || f.partials != nil || f.premaster != nil {
		t.Fatal("fail() retained handshake buffers")
	}
}

func TestInstallReadCipherStopsAfterCloseNotify(t *testing.T) {
	client, _ := pairConfigs(t)
	now := time.Unix(1_700_000_000, 0)
	key := make([]byte, 16)
	iv := make([]byte, 4)
	writer, err := newCipherState(key, iv)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := newCipherState(key, iv)
	if err != nil {
		t.Fatal(err)
	}

	c := Client(client, func([]byte) {})
	c.state = stateEstablished
	c.ccsReceived = true
	c.pendingRead = reader
	var delivered [][]byte
	c.deliver = func(b []byte) { delivered = append(delivered, bytes.Clone(b)) }
	closeRec := writer.seal(nil, contentAlert, 1, 1, []byte{1, alertCloseNotify})
	appRec := writer.seal(nil, contentApplicationData, 1, 2, []byte("must-not-deliver"))
	c.queued = [][]byte{closeRec, appRec}

	if err := c.installReadCipher(now); err != nil {
		t.Fatalf("installReadCipher err = %v", err)
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Fatalf("conn err = %v, want ErrClosed", c.Err())
	}
	if len(delivered) != 0 {
		t.Fatalf("delivered %q after queued close_notify", delivered)
	}
}

func TestHandleHandshakeRecordStopsAfterAlertInMultiFragmentRecord(t *testing.T) {
	_, server := pairConfigs(t)
	now := time.Unix(1_700_000_000, 0)

	curve := ecdh.P256()
	srvKey, err := curve.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cliKey, err := curve.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := Server(server, func([]byte) {})
	srv.state = stateWaitClientFinished
	srv.suite = suiteByID(suiteECDHEECDSAAES128GCMSHA256)
	srv.ecdhKey = srvKey
	srv.peerKey = srv.cfg.Certificate.Key.Public()
	srv.clientRandom = [32]byte{1}
	srv.serverRandom = [32]byte{2}
	srv.msgSeqRecv = 0
	srv.ccsReceived = true

	// Precompute the exact read key the server will derive after ClientKeyExchange.
	ckeBody := appendVec8(nil, cliKey.PublicKey().Bytes())
	premaster, err := srv.ecdhKey.ECDH(cliKey.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	tr := appendHandshakeHeader(nil, typeClientKeyExchange, len(ckeBody), 0, 0, len(ckeBody))
	tr = append(tr, ckeBody...)
	h := srv.suite.hash()
	h.Write(tr)
	master := masterSecret(srv.suite, premaster, h.Sum(nil), srv.clientRandom[:], srv.serverRandom[:], false)
	keys := expandKeys(srv.suite, master[:], srv.clientRandom[:], srv.serverRandom[:])
	writer, err := newCipherState(keys.clientKey, keys.clientIV)
	if err != nil {
		t.Fatal(err)
	}
	closeRec := writer.seal(nil, contentAlert, 1, 1, []byte{1, alertCloseNotify})
	srv.queued = [][]byte{closeRec}

	// Single epoch-0 handshake record containing ClientKeyExchange followed by truncated garbage.
	payload := appendHandshakeHeader(nil, typeClientKeyExchange, len(ckeBody), 0, 0, len(ckeBody))
	payload = append(payload, ckeBody...)
	payload = append(payload, typeFinished, 0) // truncated header that would yield alertDecodeError

	if err := srv.handleHandshakeRecord(0, payload, now); err != nil {
		t.Fatalf("handleHandshakeRecord err = %v, want nil after queued close_notify", err)
	}
	if !errors.Is(srv.Err(), ErrClosed) {
		t.Fatalf("srv err = %v, want ErrClosed", srv.Err())
	}
}

func TestSendClientFinishedStopsAfterQueuedAlert(t *testing.T) {
	client, _ := pairConfigs(t)
	now := time.Unix(1_700_000_000, 0)
	c := Client(client, func([]byte) {})
	c.suite = suiteByID(suiteECDHEECDSAAES128GCMSHA256)
	curve := ecdh.P256()
	var err error
	if c.ecdhKey, err = curve.GenerateKey(crand.Reader); err != nil {
		t.Fatal(err)
	}
	srvKey, err := curve.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if c.premaster, err = c.ecdhKey.ECDH(srvKey.PublicKey()); err != nil {
		t.Fatal(err)
	}
	c.clientRandom = [32]byte{3}
	c.serverRandom = [32]byte{4}
	c.certRequested = true
	// No compatible signature scheme: would return alertHandshakeFailure if sendClientFinished continued.
	c.requestedSignatures = []uint16{0xffff}
	c.ccsReceived = true

	// Compute the transcript sendClientFinished will have when it calls deriveKeys.
	certBody := marshalCertificate(c.cfg.Certificate.Chain)
	ckeBody := appendVec8(nil, c.ecdhKey.PublicKey().Bytes())
	tr := appendHandshakeHeader(nil, typeCertificate, len(certBody), 0, 0, len(certBody))
	tr = append(tr, certBody...)
	tr = appendHandshakeHeader(tr, typeClientKeyExchange, len(ckeBody), 1, 0, len(ckeBody))
	tr = append(tr, ckeBody...)
	h := c.suite.hash()
	h.Write(tr)
	master := masterSecret(c.suite, c.premaster, h.Sum(nil), c.clientRandom[:], c.serverRandom[:], false)
	keys := expandKeys(c.suite, master[:], c.clientRandom[:], c.serverRandom[:])
	writer, err := newCipherState(keys.serverKey, keys.serverIV)
	if err != nil {
		t.Fatal(err)
	}
	c.queued = [][]byte{writer.seal(nil, contentAlert, 1, 1, []byte{1, alertCloseNotify})}

	if err := c.sendClientFinished(now); err != nil {
		t.Fatalf("sendClientFinished err = %v, want nil after queued close_notify", err)
	}
	if !errors.Is(c.Err(), ErrClosed) || c.state != stateFailed {
		t.Fatalf("state=%v err=%v, want stateFailed/ErrClosed", c.state, c.Err())
	}
}

func TestCloseAndAlertClearQueuedAppData(t *testing.T) {
	client, _ := pairConfigs(t)
	c := Client(client, func([]byte) {})
	c.queuedAppDat = [][]byte{[]byte("secret")}
	c.Close()
	if c.queuedAppDat != nil {
		t.Fatal("Close() retained queuedAppDat")
	}

	c2 := Client(client, func([]byte) {})
	c2.queuedAppDat = [][]byte{[]byte("secret")}
	if err := c2.handleAlert([]byte{1, alertCloseNotify}); err != nil {
		t.Fatal(err)
	}
	if c2.queuedAppDat != nil {
		t.Fatal("handleAlert() retained queuedAppDat")
	}

	// established() still preserves early queuedAppDat for HandleDatagram to deliver.
	c3 := Client(client, func([]byte) {})
	c3.queuedAppDat = [][]byte{[]byte("early")}
	c3.established()
	if len(c3.queuedAppDat) != 1 || string(c3.queuedAppDat[0]) != "early" {
		t.Fatalf("established() dropped queuedAppDat: %q", c3.queuedAppDat)
	}
}

func TestRecordLengthLimits(t *testing.T) {
	tooLongEpoch0 := appendRecordHeader(nil, contentHandshake, 0, 1, maxPlaintextLen+1)
	if _, err := parseRecordHeader(tooLongEpoch0); !errors.Is(err, errRecordTooLong) {
		t.Fatalf("epoch-0 len %d: err = %v, want errRecordTooLong", maxPlaintextLen+1, err)
	}
	tooLongEpoch1 := appendRecordHeader(nil, contentApplicationData, 1, 1, maxCiphertextLen+1)
	if _, err := parseRecordHeader(tooLongEpoch1); !errors.Is(err, errRecordTooLong) {
		t.Fatalf("epoch-1 len %d: err = %v, want errRecordTooLong", maxCiphertextLen+1, err)
	}
	okEpoch1 := appendRecordHeader(nil, contentApplicationData, 1, 1, maxCiphertextLen)
	okEpoch1 = append(okEpoch1, make([]byte, maxCiphertextLen)...)
	if h, err := parseRecordHeader(okEpoch1); err != nil || h.length != maxCiphertextLen {
		t.Fatalf("epoch-1 max len: h=%+v err=%v", h, err)
	}

	client, server := pairConfigs(t)
	n := newNetwork(t, 12, client, server)
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatal("not established")
	}
	if err := n.ends[0].conn.Write(make([]byte, maxPlaintextLen+1)); !errors.Is(err, errRecordTooLong) {
		t.Fatalf("Write len %d: err = %v, want errRecordTooLong", maxPlaintextLen+1, err)
	}
}

func TestPartialFragmentRangeCapAndMinMTU(t *testing.T) {
	p := &partial{length: 1000}
	for i := range maxFragmentRanges {
		if !p.add(i*4, i*4+2) {
			t.Fatalf("disjoint range %d rejected early", i)
		}
	}
	if p.add(maxFragmentRanges*4, maxFragmentRanges*4+2) {
		t.Fatal("disjoint range past maxFragmentRanges was accepted")
	}
	if len(p.have)/2 != maxFragmentRanges {
		t.Fatalf("range count = %d, want %d", len(p.have)/2, maxFragmentRanges)
	}
	// A fragment that bridges/merges existing ranges is still accepted.
	if !p.add(2, 4) {
		t.Fatal("merging fragment rejected at maxFragmentRanges")
	}
	if len(p.have)/2 != maxFragmentRanges-1 {
		t.Fatalf("range count after merge = %d, want %d", len(p.have)/2, maxFragmentRanges-1)
	}

	// Tiny MTU is floored to minMTU so sendFlight never loops infinitely or panics.
	client, server := pairConfigs(t)
	client.MTU, server.MTU = 10, 10
	n := newNetwork(t, 99, client, server)
	if n.ends[0].conn.mtu != minMTU || n.ends[1].conn.mtu != minMTU {
		t.Fatalf("MTU = (%d, %d), want (%d, %d)", n.ends[0].conn.mtu, n.ends[1].conn.mtu, minMTU, minMTU)
	}
	n.start()
	n.run(time.Minute, n.established)
	if !n.established() {
		t.Fatalf("handshake with tiny configured MTU failed: client=%v server=%v", n.ends[0].err, n.ends[1].err)
	}
}

func TestMaxMTUAndMemoryCaps(t *testing.T) {
	_, server := pairConfigs(t)
	server.MTU = 100000
	s := Server(server, func([]byte) {})
	if s.mtu != maxMTU {
		t.Fatalf("MTU = %d, want clamped %d", s.mtu, maxMTU)
	}
	// Epoch-1 records before ClientHello must not be queued.
	rec := appendRecordHeader(nil, contentApplicationData, 1, 1, 64)
	rec = append(rec, make([]byte, 64)...)
	if err := s.HandleDatagram(rec, time.Unix(1, 0), func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	if len(s.queued) != 0 {
		t.Fatalf("queued %d epoch-1 records in stateWaitClientHello", len(s.queued))
	}
	// Even in stateWaitClientFinished, total queued bytes are capped at maxQueuedBytes.
	s.state = stateWaitClientFinished
	big := appendRecordHeader(nil, contentApplicationData, 1, 1, maxPlaintextLen)
	big = append(big, make([]byte, maxPlaintextLen)...)
	for i := range 10 {
		copy(big[5:], []byte{0, 0, 0, 0, 0, byte(i + 1)})
		_ = s.HandleDatagram(big, time.Unix(1, 0), func([]byte) {})
	}
	if s.queuedBytes > maxQueuedBytes {
		t.Fatalf("queuedBytes = %d > %d", s.queuedBytes, maxQueuedBytes)
	}
	// Partial handshake message allocation is capped at maxPartialBytes.
	for i := range reorderWindow {
		h := handshakeHeader{typ: typeClientHello, length: maxHandshakeMessage, messageSeq: uint16(i), fragmentOffset: 0, fragmentLength: 1}
		_ = s.handleFragment(0, h, []byte{0}, time.Unix(1, 0))
	}
	total := 0
	for _, p := range s.partials {
		total += p.length
	}
	if total > maxPartialBytes {
		t.Fatalf("partial bytes = %d > %d", total, maxPartialBytes)
	}
}
