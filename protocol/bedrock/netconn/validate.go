package netconn

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

// versionChar matches a version string consisting only of dots and digits.
var versionChar = regexp.MustCompile("^[0-9.]+$").MatchString

const (
	maxSkinDimension      = 2048
	maxSkinPixelBytes     = maxSkinDimension * maxSkinDimension * 4
	maxAnimatedImages     = 32
	maxSkinGeometryBytes  = 256 << 10
	maxResourcePatchBytes = 64 << 10
)

// ValidateIdentity holds the identity of a Bedrock login to the form of its
// IDs, as gophertunnel kept it to: an XUID that parses as an int64 or none,
// and a UUID that parses and is not nil.
func ValidateIdentity(data login.Identity) error {
	if _, err := strconv.ParseInt(data.XUID, 10, 64); err != nil && len(data.XUID) != 0 {
		return fmt.Errorf("XUID must be parseable as an int64, but got %v", data.XUID)
	}
	if id, err := uuid.Parse(data.Identity); err != nil || id == uuid.Nil {
		return fmt.Errorf("UUID must be parseable as a valid UUID, but got %v", data.Identity)
	}
	return nil
}

// ValidateClientData holds the client data of a Bedrock login to the rules
// gophertunnel kept it to: a device and a language that exist, IDs of the
// form they claim, skins of the sizes they claim. The address the client
// names the server by is read, not resolved: a lookup of a name a client
// chose would let it hold the login on a slow resolver.
func ValidateClientData(data login.ClientData) error {
	if data.DeviceOS <= 0 || data.DeviceOS > 15 {
		return fmt.Errorf("DeviceOS must carry a value between 1 and 15, but got %v", data.DeviceOS)
	}
	if !versionChar(data.GameVersion) {
		return fmt.Errorf("GameVersion must only contain dots and numbers, but got %v", data.GameVersion)
	}
	if _, err := language.Parse(strings.Replace(data.LanguageCode, "_", "-", 1)); err != nil {
		return fmt.Errorf("LanguageCode must be a valid BCP-47 ISO language code, but got %v", data.LanguageCode)
	}
	if _, err := uuid.Parse(data.PlatformOfflineID); err != nil && len(data.PlatformOfflineID) != 0 {
		return fmt.Errorf("PlatformOfflineID must be parseable as a valid UUID or empty, but got %v", data.PlatformOfflineID)
	}
	if _, err := strconv.ParseUint(data.PlatformOnlineID, 10, 64); err != nil && len(data.PlatformOnlineID) != 0 {
		return fmt.Errorf("PlatformOnlineID must be parseable as an int64 or empty, but got %v", data.PlatformOnlineID)
	}
	if _, err := uuid.Parse(data.SelfSignedID); data.SelfSignedID != "" && err != nil {
		return fmt.Errorf("SelfSignedID must be parseable as a valid UUID, but got %v", data.SelfSignedID)
	}
	if err := validateServerAddress(data.ServerAddress); err != nil {
		return err
	}
	skinLen, err := imageByteLen(data.SkinImageWidth, data.SkinImageHeight)
	if err != nil {
		return fmt.Errorf("SkinData dimensions invalid: %w", err)
	}
	if err := base64Length(data.SkinData, skinLen); err != nil {
		return fmt.Errorf("SkinData is invalid: %w", err)
	}
	capeLen, err := imageByteLen(data.CapeImageWidth, data.CapeImageHeight)
	if err != nil {
		return fmt.Errorf("CapeData dimensions invalid: %w", err)
	}
	if err := base64Length(data.CapeData, capeLen); err != nil {
		return fmt.Errorf("CapeData is invalid: %w", err)
	}
	for _, c := range data.PlayFabID {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("PlayFabID must consist of hex characters, got %v", data.PlayFabID)
		}
	}
	if len(data.AnimatedImageData) > maxAnimatedImages {
		return fmt.Errorf("AnimatedImageData count %d exceeds maximum %d", len(data.AnimatedImageData), maxAnimatedImages)
	}
	for _, anim := range data.AnimatedImageData {
		animLen, err := imageByteLen(anim.ImageWidth, anim.ImageHeight)
		if err != nil {
			return fmt.Errorf("invalid animated image dimensions: %w", err)
		}
		if err := base64Length(anim.Image, animLen); err != nil {
			return fmt.Errorf("invalid animated image data: %w", err)
		}
		if anim.Type < 0 || anim.Type > 3 {
			return fmt.Errorf("invalid animation type: %v", anim.Type)
		}
	}
	if len(data.SkinGeometry) > base64.StdEncoding.EncodedLen(maxSkinGeometryBytes) {
		return fmt.Errorf("SkinGeometry exceeds maximum size")
	}
	if geometry, err := base64.StdEncoding.DecodeString(data.SkinGeometry); err != nil {
		return fmt.Errorf("SkinGeometry was not a valid base64 string: %w", err)
	} else if len(geometry) > maxSkinGeometryBytes {
		return fmt.Errorf("SkinGeometry exceeds maximum size")
	} else if len(geometry) != 0 {
		var m map[string]any
		if err := json.Unmarshal(geometry, &m); err != nil {
			return fmt.Errorf("SkinGeometry base64 decoded was not a valid JSON string: %w", err)
		}
	}
	if len(data.SkinResourcePatch) > base64.StdEncoding.EncodedLen(maxResourcePatchBytes) {
		return fmt.Errorf("SkinResourcePatch exceeds maximum size")
	}
	patch, err := base64.StdEncoding.DecodeString(data.SkinResourcePatch)
	if err != nil {
		return fmt.Errorf("SkinResourcePatch was not a valid base64 string: %w", err)
	}
	if len(patch) > maxResourcePatchBytes {
		return fmt.Errorf("SkinResourcePatch exceeds maximum size")
	}
	var m map[string]any
	if err := json.Unmarshal(patch, &m); err != nil {
		return fmt.Errorf("SkinResourcePatch base64 decoded was not a valid JSON string: %w", err)
	}
	if data.SkinID == "" {
		return fmt.Errorf("SkinID must not be an empty string")
	}
	if data.UIProfile < 0 || data.UIProfile > 2 {
		return fmt.Errorf("UIProfile must be between 0-2, but got %v", data.UIProfile)
	}
	return nil
}

