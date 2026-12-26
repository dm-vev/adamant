package javaadapter

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/world"
)

// TestListenerShowsToJava lists the server for a client of Java Edition
// with the name and players of the host, as one of Bedrock Edition, and
// tells one that joins where to join.
func TestListenerShowsToJava(t *testing.T) {
	addr := freeAddr(t)
	host := testHost{status: server.Status{Name: "Adamant", MaxPlayers: 20}}
	l, err := Config{Address: addr, StatusOnly: true}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, host)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st := queryStatus(t, addr)
	if st.Description.Text != "Adamant" || st.Version.Protocol != -1 ||
		!strings.HasPrefix(st.Version.Name, "Bedrock ") || st.Players.Online != 0 || st.Players.Max != 20 {
		t.Fatalf("status %+v", st)
	}

	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(5 * time.Second))
	c := java.NewConn(nc)
	hs := java.AppendVarInt(nil, 774)
	hs = java.AppendString(hs, "localhost")
	hs = append(hs, 0x63, 0xdd, 2)
	_ = c.WritePacket(0x00, hs)
	_ = c.WritePacket(0x00, append(java.AppendString(nil, "Steve"), make([]byte, 16)...))
	id, fields, err := c.ReadPacket()
	if err != nil || id != 0x00 || !strings.Contains(java.NewReader(fields).String(), "Bedrock Edition") {
		t.Fatalf("login answered %#x %q, %v", id, fields, err)
	}
}

// TestStatusNamesTheJoinableVersions checks that the status and the refusal
// of a client of Java Edition name the versions of Bedrock Edition that may
// join, as the host lists them, and not the release the server implements.
func TestStatusNamesTheJoinableVersions(t *testing.T) {
	addr := freeAddr(t)
	host := testHost{status: server.Status{Name: "Adamant"}, primary: "1.26.60", joinable: []string{"26.50–26.52", "26.60–26.61"}}
	l, err := Config{Address: addr, StatusOnly: true}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, host)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	const want = "1.26.50–1.26.52, 1.26.60–1.26.61"
	if st := queryStatus(t, addr); st.Version.Name != "Bedrock "+want || st.Version.Protocol != -1 {
		t.Errorf("version %+v, want Bedrock %s", st.Version, want)
	}
	if got := loginRefusal(t, addr); !strings.Contains(got, "Bedrock Edition "+want+".") {
		t.Errorf("refusal %q does not name %s", got, want)
	}
}

// TestStatusNamesThePrimaryWithoutJoinable checks that a host that lists no
// joinable version is named by its primary.
func TestStatusNamesThePrimaryWithoutJoinable(t *testing.T) {
	addr := freeAddr(t)
	l, err := Config{Address: addr, StatusOnly: true}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, testHost{primary: "1.26.50"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if st := queryStatus(t, addr); st.Version.Name != "Bedrock 1.26.50" {
		t.Errorf("version name %q, want Bedrock 1.26.50", st.Version.Name)
	}
}

// TestVersionNameFitsTheStatus checks that the name of a host with many
// versions is cut, so that the status stays within the 32767 characters a
// client of Java Edition reads, and stays valid UTF-8.
func TestVersionNameFitsTheStatus(t *testing.T) {
	var joinable []string
	for i := range 2000 {
		joinable = append(joinable, fmt.Sprintf("%d.%d–%d.%d", i, i, i+1, i+1))
	}
	name := versionName("1.26.60", joinable)
	if len(name) > maxVersionName || !utf8.ValidString(name) || !strings.HasPrefix(name, "Bedrock 1.0.0–1.1.1, ") {
		t.Errorf("name of %d bytes %q", len(name), name)
	}
}

// loginRefusal returns the message a client of Java Edition that logs in
// to addr is refused with.
func loginRefusal(t *testing.T, addr string) string {
	t.Helper()
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(5 * time.Second))
	c := java.NewConn(nc)
	hs := java.AppendVarInt(nil, 774)
	hs = java.AppendString(hs, "localhost")
	hs = append(hs, 0x63, 0xdd, 2)
	_ = c.WritePacket(0x00, hs)
	_ = c.WritePacket(0x00, append(java.AppendString(nil, "Steve"), make([]byte, 16)...))
	id, fields, err := c.ReadPacket()
	if err != nil || id != 0x00 {
		t.Fatalf("login answered %#x %q, %v", id, fields, err)
	}
	return java.NewReader(fields).String()
}

