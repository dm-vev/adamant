package session

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

func sendHandshakeAndLoginStart(t *testing.T, addr string, protocol int32, name string, uid [16]byte) *java.Conn {
	t.Helper()
	nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nc.Close() })
	_ = nc.SetDeadline(time.Now().Add(5 * time.Second))
	c := java.NewConn(nc)

	if err := v777.WritePacket(c, &v777.HandshakeIntentionPacket{
		ProtocolVersion: protocol,
		HostName:        "127.0.0.1",
		Port:            25565,
		Intention:       v777.IntentionLogin,
	}); err != nil {
		t.Fatal(err)
	}
	if err := v777.WritePacket(c, &v777.LoginHelloC2SPacket{Name: name, ProfileID: uid}); err != nil {
		t.Fatal(err)
	}
	return c
}

func driveConfigurationClient(t *testing.T, c *java.Conn, lang string, viewDist uint8) (brand string, regNames []string, gotTags bool) {
	t.Helper()
	if err := v777.WritePacket(c, &v777.ConfigClientInformationPacket{
		Language:     lang,
		ViewDistance: viewDist,
		MainHand:     v777.ArmLeft,
	}); err != nil {
		t.Fatal(err)
	}

	for {
		id, body, err := c.ReadPacket()
		if err != nil {
			t.Fatalf("config read: %v", err)
		}
		r := java.NewReader(body)
		switch id {
		case v777.ConfigS2CCustomPayload:
			var pk v777.ConfigCustomPayloadS2CPacket
			pk.Decode(r)
			if pk.Channel == "minecraft:brand" {
				brand = java.NewReader(pk.Data).String()
			}
		case v777.ConfigS2CSelectKnownPacks:
			var pk v777.ConfigSelectKnownPacksS2CPacket
			pk.Decode(r)
			if err := v777.WritePacket(c, &v777.ConfigSelectKnownPacksC2SPacket{Packs: pk.Packs}); err != nil {
				t.Fatal(err)
			}
		case v777.ConfigS2CRegistryData:
			var pk v777.ConfigRegistryDataPacket
			pk.Decode(r)
			regNames = append(regNames, pk.Registry)
		case v777.ConfigS2CUpdateTags:
			gotTags = true
			return brand, regNames, gotTags
		default:
			t.Fatalf("unexpected config packet %#x", id)
		}
	}
}

