package session

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestWorldBlockUpdatesGroupingAndWaterlogging(t *testing.T) {
	srvConn, cliConn := testTCPJavaPair(t)
	world.DefaultBlockRegistry.Finalize()
	s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	// Batched updates in the same section should coalesce into PlayS2CSectionBlocksUpdatePacket,
	// while a lone update in another section should send PlayS2CBlockUpdatePacket.
	s.BeginBatch()
	s.ViewBlockUpdate(cube.Pos{1, 64, 1}, block.Stone{}, 0)
	s.ViewBlockUpdate(cube.Pos{2, 64, 2}, block.Dirt{}, 0)
	s.ViewBlockUpdate(cube.Pos{20, 64, 20}, block.Stone{}, 0)
	s.EndBatch()

	gotMulti, gotSingle := 0, 0
	for range 2 {
		id, body := readClientPlayPacket(t, cliConn)
		switch id {
		case v777.PlayS2CSectionBlocksUpdate:
			var pk v777.PlayS2CSectionBlocksUpdatePacket
			pk.Decode(java.NewReader(body))
			if len(pk.Blocks) != 2 {
				t.Fatalf("section update count = %d, want 2", len(pk.Blocks))
			}
			gotMulti++
		case v777.PlayS2CBlockUpdate:
			var pk v777.PlayS2CBlockUpdatePacket
			pk.Decode(java.NewReader(body))
			if pk.Pos != (java.Position{X: 20, Y: 64, Z: 20}) {
				t.Fatalf("single block pos = %+v", pk.Pos)
			}
			gotSingle++
		default:
			t.Fatalf("unexpected packet id %#x", id)
		}
	}
	if gotMulti != 1 || gotSingle != 1 {
		t.Fatalf("gotMulti=%d gotSingle=%d", gotMulti, gotSingle)
	}

	// ViewBlockUpdates with shared grouping and NBT block entity.
	u := &world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: cube.Pos{3, 70, 3}, Block: block.Stone{}, Layer: 0},
			{Pos: cube.Pos{4, 70, 4}, Block: block.Sign{Wood: block.OakWood()}, Layer: 0},
		},
	}
	s.ViewBlockUpdates(u)
	idA, _ := readClientPlayPacket(t, cliConn)
	idB, _ := readClientPlayPacket(t, cliConn)
	if idA != v777.PlayS2CSectionBlocksUpdate || idB != v777.PlayS2CBlockEntityData {
		t.Fatalf("ViewBlockUpdates ids = (%#x, %#x)", idA, idB)
	}
}

func TestWorldEventsTimeWeatherParticlesAndSounds(t *testing.T) {
	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	s.ViewTime(6000)
	id, body := readClientPlayPacket(t, cliConn)
	if id != v777.PlayS2CSetTime {
		t.Fatalf("ViewTime id = %#x, want PlayS2CSetTime", id)
	}
	var tp v777.PlayS2CSetTimePacket
	tp.Decode(java.NewReader(body))
	if len(tp.ClockStates) != 1 || tp.ClockStates[0].TotalTicks != 6000 || tp.ClockStates[0].Rate != 1.0 {
		t.Fatalf("SetTime = %+v", tp)
	}

	s.ViewTimeCycle(false)
	_, body = readClientPlayPacket(t, cliConn)
	tp.Decode(java.NewReader(body))
	if tp.ClockStates[0].Rate != 0.0 {
		t.Fatalf("paused time rate = %v, want 0.0", tp.ClockStates[0].Rate)
	}

	s.ViewWeather(true, true)
	// StartRaining + RainLevelChange + ThunderLevelChange
	evIDs := make([]uint8, 3)
	for i := range 3 {
		pid, pbody := readClientPlayPacket(t, cliConn)
		if pid != v777.PlayS2CGameEvent {
			t.Fatalf("weather packet %d id = %#x", i, pid)
		}
		var gep v777.PlayS2CGameEventPacket
		gep.Decode(java.NewReader(pbody))
		evIDs[i] = gep.Event
	}
	if evIDs[0] != v777.GameEventStartRaining || evIDs[1] != v777.GameEventRainLevelChange || evIDs[2] != v777.GameEventThunderLevelChange {
		t.Fatalf("weather events = %v", evIDs)
	}

	s.ViewWorldSpawn(cube.Pos{10, 65, -20})
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CSetDefaultSpawnPosition {
		t.Fatalf("ViewWorldSpawn id = %#x", pid)
	}

	s.ViewBlockAction(cube.Pos{1, 2, 3}, block.OpenAction{})
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CBlockEvent {
		t.Fatalf("OpenAction id = %#x", pid)
	}

	s.ViewParticle(mgl64.Vec3{1, 64, 1}, particle.Flame{})
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CLevelParticles {
		t.Fatalf("ViewParticle id = %#x", pid)
	}
	s.ViewNamedParticle(mgl64.Vec3{1, 64, 1}, "minecraft:heart", world.Overworld)
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CLevelParticles {
		t.Fatalf("ViewNamedParticle id = %#x", pid)
	}

	s.PlaySound(sound.ChestOpen{}, mgl64.Vec3{1, 64, 1})
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CSound {
		t.Fatalf("PlaySound id = %#x", pid)
	}
	s.StopSound("minecraft:music.menu", false)
	if pid, _ := readClientPlayPacket(t, cliConn); pid != v777.PlayS2CStopSound {
		t.Fatalf("StopSound id = %#x", pid)
	}
}

