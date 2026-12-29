package main

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/zyeyefyass/CubeX/internal/webhook"
)

func (s *Server) ensureWebhookMgr() *webhook.Manager {
	if s.webhookMgr == nil {
		s.webhookMgr = webhook.NewManager(s.dataDir(), version, detectOutboundIP)
		s.webhookMgr.Start()
	}
	return s.webhookMgr
}

func (s *Server) handleSystemWebhookGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mgr := s.ensureWebhookMgr()
	sendJSON(w, map[string]any{
		"ok":      true,
		"config":  mgr.GetMaskedConfig(),
		"history": mgr.GetHistory(),
	})
}

func (s *Server) handleSystemWebhookSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req webhook.SaveRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "请求格式无效: " + err.Error()})
		return
	}
	mgr := s.ensureWebhookMgr()
	masked, err := mgr.SaveConfig(req)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "WEBHOOK", "通用 Webhook 告警配置已保存")
	}
	sendJSON(w, map[string]any{
		"ok":      true,
		"config":  masked,
		"history": mgr.GetHistory(),
	})
}

func (s *Server) handleSystemWebhookDispatch(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleSystemWebhookGet(w, r)
	case http.MethodPost:
		s.handleSystemWebhookSave(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSystemWebhookTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mgr := s.ensureWebhookMgr()
	rec, err := mgr.SendTest(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		sendJSON(w, map[string]any{
			"ok":      false,
			"error":   err.Error(),
			"record":  rec,
			"history": mgr.GetHistory(),
		})
		return
	}
	sendJSON(w, map[string]any{
		"ok":      true,
		"record":  rec,
		"history": mgr.GetHistory(),
	})
}
