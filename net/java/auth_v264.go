package java

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
)

// Fixed 24-byte HKDF salt suffix used by Java Edition 26.4+ SessionKeyExchange.
var sessionKeySalt264 = func() [24]byte {
	var b [24]byte
	binary.BigEndian.PutUint64(b[0:8], uint64(3195254534265565831))
	binary.BigEndian.PutUint64(b[8:16], uint64(8302438179253405948))
	binary.BigEndian.PutUint64(b[16:24], uint64(6794457759077931664))
	return b
}()

// base32HexNoPad matches Apache Commons Base32 with hex encode table on 25 bytes (200 bits).
var base32HexNoPad = base32.HexEncoding.WithPadding(base32.NoPadding)

// ErrIntegritySignatureMismatch indicates the client's HMAC-SHA256 key-exchange
// signature did not match the derived session integrity digest.
var ErrIntegritySignatureMismatch = errors.New("java: session integrity signature mismatch")

// X25519ServerKey holds the server's X25519 keypair and its X.509 SPKI DER
// public key used by Java Edition 26.4+ (protocols 778+) login encryption.
type X25519ServerKey struct {
	Private   *ecdh.PrivateKey
	PublicDER []byte
}

// GenerateX25519ServerKey generates a fresh X25519 server keypair and its
// PKIX SubjectPublicKeyInfo DER encoding.
func GenerateX25519ServerKey() (*X25519ServerKey, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("java: generate X25519 key: %w", err)
	}
	return X25519ServerKeyFromPrivate(priv)
}

// X25519ServerKeyFromPrivate constructs an X25519ServerKey from an existing key.
func X25519ServerKeyFromPrivate(priv *ecdh.PrivateKey) (*X25519ServerKey, error) {
	if priv == nil {
		return nil, errors.New("java: nil X25519 private key")
	}
	der, err := x509.MarshalPKIXPublicKey(priv.PublicKey())
	if err != nil {
		return nil, fmt.Errorf("java: marshal X25519 PKIX public key: %w", err)
	}
	return &X25519ServerKey{Private: priv, PublicDER: der}, nil
}

// GenerateLoginSalt generates a random 64-bit salt for ClientboundKeyPacket.
func GenerateLoginSalt() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, fmt.Errorf("java: generate login salt: %w", err)
	}
	return int64(binary.BigEndian.Uint64(b[:])), nil
}

// SessionKeys264 holds the derived directional AES-128 keys, IVs, and digests
// for a Java Edition 26.4+ X25519 login handshake (server perspective).
type SessionKeys264 struct {
	ServerToClientKey [16]byte // outbound from server (streamAToB)
	ClientToServerKey [16]byte // inbound to server (streamBToA)
	ServerToClientIV  [16]byte
	ClientToServerIV  [16]byte
	AuthSignatureKey  [32]byte
	IntegrityKey      [32]byte
	IntegrityDigest   [32]byte
	AuthDigest        string
}

