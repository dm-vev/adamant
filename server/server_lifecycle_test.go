package server

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
)

type pausedService struct {
	starting, resume chan struct{}
	closes           int
}

func (s *pausedService) Start(*Server) error {
	close(s.starting)
	<-s.resume
	return nil
}
func (s *pausedService) Close() error {
	s.closes++
	return nil
}

type shutdownListener struct {
	*clienttest.Listener
	closed chan struct{}
	err    error
}

func (l *shutdownListener) Close() error {
	close(l.closed)
	_ = l.Listener.Close()
	return l.err
}

func TestShutdownDuringListen(t *testing.T) {
	service := &pausedService{starting: make(chan struct{}), resume: make(chan struct{})}
	jt := newJoinTest(t, player.NopProvider{}, Config{Services: []Service{service}})
	srv := jt.srv
	l := &shutdownListener{Listener: jt.l, closed: make(chan struct{}), err: errors.New("listener close failed")}
	srv.listeners[0] = l

	go srv.Listen()
	<-service.starting
	const callers = 16
	results := make(chan error, callers)
	for range callers {
		go func() { results <- srv.Close() }()
	}
	// Close was requested while Listen still has to register the listeners.
	<-srv.idleStop
	select {
	case <-l.closed:
		t.Error("listener closed before startup finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(service.resume)
	for range callers {
		select {
		case err := <-results:
			if err != srv.closeErr {
				t.Error("Close returned a different error instance than the recorded shutdown error")
			}
			if !errors.Is(err, l.err) {
				t.Errorf("Close error = %v, want listener error", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not finish")
		}
	}
	if service.closes != 1 || srv.listening[0].Load() {
		t.Errorf("service closed %d times, listener running = %t", service.closes, srv.listening[0].Load())
	}
	select {
	case _, ok := <-srv.incoming:
		if ok {
			t.Error("unexpected incoming player")
		}
	default:
		t.Error("Close returned before ending Accept")
	}
}

func TestShutdownProgramEndWatcher(t *testing.T) {
	// Start the process-wide signal dispatcher outside the synctest bubble.
	// Only the server's own goroutine should be required to exit here.
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM)
	defer signal.Stop(c)

	synctest.Test(t, func(t *testing.T) {
		srv := &Server{idleStop: make(chan struct{})}
		srv.CloseOnProgramEnd()
		synctest.Wait()
		// Simulate normal shutdown without sending the process a signal.
		// synctest fails if the waiter remains blocked when this returns.
		close(srv.idleStop)
	})
}

func waitForJoinState(t *testing.T, state string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", state)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestShutdownWithoutAccept(t *testing.T) {
	jt := newJoinTest(t, player.NopProvider{}, Config{SpawnTimeout: -1})
	srv := jt.srv
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })
	queued, stalled := joinLogin("Queued", ""), joinLogin("Stalled", "")
	stalled.Stall = true
	jt.l.Send(queued)
	jt.l.Send(stalled)
	waitForJoinState(t, "one bound client and one stalled start", func() bool {
		return len(srv.players.roster.Players()) == 1 && len(stalled.Games()) == 1
	})
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if got := len(srv.players.roster.Players()); got != 0 || srv.PlayerCount() != 0 {
		t.Errorf("after shutdown: listed = %d, online = %d", got, srv.PlayerCount())
	}
	rec := queued.Recorder()
	if len(rec.CallsTo("Disconnect")) != 1 || len(rec.CallsTo("CloseConnection")) != 1 || len(rec.CallsTo("Spawn")) != 0 {
		t.Error("queued player was not disconnected cleanly before spawn")
	}
	awaitRejected(t, stalled, "Connection timeout.")
}

func TestJoinOverlappingLogins(t *testing.T) {
	jt := newJoinTest(t, player.NopProvider{}, Config{ReconnectPolicy: ReconnectKickJoining})
	srv := jt.srv
	srv.Listen()
	t.Cleanup(func() { _ = srv.Close() })
	// Both joins pass the initial reconnect check before either is accepted.
	a, b := joinLogin("Alice", ""), joinLogin("ALICE", "")
	jt.l.Send(a)
	jt.l.Send(b)
	waitForJoinState(t, "both clients to bind", func() bool { return len(srv.players.roster.Players()) == 2 })
	go func() {
		for range srv.Accept() {
		}
	}()
	waitForJoinState(t, "both clients to spawn or disconnect", func() bool {
		for _, j := range []*clienttest.Join{a, b} {
			if len(j.Recorder().CallsTo("Spawn")) == 0 && len(j.Recorder().CallsTo("CloseConnection")) == 0 {
				return false
			}
		}
		return true
	})
	if got := srv.Online(); len(got) != 1 {
		t.Fatalf("accepted %d clients for the same player, want one", len(got))
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if len(srv.players.roster.Players()) != 0 {
		t.Error("a client remained on the roster after shutdown")
	}
}

type brokenBindJoin struct {
	*clienttest.Join
	rec *clienttest.Recorder
}

func (j brokenBindJoin) Start(_ context.Context, g client.Game) (client.Joining, error) {
	return &brokenBindClient{Recorder: j.rec, roster: g.Roster}, nil
}

type brokenBindClient struct {
	*clienttest.Recorder
	roster *client.Roster
}

func (c *brokenBindClient) Bind(h *world.EntityHandle, _ skin.Skin) {
	c.roster.List(client.Listed{Handle: h, Client: c})
	panic(faultcheck.Expected{Why: "test: adapter failed during Bind"})
}

func TestJoinBindPanicCleanup(t *testing.T) {
	jt := newJoinTest(t, player.NopProvider{}, Config{})
	jt.srv.Listen()
	j := brokenBindJoin{Join: joinLogin("Unbound", ""), rec: clienttest.New()}
	jt.l.Send(j)
	waitForJoinState(t, "connection to close", func() bool { return len(j.rec.CallsTo("CloseConnection")) == 1 })
	done := make(chan error, 1)
	go func() { done <- jt.srv.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close is still waiting for the unspawned player")
	}
	if len(jt.srv.players.roster.Players()) != 0 || jt.srv.PlayerCount() != 0 {
		t.Fatal("failed bind left a player listed or online")
	}
}
