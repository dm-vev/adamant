package netconn

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/resource"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/google/uuid"
)

func TestPacketLimitsIncludeEquipmentAndStackRequest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		id    uint32
		burst int
	}{
		{"MobEquipment", mc.IDMobEquipment, 120},
		{"ItemStackRequest", mc.IDItemStackRequest, 256},
	}
	for _, tc := range cases {
		c := &Conn{}
		var buf [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(buf[:], uint64(tc.id))
		raw := buf[:n]
		for i := range tc.burst {
			if c.overLimit(raw) {
				t.Fatalf("%s: rejected packet %d within burst %d", tc.name, i, tc.burst)
			}
		}
		if !c.overLimit(raw) {
			t.Fatalf("%s: failed to rate-limit packet past burst %d", tc.name, tc.burst)
		}
	}
}

func TestDeferPacketBoundsAndDetach(t *testing.T) {
	t.Parallel()
	c := &Conn{proto: versions.Model()}
	if err := c.deferPacket(mc.IDStartGame, []byte{0x0b}); !errors.Is(err, errUnknownPacket(mc.IDStartGame)) {
		t.Fatalf("server-only packet err = %v, want errUnknownPacket", err)
	}

	backing := make([]byte, 4096)
	small := backing[:16]
	if err := c.deferPacket(mc.IDText, small); err != nil {
		t.Fatalf("defer small packet: %v", err)
	}
	if cap(c.deferred[0]) > 32 {
		t.Fatalf("deferred slice kept oversized cap %d", cap(c.deferred[0]))
	}

	chunk := make([]byte, 256<<10)
	for range 3 {
		if err := c.deferPacket(mc.IDText, chunk); err != nil {
			t.Fatalf("defer chunk within budget: %v", err)
		}
	}
	if err := c.deferPacket(mc.IDText, chunk); err == nil {
		t.Fatal("deferPacket accepted payload past maxDeferredBytes")
	}
}

func TestPreSpawnRejectsUnexpectedPackets(t *testing.T) {
	l := listen(t, Config{})
	b := rawClient(t, l)
	writeRaw(t, b, &v2193.TextPacket{TextType: mc.TextTypeChat, SourceName: "Evil", Message: "early"})
	if _, err := b.ReadPacket(); err == nil {
		t.Fatal("expected server to reject unexpected pre-spawn packet")
	}
}

func TestSendPacksStateMachine(t *testing.T) {
	t.Parallel()
	c := newConn(&Listener{}, discard{}, nil)
	c.proto = versions.Model()
	tr := &packTransfer{c: c}

	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseCompleted}); err == nil {
		t.Fatal("accepted premature PackResponseCompleted before stack")
	}
	if err := tr.handleChunk(&mc.ResourcePackChunkRequestPacket{UUID: "x", ChunkIndex: 0}); err == nil {
		t.Fatal("accepted chunk request outside sending stage")
	}
	done, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseAllPacksDownloaded})
	if err != nil || done {
		t.Fatalf("AllPacksDownloaded = (%v, %v), want (false, nil)", done, err)
	}
	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseAllPacksDownloaded}); err == nil {
		t.Fatal("accepted repeated PackResponseAllPacksDownloaded")
	}
	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseSendPacks}); err == nil {
		t.Fatal("accepted PackResponseSendPacks after AllPacksDownloaded")
	}
	done, err = tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseCompleted})
	if err != nil || !done {
		t.Fatalf("PackResponseCompleted = (%v, %v), want (true, nil)", done, err)
	}

	sending := &packTransfer{c: c, stage: packStageSendingChunks, queue: []*resource.Pack{{}}}
	if _, err := sending.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseAllPacksDownloaded}); err == nil {
		t.Fatal("accepted AllPacksDownloaded while chunks remain")
	}
	if err := sending.handleChunk(&mc.ResourcePackChunkRequestPacket{UUID: "x", ChunkIndex: -1}); err == nil {
		t.Fatal("accepted negative ChunkIndex")
	}
}

func TestReadPacketIterativeNilConvert(t *testing.T) {
	t.Parallel()
	dropText := *versions.Model()
	dropText.Same = func(id uint32) bool { return id != mc.IDText }
	dropText.In = func(pk proto.Packet) []proto.Packet {
		if pk.ID() == mc.IDText {
			return nil
		}
		return []proto.Packet{pk}
	}
	c := &Conn{proto: &dropText, b: bedrock.NewConn(discard{}, bedrock.Config{})}

	encodeRaw := func(pk proto.Packet) []byte {
		w := wire.Writer{B: bedrock.AppendHeader(nil, bedrock.Header{ID: pk.ID()})}
		pk.Encode(&w)
		return w.B
	}
	textRaw := encodeRaw(&mc.TextPacket{TextType: mc.TextTypeRaw, Message: "drop"})
	emoteRaw := encodeRaw(&mc.EmotePacket{EntityRuntimeID: 1, EmoteID: "wave"})

	const drops = 5000
	c.deferred = make([][]byte, 0, drops+1)
	for range drops {
		c.deferred = append(c.deferred, textRaw)
	}
	c.deferred = append(c.deferred, emoteRaw)

	pk, err := c.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if _, ok := pk.(*mc.EmotePacket); !ok {
		t.Fatalf("ReadPacket returned %T, want *mc.EmotePacket", pk)
	}
}

