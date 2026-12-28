package java

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
)

func TestReadPacketMaxEnforcesMaxUncompressedOnUncompressedFrames(t *testing.T) {
	t.Run("compression_off", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()
		srv := NewConn(c1)
		cli := NewConn(c2)
		srv.SetMaxUncompressedPacket(64)

		go func() {
			_ = cli.WritePacket(0x01, bytes.Repeat([]byte{'a'}, 100))
		}()

		_ = c1.SetReadDeadline(time.Now().Add(time.Second))
		if _, _, err := srv.ReadPacket(); !errors.Is(err, errFrame) {
			t.Fatalf("ReadPacket() err = %v, want errFrame", err)
		}
	})

	t.Run("compression_on_uncompressed_frame", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()
		srv := NewConn(c1)
		cli := NewConn(c2)
		srv.SetCompression(256)
		cli.SetCompression(256)
		srv.SetMaxUncompressedPacket(64)

		go func() {
			// Below threshold (256), so sent with dataLength=0 (uncompressed),
			// but exceeds maxUncompressed (64).
			_ = cli.WritePacket(0x01, bytes.Repeat([]byte{'b'}, 100))
		}()

		_ = c1.SetReadDeadline(time.Now().Add(time.Second))
		if _, _, err := srv.ReadPacket(); !errors.Is(err, errFrame) {
			t.Fatalf("ReadPacket() err = %v, want errFrame", err)
		}
	})
}

func TestRemoteIPNormalizesIPv4MappedAndIPv6Slash64(t *testing.T) {
	v4 := remoteIP(&net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 1111})
	mapped := remoteIP(&net.TCPAddr{IP: net.ParseIP("::ffff:192.0.2.1"), Port: 2222})
	if v4 != "192.0.2.1/32" {
		t.Fatalf("IPv4 key = %q, want 192.0.2.1/32", v4)
	}
	if mapped != v4 {
		t.Fatalf("IPv4-mapped IPv6 key = %q, want %q", mapped, v4)
	}

	v6a := remoteIP(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:2::1"), Port: 1111})
	v6b := remoteIP(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:2:dead:beef::99"), Port: 2222})
	v6c := remoteIP(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:3::1"), Port: 3333})
	if v6a != "2001:db8:1:2::/64" {
		t.Fatalf("IPv6 key = %q, want 2001:db8:1:2::/64", v6a)
	}
	if v6a != v6b {
		t.Fatalf("same /64 keys differ: %q vs %q", v6a, v6b)
	}
	if v6a == v6c {
		t.Fatalf("different /64 keys collided: %q", v6a)
	}
}

func TestReaderSetMaxNBTElementsAndListTagEnd(t *testing.T) {
	items := make([]map[string]any, 40)
	for i := range items {
		items[i] = map[string]any{}
	}
	w := NewWriter()
	if err := w.NetworkNBT(map[string]any{"items": items}); err != nil {
		t.Fatal(err)
	}

	r := NewReader(w.B)
	r.SetMaxNBTElements(32)
	_ = r.NetworkNBT()
	if !errors.Is(r.Err(), nbt.ErrMaxElements) {
		t.Fatalf("tight budget err = %v, want nbt.ErrMaxElements", r.Err())
	}

	// TAG_List (0x09) with elemTag=TAG_End (0x00) and non-zero length must fail.
	badList := []byte{0x09, 0x00, 0x00, 0x00, 0x00, 0x05}
	r2 := NewReader(badList)
	_ = r2.NetworkNBT()
	if r2.Err() == nil {
		t.Fatal("expected error for TAG_List of TAG_End with non-zero length")
	}
}
