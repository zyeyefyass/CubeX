package probe

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestV1023_BandwidthProberQuotaCacheCancelAndNoFakeSpeed(t *testing.T) {
	t.Run("hard_chunk_limit_daily_quota_and_node_cache_isolation", func(t *testing.T) {
		var payloadHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payloadHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 512*1024))
		}))
		defer srv.Close()

		prober := NewBandwidthProber(QuotaConfig{
			MaxChunkBytes:   128 * 1024, // 128 KiB limit
			DailyQuotaBytes: 300 * 1024, // Allows 2 tests (256 KiB), rejects 3rd (384 KiB > 300 KiB)
			CacheTTL:        6 * time.Hour,
		})

		// Node A over localhost URL -> capped strictly at 128 KiB
		resA, err := prober.ProbeWithKey(t.Context(), "Node-US-01@fpA", "", srv.URL, false)
		if err != nil {
			t.Fatalf("Node A probe failed: %v", err)
		}
		if resA.BytesSampled != 128*1024 || resA.Cached || resA.ThroughputMbps <= 0 {
			t.Fatalf("unexpected Node A result: %+v", resA)
		}

		// Repeat Node A -> hits 6h cache with 0 extra HTTP hits & 0 quota usage
		resACached, err := prober.ProbeWithKey(t.Context(), "Node-US-01@fpA", "", srv.URL, false)
		if err != nil || !resACached.Cached || payloadHits.Load() != 1 {
			t.Fatalf("expected cached Node A without extra fetch, hits=%d err=%v res=%+v", payloadHits.Load(), err, resACached)
		}

		// Node B with different fingerprint MUST NOT hit Node A cache
		resB, err := prober.ProbeWithKey(t.Context(), "Node-JP-02@fpB", "", srv.URL, false)
		if err != nil || resB.Cached || payloadHits.Load() != 2 {
			t.Fatalf("expected isolated Node B fetch, hits=%d err=%v res=%+v", payloadHits.Load(), err, resB)
		}

		used, limit := prober.GetDailyUsage()
		if used != 256*1024 || limit != 300*1024 {
			t.Fatalf("daily usage = %d/%d, want %d/%d", used, limit, 256*1024, 300*1024)
		}

		// 3rd unique node must trip 24h daily quota ceiling without issuing HTTP request
		_, errQuota := prober.ProbeWithKey(t.Context(), "Node-SG-03@fpC", "", srv.URL, false)
		if !errors.Is(errQuota, ErrQuotaExceeded) || payloadHits.Load() != 2 {
			t.Fatalf("expected ErrQuotaExceeded with 2 total HTTP hits, got hits=%d err=%v", payloadHits.Load(), errQuota)
		}
	})

	t.Run("zero_byte_response_returns_error_without_fake_speed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		prober := NewBandwidthProber(DefaultQuotaConfig)
		res, err := prober.ProbeWithKey(t.Context(), "Node-Zero@fp0", "", srv.URL, false)
		if err == nil || res != nil {
			t.Fatalf("expected error on 0-byte response, got res=%+v err=%v", res, err)
		}
		if used, _ := prober.GetDailyUsage(); used != 0 {
			t.Fatalf("expected 0 quota recorded on 0-byte error, got %d", used)
		}
	})

	t.Run("context_cancel_interrupts_stream_immediately", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 32*1024))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(2 * time.Second)
		}))
		defer srv.Close()

		prober := NewBandwidthProber(DefaultQuotaConfig)
		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := prober.ProbeWithKey(ctx, "Node-Slow@fpS", "", srv.URL, false)
		if err == nil || (!errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline")) {
			t.Fatalf("expected context deadline cancellation error, got %v", err)
		}
		if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
			t.Fatalf("expected fast stream abort on ctx cancel, took %v", elapsed)
		}
	})

	t.Run("triangle_active_bandwidth_allows_downward_recalibration", func(t *testing.T) {
		te := NewTriangleEngine(0.40, 0.30, 0.30)
		te.RecordLatency("Node-US-01", 40)
		te.SetBurstSpeed("Node-US-01", 200.0)
		highScore := te.GetNodeScore("Node-US-01")
		if highScore.LastBurstMbps != 200.0 || highScore.BandwidthScore < 90 {
			t.Fatalf("expected high bandwidth score initially, got %+v", highScore)
		}
		// Subsequent active probe discovers throttling to 5 Mbps -> must overwrite high-water mark downward
		te.RecordActiveBandwidthSample("Node-US-01", 5.0, 1024*1024)
		lowScore := te.GetNodeScore("Node-US-01")
		if lowScore.LastBurstMbps != 5.0 || lowScore.BandwidthScore >= highScore.BandwidthScore {
			t.Fatalf("expected active sample to lower PeakBandwidth/BandwidthScore, got %+v vs %+v", lowScore, highScore)
		}
	})
}