func TestKeepAliveStatsTransferAndDisconnect(t *testing.T) {
	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{}, Options{Protocol: versions.Model()})

	base := time.Now()
	if err := s.tickKeepAlive(base); err != nil {
		t.Fatalf("tickKeepAlive: %v", err)
	}
	id, body := readClientPlayPacket(t, cliConn)
	if id != v777.PlayS2CKeepAlive {
		t.Fatalf("keepalive id = %#x", id)
	}
	var ka v777.PlayS2CKeepAlivePacket
	ka.Decode(java.NewReader(body))

	time.Sleep(2 * time.Millisecond)
	s.handleKeepAlive(ka.KeepAliveID)
	if s.Latency() <= 0 {
		t.Fatalf("expected positive Latency after handleKeepAlive, got %v", s.Latency())
	}

	// Simulate timeout when pending keepalive goes unanswered >= 30s.
	_ = s.tickKeepAlive(base.Add(keepAliveInterval + time.Second))
	readClientPlayPacket(t, cliConn)
	if err := s.tickKeepAlive(base.Add(keepAliveInterval + keepAliveTimeout + 2*time.Second)); err == nil {
		t.Fatal("expected keepalive timeout error after 30s")
	}

	s.Transfer(net.ParseIP("127.0.0.1"), 25566)
	tid, tbody := readClientPlayPacket(t, cliConn)
	if tid != v777.PlayS2CTransfer {
		t.Fatalf("Transfer packet id = %#x", tid)
	}
	var tr v777.PlayS2CTransferPacket
	tr.Decode(java.NewReader(tbody))
	if tr.Host != "127.0.0.1" || tr.Port != 25566 {
		t.Fatalf("Transfer = %+v", tr)
	}

	st := s.NetStats()
	if st.Addr == nil || st.Latency <= 0 {
		t.Fatalf("NetStats = %+v", st)
	}

	s.Disconnect(text.Literal("Goodbye Java"))
	did, dbody := readClientPlayPacket(t, cliConn)
	if did != v777.PlayS2CDisconnect {
		t.Fatalf("Disconnect packet id = %#x", did)
	}
	var dp v777.PlayS2CDisconnectPacket
	dp.Decode(java.NewReader(dbody))
	tag, ok := dp.Reason.(map[string]any)
	if !ok || tag["text"] != "Goodbye Java" {
		t.Fatalf("Disconnect Reason = %#v", dp.Reason)
	}
}

