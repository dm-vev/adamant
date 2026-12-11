package java

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMinecraftSHA1Vectors(t *testing.T) {
	// Official Notchian test vectors from wiki.vg / Mojang authentication docs.
	vectors := []struct {
		input string
		want  string
	}{
		{"Notch", "4ed1f46bbe04bc756bcb17c0c7ce3e4632f06a48"},
		{"jeb_", "-7c9d5b0044c130109a5d7b5fb5c317c02b4e28c1"},
		{"simon", "88e16a1019277b15d58faf0541e11910eb756f6"},
	}
	for _, tc := range vectors {
		sum := sha1.Sum([]byte(tc.input))
		if got := DigestHex(sum); got != tc.want {
			t.Fatalf("DigestHex(%q) = %q, want %q", tc.input, got, tc.want)
		}
		if got := ServerHash(tc.input, nil, nil); got != tc.want {
			t.Fatalf("ServerHash(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	// Edge boundary digests: 0, -1, -2^159.
	var zero [20]byte
	if got := DigestHex(zero); got != "0" {
		t.Fatalf("DigestHex(0) = %q", got)
	}
	var negOne [20]byte
	for i := range negOne {
		negOne[i] = 0xff
	}
	if got := DigestHex(negOne); got != "-1" {
		t.Fatalf("DigestHex(-1) = %q", got)
	}
	var minInt [20]byte
	minInt[0] = 0x80
	if got := DigestHex(minInt); got != "-8000000000000000000000000000000000000000" {
		t.Fatalf("DigestHex(minInt) = %q", got)
	}
}

func TestServerKeyAndEncryptionResponse(t *testing.T) {
	key, err := GenerateServerKey()
	if err != nil {
		t.Fatal(err)
	}
	if key.Private.N.BitLen() != 1024 {
		t.Fatalf("RSA bit length = %d, want 1024", key.Private.N.BitLen())
	}
	pubAny, err := x509.ParsePKIXPublicKey(key.PublicDER)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok || !pub.Equal(&key.Private.PublicKey) {
		t.Fatalf("parsed PKIX public key mismatch")
	}

	token, err := GenerateVerifyToken()
	if err != nil || len(token) != 4 {
		t.Fatalf("GenerateVerifyToken = %x, %v", token, err)
	}
	secret := []byte("0123456789abcdef")

	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encSecret, err := rsa.EncryptPKCS1v15(rand.Reader, pub, secret)
	if err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	encToken, err := rsa.EncryptPKCS1v15(rand.Reader, pub, token)
	if err != nil {
		t.Fatal(err)
	}

	gotSecret, err := key.VerifyEncryptionResponse(encSecret, encToken, token)
	if err != nil {
		t.Fatalf("VerifyEncryptionResponse: %v", err)
	}
	if !bytes.Equal(gotSecret, secret) {
		t.Fatalf("got secret %x, want %x", gotSecret, secret)
	}

	// Wrong verify token must fail with ErrVerifyTokenMismatch.
	wrongToken := append([]byte(nil), token...)
	wrongToken[0] ^= 0xff
	if _, err := key.VerifyEncryptionResponse(encSecret, encToken, wrongToken); !errors.Is(err, ErrVerifyTokenMismatch) {
		t.Fatalf("wrong token err = %v, want ErrVerifyTokenMismatch", err)
	}

	// Wrong shared-secret length must be rejected.
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	badSecret, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte("short"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := key.DecryptSharedSecret(badSecret); err == nil {
		t.Fatal("short secret accepted")
	}
}

func TestSessionClientHasJoined(t *testing.T) {
	wantUUID := [16]byte{0x06, 0x9a, 0x79, 0xf4, 0x44, 0xe9, 0x47, 0x26, 0xa5, 0xbe, 0xfc, 0xa9, 0x0e, 0x38, 0xaa, 0xf5}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session/minecraft/hasJoined" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		switch q.Get("username") {
		case "Notch":
			if q.Get("serverId") != "hash123" || q.Get("ip") != "203.0.113.5" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "069a79f444e94726a5befca90e38aaf5",
				"name": "Notch",
				"properties": []ProfileProperty{
					{Name: "textures", Value: "base64val", Signature: "base64sig"},
				},
			})
		case "NoIP":
			if q.Has("ip") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "069a79f4-44e9-4726-a5be-fca90e38aaf5",
				"name": "NoIP",
			})
		case "Unauthed":
			w.WriteHeader(http.StatusNoContent)
		case "BadUUID":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "xyz", "name": "BadUUID"})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := &SessionClient{BaseURL: srv.URL + "/", HTTPClient: srv.Client()}
	ctx := context.Background()

	prof, err := client.HasJoined(ctx, "Notch", "hash123", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	if prof.UUID != wantUUID || prof.Name != "Notch" || len(prof.Properties) != 1 ||
		prof.Properties[0].Name != "textures" || prof.Properties[0].Value != "base64val" || prof.Properties[0].Signature != "base64sig" {
		t.Fatalf("unexpected profile: %+v", prof)
	}

	prof2, err := client.HasJoined(ctx, "NoIP", "hash123", "")
	if err != nil || prof2.UUID != wantUUID || prof2.Name != "NoIP" {
		t.Fatalf("NoIP failed: %+v, %v", prof2, err)
	}

	if _, err := client.HasJoined(ctx, "Unauthed", "hash123", ""); !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("Unauthed err = %v, want ErrNotAuthenticated", err)
	}
	if _, err := client.HasJoined(ctx, "BadUUID", "hash123", ""); err == nil {
		t.Fatal("BadUUID should fail")
	}
	if _, err := client.HasJoined(ctx, "ServerErr", "hash123", ""); err == nil {
		t.Fatal("500 response should fail")
	}
}

func TestUUIDHelpers(t *testing.T) {
	u, err := ParseUUID("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	if err != nil {
		t.Fatal(err)
	}
	if s := FormatUUID(u); s != "069a79f4-44e9-4726-a5be-fca90e38aaf5" {
		t.Fatalf("FormatUUID = %q", s)
	}
	u2, err := ParseUUID("069a79f444e94726a5befca90e38aaf5")
	if err != nil || u2 != u {
		t.Fatalf("undashed ParseUUID = %x, %v", u2, err)
	}
	if _, err := ParseUUID("not-a-uuid"); err == nil {
		t.Fatal("invalid UUID parsed")
	}

	// OfflineUUID("Steve") == 5627dd98-e6be-3c21-b8a8-e92344183641 in Java Edition.
	steve := OfflineUUID("Steve")
	if got := FormatUUID(steve); got != "5627dd98-e6be-3c21-b8a8-e92344183641" {
		t.Fatalf("OfflineUUID(Steve) = %q, want 5627dd98-e6be-3c21-b8a8-e92344183641", got)
	}
}
