package webhook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateWebhookURL_SSRFAndPrivateLAN(t *testing.T) {
	allowed := []string{
		"http://127.0.0.1:8080/hook",
		"http://192.0.2.10/notify",
		"http://192.168.50.10:9000/alert",
		"http://10.20.30.40/hook",
		"https://hooks.example.com/cubex",
		"http://[::1]:8080/hook",
	}
	for _, u := range allowed {
		if err := ValidateWebhookURL(u); err != nil {
			t.Fatalf("expected URL allowed: %s, got err=%v", u, err)
		}
	}

	blocked := []string{
		"",
		"ftp://example.com/hook",
		"file:///etc/passwd",
		"http://0.0.0.0/hook",
		"http://[::]/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[fe80::1]/hook",
		"http://224.0.0.1/hook",
	}
	for _, u := range blocked {
		if err := ValidateWebhookURL(u); err == nil {
			t.Fatalf("expected URL blocked: %s", u)
		}
	}
}

func TestWebhook_HMACSignatureCooldownRedirectAndSecretPreserve(t *testing.T) {
	var hits atomic.Int32
	var gotSig, gotEvent string
	var gotBody []byte

	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotSig = r.Header.Get("X-CubeX-Signature-256")
		gotBody, _ = io.ReadAll(r.Body)
		var p Payload
		_ = json.Unmarshal(gotBody, &p)
		gotEvent = p.Event
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer recv.Close()

	mgr := NewManager(t.TempDir(), "v10.3.4-test", func() string { return "192.0.2.253" })
	defer mgr.Stop()

	masked, err := mgr.SaveConfig(SaveRequest{
		Enabled:         true,
		URL:             recv.URL,
		Secret:          "top-secret-key",
		CooldownMinutes: 15,
		Events:          DefaultEventFlags(),
	})
	if err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	if masked.Secret != MaskedSecret || !masked.HasSecret {
		t.Fatalf("expected masked secret in GET/Save response, got %+v", masked)
	}

	// Saving again with blank/masked secret must preserve the existing secret.
	masked2, err := mgr.SaveConfig(SaveRequest{
		Enabled:         true,
		URL:             recv.URL,
		Secret:          MaskedSecret,
		CooldownMinutes: 15,
		Events:          DefaultEventFlags(),
	})
	if err != nil || !masked2.HasSecret {
		t.Fatalf("expected secret preserved on masked save, err=%v got=%+v", err, masked2)
	}

	// First delivery succeeds with valid HMAC-SHA256 signature.
	rec1, err := mgr.deliverNow(context.Background(), EventSubUpdateFailed, "订阅异常", "连续失败 2 次", false)
	if err != nil || !rec1.Success || rec1.HTTPStatus != 200 {
		t.Fatalf("expected success delivery, rec=%+v err=%v", rec1, err)
	}
	wantSig := SignPayloadHMAC("top-secret-key", gotBody)
	if gotSig != wantSig {
		t.Fatalf("signature mismatch: got=%s want=%s", gotSig, wantSig)
	}
	if gotEvent != EventSubUpdateFailed {
		t.Fatalf("unexpected event: %s", gotEvent)
	}

	// Second delivery within cooldown must be suppressed.
	if _, err := mgr.deliverNow(context.Background(), EventSubUpdateFailed, "订阅异常", "再次失败", false); err != nil {
		t.Fatalf("unexpected err on cooldown skip: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cooldown to suppress duplicate delivery, hits=%d", hits.Load())
	}

	// Redirect blocking: server returning 302 to metadata must be rejected without following.
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redir.Close()
	if _, err := mgr.SaveConfig(SaveRequest{
		Enabled:         true,
		URL:             redir.URL,
		CooldownMinutes: 15,
		Events:          DefaultEventFlags(),
	}); err != nil {
		t.Fatalf("SaveConfig redir failed: %v", err)
	}
	recRedir, err := mgr.deliverNow(context.Background(), EventDiskCleanup, "磁盘清理", "test", false)
	if err == nil || recRedir.Success || !strings.Contains(recRedir.Error, "重定向") {
		t.Fatalf("expected redirect rejected, rec=%+v err=%v", recRedir, err)
	}

	// Async EmitAsync must never block and returns true when queued.
	if _, err := mgr.SaveConfig(SaveRequest{
		Enabled:         true,
		URL:             recv.URL,
		CooldownMinutes: 15,
		Events:          DefaultEventFlags(),
	}); err != nil {
		t.Fatalf("SaveConfig async failed: %v", err)
	}
	if !mgr.EmitAsync(EventCoreCrashRecovered, "自愈完成", "切至备用核") {
		t.Fatalf("expected EmitAsync accepted")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hits.Load() >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected async delivery to complete, hits=%d", hits.Load())
	}
}
