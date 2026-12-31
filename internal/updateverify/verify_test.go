package updateverify_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/updateverify"
)

func signCanonical(t *testing.T, priv ed25519.PrivateKey, raw string) []byte {
	t.Helper()
	canonical, _, _, err := updateverify.CanonicalizeSHA256SUMS([]byte(raw))
	if err != nil {
		t.Fatalf("CanonicalizeSHA256SUMS failed: %v", err)
	}
	sig := ed25519.Sign(priv, canonical)
	return append(append([]byte{}, []byte(raw)...), []byte("\n"+updateverify.SigCommentPrefix+" "+base64.StdEncoding.EncodeToString(sig)+"\n")...)
}

func TestVerifySHA256SUMS_ValidAndNormalization(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	sumA := sha256.Sum256([]byte("binary-a"))
	sumB := sha256.Sum256([]byte("binary-b"))
	hexA := hex.EncodeToString(sumA[:])
	hexB := hex.EncodeToString(sumB[:])

	// Sign sorted LF canonical form
	signed := signCanonical(t, priv, hexA+"  a.bin\n"+hexB+"  b.bin\n")
	// Extract sig line and rewrap with BOM, CRLF, reversed order, extra comment & blank lines
	_, _, sigB64, _ := updateverify.CanonicalizeSHA256SUMS(signed)
	messy := "\xef\xbb\xbf# release comment\r\n\r\n" +
		hexB + "  *./b.bin\r\n" +
		hexA + "  a.bin\r\n" +
		updateverify.SigCommentPrefix + " " + sigB64 + "\r\n"

	entries, err := updateverify.VerifySHA256SUMS([]byte(messy), pub)
	if err != nil {
		t.Fatalf("expected valid signature after BOM/CRLF/sort normalization, got: %v", err)
	}
	if entries["a.bin"] != hexA || entries["b.bin"] != hexB {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	// VerifyFileDigest match & mismatch
	tmp := filepath.Join(t.TempDir(), "a.bin")
	if err := os.WriteFile(tmp, []byte("binary-a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := updateverify.VerifyFileDigest(tmp, "a.bin", entries); err != nil {
		t.Fatalf("VerifyFileDigest expected nil, got: %v", err)
	}
	if err := os.WriteFile(tmp, []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := updateverify.VerifyFileDigest(tmp, "a.bin", entries); !errors.Is(err, updateverify.ErrAssetDigestInvalid) {
		t.Fatalf("expected ErrAssetDigestInvalid, got: %v", err)
	}
}

func TestVerifySHA256SUMS_RejectsTamperWrongKeyAndMissing(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	wrongPub, _, _ := ed25519.GenerateKey(rand.Reader)
	sumA := sha256.Sum256([]byte("binary-a"))
	hexA := hex.EncodeToString(sumA[:])

	// Missing signature
	if _, err := updateverify.VerifySHA256SUMS([]byte(hexA+"  a.bin\n"), pub); !errors.Is(err, updateverify.ErrMissingSignature) {
		t.Fatalf("expected ErrMissingSignature, got: %v", err)
	}

	signed := signCanonical(t, priv, hexA+"  a.bin\n")

	// Wrong public key
	if _, err := updateverify.VerifySHA256SUMS(signed, wrongPub); !errors.Is(err, updateverify.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on wrong key, got: %v", err)
	}

	// Tampered content byte
	tampered := make([]byte, len(signed))
	copy(tampered, signed)
	if tampered[0] == '0' {
		tampered[0] = '1'
	} else {
		tampered[0] = '0'
	}
	if _, err := updateverify.VerifySHA256SUMS(tampered, pub); !errors.Is(err, updateverify.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on tampered digest, got: %v", err)
	}
}
