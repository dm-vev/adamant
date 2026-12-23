package java

import (
	"crypto/ecdh"
	"crypto/x509"
	"encoding/hex"
	"testing"
)

// TestSessionKeyExchange264MatchesMojangVector cross-verifies Go's X25519 +
// HKDF-SHA256 key derivation, HMAC integrity digest, Base32Hex auth digest, and
// java.util.Random IV generation against a ground-truth vector emitted by
// Mojang's net.minecraft.util.crypto.SessionKeyExchange in Java 26.4.
func TestSessionKeyExchange264MatchesMojangVector(t *testing.T) {
	mustHex := func(s string) []byte {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	serverPrivPKCS8 := mustHex("302e020100300506032b656e04220420b947ac55d38e268fd0a11fb390d70e581a097851aa3326f8874d0b8f7ffd3f5d")
	serverPubWant := "302a300506032b656e032100044ec8cd6c3c35bfaf6291b85f7fcfceda9519d478777ac689c6da9844a5cd63"
	clientPubDER := mustHex("302a300506032b656e0321002ad3f6c12fe64c39888dca102c3afbf201bf83474ff54ac5303e0c554fe5ad7e")

	parsedPriv, err := x509.ParsePKCS8PrivateKey(serverPrivPKCS8)
	if err != nil {
		t.Fatal(err)
	}
	srvKey, err := X25519ServerKeyFromPrivate(parsedPriv.(*ecdh.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(srvKey.PublicDER); got != serverPubWant {
		t.Fatalf("PublicDER = %s, want %s", got, serverPubWant)
	}

	const (
		salt       int64 = 0x123456789ABCDEF0
		proto      int32 = 778
		serverName       = "server"
		clientName       = "TestPlayer"
	)
	keys, err := srvKey.DeriveServerSessionKeys264(clientPubDER, clientName, serverName, proto, salt, true)
	if err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"s2cKey", hex.EncodeToString(keys.ServerToClientKey[:]), "0e88a083fe672daeaf2b55acc77a3274"},
		{"c2sKey", hex.EncodeToString(keys.ClientToServerKey[:]), "7a592b5c7901bc50a4256408d1289af0"},
		{"s2cIV", hex.EncodeToString(keys.ServerToClientIV[:]), "96bcfafbc2716d64b967807f1bee598c"},
		{"c2sIV", hex.EncodeToString(keys.ClientToServerIV[:]), "f51dfb0897447a9e8c6dce24576546cd"},
		{"integrity", hex.EncodeToString(keys.IntegrityDigest[:]), "597eb7d8ad7b950f97df97857a5be5529ee36dd4241b17f7b8d4ba6e07dcad79"},
		{"authDigest", keys.AuthDigest, "3AE03T9KPPPMUQML7GIFRATL73029LUCDVOSB6UR"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s:\n  got:  %s\n  want: %s", c.name, c.got, c.want)
		}
	}
	if err := keys.VerifyIntegritySignature(keys.IntegrityDigest[:]); err != nil {
		t.Errorf("VerifyIntegritySignature failed: %v", err)
	}
	bad := keys.IntegrityDigest
	bad[0] ^= 1
	if err := keys.VerifyIntegritySignature(bad[:]); err != ErrIntegritySignatureMismatch {
		t.Errorf("expected ErrIntegritySignatureMismatch, got %v", err)
	}
}
