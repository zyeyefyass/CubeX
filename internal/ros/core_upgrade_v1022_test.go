package ros

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV1022_UpgradeCoreLivePrecheckAndDeprecatedRejection(t *testing.T) {
	mgr := newIsolatedTestROSManager(t)
	writeMockCoreBinary(t, mgr.binDir, "sing-box", "v1.14.7", 0)

	newBinPayload := buildMockBinaryPayload(t, "v1.14.8", 128)
	tarGzBytes := packTarGzSingleBinary(t, "sing-box", newBinPayload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(tarGzBytes)
	}))
	defer srv.Close()

	mgr.latestSingboxVerFn = func() (string, error) { return "v1.14.8", nil }
	mgr.SetURLOptimizer(func(_ string) string { return srv.URL + "/sing-box.tar.gz" })

	// 1. Live IR precheck provider rejects invalid live config BEFORE replacing old binary even if etc/config.json doesn't exist yet!
	mgr.SetPrecheckConfigProvider(func(coreKind string) ([]byte, error) {
		return []byte(`{"note":"INVALID_FOR_v1.14.8"}`), nil
	})
	_, err := mgr.UpgradeSingboxCore(func() error {
		t.Fatal("restartFn must not run when live IR precheck fails")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "precheck failed") {
		t.Fatalf("expected live IR precheck failure, got err=%v", err)
	}
	if got := mgr.GetLocalSingboxVersion(); got != "v1.14.7" {
		t.Fatalf("old sing-box must remain v1.14.7 after live precheck failure, got %s", got)
	}

	// 2. HTML disguised inside .gz download must fail validation before execution
	var badGz bytes.Buffer
	zw := gzip.NewWriter(&badGz)
	_, _ = zw.Write([]byte("<!DOCTYPE html><html><title>404 Mirror Page</title></html>"))
	_ = zw.Close()

	badPath := filepath.Join(t.TempDir(), "bad-mihomo")
	if err := os.WriteFile(badPath, []byte("<!DOCTYPE html><html><title>Bad Mirror</title></html>"), 0755); err != nil {
		t.Fatal(err)
	}
	if vErr := validateDownloadedCoreBinary(badPath); vErr == nil || !strings.Contains(vErr.Error(), "非合法可执行二进制") {
		t.Fatalf("expected HTML payload rejection, got %v", vErr)
	}
}
