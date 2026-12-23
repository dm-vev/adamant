package session

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/google/uuid"
)

// TestListenerOnlineLogin264And2641 verifies the full Java 26.4 (778) and
// 26.4.1 (779) X25519 + HKDF-SHA256 + ApplyOptions/OptionsApplied + deferred
// compression login handshake end-to-end over TCP.
func TestListenerOnlineLogin264And2641(t *testing.T) {
	for _, protoNum := range []int32{778, 779} {
		t.Run(fmt.Sprintf("v%d", protoNum), func(t *testing.T) {
			proto, ok := versions.ByNumber(protoNum)
			if !ok {
				t.Fatalf("missing protocol %d", protoNum)
			}
			onlineUID := uuid.New()
			var gotServerID string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotServerID = r.URL.Query().Get("serverId")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":   fmt.Sprintf("%x", onlineUID[:]),
					"name": "DeepFreeze",
				})
			}))
			defer srv.Close()

			l, err := Listen("127.0.0.1:0", ListenConfig{
				Log:                  slog.New(slog.DiscardHandler),
				AuthEnabled:          true,
				CompressionThreshold: 64,
				Allowed:              []*versions.Protocol{proto},
				Primary:              proto,
				SessionServerURL:     srv.URL,
				SessionHTTPClient:    srv.Client(),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()

			cli := sendHandshakeAndLoginStart(t, l.Addr().String(), protoNum, "DeepFreeze", [16]byte{})

			// 1. Read ClientboundKeyPacket (0x01).
			id, body, err := cli.ReadPacket()
			if err != nil || id != v777.LoginS2CHello {
				t.Fatalf("expected LoginS2CKey, got (%#x, %v)", id, err)
			}
			var keyReq codec.LoginKeyS2C264Packet
			r := java.NewReader(body)
			keyReq.Decode(r)
			if r.Err() != nil || r.Len() != 0 || !keyReq.ShouldAuthenticate {
				t.Fatalf("invalid LoginKeyS2C264Packet: %+v err=%v rem=%d", keyReq, r.Err(), r.Len())
			}

			// 2. Client generates X25519 keypair, derives session keys, and sends ServerboundKeyPacket (0x01).
			cliPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			cliPubDER, err := x509.MarshalPKIXPublicKey(cliPriv.PublicKey())
			if err != nil {
				t.Fatal(err)
			}
			keys := deriveClientSessionKeys264(t, cliPriv, cliPubDER, keyReq.ServerKey, keyReq.ServerID, "DeepFreeze", protoNum, keyReq.Salt, true)
			if err := proto.Wire.WritePacket(cli, codec.StateLogin, &codec.LoginKeyC2S264Packet{
				ClientKey: cliPubDER,
				Signature: keys.integrity,
			}); err != nil {
				t.Fatal(err)
			}

			// 3. Read ClientboundApplyOptionsPacket (0x06, encryption=1).
			id, body, err = cli.ReadPacket()
			if err != nil || id != codec.LoginS2CApplyOptions {
				t.Fatalf("expected ApplyOptions (0x06), got (%#x, %v)", id, err)
			}
			if len(body) != 1 || body[0] != codec.LoginOptionEncryption {
				t.Fatalf("ApplyOptions body = %x, want [01]", body)
			}
			// Client replies OptionsApplied (0x05) unencrypted, then enables encryption.
			if err := cli.WritePacket(codec.LoginC2SOptionsApplied, nil); err != nil {
				t.Fatal(err)
			}
			if err := cli.EnableEncryptionPair(keys.s2cKey[:], keys.s2cIV[:], keys.c2sKey[:], keys.c2sIV[:]); err != nil {
				t.Fatal(err)
			}

			// 4. Encrypted SetupCompression (0x03) -> LoginFinished (0x02, with options=0x02).
			id, body, err = cli.ReadPacket()
			if err != nil || id != v777.LoginS2CCompression {
				t.Fatalf("expected SetupCompression (0x03), got (%#x, %v)", id, err)
			}
			id, body, err = cli.ReadPacket()
			if err != nil || id != v777.LoginS2CFinished {
				t.Fatalf("expected LoginFinished (0x02), got (%#x, %v)", id, err)
			}
			var fin codec.LoginFinished264Packet
			fr := java.NewReader(body)
			fin.Decode(fr)
			if fr.Err() != nil || fr.Len() != 0 {
				t.Fatalf("invalid LoginFinished264Packet: err=%v rem=%d", fr.Err(), fr.Len())
			}
			if fin.Profile.Name != "DeepFreeze" || uuid.UUID(fin.Profile.ID) != onlineUID || fin.Options != codec.LoginOptionCompression {
				t.Fatalf("LoginFinished264Packet = %+v, want DeepFreeze/%s opts=2", fin, onlineUID)
			}
			if gotServerID != keys.authDigest {
				t.Fatalf("hasJoined serverId = %q, want %q", gotServerID, keys.authDigest)
			}

			// 5. Client sends LoginAcknowledged (still uncompressed), then enables compression.
			if err := cli.WritePacket(v777.LoginC2SAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			cli.SetCompression(64)

			// Verify encrypted+compressed Configuration packets arrive cleanly.
			id, body, err = cli.ReadPacket()
			if err != nil || id != v777.ConfigS2CCustomPayload {
				t.Fatalf("expected encrypted+compressed config brand packet, got (%#x, %v)", id, err)
			}
			_ = cli.Close()
		})
	}
}