// TestListenerCountsThePlayersOfTheHost checks that the status counts the
// players of the host, and that a maximum of 0 shows one more than them.
func TestListenerCountsThePlayersOfTheHost(t *testing.T) {
	addr := freeAddr(t)
	host := testHost{status: server.Status{Name: "Adamant", PlayerCount: 3}}
	l, err := Config{Address: addr, StatusOnly: true}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, host)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if st := queryStatus(t, addr); st.Players.Online != 3 || st.Players.Max != 4 {
		t.Fatalf("status %+v, want 3 of 4 players", st)
	}
}

// TestListenerAcceptsNoJoin checks that Accept blocks until the listener is
// closed, and that it then fails.
func TestListenerAcceptsNoJoin(t *testing.T) {
	l, err := Config{Address: "127.0.0.1:0", StatusOnly: true}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, testHost{})
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		_, err := l.Accept()
		accepted <- err
	}()
	select {
	case err := <-accepted:
		t.Fatalf("Accept returned %v before Close", err)
	case <-time.After(50 * time.Millisecond):
	}
	_ = l.Close()
	select {
	case err := <-accepted:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept after Close returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Accept did not return after Close")
	}
}

// TestListenerFailsOnABoundAddress checks that a listener refuses an address
// it cannot listen on.
func TestListenerFailsOnABoundAddress(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if _, err := (Config{Address: taken.Addr().String(), StatusOnly: true}).Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, testHost{}); err == nil ||
		!strings.HasPrefix(err.Error(), "listen for Java Edition: ") {
		t.Fatalf("listening on a bound address: %v", err)
	}
	if _, err := (Config{Address: taken.Addr().String()}).Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, testHost{}); err == nil ||
		!strings.HasPrefix(err.Error(), "listen for Java Edition: ") {
		t.Fatalf("playable listener on a bound address: %v", err)
	}
}

// TestPlayableListenerAdvertises26_3 verifies that default StatusOnly=false advertises
// 26.1–26.3, echoes supported protocols (775, 776, 777), falls back to primary (777)
// for unsupported clients, and includes deterministic player samples.
func TestPlayableListenerAdvertises26_3(t *testing.T) {
	addr := freeAddr(t)
	host := testHost{
		status:  server.Status{Name: "Adamant Java", PlayerCount: 2, MaxPlayers: 42},
		players: []string{"Notch", "Alex"},
	}
	l, err := Config{Address: addr}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, host)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	st := queryStatus(t, addr)
	if st.Version.Name != "26.1–26.4.1" || st.Version.Protocol != 779 {
		t.Fatalf("version = %+v, want 26.1–26.4.1 / 779", st.Version)
	}
	if st.Description.Text != "Adamant Java" || st.Players.Online != 2 || st.Players.Max != 42 {
		t.Fatalf("status = %+v", st)
	}
	if len(st.Players.Sample) != 2 || st.Players.Sample[0].Name != "Notch" || st.Players.Sample[0].ID == "" {
		t.Fatalf("player sample = %+v", st.Players.Sample)
	}
	for _, proto := range []int32{775, 776, 777, 778, 779} {
		pst := queryStatusAs(t, addr, proto)
		if pst.Version.Protocol != proto || pst.Version.Name != "26.1–26.4.1" {
			t.Errorf("ping proto=%d -> %+v, want echoed %d", proto, pst.Version, proto)
		}
	}
	if old := queryStatusAs(t, addr, 774); old.Version.Protocol != 779 || old.Version.Name != "26.1–26.4.1" {
		t.Errorf("ping proto=774 -> %+v, want fallback 779", old.Version)
	}
}

