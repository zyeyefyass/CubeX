//go:build ignore

// sign_sha256sums.go: 纯 Go 标准库 Ed25519 SHA256SUMS 签章/验签/密钥生成工具（零第三方依赖）。
// 用法：
//   go run scripts/sign_sha256sums.go sign   -file dist/release/SHA256SUMS  (私钥从 CUBEX_RELEASE_ED25519_PRIVKEY 读取)
//   go run scripts/sign_sha256sums.go verify -file dist/release/SHA256SUMS -pub <base64>
//   go run scripts/sign_sha256sums.go keygen (仅输出到标准输出，严禁写入仓库)
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
)

const sigPrefix = "# cubex-ed25519-sig:"

type sumEntry struct {
	hash string
	name string
}

func canonicalize(raw []byte) (canonical []byte, sigB64 string, err error) {
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var parsed []sumEntry
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			if strings.HasPrefix(t, sigPrefix) {
				sigB64 = strings.TrimSpace(strings.TrimPrefix(t, sigPrefix))
			}
			continue
		}
		fields := strings.Fields(t)
		if len(fields) < 2 {
			continue
		}
		h := strings.ToLower(fields[0])
		if len(h) != 64 {
			return nil, "", fmt.Errorf("invalid sha256 length: %q", h)
		}
		if _, decErr := hex.DecodeString(h); decErr != nil {
			return nil, "", fmt.Errorf("invalid sha256 hex: %q", h)
		}
		name := strings.TrimPrefix(strings.Join(fields[1:], " "), "*")
		name = strings.TrimPrefix(name, "./")
		parsed = append(parsed, sumEntry{hash: h, name: name})
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].name != parsed[j].name {
			return parsed[i].name < parsed[j].name
		}
		return parsed[i].hash < parsed[j].hash
	})
	var sb strings.Builder
	for _, e := range parsed {
		sb.WriteString(e.hash)
		sb.WriteString("  ")
		sb.WriteString(e.name)
		sb.WriteByte('\n')
	}
	return []byte(sb.String()), sigB64, nil
}

func parsePrivKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode privkey base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("invalid privkey size: %d (want 32 seed or 64 private key bytes)", len(raw))
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: sign_sha256sums.go <keygen|sign|verify> [flags]")
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	filePath := fs.String("file", "dist/release/SHA256SUMS", "path to SHA256SUMS")
	pubB64 := fs.String("pub", "", "base64 Ed25519 public key (32 bytes)")
	_ = fs.Parse(os.Args[2:])

	switch cmd {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fmt.Fprintln(os.Stderr, "keygen failed:", err)
			os.Exit(1)
		}
		fmt.Printf("CUBEX_RELEASE_ED25519_PUBKEY=%s\n", base64.StdEncoding.EncodeToString(pub))
		fmt.Printf("CUBEX_RELEASE_ED25519_PRIVKEY=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	case "sign":
		privEnv := strings.TrimSpace(os.Getenv("CUBEX_RELEASE_ED25519_PRIVKEY"))
		if privEnv == "" {
			fmt.Fprintln(os.Stderr, "ERROR: CUBEX_RELEASE_ED25519_PRIVKEY is required to sign SHA256SUMS")
			os.Exit(1)
		}
		priv, err := parsePrivKey(privEnv)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", err)
			os.Exit(1)
		}
		raw, err := os.ReadFile(*filePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR reading file:", err)
			os.Exit(1)
		}
		canonical, _, err := canonicalize(raw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR canonicalizing:", err)
			os.Exit(1)
		}
		if len(canonical) == 0 {
			fmt.Fprintln(os.Stderr, "ERROR: SHA256SUMS has no digest entries")
			os.Exit(1)
		}
		sig := ed25519.Sign(priv, canonical)
		out := string(canonical) + fmt.Sprintf("%s %s\n", sigPrefix, base64.StdEncoding.EncodeToString(sig))
		if err := os.WriteFile(*filePath, []byte(out), 0644); err != nil {
			fmt.Fprintln(os.Stderr, "ERROR writing signed SHA256SUMS:", err)
			os.Exit(1)
		}
		fmt.Printf("OK: signed %s (%d entries)\n", *filePath, strings.Count(string(canonical), "\n"))
	case "verify":
		pubStr := strings.TrimSpace(*pubB64)
		if pubStr == "" {
			pubStr = strings.TrimSpace(os.Getenv("CUBEX_RELEASE_ED25519_PUBKEY"))
		}
		if pubStr == "" {
			fmt.Fprintln(os.Stderr, "ERROR: -pub or CUBEX_RELEASE_ED25519_PUBKEY is required")
			os.Exit(1)
		}
		pubRaw, err := base64.StdEncoding.DecodeString(pubStr)
		if err != nil || len(pubRaw) != ed25519.PublicKeySize {
			fmt.Fprintln(os.Stderr, "ERROR: invalid Ed25519 public key")
			os.Exit(1)
		}
		raw, err := os.ReadFile(*filePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR reading file:", err)
			os.Exit(1)
		}
		canonical, sigB64, err := canonicalize(raw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR canonicalizing:", err)
			os.Exit(1)
		}
		if sigB64 == "" {
			fmt.Fprintln(os.Stderr, "ERROR: missing # cubex-ed25519-sig: line")
			os.Exit(1)
		}
		sig, err := base64.StdEncoding.DecodeString(sigB64)
		if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(pubRaw), canonical, sig) {
			fmt.Fprintln(os.Stderr, "ERROR: Ed25519 signature verification failed")
			os.Exit(1)
		}
		fmt.Printf("OK: verified %s (%d entries)\n", *filePath, strings.Count(string(canonical), "\n"))
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", cmd)
		os.Exit(2)
	}
}