func TestListenerOfflineLoginConfigAndStartPlay(t *testing.T) {
	l, err := Listen("127.0.0.1:0", ListenConfig{
		Log:                  slog.New(slog.DiscardHandler),
		AuthEnabled:          false,
		CompressionThreshold: 128,
		MaxPlayers:           20,
		MaxChunkRadius:       12,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if p, jv := l.GameVersions(); p != "26.4.1" || !slices.Equal(jv, []string{"26.1–26.1.2", "26.2", "26.3", "26.4", "26.4.1"}) {
		t.Fatalf("GameVersions = (%q, %v)", p, jv)
	}

	clientUID := [16]byte{1, 2, 3, 4}
	cli := sendHandshakeAndLoginStart(t, l.Addr().String(), v777.ProtocolVersion, "OfflineAlex", clientUID)

	// Expect compression -> LoginFinished -> send LoginAcknowledged.
	id, body, err := cli.ReadPacket()
	if err != nil || id != v777.LoginS2CCompression {
		t.Fatalf("expected LoginCompression, got (%#x, %v)", id, err)
	}
	var comp v777.LoginCompressionPacket
	comp.Decode(java.NewReader(body))
	cli.SetCompression(int(comp.Threshold))

	id, body, err = cli.ReadPacket()
	if err != nil || id != v777.LoginS2CFinished {
		t.Fatalf("expected LoginFinished, got (%#x, %v)", id, err)
	}
	var fin v777.LoginFinishedPacket
	fin.Decode(java.NewReader(body))
	wantOffUUID := java.OfflineUUID("OfflineAlex")
	if fin.Profile.ID != wantOffUUID || fin.Profile.Name != "OfflineAlex" {
		t.Fatalf("offline LoginFinished profile = %+v", fin.Profile)
	}
	if err := v777.WritePacket(cli, &v777.LoginAcknowledgedPacket{}); err != nil {
		t.Fatal(err)
	}

	// Configuration state BEFORE Listener.Accept returns Join.
	brand, regNames, gotTags := driveConfigurationClient(t, cli, "de_DE", 8)
	if brand != "Adamant" || len(regNames) != javadata.SynchronizedRegistryCount || !gotTags {
		t.Fatalf("config state mismatch: brand=%q regs=%d tags=%v", brand, len(regNames), gotTags)
	}

	join, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	login := join.Login()
	if login.Identity.Name != "OfflineAlex" || login.Identity.Authenticated || login.Identity.UUID != uuid.UUID(wantOffUUID) {
		t.Fatalf("Join.Login Identity = %+v", login.Identity)
	}
	if login.Locale == language.Und || !strings.HasPrefix(login.Locale.String(), "de") {
		t.Fatalf("Join.Login Locale = %v, want German tag", login.Locale)
	}

	w := world.Config{Dim: world.Overworld}.New()
	defer w.Close()

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		id, _, err := cli.ReadPacket()
		if err != nil || id != v777.ConfigS2CFinishConfiguration {
			t.Errorf("expected FinishConfiguration, got (%#x, %v)", id, err)
			return
		}
		_ = v777.WritePacket(cli, &v777.ConfigFinishAckPacket{})
	}()

	joining, err := join.Start(context.Background(), client.Game{
		Name:           "Adamant Test",
		Level:          w,
		World:          w,
		MaxChunkRadius: 12,
	})
	if err != nil {
		t.Fatalf("join.Start: %v", err)
	}
	<-clientDone
	defer joining.CloseConnection()

	// Verify initial Play S2C sequence.
	var gotPlayIDs []int32
	for range 10 {
		pid, pbody, err := cli.ReadPacket()
		if err != nil {
			t.Fatalf("read initial play packet: %v", err)
		}
		gotPlayIDs = append(gotPlayIDs, pid)
		if pid == v777.PlayS2CLogin {
			var lp v777.PlayS2CLoginPacket
			lp.Decode(java.NewReader(pbody))
			if lp.PlayerID != selfEntityID || lp.ChunkRadius != 8 || lp.CommonPlayerSpawnInfo.Dimension != "minecraft:overworld" {
				t.Fatalf("PlayS2CLogin = %+v", lp)
			}
		}
	}
	wantPlay := []int32{
		v777.PlayS2CLogin,
		v777.PlayS2CSetDefaultSpawnPosition,
		v777.PlayS2CChangeDifficulty,
		v777.PlayS2CPlayerAbilities,
		v777.PlayS2CSetHeldSlot,
		v777.PlayS2CUpdateRecipes,
		v777.PlayS2CRecipeBookSettings,
		v777.PlayS2CRecipeBookAdd,
		v777.PlayS2CSetChunkCacheCenter,
		v777.PlayS2CGameEvent,
	}
	if !slices.Equal(gotPlayIDs, wantPlay) {
		t.Fatalf("initial play packets = %#x, want %#x", gotPlayIDs, wantPlay)
	}
}

func TestListenerOnlineAuthRSAEncryptionAndHasJoined(t *testing.T) {
	mojangUID := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	mockMojang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session/minecraft/hasJoined" || r.URL.Query().Get("username") != "Notch" || r.URL.Query().Get("serverId") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":   strings.ReplaceAll(mojangUID.String(), "-", ""),
			"name": "Notch",
			"properties": []map[string]string{{
				"name":      "textures",
				"value":     "dGV4dHVyZQ==",
				"signature": "c2ln",
			}},
		})
	}))
	defer mockMojang.Close()

	l, err := Listen("127.0.0.1:0", ListenConfig{
		Log:                  slog.New(slog.DiscardHandler),
		AuthEnabled:          true,
		CompressionThreshold: -1,
		SessionServerURL:     mockMojang.URL,
		SessionHTTPClient:    mockMojang.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	cli := sendHandshakeAndLoginStart(t, l.Addr().String(), v777.ProtocolVersion, "Notch", [16]byte{})

	id, body, err := cli.ReadPacket()
	if err != nil || id != v777.LoginS2CHello {
		t.Fatalf("expected LoginHelloS2C, got (%#x, %v)", id, err)
	}
	var hello v777.LoginHelloS2CPacket
	hello.Decode(java.NewReader(body))
	if !hello.ShouldAuthenticate || len(hello.PublicKey) == 0 || len(hello.Challenge) != 4 {
		t.Fatalf("unexpected LoginHelloS2C: %+v", hello)
	}

	pubAny, err := x509.ParsePKIXPublicKey(hello.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := pubAny.(*rsa.PublicKey)
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encSecret, err := rsa.EncryptPKCS1v15(rand.Reader, pub, secret)
	if err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encToken, err := rsa.EncryptPKCS1v15(rand.Reader, pub, hello.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	if err := v777.WritePacket(cli, &v777.LoginKeyPacket{KeyBytes: encSecret, EncryptedChallenge: encToken}); err != nil {
		t.Fatal(err)
	}
	if err := cli.EnableEncryption(secret); err != nil {
		t.Fatal(err)
	}

	id, body, err = cli.ReadPacket()
	if err != nil || id != v777.LoginS2CFinished {
		t.Fatalf("expected encrypted LoginFinished, got (%#x, %v)", id, err)
	}
	var fin v777.LoginFinishedPacket
	fin.Decode(java.NewReader(body))
	if fin.Profile.ID != [16]byte(mojangUID) || len(fin.Profile.Properties) != 1 || fin.Profile.Properties[0].Signature.Val != "c2ln" {
		t.Fatalf("authenticated profile = %+v", fin.Profile)
	}
	_ = v777.WritePacket(cli, &v777.LoginAcknowledgedPacket{})
	driveConfigurationClient(t, cli, "en_US", 10)

	join, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	login := join.Login()
	if !login.Identity.Authenticated || login.Identity.UUID != mojangUID || login.Identity.Name != "Notch" {
		t.Fatalf("online Identity = %+v", login.Identity)
	}

	// Verify Reject sends ConfigDisconnectPacket and releases slot cleanly.
	join.Reject(text.Literal("Maintenance"))
	id, body, err = cli.ReadPacket()
	if err != nil || id != v777.ConfigS2CDisconnect {
		t.Fatalf("expected ConfigDisconnect, got (%#x, %v)", id, err)
	}
	var dp v777.ConfigDisconnectPacket
	dp.Decode(java.NewReader(body))
	tag, _ := dp.Reason.(map[string]any)
	if tag["text"] != "Maintenance" {
		t.Fatalf("ConfigDisconnect reason = %#v", dp.Reason)
	}
}

type mockAdmission struct {
	deny   bool
	bypass bool
}

func (m mockAdmission) Allow(_ net.Addr, id client.Identity, _ client.Profile) (string, bool) {
	if m.deny {
		return "Banned from server.", false
	}
	return "", true
}

func (m mockAdmission) BypassesPlayerLimit(client.Identity) bool { return m.bypass }

func TestListenerProtocolMismatchAllowerAndMaxPlayers(t *testing.T) {
	l, err := Listen("127.0.0.1:0", ListenConfig{
		Log:                  slog.New(slog.DiscardHandler),
		AuthEnabled:          false,
		CompressionThreshold: -1,
		MaxPlayers:           1,
		Allower:              mockAdmission{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	// Protocol mismatch sends LoginDisconnectPacket naming supported Java versions.
	bad := sendHandshakeAndLoginStart(t, l.Addr().String(), 767, "OldClient", [16]byte{})
	id, body, err := bad.ReadPacket()
	if err != nil || id != v777.LoginS2CDisconnect {
		t.Fatalf("mismatch response = (%#x, %v)", id, err)
	}
	var disc v777.LoginDisconnectPacket
	disc.Decode(java.NewReader(body))
	if !strings.Contains(disc.ReasonJSON, "Minecraft: Java Edition 26.1–26.4.1") {
		t.Fatalf("mismatch reason = %q", disc.ReasonJSON)
	}

	// Fill the single player slot.
	c1 := sendHandshakeAndLoginStart(t, l.Addr().String(), v777.ProtocolVersion, "First", [16]byte{})
	id, _, _ = c1.ReadPacket() // LoginFinished
	if id != v777.LoginS2CFinished {
		t.Fatalf("c1 id = %#x", id)
	}
	_ = v777.WritePacket(c1, &v777.LoginAcknowledgedPacket{})
	driveConfigurationClient(t, c1, "en_US", 8)
	j1, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}

	// Second player hits MaxPlayers == 1.
	c2 := sendHandshakeAndLoginStart(t, l.Addr().String(), v777.ProtocolVersion, "Second", [16]byte{})
	id, body, err = c2.ReadPacket()
	if err != nil || id != v777.LoginS2CDisconnect {
		t.Fatalf("full server response = (%#x, %v)", id, err)
	}
	disc.Decode(java.NewReader(body))
	if !strings.Contains(disc.ReasonJSON, "full") {
		t.Fatalf("full server reason = %q", disc.ReasonJSON)
	}

	// Rejecting first player releases the slot for a new connection.
	j1.Reject(text.Literal("bye"))
	c3 := sendHandshakeAndLoginStart(t, l.Addr().String(), v777.ProtocolVersion, "Third", [16]byte{})
	id, _, err = c3.ReadPacket()
	if err != nil || id != v777.LoginS2CFinished {
		t.Fatalf("expected slot freed after Reject, got (%#x, %v)", id, err)
	}
	_ = v777.WritePacket(c3, &v777.LoginAcknowledgedPacket{})
	driveConfigurationClient(t, c3, "en_US", 8)
	j3, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	// Cancelled ctx on Start leaves connection open so Reject can follow.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := j3.Start(ctx, client.Game{}); err == nil {
		t.Fatal("expected Start to fail when ctx already cancelled")
	}
	j3.Reject(text.Literal("timed out"))
}

func driveConfigurationWithPack(t *testing.T, c *java.Conn, wire *codec.Codec, knownPackVersion string) (hasFullRegistryNBT bool, packVersionSeen string) {
	t.Helper()
	idPayload, _ := wire.WireID(codec.StateConfig, v777.ConfigS2CCustomPayload)
	idKnownPacks, _ := wire.WireID(codec.StateConfig, v777.ConfigS2CSelectKnownPacks)
	idRegData, _ := wire.WireID(codec.StateConfig, v777.ConfigS2CRegistryData)
	idUpdateTags, _ := wire.WireID(codec.StateConfig, v777.ConfigS2CUpdateTags)
	gotInfo := false
	for {
		id, body, err := c.ReadPacket()
		if err != nil {
			t.Fatalf("read config packet: %v", err)
		}
		r := java.NewReader(body)
		switch id {
		case idPayload:
		case idKnownPacks:
			var pk v777.ConfigSelectKnownPacksS2CPacket
			pk.Decode(r)
			if len(pk.Packs) > 0 {
				packVersionSeen = pk.Packs[0].Version
			}
			if !gotInfo {
				gotInfo = true
				_ = wire.WritePacket(c, codec.StateConfig, &v777.ConfigClientInformationPacket{
					Language:     "en_US",
					ViewDistance: 8,
					MainHand:     v777.ArmRight,
				})
			}
			var packs []v777.KnownPack
			if knownPackVersion != "" {
				packs = []v777.KnownPack{{Namespace: "minecraft", ID: "core", Version: knownPackVersion}}
			}
			_ = wire.WritePacket(c, codec.StateConfig, &v777.ConfigSelectKnownPacksC2SPacket{Packs: packs})
		case idRegData:
			var pk v777.ConfigRegistryDataPacket
			pk.Decode(r)
			for _, e := range pk.Entries {
				if e.Data.Set {
					hasFullRegistryNBT = true
					break
				}
			}
		case idUpdateTags:
			return hasFullRegistryNBT, packVersionSeen
		}
	}
}

func TestListenerMultiVersionKnownPacksAndAllowedFiltering(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	p776, _ := versions.ByNumber(776)
	l, err := Listen("127.0.0.1:0", ListenConfig{
		Log:                  slog.New(slog.DiscardHandler),
		AuthEnabled:          false,
		CompressionThreshold: -1,
		Allowed:              []*versions.Protocol{p775, p776},
		Primary:              p776,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if p, jv := l.GameVersions(); p != "26.2" || !slices.Equal(jv, []string{"26.1–26.1.2", "26.2"}) {
		t.Fatalf("GameVersions = (%q, %v)", p, jv)
	}

	// 777 is rejected because only 775 & 776 are allowed.
	bad := sendHandshakeAndLoginStart(t, l.Addr().String(), 777, "TooNew", [16]byte{})
	id, body, err := bad.ReadPacket()
	if err != nil || id != v777.LoginS2CDisconnect {
		t.Fatalf("expected LoginDisconnect for disallowed 777, got (%#x, %v)", id, err)
	}
	var disc v777.LoginDisconnectPacket
	disc.Decode(java.NewReader(body))
	if !strings.Contains(disc.ReasonJSON, "26.1–26.2") {
		t.Fatalf("mismatch reason = %q, want 26.1–26.2", disc.ReasonJSON)
	}

	// 775 client reporting exact core pack 26.1.2 skips full registry NBT entries.
	cExact := sendHandshakeAndLoginStart(t, l.Addr().String(), 775, "Exact775", [16]byte{})
	id, _, _ = cExact.ReadPacket()
	if id != v777.LoginS2CFinished {
		t.Fatalf("cExact id = %#x", id)
	}
	_ = v777.WritePacket(cExact, &v777.LoginAcknowledgedPacket{})
	hasNBT, packVer := driveConfigurationWithPack(t, cExact, codec.V775, "26.1.2")
	if packVer != "26.1.2" || hasNBT {
		t.Fatalf("775 exact pack: packVer=%q hasNBT=%v, want 26.1.2 / false", packVer, hasNBT)
	}
	j1, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if j1.(*javaJoin).proto.Number != 775 {
		t.Fatalf("join1 proto = %d, want 775", j1.(*javaJoin).proto.Number)
	}
	j1.Reject(text.Literal("ok"))

	// 775 client reporting older pack 26.1 receives full NBT registries.
	cOld := sendHandshakeAndLoginStart(t, l.Addr().String(), 775, "Old775", [16]byte{})
	_, _, _ = cOld.ReadPacket()
	_ = v777.WritePacket(cOld, &v777.LoginAcknowledgedPacket{})
	hasNBT, packVer = driveConfigurationWithPack(t, cOld, codec.V775, "26.1")
	if packVer != "26.1.2" || !hasNBT {
		t.Fatalf("775 older pack 26.1: packVer=%q hasNBT=%v, want 26.1.2 / true", packVer, hasNBT)
	}
	j2, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	j2.Reject(text.Literal("ok"))

	// 776 client joins with 26.2 table & codec.
	c776 := sendHandshakeAndLoginStart(t, l.Addr().String(), 776, "Client776", [16]byte{})
	_, _, _ = c776.ReadPacket()
	_ = v777.WritePacket(c776, &v777.LoginAcknowledgedPacket{})
	_, packVer = driveConfigurationWithPack(t, c776, codec.V776, "26.2")
	if packVer != "26.2" {
		t.Fatalf("776 packVer = %q, want 26.2", packVer)
	}
	j3, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if j3.(*javaJoin).proto.Number != 776 {
		t.Fatalf("join3 proto = %d, want 776", j3.(*javaJoin).proto.Number)
	}
	j3.Reject(text.Literal("ok"))
}
