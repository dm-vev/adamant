package java

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultSessionServerURL is the Mojang session server base URL used to verify
// online-mode Java Edition logins.
const DefaultSessionServerURL = "https://sessionserver.mojang.com"

var (
	// ErrNotAuthenticated indicates Mojang's session server did not confirm
	// the player's login (HTTP 204 No Content).
	ErrNotAuthenticated = errors.New("java: player not authenticated by session server")
	// ErrVerifyTokenMismatch indicates the client's encrypted verify token did
	// not match the server's challenge token.
	ErrVerifyTokenMismatch = errors.New("java: verify token mismatch")
)

// ServerKey holds the server's RSA-1024 keypair and its PKIX DER public key
// sent to clients during online-mode login encryption.
type ServerKey struct {
	Private   *rsa.PrivateKey
	PublicDER []byte
}

// GenerateServerKey generates a fresh 1024-bit RSA keypair and its PKIX
// SubjectPublicKeyInfo DER encoding.
func GenerateServerKey() (*ServerKey, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		return nil, fmt.Errorf("java: generate RSA-1024 key: %w", err)
	}
	return ServerKeyFromPrivate(priv)
}

// ServerKeyFromPrivate constructs a ServerKey from an existing RSA private key.
func ServerKeyFromPrivate(priv *rsa.PrivateKey) (*ServerKey, error) {
	if priv == nil {
		return nil, errors.New("java: nil RSA private key")
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("java: marshal PKIX public key: %w", err)
	}
	return &ServerKey{Private: priv, PublicDER: der}, nil
}

// DecryptPKCS1v15 decrypts RSA PKCS#1 v1.5 ciphertext using the server key.
func (k *ServerKey) DecryptPKCS1v15(ciphertext []byte) ([]byte, error) {
	if k == nil || k.Private == nil {
		return nil, errors.New("java: server key is uninitialized")
	}
	if len(ciphertext) != k.Private.Size() {
		return nil, fmt.Errorf("java: invalid RSA ciphertext length %d, want %d", len(ciphertext), k.Private.Size())
	}
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	plain, err := rsa.DecryptPKCS1v15(rand.Reader, k.Private, ciphertext)
	if err != nil {
		return nil, fmt.Errorf("java: RSA decrypt: %w", err)
	}
	return plain, nil
}

// DecryptSharedSecret decrypts the 16-byte AES-128 shared secret from a
// ServerboundKeyPacket.
func (k *ServerKey) DecryptSharedSecret(encSecret []byte) ([]byte, error) {
	secret, err := k.DecryptPKCS1v15(encSecret)
	if err != nil {
		return nil, err
	}
	if len(secret) != 16 {
		return nil, fmt.Errorf("java: shared secret length %d, want 16", len(secret))
	}
	return secret, nil
}

// VerifyEncryptionResponse decrypts the verify token and shared secret from a
// client's Encryption Response using constant-time PKCS#1 v1.5 session-key
// decryption (preventing Bleichenbacher padding/timing oracles), confirms
// expectedToken matches in constant time, and returns the 16-byte shared secret.
func (k *ServerKey) VerifyEncryptionResponse(encSecret, encVerifyToken, expectedToken []byte) ([]byte, error) {
	if k == nil || k.Private == nil {
		return nil, errors.New("java: server key is uninitialized")
	}
	if len(expectedToken) == 0 {
		return nil, ErrVerifyTokenMismatch
	}
	size := k.Private.Size()
	if len(encVerifyToken) != size || len(encSecret) != size {
		return nil, fmt.Errorf("java: invalid RSA ciphertext length, want %d", size)
	}
	// Pre-fill both buffers with random bytes so DecryptPKCS1v15SessionKey
	// masks invalid padding without returning a distinguishing error.
	token := make([]byte, len(expectedToken))
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("java: rand token fallback: %w", err)
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("java: rand secret fallback: %w", err)
	}
	// Always decrypt both ciphertexts before checking token equality.
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	tokErr := rsa.DecryptPKCS1v15SessionKey(rand.Reader, k.Private, encVerifyToken, token)
	//nolint:staticcheck // Java Edition protocol mandates RSA PKCS#1 v1.5 for login encryption.
	secErr := rsa.DecryptPKCS1v15SessionKey(rand.Reader, k.Private, encSecret, secret)
	tokOK := subtle.ConstantTimeCompare(token, expectedToken)
	if tokErr != nil {
		return nil, fmt.Errorf("java: RSA decrypt verify token: %w", tokErr)
	}
	if secErr != nil {
		return nil, fmt.Errorf("java: RSA decrypt shared secret: %w", secErr)
	}
	if tokOK != 1 {
		return nil, ErrVerifyTokenMismatch
	}
	return secret, nil
}

// GenerateVerifyToken generates a random 4-byte login verification token.
func GenerateVerifyToken() ([]byte, error) {
	token := make([]byte, 4)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("java: generate verify token: %w", err)
	}
	return token, nil
}

// ServerHash computes the Minecraft SHA-1 server digest hex string of
// serverID || sharedSecret || publicKeyDER.
func ServerHash(serverID string, sharedSecret, publicKeyDER []byte) string {
	h := sha1.New()
	_, _ = h.Write([]byte(serverID))
	_, _ = h.Write(sharedSecret)
	_, _ = h.Write(publicKeyDER)
	var sum [20]byte
	copy(sum[:], h.Sum(nil))
	return DigestHex(sum)
}

