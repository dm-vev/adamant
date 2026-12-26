package java

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
)

func TestCountNetworkNBTElementsChargesRootTag(t *testing.T) {
	if _, err := countNetworkNBTElements([]byte{tagEnd}, 0); !errors.Is(err, nbt.ErrMaxElements) {
		t.Fatalf("limit=0 got err=%v, want ErrMaxElements", err)
	}
	// Root scalar (TAG_Int) must charge 1 element.
	intTag := []byte{0x03, 0, 0, 0, 1}
	if _, err := countNetworkNBTElements(intTag, 0); !errors.Is(err, nbt.ErrMaxElements) {
		t.Fatalf("root int with limit=0 got err=%v, want ErrMaxElements", err)
	}
	used, err := countNetworkNBTElements(intTag, 1)
	if err != nil || used != 1 {
		t.Fatalf("root int with limit=1 got (%d, %v), want (1, nil)", used, err)
	}
	// Empty compound (root tag + TAG_End) charges 2 elements.
	emptyCompound := []byte{tagCompound, tagEnd}
	if _, err := countNetworkNBTElements(emptyCompound, 1); !errors.Is(err, nbt.ErrMaxElements) {
		t.Fatalf("empty compound with limit=1 got err=%v, want ErrMaxElements", err)
	}
	used, err = countNetworkNBTElements(emptyCompound, 2)
	if err != nil || used != 2 {
		t.Fatalf("empty compound with limit=2 got (%d, %v), want (2, nil)", used, err)
	}
}

func TestStatusJSONDropsFaviconOnUTF16Overflow(t *testing.T) {
	// 20000 surrogate-pair runes => 20000 runes (<= 32767) but 40000 UTF-16 code units (> 32767).
	desc := strings.Repeat("\U0001F600", 20000)
	ln, err := Listen("127.0.0.1:0", func() Status {
		return Status{
			Name:        "Adamant",
			Protocol:    777,
			Description: desc,
			Favicon:     "data:image/png;base64,AAAA",
		}
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	nc, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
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
	id, body, err := c.ReadPacket()
	if err != nil || id != 0x00 {
		t.Fatalf("read status response: id=%d err=%v", id, err)
	}
	r := NewReader(body)
	raw := r.StringMax(100000)
	if r.Err() != nil {
		t.Fatalf("decode status json string: %v", r.Err())
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal status json: %v", err)
	}
	if _, hasFavicon := resp["favicon"]; hasFavicon {
		t.Fatal("expected favicon to be dropped when status JSON exceeds 32767 UTF-16 code units")
	}
}

type failingWriteConn struct {
	net.Conn
	err error
}

func (f failingWriteConn) Write([]byte) (int, error) { return 0, f.err }

func TestSetBufferedFalseReturnsFlushError(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	want := errors.New("boom write")
	c := NewConn(failingWriteConn{Conn: a, err: want})
	if err := c.SetBuffered(true); err != nil {
		t.Fatalf("SetBuffered(true) returned %v", err)
	}
	if err := c.WritePacket(0x01, []byte{1, 2, 3}); err != nil {
		t.Fatalf("buffered WritePacket returned %v", err)
	}
	if err := c.SetBuffered(false); !errors.Is(err, want) {
		t.Fatalf("SetBuffered(false) = %v, want %v", err, want)
	}
}