func TestWorldSwitchSendsRespawnAndResetsLoadedChunks(t *testing.T) {
	w1 := world.Config{Dim: world.Overworld}.New()
	defer w1.Close()
	w2 := world.Config{Dim: world.Nether}.New()
	defer w2.Close()

	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: w1.BlockRegistry()}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	<-w1.Exec(func(tx *world.Tx) {
		s.initChunkLoader(tx, mgl64.Vec3{0, 64, 0})
		s.loadedChunksMu.Lock()
		s.loadedChunks[world.ChunkPos{0, 0}] = struct{}{}
		s.loadedChunksMu.Unlock()
	})

	var afterLoaded int
	var afterDim world.Dimension
	// Trigger switch from Overworld to Nether inside a transaction on w2.
	<-w2.Exec(func(tx *world.Tx) {
		ctrl := dummyControllable{pos: mgl64.Vec3{16, 64, 16}, gm: world.GameModeSurvival}
		s.switchWorldDimension(tx, w2, ctrl)
		s.loadedChunksMu.Lock()
		afterLoaded = len(s.loadedChunks)
		s.loadedChunksMu.Unlock()
		afterDim = s.currentDim()
	})

	if afterLoaded != 0 || afterDim != world.Nether {
		t.Fatalf("after switch dim=%v loaded=%d, want Nether/0", afterDim, afterLoaded)
	}

	var sawRespawn, sawGameEvent, sawCenter bool
	for range 12 {
		if sawRespawn && sawGameEvent && sawCenter {
			break
		}
		pid, pbody := readClientPlayPacket(t, cliConn)
		switch pid {
		case v777.PlayS2CRespawn:
			var rp v777.PlayS2CRespawnPacket
			rp.Decode(java.NewReader(pbody))
			if rp.CommonPlayerSpawnInfo.Dimension != "minecraft:the_nether" {
				t.Fatalf("respawn dim = %q", rp.CommonPlayerSpawnInfo.Dimension)
			}
			sawRespawn = true
		case v777.PlayS2CGameEvent:
			var gp v777.PlayS2CGameEventPacket
			gp.Decode(java.NewReader(pbody))
			if gp.Event == v777.GameEventLevelChunksStart {
				sawGameEvent = true
			}
		case v777.PlayS2CSetChunkCacheCenter:
			sawCenter = true
		}
	}
	if !sawRespawn || !sawGameEvent || !sawCenter {
		t.Fatalf("missing switch packets: respawn=%v gameEvent=%v center=%v", sawRespawn, sawGameEvent, sawCenter)
	}
}

type dummyControllable struct {
	Controllable
	pos mgl64.Vec3
	gm  world.GameMode
}

func (d dummyControllable) Position() mgl64.Vec3     { return d.pos }
func (d dummyControllable) Rotation() cube.Rotation  { return cube.Rotation{} }
func (d dummyControllable) GameMode() world.GameMode { return d.gm }
func (d dummyControllable) H() *world.EntityHandle   { return nil }

func TestSnowballParticleFallbackPayloadOnV264(t *testing.T) {
	for _, protoNum := range []int32{778, 779} {
		t.Run(fmt.Sprintf("v%d", protoNum), func(t *testing.T) {
			proto, ok := versions.ByNumber(protoNum)
			if !ok {
				t.Fatalf("missing protocol %d", protoNum)
			}
			tbl, ok := javadata.ForProtocol(protoNum)
			if !ok {
				t.Fatalf("missing javadata for v%d", protoNum)
			}
			wantItemParticleID, ok := tbl.ParticleTypeID("minecraft:item")
			if !ok {
				t.Fatalf("v%d missing minecraft:item particle", protoNum)
			}
			wantSnowballID, ok := tbl.ItemID("minecraft:snowball")
			if !ok {
				t.Fatalf("v%d missing minecraft:snowball item", protoNum)
			}

			srvConn, cliConn := testTCPJavaPair(t)
			s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: proto})
			defer s.CloseConnection()

			check := func(label string, emit func()) {
				emit()
				wireID, body := readClientPlayPacket(t, cliConn)
				if wireID != v777.PlayS2CLevelParticles+1 {
					t.Fatalf("%s: wireID = %#x, want %#x", label, wireID, v777.PlayS2CLevelParticles+1)
				}
				r := java.NewReader(body)
				gotTypeID := r.VarInt()
				if gotTypeID != wantItemParticleID {
					t.Fatalf("%s: particle type = %d, want %d (minecraft:item)", label, gotTypeID, wantItemParticleID)
				}
				// Decode ItemParticleOption payload: ItemID VarInt, Count VarInt, Patch (added/removed component counts).
				r2 := java.NewReader(body)
				_ = r2.VarInt()
				itemID := r2.VarInt()
				count := r2.VarInt()
				added := r2.VarInt()
				removed := r2.VarInt()
				if r2.Err() != nil || itemID != wantSnowballID || count != 1 || added != 0 || removed != 0 {
					t.Fatalf("%s: item payload = (itemID=%d, count=%d, added=%d, removed=%d, err=%v), want (%d, 1, 0, 0, nil)",
						label, itemID, count, added, removed, r2.Err(), wantSnowballID)
				}
			}

			check("ViewParticle(SnowballPoof)", func() {
				s.ViewParticle(mgl64.Vec3{1, 64, 1}, particle.SnowballPoof{})
			})
			check("ViewNamedParticle(minecraft:item_snowball)", func() {
				s.ViewNamedParticle(mgl64.Vec3{1, 64, 1}, "minecraft:item_snowball", world.Overworld)
			})
			check("ViewNamedParticle(item_snowball)", func() {
				s.ViewNamedParticle(mgl64.Vec3{1, 64, 1}, "item_snowball", world.Overworld)
			})
		})
	}
}

