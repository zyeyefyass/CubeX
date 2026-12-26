package compiler

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
)

// IsRuleSetAvailable checks whether a compiled binary MRS/SRS rule set exists on disk.
func IsRuleSetAvailable(ruleFilename string, minSize int64) bool {
	return isRuleSetAvailable(ruleFilename, minSize)
}

// isRuleSetAvailable checks whether a compiled binary MRS/SRS rule set exists on disk.
func isRuleSetAvailable(ruleFilename string, minSize int64) bool {
	clean := strings.TrimPrefix(ruleFilename, "./")
	clean = strings.TrimPrefix(clean, "/")
	if envStore := strings.TrimSpace(os.Getenv("CUBEX_STORE_DIR")); envStore != "" {
		storeEtc := filepath.Join(envStore, "etc")
		if info, err := os.Stat(storeEtc); err == nil && info.IsDir() {
			if fi, err := os.Stat(filepath.Join(storeEtc, clean)); err == nil && fi.Size() > minSize {
				return true
			}
			if rulesInfo, rErr := os.Stat(filepath.Join(storeEtc, "rules")); rErr == nil && rulesInfo.IsDir() {
				return false
			}
		}
	}
	var candidates []string
	candidates = append(candidates,
		filepath.Join("/app/store/etc", clean),
		filepath.Join("/opt/cubex/store/etc", clean),
		filepath.Join("/opt/CubeX/etc", clean),
		filepath.Join("/opt/cubex/etc", clean),
		filepath.Join("/app/etc", clean),
		filepath.Join("store", "etc", clean),
		filepath.Join("etc", clean),
		clean,
		ruleFilename,
		filepath.Join("..", "etc", clean),
		filepath.Join("..", "..", "etc", clean),
	)
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.Size() > minSize {
			return true
		}
	}
	return false
}

func isGeoSiteDataAvailable() bool {
	return isRuleSetAvailable("geosite.dat", 1024) || isRuleSetAvailable("GeoSite.dat", 1024)
}

func isGeoIPDataAvailable() bool {
	return isRuleSetAvailable("geoip.metadb", 1024) || isRuleSetAvailable("GeoIP.dat", 1024) ||
		isRuleSetAvailable("geoip.dat", 1024) || isRuleSetAvailable("Country.mmdb", 1024)
}

// ValidSSCiphers defines Shadowsocks ciphers supported across Mihomo and Sing-box.
var ValidSSCiphers = map[string]bool{
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true,
	"rc4-md5": true, "chacha20-ietf": true, "chacha20-ietf-poly1305": true,
	"xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
	"2022-blake3-chacha20-poly1305": true,
	"none":                          true, "dummy": true,
}

// cleanSingleSSKey decodes and validates a single base64 key against expectedLen.
func cleanSingleSSKey(rawKey string, expectedLen int) (string, bool) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return "", false
	}
	// Try standard decoding first
	decoded, err := base64.StdEncoding.DecodeString(rawKey)
	if err == nil && len(decoded) == expectedLen {
		return base64.StdEncoding.EncodeToString(decoded), true
	}

	// Try normalizing URL-safe base64 and missing padding
	padded := strings.ReplaceAll(rawKey, "-", "+")
	padded = strings.ReplaceAll(padded, "_", "/")
	pad := len(padded) % 4
	if pad > 0 {
		padded += strings.Repeat("=", 4-pad)
	}

	decoded, err = base64.StdEncoding.DecodeString(padded)
	if err == nil && len(decoded) == expectedLen {
		return base64.StdEncoding.EncodeToString(decoded), true
	}

	return "", false
}

// CleanSS2022Password validates and normalizes Shadowsocks-2022 keys.
// Supports both single-key and multi-user format (<server_key>:<user_key>).
// If URL-safe base64 is detected, it converts it to standard base64 and verifies exact byte length.
func CleanSS2022Password(cipher, rawPwd string) (string, bool) {
	cipher = strings.ToLower(cipher)
	if !strings.HasPrefix(cipher, "2022-") {
		return rawPwd, true
	}

	expectedLen := 0
	switch cipher {
	case "2022-blake3-aes-128-gcm":
		expectedLen = 16
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		expectedLen = 32
	default:
		return "", false
	}

	// Multi-user format (<server_key>:<user_key>)
	if strings.Contains(rawPwd, ":") {
		parts := strings.Split(rawPwd, ":")
		if len(parts) != 2 {
			return "", false
		}
		k1, ok1 := cleanSingleSSKey(parts[0], expectedLen)
		k2, ok2 := cleanSingleSSKey(parts[1], expectedLen)
		if !ok1 || !ok2 {
			return "", false
		}
		return k1 + ":" + k2, true
	}

	return cleanSingleSSKey(rawPwd, expectedLen)
}
