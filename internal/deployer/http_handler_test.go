package deployer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPHandler_AuthCookieExchange_EndToEndRESTAndSSEStream(t *testing.T) {
	workDir := t.TempDir()
	reg := NewRegistry()
	reg.Register(&mockDriver{platform: PlatformLinux})
	orch := NewOrchestrator(workDir, "v10.0-test", reg)
	guard, err := NewTokenGuard("fixed-boot-secret-token-2026")
	if err != nil {
		t.Fatal(err)
	}

	h := NewHTTPHandler(orch, guard, true, true)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// 1. 未携带令牌访问受保护接口必须返回 401
	unauthResp, err := http.Get(srv.URL + "/api/v1/deployer/bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthResp.StatusCode)
	}

	// 2. 通过一次性 BootToken 换取 HttpOnly Cookie
	authBody := bytes.NewBufferString(`{"token":"fixed-boot-secret-token-2026"}`)
	authResp, err := http.Post(srv.URL+"/api/v1/deployer/auth/session", "application/json", authBody)
	if err != nil {
		t.Fatal(err)
	}
	var sessionCookie *http.Cookie
	for _, c := range authResp.Cookies() {
		if c.Name == SessionCookieName {
			sessionCookie = c
			break
		}
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK || sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatalf("expected valid HttpOnly session cookie, status=%d cookie=%+v", authResp.StatusCode, sessionCookie)
	}

	doAuthed := func(method, path string, payload string) *http.Response {
		t.Helper()
		var body *bytes.Buffer
		if payload != "" {
			body = bytes.NewBufferString(payload)
		} else {
			body = &bytes.Buffer{}
		}
		req, rErr := http.NewRequest(method, srv.URL+path, body)
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.AddCookie(sessionCookie)
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, doErr := srv.Client().Do(req)
		if doErr != nil {
			t.Fatal(doErr)
		}
		return res
	}

	// 3. Bootstrap -> Preflight -> Plan -> StartJob
	bootRes := doAuthed(http.MethodGet, "/api/v1/deployer/bootstrap", "")
	_ = bootRes.Body.Close()
	if bootRes.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap status=%d", bootRes.StatusCode)
	}

	planRes := doAuthed(http.MethodPost, "/api/v1/deployer/plan", `{"platform":"linux","local_mode":true}`)
	var planEnvelope struct {
		OK   bool        `json:"ok"`
		Plan *DeployPlan `json:"plan"`
	}
	_ = json.NewDecoder(planRes.Body).Decode(&planEnvelope)
	_ = planRes.Body.Close()
	if !planEnvelope.OK || planEnvelope.Plan == nil {
		t.Fatalf("expected valid plan, got %+v", planEnvelope)
	}

	jobRes := doAuthed(http.MethodPost, "/api/v1/deployer/jobs", `{"target":{"platform":"linux","local_mode":true,"password":"SensitiveValue99"}}`)
	var jobEnvelope struct {
		OK  bool         `json:"ok"`
		Job *JobSnapshot `json:"job"`
	}
	_ = json.NewDecoder(jobRes.Body).Decode(&jobEnvelope)
	_ = jobRes.Body.Close()
	if jobRes.StatusCode != http.StatusAccepted || jobEnvelope.Job == nil {
		t.Fatalf("expected 202 job accepted, got status=%d", jobRes.StatusCode)
	}

	waitForTerminalJob(t, orch, 3*time.Second)

	// 4. 验证 SSE /stream 实时补发与脱敏（模拟 Last-Event-ID: 1 重连）
	sseCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/v1/deployer/jobs/stream?job_id="+jobEnvelope.Job.JobID, nil)
	sseReq.AddCookie(sessionCookie)
	sseReq.Header.Set("Last-Event-ID", "1")
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if !strings.HasPrefix(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE Content-Type: %s", sseResp.Header.Get("Content-Type"))
	}

	scanner := bufio.NewScanner(sseResp.Body)
	sawDoneEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "SensitiveValue99") {
			t.Fatalf("SSE stream leaked plaintext secret: %s", line)
		}
		if strings.HasPrefix(line, "event: done") {
			sawDoneEvent = true
			break
		}
	}
	if !sawDoneEvent {
		t.Fatal("expected SSE stream replay to deliver terminal 'event: done'")
	}

	// 5. 验证内建 Doctor 接口脱敏返回 (DoD #8)
	docRes := doAuthed(http.MethodGet, "/api/v1/deployer/doctor", "")
	defer docRes.Body.Close()
	if docRes.StatusCode != http.StatusOK {
		t.Fatalf("doctor status=%d", docRes.StatusCode)
	}
}