func TestMusicDiscPlayAndEndPackets(t *testing.T) {
	t.Run("v777", func(t *testing.T) {
		srvConn, cliConn := testTCPJavaPair(t)
		s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: versions.Model()})
		defer s.CloseConnection()

		wantCatID, ok := s.table().SoundEventID("minecraft:music_disc.cat")
		if !ok {
			t.Fatal("v777 missing minecraft:music_disc.cat")
		}
		s.PlaySound(sound.MusicDiscPlay{DiscType: sound.DiscCat()}, mgl64.Vec3{1, 64, 2})
		pid, body := readClientPlayPacket(t, cliConn)
		if pid != v777.PlayS2CSound {
			t.Fatalf("MusicDiscPlay id = %#x, want PlayS2CSound", pid)
		}
		var sp v777.PlayS2CSoundPacket
		sp.Decode(java.NewReader(body))
		if sp.Sound.HasDirect || sp.Sound.ID != wantCatID || sp.Source != v777.SoundSourceRecords || sp.Volume != 4.0 {
			t.Fatalf("MusicDiscPlay(cat) = %+v, want id=%d source=%d vol=4.0", sp, wantCatID, v777.SoundSourceRecords)
		}

		wantFallbackID, ok := s.table().SoundEventID("minecraft:music_disc.13")
		if !ok {
			t.Fatal("v777 missing minecraft:music_disc.13")
		}
		s.PlaySound(sound.MusicDiscPlay{DiscType: sound.DiscFlurry()}, mgl64.Vec3{1, 64, 2})
		pid, body = readClientPlayPacket(t, cliConn)
		if pid != v777.PlayS2CSound {
			t.Fatalf("MusicDiscPlay(flurry) id = %#x, want PlayS2CSound", pid)
		}
		sp = v777.PlayS2CSoundPacket{}
		sp.Decode(java.NewReader(body))
		if sp.Sound.HasDirect || sp.Sound.ID != wantFallbackID || sp.Source != v777.SoundSourceRecords {
			t.Fatalf("MusicDiscPlay(flurry) on v777 = %+v, want fallback id=%d", sp, wantFallbackID)
		}

		s.ViewSound(mgl64.Vec3{1, 64, 2}, sound.MusicDiscEnd{})
		pid, body = readClientPlayPacket(t, cliConn)
		if pid != v777.PlayS2CStopSound {
			t.Fatalf("MusicDiscEnd id = %#x, want PlayS2CStopSound", pid)
		}
		var stop v777.PlayS2CStopSoundPacket
		stop.Decode(java.NewReader(body))
		if !stop.Source.Set || stop.Source.Val != v777.SoundSourceRecords || stop.Name.Set {
			t.Fatalf("MusicDiscEnd = %+v, want Source=Some(Records) Name=None", stop)
		}
	})

	t.Run("v778_flurry_native", func(t *testing.T) {
		proto, ok := versions.ByNumber(778)
		if !ok {
			t.Fatal("missing protocol 778")
		}
		srvConn, cliConn := testTCPJavaPair(t)
		s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: proto})
		defer s.CloseConnection()

		wantFlurryID, ok := s.table().SoundEventID("minecraft:music_disc.flurry")
		if !ok {
			t.Fatal("v778 missing minecraft:music_disc.flurry")
		}
		s.PlaySound(sound.MusicDiscPlay{DiscType: sound.DiscFlurry()}, mgl64.Vec3{0, 64, 0})
		pid, body := readClientPlayPacket(t, cliConn)
		if pid != v777.PlayS2CSound+1 {
			t.Fatalf("v778 MusicDiscPlay id = %#x, want %#x", pid, v777.PlayS2CSound+1)
		}
		var sp v777.PlayS2CSoundPacket
		sp.Decode(java.NewReader(body))
		if sp.Sound.HasDirect || sp.Sound.ID != wantFlurryID || sp.Source != v777.SoundSourceRecords {
			t.Fatalf("v778 MusicDiscPlay(flurry) = %+v, want id=%d", sp, wantFlurryID)
		}
	})
}