// DeriveServerSessionKeys264 derives Java Edition 26.4+ session keys from the
// server's X25519 keypair and the client's X.509 SPKI DER public key.
func (k *X25519ServerKey) DeriveServerSessionKeys264(
	clientPubDER []byte,
	clientName string,
	serverName string,
	protocolVersion int32,
	salt int64,
	authRequested bool,
) (*SessionKeys264, error) {
	if k == nil || k.Private == nil {
		return nil, errors.New("java: X25519 server key is uninitialized")
	}
	parsed, err := x509.ParsePKIXPublicKey(clientPubDER)
	if err != nil {
		return nil, fmt.Errorf("java: parse client X25519 PKIX key: %w", err)
	}
	clientPub, ok := parsed.(*ecdh.PublicKey)
	if !ok || clientPub.Curve() != ecdh.X25519() {
		return nil, errors.New("java: client public key is not X25519")
	}
	shared, err := k.Private.ECDH(clientPub)
	if err != nil {
		return nil, fmt.Errorf("java: X25519 key agreement: %w", err)
	}
	// HKDF-SHA256 Extract with salt = int64BE(salt) || sessionKeySalt264.
	var fullSalt [32]byte
	binary.BigEndian.PutUint64(fullSalt[0:8], uint64(salt))
	copy(fullSalt[8:], sessionKeySalt264[:])
	prk := hmacSHA256(fullSalt[:], shared)

	connParams := fmt.Sprintf("a=%s;b=%s;protocol=%d", serverName, clientName, protocolVersion)
	authParams := fmt.Sprintf("a=%s;b=%s", serverName, clientName)

	keys := &SessionKeys264{}
	copy(keys.ServerToClientKey[:], hkdfSHA256Expand(prk, []byte("a_to_b;"+connParams), 16))
	copy(keys.ClientToServerKey[:], hkdfSHA256Expand(prk, []byte("b_to_a;"+connParams), 16))
	copy(keys.AuthSignatureKey[:], hkdfSHA256Expand(prk, []byte("authenticate;"+authParams), 32))
	copy(keys.IntegrityKey[:], hkdfSHA256Expand(prk, []byte("verify;"+authParams), 32))

	// Integrity digest: HMAC-SHA256(integrityKey,
	//   proto(4BE) '+' salt(8BE) '+' (auth?1:2) '+' serverName '+' serverDER '+' clientName '+' clientDER)
	im := hmac.New(sha256.New, keys.IntegrityKey[:])
	var buf4 [4]byte
	var buf8 [8]byte
	binary.BigEndian.PutUint32(buf4[:], uint32(protocolVersion))
	binary.BigEndian.PutUint64(buf8[:], uint64(salt))
	im.Write(buf4[:])
	im.Write([]byte{'+'})
	im.Write(buf8[:])
	im.Write([]byte{'+'})
	if authRequested {
		im.Write([]byte{1})
	} else {
		im.Write([]byte{2})
	}
	im.Write([]byte{'+'})
	im.Write([]byte(serverName))
	im.Write([]byte{'+'})
	im.Write(k.PublicDER)
	im.Write([]byte{'+'})
	im.Write([]byte(clientName))
	im.Write([]byte{'+'})
	im.Write(clientPubDER)
	copy(keys.IntegrityDigest[:], im.Sum(nil))

	// Auth digest: Base32Hex(HMAC-SHA256(authKey, serverDER '+' clientDER)[:25])
	am := hmac.New(sha256.New, keys.AuthSignatureKey[:])
	am.Write(k.PublicDER)
	am.Write([]byte{'+'})
	am.Write(clientPubDER)
	authSum := am.Sum(nil)
	keys.AuthDigest = base32HexNoPad.EncodeToString(authSum[:25])

	// IVPair from java.util.Random(Arrays.hashCode(integrityDigest)).
	rng := newJavaRandom(int64(javaArraysHashCode(keys.IntegrityDigest[:])))
	rng.nextBytes(keys.ServerToClientIV[:])
	rng.nextBytes(keys.ClientToServerIV[:])
	return keys, nil
}

// VerifyIntegritySignature checks the client's 32-byte signature in constant time.
func (s *SessionKeys264) VerifyIntegritySignature(sig []byte) error {
	if subtle.ConstantTimeCompare(s.IntegrityDigest[:], sig) != 1 {
		return ErrIntegritySignatureMismatch
	}
	return nil
}

func hmacSHA256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

func hkdfSHA256Expand(prk, info []byte, length int) []byte {
	out := make([]byte, 0, length)
	var prev []byte
	for ctr := byte(1); len(out) < length; ctr++ {
		m := hmac.New(sha256.New, prk)
		m.Write(prev)
		m.Write(info)
		m.Write([]byte{ctr})
		prev = m.Sum(nil)
		need := min(len(prev), length-len(out))
		out = append(out, prev[:need]...)
	}
	return out
}

// javaArraysHashCode matches java.util.Arrays.hashCode(byte[]).
func javaArraysHashCode(b []byte) int32 {
	result := int32(1)
	for _, x := range b {
		result = 31*result + int32(int8(x))
	}
	return result
}

// javaRandom matches java.util.Random (48-bit LCG).
type javaRandom struct {
	seed uint64
}

const (
	javaRandMult = 0x5DEECE66D
	javaRandAdd  = 0xB
	javaRandMask = (1 << 48) - 1
)

func newJavaRandom(seed int64) *javaRandom {
	return &javaRandom{seed: (uint64(seed) ^ javaRandMult) & javaRandMask}
}

func (r *javaRandom) next32() int32 {
	r.seed = (r.seed*javaRandMult + javaRandAdd) & javaRandMask
	return int32(r.seed >> 16)
}

func (r *javaRandom) nextBytes(dst []byte) {
	for i := 0; i < len(dst); {
		rnd := r.next32()
		for n := min(len(dst)-i, 4); n > 0; n-- {
			dst[i] = byte(rnd)
			i++
			rnd >>= 8
		}
	}
}
