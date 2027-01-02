package session

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/text"
)

const (
	keepAliveInterval = 15 * time.Second
	keepAliveTimeout  = 30 * time.Second
)

var (
	sessionCleanupMu sync.Mutex
	sessionCleanups  = make(map[*Session]func())
)

func registerSessionCleanup(s *Session, fn func()) {
	if s == nil || fn == nil {
		return
	}
	sessionCleanupMu.Lock()
	sessionCleanups[s] = fn
	sessionCleanupMu.Unlock()
}

func runSessionCleanup(s *Session) {
	sessionCleanupMu.Lock()
	fn := sessionCleanups[s]
	delete(sessionCleanups, s)
	sessionCleanupMu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Session) tickKeepAlive(now time.Time) error {
	s.keepAliveMu.Lock()
	if s.keepAlivePending {
		timedOut := now.Sub(s.keepAliveSent) >= keepAliveTimeout
		s.keepAliveMu.Unlock()
		if timedOut {
			return errors.New("java: keepalive timed out")
		}
		return nil
	}
	if !s.keepAliveSent.IsZero() && now.Sub(s.keepAliveSent) < keepAliveInterval {
		s.keepAliveMu.Unlock()
		return nil
	}
	id := now.UnixNano()
	if id == s.keepAliveID || id == 0 {
		id = s.keepAliveID + 1
	}
	s.keepAliveID = id
	s.keepAliveSent = now
	s.keepAlivePending = true
	s.keepAliveMu.Unlock()

	s.writePacket(&v777.PlayS2CKeepAlivePacket{KeepAliveID: id})
	return nil
}

func (s *Session) handleKeepAlive(id int64) {
	now := time.Now()
	s.keepAliveMu.Lock()
	if s.keepAlivePending && s.keepAliveID == id {
		rtt := now.Sub(s.keepAliveSent) / 2
		if rtt < 0 {
			rtt = 0
		}
		s.latency.Store(int64(rtt))
		s.keepAlivePending = false
	}
	s.keepAliveMu.Unlock()
}

// Addr returns the remote network address of the session's client.
func (s *Session) Addr() net.Addr {
	if s == nil || s.conn == nil {
		return nil
	}
	return s.conn.RemoteAddr()
}

// Latency returns the most recently measured keepalive round-trip duration.
func (s *Session) Latency() time.Duration {
	if s == nil {
		return 0
	}
	return time.Duration(s.latency.Load())
}

// NetStats returns connection diagnostics matching client.NetStats.
func (s *Session) NetStats() client.NetStats {
	if s == nil {
		return client.NetStats{}
	}
	st := client.NetStats{
		Addr:    s.Addr(),
		Latency: s.Latency(),
	}
	s.packetsMu.Lock()
	st.Queued = len(s.pendingPackets) + len(s.heldPackets)
	s.packetsMu.Unlock()
	s.inboxMu.Lock()
	st.Inbox = len(s.inbox)
	s.inboxMu.Unlock()
	return st
}

// LastActivity returns the timestamp of the most recent inbound packet.
func (s *Session) LastActivity() time.Time {
	if s == nil {
		return time.Time{}
	}
	ns := s.lastActivity.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// ChunkRadius returns the active view radius in chunks.
func (s *Session) ChunkRadius() int32 {
	if s == nil {
		return 0
	}
	return s.chunkRadius.Load()
}

// Profile returns the client profile metadata captured at login.
func (s *Session) Profile() client.Profile {
	if s == nil {
		return client.Profile{}
	}
	return s.profile
}

// CloseConnection shuts down the underlying TCP connection once and releases
// any listener admission slot associated with this session.
func (s *Session) CloseConnection() {
	if s == nil {
		return
	}
	s.connOnce.Do(func() {
		s.closing.Store(true)
		s.clearPacketQueue()
		s.blockUpdatesMu.Lock()
		clear(s.blockUpdates)
		clear(s.blockEntityUpdates)
		s.blockUpdates = nil
		s.blockEntityUpdates = nil
		s.blockUpdatesMu.Unlock()
		if s.conn != nil {
			_ = s.conn.Close()
		}
		runSessionCleanup(s)
	})
}

// ViewFailed closes the session when viewing a world update panics.
func (s *Session) ViewFailed() {
	s.CloseConnection()
}

// Transfer redirects the Java client to another host and port.
func (s *Session) Transfer(ip net.IP, port int) {
	if s == nil || s.closing.Load() || ip == nil || port < 0 || port > 65535 {
		if s != nil && s.conf.Log != nil && (ip == nil || port < 0 || port > 65535) {
			s.conf.Log.Error("Transfer: invalid target", "ip", ip, "port", port)
		}
		return
	}
	s.writePacket(&v777.PlayS2CTransferPacket{
		Host: ip.String(),
		Port: int32(port),
	})
}

// Disconnect transmits PlayS2CDisconnectPacket with reason and closes the session.
func (s *Session) Disconnect(reason text.Text) {
	if s == nil {
		return
	}
	s.inboxMu.Lock()
	s.inboxClosed = true
	s.inboxMu.Unlock()

	if !s.closing.Swap(true) && s.conn != nil {
		s.clearPacketQueue()
		pkt := &v777.PlayS2CDisconnectPacket{Reason: javatext.NBT(reason)}
		if s.connWriteMu.TryLock() {
			func() {
				defer s.connWriteMu.Unlock()
				_ = s.conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
				_ = s.codec().WritePacket(s.conn, codec.StatePlay, pkt)
				_ = s.conn.SetWriteDeadline(time.Time{})
			}()
		} else {
			timer := time.AfterFunc(250*time.Millisecond, s.CloseConnection)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						if s.conf.Log != nil {
							s.conf.Log.Error("Java Disconnect panicked", "panic", r)
						}
					}
					timer.Stop()
					s.CloseConnection()
				}()
				s.connWriteMu.Lock()
				defer s.connWriteMu.Unlock()
				_ = s.conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
				_ = s.codec().WritePacket(s.conn, codec.StatePlay, pkt)
				_ = s.conn.SetWriteDeadline(time.Time{})
			}()
			return
		}
	}
	s.CloseConnection()
}
