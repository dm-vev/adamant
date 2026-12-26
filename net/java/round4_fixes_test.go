package java

import (
	"net"
	"testing"
	"time"
)

func TestRound4ListenerNilStatusProviderDoesNotPanicOrLeak(t *testing.T) {
	ln, err := Listen("127.0.0.1:0", nil)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	if got := queryStatusWithProtocol(t, ln.Addr().String(), 777); got != 777 {
		t.Fatalf("nil StatusProvider protocol = %d, want echoed 777", got)
	}

	deadline := time.Now().Add(time.Second)
	for len(ln.handshakes) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(ln.handshakes) != 0 {
		t.Fatalf("handshake slots leaked: %d", len(ln.handshakes))
	}
}

func TestRound4ListenerPanickingStatusProviderRecoversAndReleases(t *testing.T) {
	ln, err := Listen("127.0.0.1:0", func() Status {
		panic("boom")
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	nc, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(2 * time.Second))

	c := NewConn(nc)
	hs := AppendVarInt(nil, 777)
	hs = AppendString(hs, "localhost")
	hs = append(hs, 0x63, 0xDD)
	hs = AppendVarInt(hs, stateStatus)
	if err := c.WritePacket(0x00, hs); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	if err := c.WritePacket(0x00, nil); err != nil {
		t.Fatalf("write status request: %v", err)
	}
	if _, _, err := c.ReadPacket(); err == nil {
		t.Fatal("expected connection to close on panicking status provider")
	}

	deadline := time.Now().Add(time.Second)
	for len(ln.handshakes) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(ln.handshakes) != 0 {
		t.Fatalf("handshake slots leaked after panic: %d", len(ln.handshakes))
	}
}
