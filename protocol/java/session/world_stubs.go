package session

import (
	"net"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Stubs owned by java-world; remove this file once world files replace every symbol.

// Listener accepts admitted Java 26.3 joins.
type Listener struct{}

func Listen(string, ListenConfig) (*Listener, error) { return &Listener{}, nil }
func (l *Listener) Accept() (client.Join, error)   { return nil, net.ErrClosed }
func (l *Listener) Close() error                   { return nil }
func (l *Listener) Addr() net.Addr                 { return nil }
func (l *Listener) GameVersions() (string, []string) {
	return "26.3", []string{"26.3"}
}

func (s *Session) initChunkLoader(*world.Tx, mgl64.Vec3) {}
func (s *Session) closeChunkLoader(*world.Tx)            {}
func (s *Session) handleKeepAlive(int64)                 {}
func (s *Session) handleChunkBatchReceived(float32)      {}
func (s *Session) tickWorld(*world.Tx, Controllable) error {
	return nil
}
func (s *Session) flushBlockUpdates() {}

func (s *Session) ViewChunk(world.ChunkPos, world.Dimension, *world.Column) {}
func (s *Session) ViewBlockUpdate(cube.Pos, world.Block, int)               {}
func (s *Session) ViewBlockUpdates(*world.BlockUpdates)                     {}
func (s *Session) ViewBlockAction(cube.Pos, world.BlockAction)              {}
func (s *Session) ViewTime(int)                                             {}
func (s *Session) ViewTimeCycle(bool)                                       {}
func (s *Session) ViewWorldSpawn(cube.Pos)                                  {}
func (s *Session) ViewWeather(bool, bool)                                   {}
func (s *Session) ViewParticle(mgl64.Vec3, world.Particle)                  {}
func (s *Session) ViewNamedParticle(mgl64.Vec3, string, world.Dimension)    {}
func (s *Session) ViewSound(mgl64.Vec3, world.Sound)                        {}
func (s *Session) PlaySound(world.Sound, mgl64.Vec3)                        {}
func (s *Session) StopSound(string, bool)                                   {}

func (s *Session) Addr() net.Addr              { return s.conn.RemoteAddr() }
func (s *Session) Latency() time.Duration      { return time.Duration(s.latency.Load()) }
func (s *Session) NetStats() client.NetStats   { return client.NetStats{} }
func (s *Session) LastActivity() time.Time     { return time.Unix(0, s.lastActivity.Load()) }
func (s *Session) ChunkRadius() int32          { return s.chunkRadius.Load() }
func (s *Session) Profile() client.Profile     { return s.profile }
func (s *Session) CloseConnection()            { s.connOnce.Do(func() { s.closing.Store(true) }) }
func (s *Session) ViewFailed()                 { s.CloseConnection() }
func (s *Session) Transfer(net.IP, int)        {}
func (s *Session) Disconnect(text.Text)        {}