// validateServerAddress checks the address a client names the server by:
// a URL of the signaling, or a host and a port. A client before 1.26.60
// repeats the port of the URL after it, https://host:port:port, and one of
// 1.26.60 does not, https://host:port (gophertunnel #544). Either is
// taken, from a client of any protocol; a repeated port that differs is
// not.
func validateServerAddress(addr string) error {
	if strings.Contains(addr, "://") {
		s := addr
		if i := strings.LastIndex(s, ":"); i > 0 {
			if v, err := url.Parse(s[:i]); err == nil && v.Port() != "" && v.Port() == s[i+1:] {
				s = s[:i]
			}
		}
		u, err := url.Parse(s)
		if err != nil {
			return fmt.Errorf("ServerAddress must be a URL, but got %v", addr)
		}
		if _, _, err := net.SplitHostPort(u.Host); err != nil || u.Hostname() == "" || u.Port() == "" || u.Scheme != "https" && u.Scheme != "http" {
			return fmt.Errorf("ServerAddress is invalid: %v", addr)
		}
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("ServerAddress must be a host and a port, but got %v", addr)
	}
	if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 && port != "0" {
		return fmt.Errorf("ServerAddress has an invalid port: %v", addr)
	}
	if strings.ContainsAny(host, " /\\\x00") {
		return fmt.Errorf("ServerAddress has an invalid host: %v", addr)
	}
	return nil
}

// imageByteLen computes w*h*4 while guarding against negative, excessive, or overflowing dimensions.
func imageByteLen(w, h int) (int, error) {
	if w < 0 || h < 0 {
		return 0, fmt.Errorf("negative dimensions %dx%d", w, h)
	}
	if w > maxSkinDimension || h > maxSkinDimension {
		return 0, fmt.Errorf("dimensions %dx%d exceed maximum %d", w, h, maxSkinDimension)
	}
	if w == 0 || h == 0 {
		return 0, nil
	}
	if h > maxSkinPixelBytes/4/w {
		return 0, fmt.Errorf("dimensions %dx%d overflow maximum byte size", w, h)
	}
	return w * h * 4, nil
}

// base64Length decodes base64 data and checks it is of the length passed.
func base64Length(data string, length int) error {
	if len(data) > base64.StdEncoding.EncodedLen(length) {
		return fmt.Errorf("invalid encoded size: got %v, max %v", len(data), base64.StdEncoding.EncodedLen(length))
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return fmt.Errorf("decode base64 data: %w", err)
	}
	if len(b) != length {
		return fmt.Errorf("invalid size: got %v, expected one of %v", len(b), []int{length})
	}
	return nil
}