func TestStartGameIgnoresDuplicateChunkRadius(t *testing.T) {
	l := listen(t, Config{})
	link := proxyLink(t, l)
	b := openProxiedFrom(t, link, "DupRadius", "203.0.113.9:4242")
	readUntil(t, b, v2193.IDResourcePacksInfo)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseAllPacksDownloaded})
	readUntil(t, b, v2193.IDResourcePackStack)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseCompleted})

	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	gd := gameData()
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- c.StartGameContext(ctx, gd)
	}()

	readUntil(t, b, v2193.IDStartGame)
	writeRaw(t, b, &v2193.RequestChunkRadiusPacket{ChunkRadius: 6})
	readUntil(t, b, v2193.IDPlayStatus)
	writeRaw(t, b, &v2193.RequestChunkRadiusPacket{ChunkRadius: 12})
	writeRaw(t, b, &v2193.SetLocalPlayerAsInitialisedPacket{EntityRuntimeID: gd.EntityRuntimeID})

	if err := <-done; err != nil {
		t.Fatalf("StartGameContext: %v", err)
	}
	if got := c.ChunkRadius(); got != 6 {
		t.Fatalf("ChunkRadius = %d, want 6 (first request)", got)
	}
	var _ net.Addr = c.RemoteAddr()
}

func testResourcePack(t *testing.T) *resource.Pack {
	t.Helper()
	dir := t.TempDir()
	manifest, err := json.Marshal(resource.Manifest{
		FormatVersion: 2,
		Header: resource.Header{
			Name:               "cached-test-pack",
			Description:        "test pack",
			UUID:               resource.UUID(uuid.New()),
			Version:            [3]int{1, 0, 0},
			MinimumGameVersion: [3]int{1, 20, 0},
		},
		Modules: []resource.Module{{
			UUID:        uuid.NewString(),
			Description: "test module",
			Type:        "resources",
			Version:     [3]int{1, 0, 0},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	pack, err := resource.ReadPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	return pack
}

func TestSendPacksCachedRequiredPack(t *testing.T) {
	pack := testResourcePack(t)
	l := listen(t, Config{
		ResourcePacks:        []*resource.Pack{pack},
		TexturePacksRequired: true,
	})
	link := proxyLink(t, l)
	b := openProxiedFrom(t, link, "CachedPack", "203.0.113.10:4242")

	rawInfo := readUntil(t, b, v2193.IDResourcePacksInfo)
	info, ok := rawInfo.(*v2193.ResourcePacksInfoPacket)
	if !ok {
		t.Fatalf("got %T, want *v2193.ResourcePacksInfoPacket", rawInfo)
	}
	if !info.TexturePackRequired || len(info.TexturePacks) != 1 {
		t.Fatalf("ResourcePacksInfo = (required=%v, packs=%d), want (true, 1)", info.TexturePackRequired, len(info.TexturePacks))
	}

	// Client already has the required pack cached: respond directly with AllPacksDownloaded.
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseAllPacksDownloaded})
	readUntil(t, b, v2193.IDResourcePackStack)
	writeRaw(t, b, &v2193.ResourcePackClientResponsePacket{Response: v2193.PackResponseCompleted})

	c, err := l.Accept()
	if err != nil {
		t.Fatalf("cached required pack client rejected: %v", err)
	}
	defer c.Close()

	// Verify packTransfer rejects replay of SendPacks/AllPacksDownloaded and empty SendPacks.
	tr := &packTransfer{c: newConn(l, discard{}, nil)}
	tr.c.proto = versions.Model()
	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseSendPacks}); err == nil {
		t.Fatal("accepted empty PackResponseSendPacks")
	}
	if done, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseAllPacksDownloaded}); err != nil || done {
		t.Fatalf("AllPacksDownloaded on required pack = (%v, %v), want (false, nil)", done, err)
	}
	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseSendPacks, PacksToDownload: []string{pack.UUID().String()}}); err == nil {
		t.Fatal("accepted SendPacks replay after AllPacksDownloaded")
	}
	if _, err := tr.handleResponse(&mc.ResourcePackClientResponsePacket{Response: mc.PackResponseAllPacksDownloaded}); err == nil {
		t.Fatal("accepted AllPacksDownloaded replay")
	}
}

func TestSendPacksRejectsChunkPastEOF(t *testing.T) {
	t.Parallel()
	pack := testResourcePack(t)
	c := newConn(&Listener{}, discard{}, nil)
	c.proto = versions.Model()
	tr := &packTransfer{
		c:       c,
		stage:   packStageSendingChunks,
		current: pack,
		offset:  uint64(pack.Len()),
	}
	nextIdx := int32((uint64(pack.Len()) + packChunkSize - 1) / packChunkSize)
	if err := tr.handleChunk(&mc.ResourcePackChunkRequestPacket{UUID: pack.UUID().String(), ChunkIndex: nextIdx}); err == nil {
		t.Fatal("accepted chunk request at/past EOF")
	}
}
