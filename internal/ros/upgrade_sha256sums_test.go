package ros

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/updateverify"
)

func TestVerifyPanelReleaseSignature_DownloadsSmallSHA256SUMS(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	t.Setenv("CUBEX_RELEASE_ED25519_PUBKEY", base64.StdEncoding.EncodeToString(pub))
	t.Setenv("CUBEX_ALLOW_UNSIGNED_PANEL_UPDATE", "")

	dir := t.TempDir()
	localBin := filepath.Join(dir, "cubexd.new")
	payload := bytes.Repeat([]byte("A"), 128)
	if err := os.WriteFile(localBin, payload, 0755); err != nil {
		t.Fatalf("write mock binary: %v", err)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s  cubexd-linux-amd64\n", hexSum)
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&sb, "%s  CubeX-v10.3.7-asset-%02d.tar.gz\n", strings.Repeat("b", 64), i)
	}
	canonical, _, _, err := updateverify.CanonicalizeSHA256SUMS([]byte(sb.String()))
	if err != nil {
		t.Fatalf("canonicalize sums: %v", err)
	}
	sig := ed25519.Sign(priv, canonical)
	signedSums := append([]byte(sb.String()), []byte(fmt.Sprintf("%s %s\n", updateverify.SigCommentPrefix, base64.StdEncoding.EncodeToString(sig)))...)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/v10.3.7/SHA256SUMS":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(signedSums)
		case "/small-bin":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("short-binary"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	mgr := NewManager(dir)
	defer mgr.Close()

	// Must accept ~1.5 KiB signed SHA256SUMS even when dest filename contains "cubexd"
	if err := mgr.verifyPanelReleaseSignature("v10.3.7", ts.URL, "cubexd-linux-amd64", localBin); err != nil {
		t.Fatalf("verifyPanelReleaseSignature failed for cubexd.new: %v", err)
	}
	// Also cover zip fallback temp name ("cubexd.new.zip.sha256sums")
	localZip := filepath.Join(dir, "cubexd.new.zip")
	if err := os.WriteFile(localZip, payload, 0644); err != nil {
		t.Fatalf("write mock zip: %v", err)
	}
	if err := mgr.downloadFile(ts.URL+"/download/v10.3.7/SHA256SUMS", localZip+".sha256sums"); err != nil {
		t.Fatalf("download cubexd.new.zip.sha256sums failed: %v", err)
	}
	// Real binary target still enforces 5 MiB floor
	if err := mgr.downloadFile(ts.URL+"/small-bin", filepath.Join(dir, "cubexd.bad.new")); err == nil || !strings.Contains(err.Error(), "binary package too small") {
		t.Fatalf("expected small cubexd binary rejected, got err=%v", err)
	}
}