type clientKeys264 struct {
	s2cKey, c2sKey [16]byte
	s2cIV, c2sIV   [16]byte
	integrity      [32]byte
	authDigest     string
}

func deriveClientSessionKeys264(t *testing.T, cliPriv *ecdh.PrivateKey, cliPubDER, srvPubDER []byte, srvName, cliName string, proto int32, salt int64, authReq bool) clientKeys264 {
	t.Helper()
	parsed, err := x509.ParsePKIXPublicKey(srvPubDER)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := cliPriv.ECDH(parsed.(*ecdh.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	var fullSalt [32]byte
	binary.BigEndian.PutUint64(fullSalt[0:8], uint64(salt))
	binary.BigEndian.PutUint64(fullSalt[8:16], uint64(3195254534265565831))
	binary.BigEndian.PutUint64(fullSalt[16:24], uint64(8302438179253405948))
	binary.BigEndian.PutUint64(fullSalt[24:32], uint64(6794457759077931664))
	hm := func(k, d []byte) []byte { m := hmac.New(sha256.New, k); m.Write(d); return m.Sum(nil) }
	exp := func(prk []byte, info string, n int) []byte {
		m := hmac.New(sha256.New, prk)
		m.Write([]byte(info))
		m.Write([]byte{1})
		return m.Sum(nil)[:n]
	}
	prk := hm(fullSalt[:], shared)
	cp := fmt.Sprintf("a=%s;b=%s;protocol=%d", srvName, cliName, proto)
	ap := fmt.Sprintf("a=%s;b=%s", srvName, cliName)
	var out clientKeys264
	copy(out.s2cKey[:], exp(prk, "a_to_b;"+cp, 16))
	copy(out.c2sKey[:], exp(prk, "b_to_a;"+cp, 16))
	authKey := exp(prk, "authenticate;"+ap, 32)
	intKey := exp(prk, "verify;"+ap, 32)

	im := hmac.New(sha256.New, intKey)
	var b4 [4]byte
	var b8 [8]byte
	binary.BigEndian.PutUint32(b4[:], uint32(proto))
	binary.BigEndian.PutUint64(b8[:], uint64(salt))
	im.Write(b4[:])
	im.Write([]byte{'+'})
	im.Write(b8[:])
	im.Write([]byte{'+'})
	if authReq {
		im.Write([]byte{1})
	} else {
		im.Write([]byte{2})
	}
	im.Write([]byte{'+'})
	im.Write([]byte(srvName))
	im.Write([]byte{'+'})
	im.Write(srvPubDER)
	im.Write([]byte{'+'})
	im.Write([]byte(cliName))
	im.Write([]byte{'+'})
	im.Write(cliPubDER)
	copy(out.integrity[:], im.Sum(nil))

	am := hmac.New(sha256.New, authKey)
	am.Write(srvPubDER)
	am.Write([]byte{'+'})
	am.Write(cliPubDER)
	out.authDigest = base32.HexEncoding.WithPadding(base32.NoPadding).EncodeToString(am.Sum(nil)[:25])

	var h int32 = 1
	for _, x := range out.integrity {
		h = 31*h + int32(int8(x))
	}
	seed := (uint64(int64(h)) ^ 0x5DEECE66D) & ((1 << 48) - 1)
	nextBytes := func(dst []byte) {
		for i := 0; i < len(dst); {
			seed = (seed*0x5DEECE66D + 0xB) & ((1 << 48) - 1)
			r := int32(seed >> 16)
			for n := min(len(dst)-i, 4); n > 0; n-- {
				dst[i] = byte(r)
				i++
				r >>= 8
			}
		}
	}
	nextBytes(out.s2cIV[:])
	nextBytes(out.c2sIV[:])
	return out
}
