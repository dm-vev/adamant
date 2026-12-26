package client

import (
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/net/bedrock"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/codec"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/wire"
)

type pipeMessageConn struct {
	in   chan []byte
	out  chan []byte
	done chan struct{}
	once *sync.Once
}

func newPipeMessageConn() (clientSide, serverSide *pipeMessageConn) {
	a, b := make(chan []byte, 16), make(chan []byte, 16)
	done := make(chan struct{})
	once := new(sync.Once)
	return &pipeMessageConn{in: a, out: b, done: done, once: once}, &pipeMessageConn{in: b, out: a, done: done, once: once}
}

func (p *pipeMessageConn) ReadMessage() ([]byte, error) {
	select {
	case msg := <-p.in:
		return msg, nil
	case <-p.done:
		return nil, io.EOF
	}
}

func (p *pipeMessageConn) Send(msg []byte) error {
	cp := append([]byte(nil), msg...)
	select {
	case p.out <- cp:
		return nil
	case <-p.done:
		return io.ErrClosedPipe
	}
}

func (p *pipeMessageConn) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

func TestJoinResourcePackResponsesAndShieldPropagation(t *testing.T) {
	origState := shieldIDState
	origHooks := make(map[int32]func(int32), len(codec.All()))
	gotIDs := make(map[int32]int32, len(codec.All()))
	for _, c := range codec.All() {
		origHooks[c.Number] = c.SetShieldID
		num := c.Number
		c.SetShieldID = func(id int32) { gotIDs[num] = id }
	}
	shieldIDMu.Lock()
	shieldIDState = make(map[int32]uint8)
	shieldIDMu.Unlock()
	t.Cleanup(func() {
		shieldIDMu.Lock()
		shieldIDState = origState
		shieldIDMu.Unlock()
		for _, c := range codec.All() {
			c.SetShieldID = origHooks[c.Number]
		}
	})

	cliPipe, srvPipe := newPipeMessageConn()
	defer cliPipe.Close()
	defer srvPipe.Close()

	srvBatch := bedrock.NewConn(srvPipe, bedrock.Config{Threshold: 1 << 30})

	writeSrv := func(pk proto.Packet) error {
		return codec.V2193.Encode(pk, pk, func(out proto.Packet) error {
			var w wire.Writer
			w.B = bedrock.AppendHeader(w.B[:0], bedrock.Header{ID: out.ID()})
			out.Encode(&w)
			if err := srvBatch.WritePacket(w.B); err != nil {
				return err
			}
			return srvBatch.Flush()
		})
	}
	readSrv := func() proto.Packet {
		t.Helper()
		raw, err := srvBatch.ReadPacket()
		if err != nil {
			t.Fatalf("server read: %v", err)
		}
		h, body, err := bedrock.ReadHeader(raw)
		if err != nil {
			t.Fatalf("server header: %v", err)
		}
		pks := codec.V2193.Decode(h.ID, wire.NewReader(body))
		if len(pks) != 1 {
			t.Fatalf("server decode %d: got %d packets", h.ID, len(pks))
		}
		return pks[0]
	}

	c := &Conn{
		b:     bedrock.NewConn(cliPipe, bedrock.Config{Threshold: 1 << 30}),
		proto: codec.V2193,
	}

	joinErr := make(chan error, 1)
	go func() {
		err := c.join(Config{ChunkRadius: 8}, []byte("req"))
		joinErr <- err
		if err != nil {
			_ = cliPipe.Close()
		}
	}()

	if _, ok := readSrv().(*mc.RequestNetworkSettingsPacket); !ok {
		t.Fatal("expected RequestNetworkSettingsPacket")
	}
	if err := writeSrv(&mc.NetworkSettingsPacket{CompressionAlgorithm: bedrock.AlgorithmNone}); err != nil {
		t.Fatal(err)
	}
	srvBatch.EnableCompression(bedrock.None{})
	if raw, err := srvBatch.ReadPacket(); err != nil {
		t.Fatalf("read LoginPacket: %v (joinErr=%v)", err, <-joinErr)
	} else {
		h, body, err := bedrock.ReadHeader(raw)
		if err != nil {
			t.Fatalf("login header: %v", err)
		}
		pks := codec.V2193.Decode(h.ID, wire.NewReader(body))
		if len(pks) != 1 {
			t.Fatalf("login decode %d: got %d", h.ID, len(pks))
		}
		if _, ok := pks[0].(*mc.LoginPacket); !ok {
			t.Fatalf("expected LoginPacket, got %T", pks[0])
		}
	}
	if err := writeSrv(&mc.PlayStatusPacket{Status: loginSuccess}); err != nil {
		t.Fatal(err)
	}
	if err := writeSrv(&mc.ResourcePacksInfoPacket{}); err != nil {
		t.Fatal(err)
	}
	resp1, ok := readSrv().(*mc.ResourcePackClientResponsePacket)
	if !ok || resp1.Response != mc.PackResponseAllPacksDownloaded {
		t.Fatalf("ResourcePacksInfo response = %#v, want Response=%d", resp1, mc.PackResponseAllPacksDownloaded)
	}
	if err := writeSrv(&mc.ResourcePackStackPacket{}); err != nil {
		t.Fatal(err)
	}
	resp2, ok := readSrv().(*mc.ResourcePackClientResponsePacket)
	if !ok || resp2.Response != mc.PackResponseCompleted {
		t.Fatalf("ResourcePackStack response = %#v, want Response=%d", resp2, mc.PackResponseCompleted)
	}
	if err := writeSrv(&mc.StartGamePacket{EntityRuntimeID: 42}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSrv().(*mc.RequestChunkRadiusPacket); !ok {
		t.Fatal("expected RequestChunkRadiusPacket")
	}
	if err := writeSrv(&mc.ItemRegistryPacket{Items: []mc.ItemEntry{{Name: "minecraft:shield", RuntimeID: 377}}}); err != nil {
		t.Fatal(err)
	}
	if err := writeSrv(&mc.PlayStatusPacket{Status: playerSpawn}); err != nil {
		t.Fatal(err)
	}
	initPk, ok := readSrv().(*mc.SetLocalPlayerAsInitialisedPacket)
	if !ok || initPk.EntityRuntimeID != 42 {
		t.Fatalf("init packet = %#v", initPk)
	}
	if err := <-joinErr; err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("join: %v", err)
	}

	// Shield ID 377 must be set on V2193 and all newer codecs, not older ones.
	for _, cc := range codec.All() {
		want := int32(0)
		if cc.Number >= codec.V2193.Number {
			want = 377
		}
		if gotIDs[cc.Number] != want {
			t.Errorf("protocol %d shield ID = %d, want %d", cc.Number, gotIDs[cc.Number], want)
		}
	}

	// An exact login on V2259 must replace the fallback from V2193, and a
	// second call on V2259 must not overwrite the exact value.
	setCodecShieldID(codec.V2259, 411)
	if gotIDs[codec.V2259.Number] != 411 {
		t.Fatalf("V2259 shield ID after exact = %d, want 411", gotIDs[codec.V2259.Number])
	}
	setCodecShieldID(codec.V2259, 999)
	if gotIDs[codec.V2259.Number] != 411 {
		t.Fatalf("V2259 shield ID overwritten to %d, want 411", gotIDs[codec.V2259.Number])
	}
}