// DigestHex formats a 20-byte SHA-1 digest as Minecraft's signed
// two's-complement big-endian hexadecimal string without leading zeros.
func DigestHex(sum [20]byte) string {
	neg := sum[0]&0x80 != 0
	if neg {
		for i := range sum {
			sum[i] = ^sum[i]
		}
		for i := len(sum) - 1; i >= 0; i-- {
			sum[i]++
			if sum[i] != 0 {
				break
			}
		}
	}
	s := strings.TrimLeft(hex.EncodeToString(sum[:]), "0")
	if s == "" {
		return "0"
	}
	if neg {
		return "-" + s
	}
	return s
}

// ProfileProperty is a signed or unsigned property returned by Mojang's
// session server (typically "textures").
type ProfileProperty struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Signature string `json:"signature,omitempty"`
}

// GameProfile holds an authenticated player's UUID, canonical username, and
// profile properties.
type GameProfile struct {
	UUID       [16]byte
	Name       string
	Properties []ProfileProperty
}

// SessionClient queries Mojang's sessionserver hasJoined endpoint.
type SessionClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewSessionClient returns a SessionClient configured for Mojang's production
// session server using a pure-Go DNS resolver and tuned HTTP/2 transport so
// cold first-login lookups never stall on cgo getaddrinfo single-socket timeouts.
func NewSessionClient() *SessionClient {
	return &SessionClient{
		BaseURL:    DefaultSessionServerURL,
		HTTPClient: newDefaultSessionHTTPClient(),
	}
}

func newDefaultSessionHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:       4 * time.Second,
		KeepAlive:     30 * time.Second,
		FallbackDelay: 150 * time.Millisecond,
		Resolver:      &net.Resolver{PreferGo: true},
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   4 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
	}
}

type hasJoinedResponse struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Properties []ProfileProperty `json:"properties"`
}

// Warm pre-resolves DNS and establishes an idle keep-alive TLS connection to
// the configured session server so the very first online-mode player login does
// not pay cold DNS/TLS handshake latency during "Encrypting...".
func (c *SessionClient) Warm(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqURL, err := c.buildHasJoinedURL("_", "0", "")
	if err != nil {
		return
	}
	warmCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(warmCtx, http.MethodGet, reqURL, nil)
	if err != nil {
		return
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}

// HasJoined verifies an online-mode player login against the session server.
// Pass clientIP empty to omit the optional "ip" query parameter.
func (c *SessionClient) HasJoined(ctx context.Context, username, serverHash, clientIP string) (*GameProfile, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqURL, err := c.buildHasJoinedURL(username, serverHash, clientIP)
	if err != nil {
		return nil, err
	}
	attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	gp, retryable, err := c.doHasJoined(attemptCtx, reqURL)
	cancel()
	if err == nil || !retryable || ctx.Err() != nil {
		return gp, err
	}
	gp, _, err = c.doHasJoined(ctx, reqURL)
	return gp, err
}

func (c *SessionClient) doHasJoined(ctx context.Context, reqURL string) (*GameProfile, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("java: build session request: %w", err)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("java: session request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return nil, false, ErrNotAuthenticated
	}
	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout
		return nil, retry, fmt.Errorf("java: session server returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, true, fmt.Errorf("java: read session response: %w", err)
	}
	var parsed hasJoinedResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, false, fmt.Errorf("java: decode session response: %w", err)
	}
	id, err := ParseUUID(parsed.ID)
	if err != nil {
		return nil, false, fmt.Errorf("java: invalid session uuid %q: %w", parsed.ID, err)
	}
	if parsed.Name == "" {
		return nil, false, errors.New("java: session response missing player name")
	}
	return &GameProfile{
		UUID:       id,
		Name:       parsed.Name,
		Properties: parsed.Properties,
	}, false, nil
}

var defaultSessionHTTPClient = newDefaultSessionHTTPClient()

func (c *SessionClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return defaultSessionHTTPClient
}

func (c *SessionClient) buildHasJoinedURL(username, serverHash, clientIP string) (string, error) {
	base := DefaultSessionServerURL
	if c != nil && c.BaseURL != "" {
		base = c.BaseURL
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/session/minecraft/hasJoined")
	if err != nil {
		return "", fmt.Errorf("java: invalid session base URL %q: %w", base, err)
	}
	q := u.Query()
	q.Set("username", username)
	q.Set("serverId", serverHash)
	if clientIP != "" {
		q.Set("ip", clientIP)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ParseUUID parses a 32-hex undashed or 36-char hyphenated UUID string.
func ParseUUID(s string) ([16]byte, error) {
	var u [16]byte
	if len(s) == 36 {
		if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
			return u, errors.New("java: malformed hyphenated UUID")
		}
		s = s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	}
	if len(s) != 32 {
		return u, fmt.Errorf("java: invalid UUID length %d", len(s))
	}
	if _, err := hex.Decode(u[:], []byte(s)); err != nil {
		return [16]byte{}, fmt.Errorf("java: invalid UUID hex: %w", err)
	}
	return u, nil
}

// FormatUUID formats a 16-byte UUID in canonical lowercase hyphenated form.
func FormatUUID(u [16]byte) string {
	var dst [36]byte
	hex.Encode(dst[0:8], u[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], u[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], u[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], u[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], u[10:16])
	return string(dst[:])
}

// OfflineUUID computes Java Edition's deterministic offline-mode v3 UUID for
// "OfflinePlayer:" + name.
func OfflineUUID(name string) [16]byte {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0f) | 0x30
	sum[8] = (sum[8] & 0x3f) | 0x80
	return sum
}
