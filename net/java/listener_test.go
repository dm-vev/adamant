package java

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

func queryStatusWithProtocol(t *testing.T, addr string, clientProto int32) int32 {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(2 * time.Second))

	c := NewConn(nc)
	hs := AppendVarInt(nil, clientProto)
	hs = AppendString(hs, "localhost")
	hs = append(hs, 0x63, 0xDD)
	hs = AppendVarInt(hs, stateStatus)
	if err := c.WritePacket(0x00, hs); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	if err := c.WritePacket(0x00, nil); err != nil {
		t.Fatalf("write status request: %v", err)
	}

	id, body, err := c.ReadPacket()
	if err != nil || id != 0x00 {
		t.Fatalf("read status response: id=%d err=%v", id, err)
	}
	r := NewReader(body)
	raw := r.String()
	if r.Err() != nil {
		t.Fatalf("parse status string: %v", r.Err())
	}

	var parsed struct {
		Version struct {
			Protocol int32 `json:"protocol"`
		} `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal status json: %v", err)
	}

	ping := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	if err := c.WritePacket(0x01, ping); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	pid, pong, err := c.ReadPacket()
	if err != nil || pid != 0x01 || string(pong) != string(ping) {
		t.Fatalf("pong = (0x%02X, %x, %v)", pid, pong, err)
	}
	return parsed.Version.Protocol
}

func TestListenerSupportedProtocolsStatus(t *testing.T) {
	ln, err := Listen("127.0.0.1:0", func() Status {
		return Status{
			Name:               "Adamant",
			Protocol:           777,
			SupportedProtocols: []int32{775, 776, 777},
			Description:        "Multi-version Java test",
			Online:             3,
			Max:                20,
		}
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	addr := ln.Addr().String()
	for _, tc := range []struct {
		client int32
		want   int32
	}{
		{775, 775},
		{776, 776},
		{777, 777},
		{774, 777},
	} {
		if got := queryStatusWithProtocol(t, addr, tc.client); got != tc.want {
			t.Fatalf("client protocol %d got status protocol %d, want %d", tc.client, got, tc.want)
		}
	}

	if _, _, err := QueryStatus(addr, 2*time.Second); err != nil {
		t.Fatalf("QueryStatus: %v", err)
	}
}

func TestListenerZeroProtocolEchoesClient(t *testing.T) {
	ln, err := Listen("127.0.0.1:0", func() Status {
		return Status{Name: "Adamant", Protocol: 0, Description: "Wildcard"}
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	if got := queryStatusWithProtocol(t, ln.Addr().String(), 774); got != 774 {
		t.Fatalf("wildcard status protocol = %d, want 774", got)
	}
}