func TestPlayableListenerCustomProtocolRange(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	p776, _ := versions.ByNumber(776)
	addr := freeAddr(t)
	l, err := Config{
		Address:   addr,
		Protocols: []*versions.Protocol{p775, p776},
		Primary:   p775,
	}.Listener(server.Config{Log: slog.New(slog.DiscardHandler)}, testHost{status: server.Status{Name: "Adamant"}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	for _, proto := range []int32{775, 776} {
		st := queryStatusAs(t, addr, proto)
		if st.Version.Protocol != proto || st.Version.Name != "26.1–26.2" {
			t.Errorf("ping proto=%d -> %+v, want echoed %d / 26.1–26.2", proto, st.Version, proto)
		}
	}
	if st := queryStatusAs(t, addr, 777); st.Version.Protocol != 775 || st.Version.Name != "26.1–26.2" {
		t.Errorf("ping proto=777 -> %+v, want primary 775 / 26.1–26.2", st.Version)
	}
}

func queryStatusAs(t *testing.T, addr string, protocol int32) javaStatus {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(5 * time.Second))
	c := java.NewConn(nc)
	hs := java.AppendVarInt(nil, protocol)
	hs = java.AppendString(hs, "localhost")
	hs = append(hs, 0x63, 0xdd, 1)
	if err := c.WritePacket(0x00, hs); err != nil {
		t.Fatal(err)
	}
	if err := c.WritePacket(0x00, nil); err != nil {
		t.Fatal(err)
	}
	id, fields, err := c.ReadPacket()
	if err != nil || id != 0x00 {
		t.Fatalf("status packet = %#x, err=%v", id, err)
	}
	raw := java.NewReader(fields).String()
	var st javaStatus
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return st
}

// javaStatus is the part of the status of the server a test reads.
type javaStatus struct {
	Version struct {
		Name     string
		Protocol int32
	}
	Players struct {
		Online, Max int
		Sample      []java.StatusPlayer
	}
	Description struct{ Text string }
	Favicon     string
}

// queryStatus asks the listener on addr for its status as a client of Java
// Edition does.
func queryStatus(t *testing.T, addr string) javaStatus {
	t.Helper()
	status, _, err := java.QueryStatus(addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var st javaStatus
	if err := json.Unmarshal(status, &st); err != nil {
		t.Fatalf("status %s: %v", status, err)
	}
	return st
}

// freeAddr returns a TCP address on the loopback that nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()
	return addr
}

// testHost is a Host of a fixed status, with no players and no world.
type testHost struct {
	status   server.Status
	primary  string
	joinable []string
	players  []string
}

func (h testHost) Status() server.Status  { return h.status }
func (h testHost) PlayerNames() []string  { return h.players }
func (h testHost) World() *world.World    { return nil }
func (h testHost) WhitelistEnabled() bool { return false }
func (h testHost) GameVersions() (string, []string) {
	if h.primary == "" {
		return "1.26.60", nil
	}
	return h.primary, h.joinable
}

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFaviconValidationAndStatusResponse(t *testing.T) {
	dir := t.TempDir()
	goodPNG := makeTestPNG(t, 64, 64)
	goodPath := filepath.Join(dir, "good.png")
	if err := os.WriteFile(goodPath, goodPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	wantURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(goodPNG)
	if got := loadFavicon(goodPath, slog.New(slog.DiscardHandler)); got != wantURI {
		t.Fatalf("loadFavicon(good) mismatch: len=%d want=%d", len(got), len(wantURI))
	}

	// Wrong dimensions rejected.
	badDimPath := filepath.Join(dir, "32x32.png")
	if err := os.WriteFile(badDimPath, makeTestPNG(t, 32, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadFavicon(badDimPath, slog.New(slog.DiscardHandler)); got != "" {
		t.Fatalf("loadFavicon(32x32) = %q, want empty", got)
	}

	// Corrupt PNG rejected.
	badPNGPath := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(badPNGPath, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadFavicon(badPNGPath, slog.New(slog.DiscardHandler)); got != "" {
		t.Fatalf("loadFavicon(bad) = %q, want empty", got)
	}

	// Both StatusOnly and playable listeners serve the favicon field.
	for _, statusOnly := range []bool{false, true} {
		addr := freeAddr(t)
		l, err := Config{Address: addr, StatusOnly: statusOnly, Icon: goodPath}.Listener(
			server.Config{Log: slog.New(slog.DiscardHandler)},
			testHost{status: server.Status{Name: "IconTest", MaxPlayers: 10}},
		)
		if err != nil {
			t.Fatal(err)
		}
		st := queryStatus(t, addr)
		_ = l.Close()
		if st.Favicon != wantURI {
			t.Fatalf("statusOnly=%t: favicon len=%d, want %d", statusOnly, len(st.Favicon), len(wantURI))
		}
	}

	// Listener drops favicon when combined status JSON exceeds Java's 32767-char limit.
	addr := freeAddr(t)
	jl, err := java.Listen(addr, func() java.Status {
		return java.Status{
			Name:        "Test",
			Protocol:    777,
			Description: strings.Repeat("a", 32600),
			Favicon:     wantURI,
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer jl.Close()
	st := queryStatus(t, addr)
	if st.Favicon != "" {
		t.Fatalf("oversized status kept favicon (%d bytes)", len(st.Favicon))
	}
}
