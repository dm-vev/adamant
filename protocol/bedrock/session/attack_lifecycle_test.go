package session_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/protocol/bedrock/netconn"
	"github.com/dm-vev/adamant/protocol/bedrock/session"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestMeleeHitStopsUpdatingRemovedTarget(t *testing.T) {
	for _, lethal := range []bool{false, true} {
		for _, critical := range []bool{false, true} {
			name := "surviving"
			if lethal {
				name = "lethal"
			}
			if critical {
				name += " critical"
			}
			t.Run(name, func(t *testing.T) {
				var logs bytes.Buffer
				conn := &attackTestConn{}
				s := session.Config{Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), MaxChunkRadius: 1}.New(conn)
				t.Cleanup(s.CloseConnection)
				w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
				t.Cleanup(func() { _ = w.Close() })
				pos := mgl64.Vec3{8.5, 64, 8.5}
				var loader *world.Loader
				<-w.Exec(func(tx *world.Tx) {
					tx.SetBlock(cube.Pos{8, 63, 8}, block.Stone{}, nil)
					loader = world.NewLoader(1, w, meleeTargetViewer{session: s})
					loader.Move(tx, pos)
					loader.Load(tx, 1)
				})
				<-w.Exec(func(tx *world.Tx) {
					defer loader.Close(tx)
					cfg := player.Config{Position: pos}
					if critical {
						cfg.FallDistance = 1
					}
					p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(player.Type, cfg)).(*player.Player)
					p.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).WithEnchantments(item.NewEnchantment(enchantment.FireAspect, 1)), item.Stack{})
					for i := int64(1); i <= 20; i++ {
						p.Tick(tx, i)
					}
					if critical {
						tx.SetBlock(cube.Pos{8, 63, 8}, block.Air{}, nil)
						p.Tick(tx, 21)
					}
					cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{0, 0, 1})})).(*entity.Cow)
					if lethal {
						cow.SetMaxHealth(1)
					} else {
						cow.SetMaxHealth(100)
						cow.Heal(100, entity.FoodHealingSource{})
					}
					if !p.AttackEntity(cow) {
						t.Fatal("attack was rejected")
					}
					held, _ := p.HeldItems()
					if held.Durability() != held.MaxDurability()-1 {
						t.Errorf("sword durability = %d, want %d", held.Durability(), held.MaxDurability()-1)
					}
					if cow.H().Closed() != lethal {
						t.Fatalf("target removed = %v, want %v", cow.H().Closed(), lethal)
					}
					if !lethal && cow.OnFireDuration() == 0 {
						t.Error("surviving target did not receive Fire Aspect")
					}
				})
				const marker = "melee-lifecycle-done"
				s.SendMessage(text.Literal(marker))
				conn.waitForMessage(t, marker)
				if strings.Contains(logs.String(), "entity runtime ID not found") {
					t.Errorf("attack used a removed entity: %s", &logs)
				}
				conn.mu.Lock()
				defer conn.mu.Unlock()
				criticals, deaths := 0, 0
				for _, pk := range conn.packets {
					switch pk := pk.(type) {
					case *mc.AnimatePacket:
						if pk.EntityRuntimeID == 0 {
							t.Error("animation targets runtime ID zero")
						}
						if pk.ActionType == mc.AnimateActionCriticalHit {
							criticals++
						}
					case *mc.SetActorDataPacket:
						if pk.EntityRuntimeID == 0 {
							t.Error("metadata targets runtime ID zero")
						}
					case *mc.ActorEventPacket:
						if pk.EventType == mc.ActorEventDeath {
							deaths++
						}
					}
				}
				if !lethal && critical && criticals != 1 {
					t.Errorf("surviving critical-hit animations = %d, want 1", criticals)
				}
				if lethal && deaths != 1 {
					t.Errorf("death animations = %d, want 1", deaths)
				}
			})
		}
	}
}

// Forward mob updates to a real session while keeping the attacking player
// separate from the observing client.
type meleeTargetViewer struct {
	world.NopViewer
	session *session.Session
}

func (v meleeTargetViewer) ViewEntity(e world.Entity) {
	if e.H().Type() != player.Type {
		v.session.ViewEntity(e)
	}
}
func (v meleeTargetViewer) HideEntity(e world.Entity) {
	if e.H().Type() != player.Type {
		v.session.HideEntity(e)
	}
}
func (v meleeTargetViewer) ViewEntityState(e world.Entity) {
	if e.H().Type() != player.Type {
		v.session.ViewEntityState(e)
	}
}
func (v meleeTargetViewer) ViewEntityAction(e world.Entity, action world.EntityAction) {
	if e.H().Type() != player.Type {
		v.session.ViewEntityAction(e, action)
	}
}

// attackTestConn records the packets its session writes.
type attackTestConn struct {
	mu      sync.Mutex
	packets []proto.Packet
}

func (*attackTestConn) Close() error { return nil }

func (*attackTestConn) IdentityData() login.Identity {
	return login.Identity{Identity: uuid.NewString(), DisplayName: "Test"}
}

func (*attackTestConn) ClientData() login.ClientData { return login.ClientData{} }
func (*attackTestConn) ClientCacheEnabled() bool     { return false }
func (*attackTestConn) ChunkRadius() int             { return 1 }
func (*attackTestConn) Latency() time.Duration       { return 0 }
func (*attackTestConn) Flush() error                 { return nil }
func (*attackTestConn) RemoteAddr() net.Addr         { return &net.TCPAddr{} }
func (*attackTestConn) ReadPacket() (proto.Packet, error) {
	return nil, io.EOF
}
func (c *attackTestConn) WritePacket(pk proto.Packet) error {
	c.mu.Lock()
	c.packets = append(c.packets, pk)
	c.mu.Unlock()
	return nil
}
func (*attackTestConn) StartGameContext(context.Context, netconn.GameData) error { return nil }

func (c *attackTestConn) waitForMessage(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for _, pk := range c.packets {
			if text, ok := pk.(*mc.TextPacket); ok && text.Message == marker {
				c.mu.Unlock()
				return
			}
		}
		c.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for packet writer")
}
