package ros

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV1033_AllGeoRuleDefsPathsAndMappings(t *testing.T) {
	if len(allGeoRuleDefs) != 105 {
		t.Fatalf("expected 105 geo rule defs, got %d", len(allGeoRuleDefs))
	}

	expected := map[string]string{
		"GeoIP.dat":               "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/geoip.dat",
		"geosite.dat":             "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/geosite.dat",
		"geoip.metadb":            "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/geoip.metadb",
		"rules/ads_domain.mrs":    "https://gcore.jsdelivr.net/gh/217heidai/adblockfilters@main/rules/adblockmihomo.mrs",
		"rules/adblocksingbox.srs": "https://gcore.jsdelivr.net/gh/217heidai/adblockfilters@main/rules/adblocksingbox.srs",
		"rules/privacy_domain.mrs": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/private.mrs",
		"rules/privacy.srs":       "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/private.srs",
		"rules/cn_domain.mrs":     "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs",
		"rules/cn_domain.srs":     "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/cn.srs",
		"rules/cn_ip.mrs":         "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/cn.mrs",
		"rules/cn_ip.srs":         "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/cn.srs",
		"rules/cn_not_domain.mrs": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/geolocation-!cn.mrs",
		"rules/cn_not_domain.srs": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/geolocation-!cn.srs",
		"rules/gfw_domain.mrs":    "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/gfw.mrs",
		"rules/gfw.srs":           "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/gfw.srs",
		"rules/telegram_ip.mrs":   "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/telegram.mrs",
		"rules/telegram_ip.srs":   "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/telegram.srs",
	}

	byFilename := make(map[string]ruleItemDef, len(allGeoRuleDefs))
	for _, def := range allGeoRuleDefs {
		if strings.Contains(def.URL, "MetaCubeX/meta-rules-dat") && strings.Contains(def.URL, "/rules/") {
			t.Fatalf("MetaCubeX URL must not contain /rules/ subdir: %s -> %s", def.Filename, def.URL)
		}
		byFilename[def.Filename] = def
	}

	for fn, wantURL := range expected {
		def, ok := byFilename[fn]
		if !ok {
			t.Fatalf("missing rule def %q", fn)
		}
		if def.URL != wantURL {
			t.Fatalf("rule %q URL = %q, want %q", fn, def.URL, wantURL)
		}
	}
}

func TestV1033_DownloadValidationSmallMagicRejectBadAndSyncAlias(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)
	defer mgr.Close()

	// Build payloads:
	// 1. Valid zoom.srs (68 bytes, starts with SRS\x03)
	zoomSRS := make([]byte, 68)
	copy(zoomSRS, []byte("SRS\x03x\xda"))
	// 2. Valid zoom.mrs (82 bytes, starts with zstd magic 0x28 0xB5 0x2F 0xFD)
	zoomMRS := make([]byte, 82)
	copy(zoomMRS, []byte{0x28, 0xB5, 0x2F, 0xFD, 0x04, 0x58, 0x10})
	// 3. Valid mock metadb (>= 64 KiB + MMDB tail marker)
	goodMetaDB := make([]byte, 68*1024)
	copy(goodMetaDB[len(goodMetaDB)-20:], []byte("\xAB\xCD\xEFMaxMind.com"))
	sum := sha256.Sum256(goodMetaDB)
	goodMetaSHA := hex.EncodeToString(sum[:]) + "  geoip.metadb\n"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zoom.srs":
			_, _ = w.Write(zoomSRS)
		case "/zoom.mrs":
			_, _ = w.Write(zoomMRS)
		case "/bad.srs":
			_, _ = w.Write([]byte("NOT_SRS_GARBAGE_BYTES_0123456789"))
		case "/bad.mrs":
			_, _ = w.Write([]byte("PLAIN_TEXT_CORRUPTED_MRS_PAYLOAD"))
		case "/html.srs":
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>502 Bad Gateway</body></html>"))
		case "/bad_meta/geoip.metadb":
			_, _ = w.Write(make([]byte, 68*1024))
		case "/good/MetaCubeX/meta-rules-dat/release/geoip.metadb":
			_, _ = w.Write(goodMetaDB)
		case "/good/MetaCubeX/meta-rules-dat/release/geoip.metadb.sha256sum":
			_, _ = w.Write([]byte(goodMetaSHA))
		case "/badsha/MetaCubeX/meta-rules-dat/release/geoip.metadb":
			_, _ = w.Write(goodMetaDB)
		case "/badsha/MetaCubeX/meta-rules-dat/release/geoip.metadb.sha256sum":
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  geoip.metadb\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// Allow small legitimate SRS (68B) and MRS (82B) even inside a parent directory named /opt/cubex/store/etc/rules
	cubexSubDir := filepath.Join(dir, "opt", "cubex", "store", "etc", "rules")
	if err := os.MkdirAll(cubexSubDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := mgr.downloadFile(ts.URL+"/zoom.srs", filepath.Join(cubexSubDir, "zoom.srs")); err != nil {
		t.Fatalf("download zoom.srs (68B) inside cubex/ dir failed: %v", err)
	}
	if err := mgr.downloadFile(ts.URL+"/zoom.mrs", filepath.Join(cubexSubDir, "zoom.mrs")); err != nil {
		t.Fatalf("download zoom.mrs (82B) inside cubex/ dir failed: %v", err)
	}

	// Preserve healthy file on bad download attempt
	healthySRS := filepath.Join(dir, "keep.srs")
	if err := os.WriteFile(healthySRS, zoomSRS, 0644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.downloadFile(ts.URL+"/bad.srs", healthySRS+".tmp"); err == nil {
		t.Fatalf("expected invalid .srs magic to be rejected")
	}
	if got, _ := os.ReadFile(healthySRS); len(got) != 68 {
		t.Fatalf("existing healthy file corrupted on failed download")
	}

	if err := mgr.downloadFile(ts.URL+"/bad.mrs", filepath.Join(dir, "bad.mrs")); err == nil {
		t.Fatalf("expected invalid .mrs magic to be rejected")
	}
	if err := mgr.downloadFile(ts.URL+"/html.srs", filepath.Join(dir, "html.srs")); err == nil {
		t.Fatalf("expected HTML payload to be rejected")
	}
	if err := mgr.downloadFile(ts.URL+"/bad_meta/geoip.metadb", filepath.Join(dir, "bad.metadb")); err == nil {
		t.Fatalf("expected metadb without MaxMind marker to be rejected")
	}

	// Official release asset URL check (SHA256 match succeeds, mismatch fails)
	if err := mgr.downloadFile(ts.URL+"/good/MetaCubeX/meta-rules-dat/release/geoip.metadb", filepath.Join(dir, "geoip.metadb")); err != nil {
		t.Fatalf("expected valid metadb + matching sha256sum to succeed: %v", err)
	}
	if err := mgr.downloadFile(ts.URL+"/badsha/MetaCubeX/meta-rules-dat/release/geoip.metadb", filepath.Join(dir, "geoip_badsha.metadb")); err == nil {
		t.Fatalf("expected sha256sum mismatch to fail")
	}

	// Alias sync check
	aliasDst := filepath.Join(dir, "rules", "geosite-cn.srs")
	if err := syncRuleAliasFile(filepath.Join(cubexSubDir, "zoom.srs"), aliasDst); err != nil {
		t.Fatalf("syncRuleAliasFile failed: %v", err)
	}
	if got, err := os.ReadFile(aliasDst); err != nil || len(got) != 68 {
		t.Fatalf("alias sync content mismatch: err=%v len=%d", err, len(got))
	}
}
