package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/dnsrewrite"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

func resolveProxyFromIR(ir *schema.ConfigIR, name string, depth int) *schema.ProxyNode {

	if ir == nil || name == "" || depth > 8 {

		return nil

	}

	trimmed := strings.TrimSpace(name)

	for i := range ir.Proxies {

		if ir.Proxies[i].Name == trimmed && ir.Proxies[i].Type != "direct" && ir.Proxies[i].Type != "block" && ir.Proxies[i].Type != "reject" {

			return &ir.Proxies[i]

		}

	}

	for _, g := range ir.Groups {

		if g.Name == trimmed || strings.EqualFold(g.Name, trimmed) {

			nxt := g.Now

			if nxt == "" && len(g.Proxies) > 0 {

				nxt = g.Proxies[0]

			}

			if nxt != "" && nxt != trimmed {

				if found := resolveProxyFromIR(ir, nxt, depth+1); found != nil {

					return found

				}

			}

		}

	}

	for i := range ir.Proxies {

		if strings.Contains(strings.ToLower(ir.Proxies[i].Name), strings.ToLower(trimmed)) && ir.Proxies[i].Type != "direct" {

			return &ir.Proxies[i]

		}

	}

	return nil

}

type subSyncFailureItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Domain     string `json:"domain"`
	Category   string `json:"category"`
	HTTPStatus int    `json:"http_status,omitempty"`
	UsedProxy  bool   `json:"used_proxy,omitempty"`
	Error      string `json:"error"`
	Hint       string `json:"hint,omitempty"`
}

// resolveReadyLocalMixedProxy 在订阅直连失败前轻量化先验自检本地核心存活、存在真实出站节点与 MixedPort TCP 监听就绪。
func (s *Server) resolveReadyLocalMixedProxy(ctx context.Context) (string, bool) {
	if s == nil || s.engMgr == nil {
		return "", false
	}
	if !s.engMgr.IsCoreReady() || s.engMgr.GetCurrentProcPID() <= 0 {
		return "", false
	}
	ir := s.engMgr.GetIR()
	if ir == nil || ir.Meta.ProxyPaused || ir.Meta.ProxyMode == schema.ModeDirect {
		return "", false
	}
	hasRealProxy := false
	for _, p := range ir.Proxies {
		if p.Type != "" && p.Type != "direct" && p.Type != "block" && p.Type != "reject" {
			hasRealProxy = true
			break
		}
	}
	if !hasRealProxy {
		return "", false
	}
	mixedHostPort := config.ResolveMixedProxyAddr(ir.Network.MixedPort)
	if mixedHostPort == "" {
		return "", false
	}
	d := net.Dialer{Timeout: 80 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp", mixedHostPort)
	if err != nil {
		return "", false
	}
	_ = conn.Close()
	return config.ResolveMixedProxyURL(ir.Network.MixedPort), true
}

func (s *Server) newSubFetcher() *sub.Fetcher {
	return sub.NewFetcherWithOptions(sub.FetchOptions{
		ProxyReadyCheck: s.resolveReadyLocalMixedProxy,
	})
}

func (s *Server) recordSubFetchFailure(subID, subName, category string) {
	s.subFailStreakMu.Lock()
	if s.subFailStreak == nil {
		s.subFailStreak = make(map[string]int)
	}
	s.subFailStreak[subID]++
	streak := s.subFailStreak[subID]
	s.subFailStreakMu.Unlock()
	if streak >= 2 && s.webhookMgr != nil {
		s.webhookMgr.EmitAsync(
			"sub_update_failed",
			"订阅连续更新失败",
			fmt.Sprintf("订阅「%s」已连续失败 %d 次 (类型: %s)，已继续保留本地可用节点", subName, streak, category),
		)
	}
}

func (s *Server) resetSubFetchFailure(subID string) {
	s.subFailStreakMu.Lock()
	if s.subFailStreak != nil {
		delete(s.subFailStreak, subID)
	}
	s.subFailStreakMu.Unlock()
}

func clearSubErrorRecord(subRec *schema.Subscription) {
	if subRec == nil {
		return
	}
	subRec.LastStatus = "ok"
	subRec.LastErrorCategory = ""
	subRec.LastErrorHTTP = 0
	subRec.LastErrorMessage = ""
	subRec.LastErrorHint = ""
	subRec.LastErrorAt = 0
}

func applySubFetchErrorRecord(subRec *schema.Subscription, err error) subSyncFailureItem {
	cat, dom, usedProxy, httpStatus, hint := sub.ClassifyFetchErrorDetails(err)
	if cat == "" {
		cat = "network_error"
	}
	msg := "订阅拉取失败"
	if err != nil {
		msg = err.Error()
	}
	if hint == "" {
		hint = sub.SuggestFetchHint(cat, httpStatus, msg)
	}
	if subRec != nil {
		subRec.LastStatus = "error"
		subRec.LastErrorCategory = cat
		subRec.LastErrorHTTP = httpStatus
		subRec.LastErrorMessage = msg
		subRec.LastErrorHint = hint
		subRec.LastErrorAt = time.Now().Unix()
	}
	item := subSyncFailureItem{
		Domain:     dom,
		Category:   cat,
		HTTPStatus: httpStatus,
		UsedProxy:  usedProxy,
		Error:      msg,
		Hint:       hint,
	}
	if subRec != nil {
		item.ID = subRec.ID
		item.Name = subRec.Name
	}
	return item
}

func applySubCircuitBreakRecord(subRec *schema.Subscription, msg string) {
	if subRec == nil {
		return
	}
	subRec.LastStatus = "circuit_broken"
	subRec.LastErrorCategory = "circuit_broken"
	subRec.LastErrorHTTP = 0
	subRec.LastErrorMessage = msg
	subRec.LastErrorHint = "远端节点数骤降已触发防清空保护，保留原可用节点；若确认服务商正常精简，可展开或点强制更新"
	subRec.LastErrorAt = time.Now().Unix()
}

func collectSubProxies(proxies []schema.ProxyNode, subID string) []schema.ProxyNode {
	var out []schema.ProxyNode
	for _, p := range proxies {
		if p.SubID == subID {
			out = append(out, p)
		}
	}
	return out
}

func snapshotSubBeforeReplace(s *Server, subRec schema.Subscription, oldNodes []schema.ProxyNode, reason string) {
	if s == nil || s.subSnapshots == nil || len(oldNodes) == 0 || subRec.ID == "" {
		return
	}
	if _, err := s.subSnapshots.SaveIfChanged(subRec, oldNodes, reason); err != nil {
		log.Printf("⚠️ [SubSnapshot] 保存订阅 %s 更新前快照失败: %v", subRec.ID, err)
	}
}


func (s *Server) handleRulesDeltaStatus(w http.ResponseWriter, r *http.Request) {
	if s.deltaRulesMgr == nil {
		sendJSON(w, map[string]any{"status": "error", "message": "delta manager not initialized"})
		return
	}
	sendJSON(w, map[string]any{
		"status": "ok",
		"delta":  s.deltaRulesMgr.GetStatus(),
	})
}

// --- 维度三：物理双 WAN 动态感知与对等运营商分流 ---


func (s *Server) handleDNSPrefetchStatus(w http.ResponseWriter, r *http.Request) {
	st := s.dnsPrefetchMgr.GetStatus()
	sendJSON(w, map[string]any{"status": "ok", "prefetch": st})
}


func (s *Server) handleDNSPrefetchToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	st := s.dnsPrefetchMgr.Toggle(req.Enabled)
	action := "启用"
	if !req.Enabled {
		action = "暂停"
	}
	s.logBuffer.Add("INFO", "DNS", fmt.Sprintf("DNS 常访域名主动预取与负缓存免疫巡航已%s", action))
	sendJSON(w, map[string]any{"status": "ok", "prefetch": st})
}


func (s *Server) handleDNSPrefetchFlush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := s.dnsPrefetchMgr.Flush()
	s.logBuffer.Add("INFO", "DNS", "已刷新常访域名内存热池并重置负缓存免疫计数")
	sendJSON(w, map[string]any{"status": "ok", "prefetch": st})
}

// ── 宿主底座策略路由影子巡检与防篡改自愈器 API ──


func (s *Server) handleSubAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Name string `json:"name"`

		URL string `json:"url"`

		Type string `json:"type"`

		Content string `json:"content"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if req.URL == "" && req.Content == "" {

		http.Error(w, "url or content required", http.StatusBadRequest)

		return

	}

	var res *sub.FetchResult

	if req.Content != "" {

		nodes, err := sub.UniversalSmartParse(req.Content)

		if err != nil {

			sendJSON(w, map[string]any{"status": "error", "error": err.Error()})

			return

		}

		res = &sub.FetchResult{

			Nodes: nodes,

			NodeCount: len(nodes),

			DurationMs: 1,
		}

	} else if strings.HasPrefix(req.URL, "http://") || strings.HasPrefix(req.URL, "https://") {

		fetcher := s.newSubFetcher()

		var err error

		res, err = fetcher.FetchWithContext(r.Context(), req.URL)

		if err != nil {
			cat, dom, usedProxy, httpStatus, hint := sub.ClassifyFetchErrorDetails(err)
			sendJSON(w, map[string]any{
				"status":         "error",
				"error":          err.Error(),
				"error_category": cat,
				"error_domain":   dom,
				"http_status":    httpStatus,
				"error_hint":     hint,
				"used_proxy":     usedProxy,
			})

			return

		}

	} else if strings.HasPrefix(req.URL, "file://") {

		dataDir := filepath.Clean(s.dataDir())
		rawPath := strings.TrimPrefix(req.URL, "file://")
		absPath, absErr := filepath.Abs(rawPath)
		rel, relErr := filepath.Rel(dataDir, absPath)
		if absErr != nil || relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			sendJSON(w, map[string]any{"status": "error", "error": "本地订阅文件仅允许读取数据目录内的文件"})
			return
		}

		data, err := os.ReadFile(absPath)

		if err != nil {

			sendJSON(w, map[string]any{"status": "error", "error": err.Error()})

			return

		}

		nodes, err := sub.ParseSubscription(data)

		if err != nil {

			sendJSON(w, map[string]any{"status": "error", "error": err.Error()})

			return

		}

		res = &sub.FetchResult{

			Nodes: nodes,

			NodeCount: len(nodes),

			DurationMs: 1,
		}

	} else {

		sendJSON(w, map[string]any{"status": "error", "error": "不支持的订阅协议，仅允许 http/https 或数据目录内 file://"})
		return

	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()

	subID := fmt.Sprintf("sub_%d", time.Now().Unix())

	if req.Name == "" {

		req.Name = fmt.Sprintf("订阅 %d", len(ir.Subscriptions)+1)

	}

	newSub := schema.Subscription{

		ID: subID,

		Name: req.Name,

		URL: req.URL,

		Type: req.Type,

		Enabled: true,

		NodeCount: res.NodeCount,

		UsedBytes: res.Upload + res.Download,

		TotalBytes: res.Total,

		ExpireAt: res.Expire,

		UpdatedAt: time.Now(),
	}

	ir.Subscriptions = append(ir.Subscriptions, newSub)

	// Merge new nodes into Proxies with airport prefix

	nodeNames := make([]string, 0, len(res.Nodes))

	for _, n := range res.Nodes {

		n.SubID = subID

		prefix := fmt.Sprintf("[%s]", req.Name)

		if !strings.HasPrefix(n.Name, prefix) {

			n.Name = fmt.Sprintf("%s %s", prefix, n.Name)

		}

		ir.Proxies = append(ir.Proxies, n)

		nodeNames = append(nodeNames, n.Name)

	}

	schema.SyncAllStrategyGroups(ir)

	s.engMgr.UpdateIR(ir)

	// Re-trigger compilation for active engine
	resp := map[string]any{
		"ok":          true,
		"status":      "added",
		"sub_id":      subID,
		"node_count":  res.NodeCount,
		"duration_ms": res.DurationMs,
	}
	s.reloadActiveEngineWithNotice("订阅已保存", resp)
	s.scheduleBackgroundSubNodesProbe([]string{subID})
	sendJSON(w, resp)

}


func (s *Server) handleSubBatchAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Items []struct {
			Name string `json:"name"`

			URL string `json:"url"`
		} `json:"items"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	if len(req.Items) == 0 {

		sendJSON(w, map[string]any{"ok": false, "error": "请至少提供一条有效的网络订阅"})

		return

	}

	type fetchedSubItem struct {
		name string
		url  string
		res  *sub.FetchResult
	}
	var fetchedItems []fetchedSubItem
	var failedItems []map[string]string
	fetcher := s.newSubFetcher()

	for _, item := range req.Items {
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" {
			continue
		}
		name := strings.TrimSpace(item.Name)
		res, err := fetcher.FetchWithContext(r.Context(), rawURL)
		if err != nil || res == nil || res.NodeCount == 0 || len(res.Nodes) == 0 {
			cat, dom, _, httpCode, hint := sub.ClassifyFetchErrorDetails(err)
			if cat == "" {
				cat = "empty_body"
				hint = sub.SuggestFetchHint(cat, 0, "")
			}
			errText := "未解析到有效节点"
			if err != nil {
				errText = err.Error()
			}
			failedItems = append(failedItems, map[string]string{
				"name":        name,
				"domain":      dom,
				"category":    cat,
				"http_status": strconv.Itoa(httpCode),
				"hint":        hint,
				"error":       errText,
			})
			continue
		}
		fetchedItems = append(fetchedItems, fetchedSubItem{
			name: name,
			url:  rawURL,
			res:  res,
		})
	}

	if len(fetchedItems) == 0 {
		msg := "所有订阅链接均拉取或解析失败，未导入任何空订阅"
		if len(failedItems) > 0 && failedItems[0]["error"] != "" {
			msg = fmt.Sprintf("批量导入失败（%d 条均未获取到有效节点）: %s", len(failedItems), failedItems[0]["error"])
		}
		sendJSON(w, map[string]any{
			"ok":           false,
			"error":        msg,
			"added_subs":   0,
			"total_nodes":  0,
			"failed_count": len(failedItems),
			"failed_items": failedItems,
		})
		return
	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()
	addedCount := 0
	totalNodes := 0
	nowTs := time.Now()

	addedIDs := make([]string, 0, len(fetchedItems))
	for i, it := range fetchedItems {
		name := it.name
		if name == "" {
			name = fmt.Sprintf("网络订阅 %d", len(ir.Subscriptions)+1)
		}
		subID := fmt.Sprintf("sub_%d_%d", nowTs.Unix(), i)
		addedIDs = append(addedIDs, subID)
		newSub := schema.Subscription{
			ID:         subID,
			Name:       name,
			URL:        it.url,
			Enabled:    true,
			NodeCount:  it.res.NodeCount,
			UsedBytes:  it.res.Upload + it.res.Download,
			TotalBytes: it.res.Total,
			ExpireAt:   it.res.Expire,
			UpdatedAt:  nowTs,
		}
		ir.Subscriptions = append(ir.Subscriptions, newSub)

		prefix := fmt.Sprintf("[%s]", name)
		for _, n := range it.res.Nodes {
			n.SubID = subID
			if !strings.HasPrefix(n.Name, prefix) {
				n.Name = fmt.Sprintf("%s %s", prefix, n.Name)
			}
			ir.Proxies = append(ir.Proxies, n)
			totalNodes++
		}
		addedCount++
	}

	resp := map[string]any{
		"ok":           true,
		"added_subs":   addedCount,
		"total_nodes":  totalNodes,
		"failed_count": len(failedItems),
		"failed_items": failedItems,
	}
	if addedCount > 0 {
		schema.SyncAllStrategyGroups(ir)
		s.engMgr.UpdateIR(ir)
		s.reloadActiveEngineWithNotice("批量订阅已保存", resp)
		s.scheduleBackgroundSubNodesProbe(addedIDs)
	}

	sendJSON(w, resp)

}


func (s *Server) handleSubDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	if req.ID == "" {

		http.Error(w, "id required", http.StatusBadRequest)

		return

	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()

	newSubs := make([]schema.Subscription, 0)

	for _, sub := range ir.Subscriptions {

		if sub.ID != req.ID {

			newSubs = append(newSubs, sub)

		}

	}

	ir.Subscriptions = newSubs

	// Remove proxies belonging to this sub

	newProxies := make([]schema.ProxyNode, 0)

	removedNames := make(map[string]bool)

	for _, p := range ir.Proxies {

		if p.SubID == req.ID {

			removedNames[p.Name] = true

		} else {

			newProxies = append(newProxies, p)

		}

	}

	ir.Proxies = newProxies

	// Clean up groups

	for i := range ir.Groups {

		newGrpProxies := make([]string, 0)

		for _, name := range ir.Groups[i].Proxies {

			if !removedNames[name] {

				newGrpProxies = append(newGrpProxies, name)

			}

		}

		ir.Groups[i].Proxies = newGrpProxies

		if removedNames[ir.Groups[i].Now] && len(newGrpProxies) > 0 {

			ir.Groups[i].Now = newGrpProxies[0]

		}

	}

	s.engMgr.UpdateIR(ir)

	if s.subSnapshots != nil {
		_ = s.subSnapshots.DeleteSubSnapshots(req.ID)
	}

	_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())

	sendJSON(w, map[string]any{"ok": true, "deleted_id": req.ID})

}


func (s *Server) handleSubToggle(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`

		Enabled bool `json:"enabled"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()

	for i := range ir.Subscriptions {

		if ir.Subscriptions[i].ID == req.ID {

			ir.Subscriptions[i].Enabled = req.Enabled

			break

		}

	}

	schema.SyncAllStrategyGroups(ir)

	s.engMgr.UpdateIR(ir)

	_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())

	sendJSON(w, map[string]any{"ok": true})

}


func (s *Server) handleNodeAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Name        string `json:"name"`
		Link        string `json:"link"`
		DialerProxy string `json:"dialer_proxy"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	req.Link = strings.TrimSpace(req.Link)

	if req.Link == "" {

		sendJSON(w, map[string]any{"ok": false, "error": "节点链接不能为空"})

		return

	}

	var node schema.ProxyNode

	var err error

	if strings.Contains(req.Link, "://") {

		node, err = sub.ParseURILink(req.Link)

	} else {

		nodes, pErr := sub.UniversalSmartParse(req.Link)

		if pErr == nil && len(nodes) > 0 {

			node = nodes[0]

		} else {

			err = fmt.Errorf("无法解析节点链接")

		}

	}

	if err != nil || node.Server == "" {

		sendJSON(w, map[string]any{"ok": false, "error": "节点格式无法识别，请检查 ss://, vmess://, vless://, trojan://, hysteria2://, tuic://, socks5://, http:// 链接"})

		return

	}

	ir := s.engMgr.GetIR()

	if isSelfLoopbackProxyTarget(node, ir.Network.ClashAPIPort, ir) {

		sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("禁止将 CubeX 自身监听端口 (%s:%d) 添加为出站节点，请填写其它客户端或远端代理端口", node.Server, node.Port)})

		return

	}

	if req.Name != "" {

		node.Name = req.Name

	}

	if node.Name == "" {

		node.Name = fmt.Sprintf("节点-%s:%d", node.Server, node.Port)

	}

	if !strings.HasPrefix(node.Name, "[自建]") {

		node.Name = fmt.Sprintf("[自建] %s", node.Name)

	}

	node.SubID = "custom"

	// Ensure unique node name

	exists := false

	for _, p := range ir.Proxies {

		if p.Name == node.Name {

			exists = true

			break

		}

	}

	if exists {

		node.Name = fmt.Sprintf("%s (%d)", node.Name, time.Now().Unix()%1000)

	}

	if dp := strings.TrimSpace(req.DialerProxy); dp != "" {
		if err := validateAndApplyChainHop(ir, -1, node.Name, dp); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		node.DialerProxy = dp
	}

	ir.Proxies = append(ir.Proxies, node)

	schema.SyncAllStrategyGroups(ir)

	s.engMgr.UpdateIR(ir)

	resp := map[string]any{
		"ok":   true,
		"node": node,
	}
	s.reloadActiveEngineWithNotice("自建节点已保存", resp)
	sendJSON(w, resp)

}


func (s *Server) handleNodeBatchAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Items []struct {
			Name        string `json:"name"`
			Link        string `json:"link"`
			DialerProxy string `json:"dialer_proxy"`
		} `json:"items"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	if len(req.Items) == 0 {

		sendJSON(w, map[string]any{"ok": false, "error": "请至少提供一个有效的节点链接"})

		return

	}

	ir := s.engMgr.GetIR()

	addedCount := 0
	skippedLoopback := 0

	for i, item := range req.Items {

		link := strings.TrimSpace(item.Link)

		if link == "" {

			continue

		}

		name := strings.TrimSpace(item.Name)

		var node schema.ProxyNode

		var err error

		if strings.Contains(link, "://") {

			node, err = sub.ParseURILink(link)

		} else {

			nodes, pErr := sub.UniversalSmartParse(link)

			if pErr == nil && len(nodes) > 0 {

				node = nodes[0]

			} else {

				err = fmt.Errorf("无法解析节点")

			}

		}

		if err != nil || node.Server == "" {

			continue

		}

		if isSelfLoopbackProxyTarget(node, ir.Network.ClashAPIPort, ir) {

			skippedLoopback++

			continue

		}

		if name != "" {

			node.Name = name

		}

		if node.Name == "" {

			node.Name = fmt.Sprintf("节点-%s:%d", node.Server, node.Port)

		}

		if !strings.HasPrefix(node.Name, "[自建]") {

			node.Name = fmt.Sprintf("[自建] %s", node.Name)

		}

		node.SubID = "custom"

		for _, p := range ir.Proxies {

			if p.Name == node.Name {

				node.Name = fmt.Sprintf("%s (%d)", node.Name, (time.Now().Unix()%1000)+int64(i))

				break

			}

		}

		if dp := strings.TrimSpace(item.DialerProxy); dp != "" {
			if cErr := validateAndApplyChainHop(ir, -1, node.Name, dp); cErr == nil {
				node.DialerProxy = dp
			}
		}

		ir.Proxies = append(ir.Proxies, node)

		addedCount++

	}

	if addedCount > 0 {

		schema.SyncAllStrategyGroups(ir)

		s.engMgr.UpdateIR(ir)

		_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())

	}

	resp := map[string]any{
		"ok":               true,
		"added_nodes":      addedCount,
		"skipped_loopback": skippedLoopback,
	}
	if addedCount > 0 {
		s.reloadActiveEngineWithNotice("批量自建节点已保存", resp)
	}
	sendJSON(w, resp)

}


func (s *Server) handleNodeDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Name string `json:"name"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	if req.Name == "" {

		http.Error(w, "name required", http.StatusBadRequest)

		return

	}

	ir := s.engMgr.GetIR()

	newProxies := make([]schema.ProxyNode, 0)

	for _, p := range ir.Proxies {

		if p.Name != req.Name {

			newProxies = append(newProxies, p)

		}

	}

	ir.Proxies = newProxies

	for i := range ir.Groups {

		newGrpProxies := make([]string, 0)

		for _, name := range ir.Groups[i].Proxies {

			if name != req.Name {

				newGrpProxies = append(newGrpProxies, name)

			}

		}

		ir.Groups[i].Proxies = newGrpProxies

		if ir.Groups[i].Now == req.Name && len(newGrpProxies) > 0 {

			ir.Groups[i].Now = newGrpProxies[0]

		}

	}

	s.UpdateIRAndReload(ir, 50*time.Millisecond)

	sendJSON(w, map[string]any{"ok": true, "deleted_name": req.Name})

}

func validateAndApplyChainHop(ir *schema.ConfigIR, targetIdx int, nodeName, rawDialer string) error {
	dp := strings.TrimSpace(rawDialer)
	if dp == "" {
		return nil
	}
	if strings.ContainsAny(dp, "\r\n\t") {
		return fmt.Errorf("前置中转名称包含非法控制字符")
	}
	if schema.IsReservedChainTarget(dp) || dp == nodeName {
		return fmt.Errorf("前置中转跳板不可指向节点自身或 DIRECT / REJECT / GLOBAL")
	}

	foundTarget := false
	for i, p := range ir.Proxies {
		if i == targetIdx || p.Disabled || p.Name == "" || schema.IsInformationalOrInvalidNode(p.Name) {
			continue
		}
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt == "" || pt == "direct" || pt == "block" || pt == "reject" {
			continue
		}
		if p.Name == dp {
			foundTarget = true
			break
		}
	}
	if !foundTarget {
		for _, g := range ir.Groups {
			if !g.Disabled && g.Name == dp {
				foundTarget = true
				break
			}
		}
	}
	if !foundTarget {
		return fmt.Errorf("未找到有效的前置中转目标 %q，请选择在用节点或策略组", dp)
	}

	simIR := ir.Clone()
	if targetIdx >= 0 && targetIdx < len(simIR.Proxies) {
		simIR.Proxies[targetIdx].Name = nodeName
		simIR.Proxies[targetIdx].DialerProxy = dp
		if simIR.Proxies[targetIdx].RawConfig != nil {
			delete(simIR.Proxies[targetIdx].RawConfig, "dialer-proxy")
			delete(simIR.Proxies[targetIdx].RawConfig, "underlying-proxy")
			delete(simIR.Proxies[targetIdx].RawConfig, "detour")
		}
	} else {
		simIR.Proxies = append(simIR.Proxies, schema.ProxyNode{
			Name:        nodeName,
			Type:        "socks5",
			Server:      "198.51.100.1",
			Port:        1080,
			SubID:       "custom",
			DialerProxy: dp,
		})
	}
	schema.SyncAllStrategyGroups(simIR)
	if chain, cyclic := schema.DetectChainCycle(simIR); cyclic {
		return fmt.Errorf("检测到链式代理环路（%s），请更换其它前置中转跳板", chain)
	}
	return nil
}

func (s *Server) handleNodeUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SubID       string  `json:"sub_id"`
		Name        string  `json:"name"`
		NewName     string  `json:"new_name"`
		Link        string  `json:"link"`
		DialerProxy *string `json:"dialer_proxy"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "请求格式无效: " + err.Error()})
		return
	}

	origName := strings.TrimSpace(req.Name)
	if origName == "" {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": "节点名称不能为空"})
		return
	}

	ir := s.engMgr.GetIR()
	targetIdx := -1
	for i, p := range ir.Proxies {
		if p.Name == origName && (req.SubID == "" || p.SubID == req.SubID) {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		w.WriteHeader(http.StatusNotFound)
		sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("未找到节点 %q", origName)})
		return
	}

	updated := ir.Proxies[targetIdx]
	isCustom := updated.SubID == "custom" || updated.SubID == ""
	newLink := strings.TrimSpace(req.Link)
	if newLink != "" && isCustom {
		var parsed schema.ProxyNode
		var pErr error
		if strings.Contains(newLink, "://") {
			parsed, pErr = sub.ParseURILink(newLink)
		} else {
			nodes, uErr := sub.UniversalSmartParse(newLink)
			if uErr == nil && len(nodes) > 0 {
				parsed = nodes[0]
			} else {
				pErr = fmt.Errorf("无法解析节点链接")
			}
		}
		if pErr != nil || parsed.Server == "" {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "节点链接格式无法识别"})
			return
		}
		if isSelfLoopbackProxyTarget(parsed, ir.Network.ClashAPIPort, ir) {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("禁止将 CubeX 自身监听端口 (%s:%d) 添加为出站节点", parsed.Server, parsed.Port)})
			return
		}
		parsed.Name = updated.Name
		parsed.SubID = updated.SubID
		parsed.Disabled = updated.Disabled
		parsed.DialerProxy = updated.DialerProxy
		updated = parsed
	}

	if nn := strings.TrimSpace(req.NewName); nn != "" && isCustom {
		if strings.ContainsAny(nn, "\r\n") {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "节点名称包含非法换行符"})
			return
		}
		if !strings.HasPrefix(nn, "[自建]") {
			nn = "[自建] " + nn
		}
		for i, p := range ir.Proxies {
			if i != targetIdx && p.Name == nn {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("节点名称 %q 已存在", nn)})
				return
			}
		}
		updated.Name = nn
	}

	if req.DialerProxy != nil {
		dp := strings.TrimSpace(*req.DialerProxy)
		if dp != "" {
			if err := validateAndApplyChainHop(ir, targetIdx, updated.Name, dp); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		updated.DialerProxy = dp
		if updated.RawConfig != nil {
			delete(updated.RawConfig, "dialer-proxy")
			delete(updated.RawConfig, "underlying-proxy")
			delete(updated.RawConfig, "detour")
		}
	}

	oldName := ir.Proxies[targetIdx].Name
	ir.Proxies[targetIdx] = updated
	if oldName != updated.Name {
		for i := range ir.Proxies {
			if ir.Proxies[i].DialerProxy == oldName {
				ir.Proxies[i].DialerProxy = updated.Name
			}
		}
	}

	schema.SyncAllStrategyGroups(ir)
	s.engMgr.UpdateIR(ir)

	resp := map[string]any{
		"ok":   true,
		"node": updated,
	}
	s.reloadActiveEngineWithNotice("节点链式配置已保存", resp)
	sendJSON(w, resp)
}

func applySubDisabledState(sub schema.Subscription, node *schema.ProxyNode) {
	if node == nil {
		return
	}
	node.Disabled = sub.ShouldDisableNode(*node)
	if node.Disabled {
		node.Delay = 0
		node.DelayStatus = "disabled"
		node.DelayText = "已禁用"
	}
}

func (s *Server) handleNodeToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendJSONError(w, http.StatusMethodNotAllowed, "请求方法不支持，请使用 POST")
		return
	}

	var req struct {
		Name     string `json:"name"`
		NodeName string `json:"node_name"`
		SubID    string `json:"sub_id"`
		Disabled *bool  `json:"disabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSONError(w, http.StatusBadRequest, "请求参数 JSON 解析失败: "+err.Error())
		return
	}

	targetName := strings.TrimSpace(req.Name)
	if targetName == "" {
		targetName = strings.TrimSpace(req.NodeName)
	}
	if targetName == "" {
		sendJSONError(w, http.StatusBadRequest, "节点名称不能为空")
		return
	}
	reqSubID := strings.TrimSpace(req.SubID)

	s.subSyncMu.Lock()
	ir := s.engMgr.GetIR()
	if ir == nil {
		s.subSyncMu.Unlock()
		sendJSONError(w, http.StatusInternalServerError, "系统配置尚未初始化")
		return
	}

	foundIdx := -1
	for i, p := range ir.Proxies {
		if p.Name == targetName && (reqSubID == "" || p.SubID == reqSubID) {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 && reqSubID == "custom" {
		for i, p := range ir.Proxies {
			if p.Name == targetName && p.SubID == "" {
				foundIdx = i
				break
			}
		}
	}
	if foundIdx < 0 {
		s.subSyncMu.Unlock()
		sendJSONError(w, http.StatusNotFound, fmt.Sprintf("未找到目标节点: %s", targetName))
		return
	}

	nextDisabled := !ir.Proxies[foundIdx].Disabled
	if req.Disabled != nil {
		nextDisabled = *req.Disabled
	}
	ir.Proxies[foundIdx].Disabled = nextDisabled
	if nextDisabled {
		ir.Proxies[foundIdx].Delay = 0
		ir.Proxies[foundIdx].DelayStatus = "disabled"
		ir.Proxies[foundIdx].DelayText = "已禁用"
		s.delayCacheMu.Lock()
		if s.delayCache != nil {
			delete(s.delayCache, ir.Proxies[foundIdx].Name)
		}
		s.delayCacheMu.Unlock()
	} else if ir.Proxies[foundIdx].DelayStatus == "disabled" {
		ir.Proxies[foundIdx].DelayStatus = ""
		ir.Proxies[foundIdx].DelayText = ""
	}

	nodeSnap := ir.Proxies[foundIdx]
	subID := nodeSnap.SubID
	if subID != "" && subID != "custom" {
		for i := range ir.Subscriptions {
			if ir.Subscriptions[i].ID == subID {
				ir.Subscriptions[i].SetNodeDisabled(nodeSnap, nextDisabled)
				break
			}
		}
	}

	schema.SyncAllStrategyGroups(ir)
	err := s.engMgr.UpdateIRWithErr(ir)
	s.subSyncMu.Unlock()
	if err != nil {
		sendJSONError(w, http.StatusInternalServerError, "保存节点禁用状态失败: "+err.Error())
		return
	}

	actionLabel := "已启用节点"
	if nextDisabled {
		actionLabel = "已禁用节点"
	}
	resp := map[string]any{
		"ok":       true,
		"name":     nodeSnap.Name,
		"sub_id":   subID,
		"disabled": nextDisabled,
		"message":  fmt.Sprintf("%s: %s", actionLabel, nodeSnap.Name),
	}
	_ = s.reloadActiveEngineWithNotice(actionLabel, resp)
	sendJSON(w, resp)
}


func (s *Server) handleGroupSelect(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Group string `json:"group"`

		Node string `json:"node"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if req.Group == "" || req.Node == "" {

		http.Error(w, "group and node required", http.StatusBadRequest)

		return

	}

	ir := s.engMgr.GetIR()

	updated := false

	for i := range ir.Groups {

		if ir.Groups[i].Name == req.Group {

			ir.Groups[i].Now = req.Node

			updated = true

			break

		}

	}

	if updated {

		s.engMgr.UpdateIR(ir)

		clashPort := ir.Network.ClashAPIPort
		if clashPort <= 0 {
			clashPort = 9090
		}
		clashSecret := ir.Network.ClashSecret
		groupName := req.Group
		targetNode := req.Node

		// If Clash API is available, notify Mihomo / sing-box and purge stale connections
		SafeGo("GroupSelectPurge", func() {

			payload, _ := json.Marshal(map[string]string{"name": targetNode})

			escapedGroup := encodeClashProxyPath(groupName)

			reqURL := fmt.Sprintf("http://127.0.0.1:%d/proxies/%s", clashPort, escapedGroup)

			client := http.Client{Timeout: 1 * time.Second}

			cReq, err := http.NewRequest(http.MethodPut, reqURL, bytes.NewBuffer(payload))

			if err == nil {

				cReq.Header.Set("Content-Type", "application/json")
				if clashSecret != "" {
					cReq.Header.Set("Authorization", "Bearer "+clashSecret)
				}

				if resp, err := client.Do(cReq); err == nil && resp != nil {

					netutil.DrainAndCloseBody(resp)

				}

			}

			// Terminate active HTTP/2 and keep-alive sockets so new traffic immediately routes through the new node

			delReq, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("http://127.0.0.1:%d/connections", clashPort), nil)

			if err == nil {
				if clashSecret != "" {
					delReq.Header.Set("Authorization", "Bearer "+clashSecret)
				}

				if resp, err := client.Do(delReq); err == nil && resp != nil {

					netutil.DrainAndCloseBody(resp)

				}

			}

		})

	}

	sendJSON(w, map[string]any{

		"ok": true,

		"group": req.Group,

		"now": req.Node,
	})

}


func (s *Server) handleMinimalGroupsToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		MinimalGroups bool `json:"minimal_groups"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ir := s.engMgr.GetIR()
	ir.Meta.MinimalGroups = req.MinimalGroups
	schema.SyncAllStrategyGroups(ir)
	s.engMgr.UpdateIR(ir)

	notice := "已恢复标准全量地区与业务策略分组"
	if req.MinimalGroups {
		notice = "已切换为极简核心策略组视图，冗余规则目标已自动安全回退"
	}
	resp := map[string]any{
		"ok":             true,
		"minimal_groups": ir.Meta.MinimalGroups,
		"group_count":    len(ir.Groups),
	}
	s.reloadActiveEngineWithNotice(notice, resp)
	sendJSON(w, resp)
}

func (s *Server) handleGroupRuleToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		GroupName string `json:"group_name"`
		Disabled  bool   `json:"disabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}
	groupName := strings.TrimSpace(req.GroupName)
	if groupName == "" {
		sendJSON(w, map[string]any{"ok": false, "error": "group_name 不能为空"})
		return
	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()
	if ir == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "IR 尚未初始化"})
		return
	}
	idx := -1
	for i := range ir.Groups {
		if ir.Groups[i].Name == groupName {
			idx = i
			break
		}
	}
	if idx < 0 && groupName != "🛑 广告拦截" {
		sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("策略分组「%s」不存在", groupName)})
		return
	}
	if groupName == "DIRECT" || groupName == "REJECT" || groupName == "🎯 国内流量" || groupName == "🎯 全球直连" {
		sendJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("基础底座分组「%s」不允许停用内置直连/放行规则", groupName)})
		return
	}

	prevIR := ir.Clone()
	if idx >= 0 {
		ir.Groups[idx].RuleDisabled = req.Disabled
	}
	if groupName == "🛑 广告拦截" {
		ir.AdBlockEnabled = !req.Disabled
		if s.adblockMgr != nil {
			_ = s.adblockMgr.SetFilterEnabled(!req.Disabled)
		}
	}
	if err := s.engMgr.UpdateIRWithErr(ir); err != nil {
		_ = s.engMgr.UpdateIRWithErr(prevIR)
		sendJSON(w, map[string]any{"ok": false, "error": "持久化规则分组开关失败: " + err.Error()})
		return
	}

	notice := fmt.Sprintf("已恢复「%s」独立分流规则匹配", groupName)
	if req.Disabled {
		if groupName == "🛑 广告拦截" {
			notice = "已停用「🛑 广告拦截」拦截规则（不再拦截广告域名）"
		} else {
			notice = fmt.Sprintf("已旁路「%s」专属分流规则（相关流量顺延进入默认分流）", groupName)
		}
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "GROUP_RULE", notice)
	}
	resp := map[string]any{
		"ok":              true,
		"group_name":      groupName,
		"rule_disabled":   req.Disabled,
		"adblock_enabled": ir.AdBlockEnabled,
	}
	s.reloadActiveEngineWithNotice(notice, resp)
	sendJSON(w, resp)
}

func (s *Server) handleCustomGroupAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Name string `json:"name"`

		Icon string `json:"icon"`

		Type string `json:"type"`

		Proxies []string `json:"proxies"`

		Now string `json:"now"`

		RuleType string `json:"rule_type"`

		RuleValue string `json:"rule_value"`

		FilterKeywords []string `json:"filter_keywords"`

		ExcludeKeywords []string `json:"exclude_keywords"`

		FilterLogic string `json:"filter_logic"`

		FilterRegex string `json:"filter_regex"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	req.Name = strings.TrimSpace(req.Name)

	if req.Name == "" {

		sendJSON(w, map[string]any{"ok": false, "error": "业务分流名称不能为空"})

		return

	}

	ir := s.engMgr.GetIR()

	for _, g := range ir.Groups {

		if g.Name == req.Name {

			sendJSON(w, map[string]any{"ok": false, "error": "该策略组名称已存在"})

			return

		}

	}

	if req.Type == "" {

		req.Type = "select"

	}

	if req.Icon == "" {

		req.Icon = "default"

	}

	if len(req.FilterKeywords) > 0 || len(req.ExcludeKeywords) > 0 || req.FilterRegex != "" {

		matched := schema.FilterNodesByKeywordsWithExclude(ir.Proxies, req.FilterKeywords, req.ExcludeKeywords, req.FilterLogic, req.FilterRegex)

		if len(matched) > 0 {

			schema.SortNodeNamesByHealthAndQuality(matched, ir.Proxies)
			req.Proxies = matched

		} else {

			req.Proxies = []string{"DIRECT"}

		}

	}

	if len(req.Proxies) == 0 {

		req.Proxies = []string{"🇭🇰 香港自动", "🇹🇼 台湾自动", "🇸🇬🇯🇵🇰🇷 新日韩自动", "🇺🇸 美国自动", "🏠 自建自动", "🌐 其它自动", "DIRECT"}

	}

	if req.Now == "" || req.Now == "🇸🇬 新加坡自动" || req.Now == "🇯🇵 日韩自动" {

		req.Now = req.Proxies[0]

	}

	newGroup := schema.StrategyGroup{

		Name: req.Name,

		Type: req.Type,

		Proxies: req.Proxies,

		Now: req.Now,

		Icon: req.Icon,

		Category: "business",

		IsCustom: true,

		FilterKeywords: req.FilterKeywords,

		ExcludeKeywords: req.ExcludeKeywords,

		FilterLogic: req.FilterLogic,

		FilterRegex: req.FilterRegex,
	}

	ir.Groups = append(ir.Groups, newGroup)

	if req.RuleValue != "" {

		rType := req.RuleType

		if rType == "" {

			rType = "geosite"

		}

		ir.Rules = append([]schema.Rule{

			{

				Type: rType,

				Value: req.RuleValue,

				Target: req.Name,
			},
		}, ir.Rules...)

	}

	s.engMgr.UpdateIR(ir)

	resp := map[string]any{"ok": true, "group": newGroup}
	s.reloadActiveEngineWithNotice("策略组已保存", resp)
	sendJSON(w, resp)

}


func (s *Server) handleSubEdit(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		URL        string `json:"url"`
		AutoUpdate *bool  `json:"auto_update"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	req.ID = strings.TrimSpace(req.ID)

	req.URL = strings.TrimSpace(req.URL)

	req.Name = strings.TrimSpace(req.Name)

	if req.ID == "" {

		sendJSON(w, map[string]any{"ok": false, "error": "订阅 ID 不能为空"})

		return

	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()

	subIdx := -1

	for i := range ir.Subscriptions {

		if ir.Subscriptions[i].ID == req.ID {

			subIdx = i

			break

		}

	}

	if subIdx == -1 {

		sendJSON(w, map[string]any{"ok": false, "error": "未找到指定订阅"})

		return

	}

	if req.URL == "" {

		req.URL = ir.Subscriptions[subIdx].URL

	}

	// 1. 若 URL 未发生变化（仅修改名称或自动更新开关），秒级更新并落盘，无需发起耗时网络重拉

	if req.URL == ir.Subscriptions[subIdx].URL {

		resp := map[string]any{
			"ok":          true,
			"node_count":  ir.Subscriptions[subIdx].NodeCount,
			"name":        ir.Subscriptions[subIdx].Name,
			"url":         ir.Subscriptions[subIdx].URL,
			"auto_update": ir.Subscriptions[subIdx].IsAutoUpdateEnabled(),
		}

		changedName := false
		if req.Name != "" && req.Name != ir.Subscriptions[subIdx].Name {

			oldName := ir.Subscriptions[subIdx].Name

			ir.Subscriptions[subIdx].Name = req.Name

			oldPrefix := fmt.Sprintf("[%s]", oldName)

			newPrefix := fmt.Sprintf("[%s]", req.Name)

			for j := range ir.Proxies {

				if ir.Proxies[j].SubID == req.ID {

					if strings.HasPrefix(ir.Proxies[j].Name, oldPrefix) {

						ir.Proxies[j].Name = newPrefix + strings.TrimPrefix(ir.Proxies[j].Name, oldPrefix)

					}

				}

			}

			changedName = true
		}

		changedAuto := false
		if req.AutoUpdate != nil {
			val := *req.AutoUpdate
			if ir.Subscriptions[subIdx].IsAutoUpdateEnabled() != val {
				ir.Subscriptions[subIdx].AutoUpdate = &val
				resp["auto_update"] = val
				changedAuto = true
			}
		}

		if changedName {
			schema.SyncAllStrategyGroups(ir)
			s.engMgr.UpdateIR(ir)
			s.reloadActiveEngineWithNotice("订阅信息已保存", resp)
			resp["name"] = ir.Subscriptions[subIdx].Name
		} else if changedAuto {
			s.engMgr.UpdateIR(ir)
		}

		sendJSON(w, resp)

		return

	}

	// 2. 若 URL 发生变化，则向新地址拉取节点并校验解析

	fetcher := s.newSubFetcher()

	res, err := fetcher.FetchWithContext(r.Context(), req.URL)

	if err != nil || res == nil || res.NodeCount == 0 {

		errMsg := "新订阅链接验证失败（未能获取到有效节点），已自动保留现有节点与配置！"
		var cat, dom, hint string
		var usedProxy bool
		var httpStatus int

		if err != nil {
			cat, dom, usedProxy, httpStatus, hint = sub.ClassifyFetchErrorDetails(err)
			errMsg = fmt.Sprintf("新订阅解析失败: %v，已安全保留原配置！", err)

		} else {
			cat = "empty_body"
			hint = sub.SuggestFetchHint(cat, 0, "")
		}

		sendJSON(w, map[string]any{
			"ok":             false,
			"error":          errMsg,
			"error_category": cat,
			"error_domain":   dom,
			"http_status":    httpStatus,
			"error_hint":     hint,
			"used_proxy":     usedProxy,
		})

		return

	}

	// Fetch succeeded: snapshot previous working nodes before replacing them
	oldSubNodes := collectSubProxies(ir.Proxies, req.ID)
	snapshotSubBeforeReplace(s, ir.Subscriptions[subIdx], oldSubNodes, "修改订阅链接前备份")

	if req.Name != "" {

		ir.Subscriptions[subIdx].Name = req.Name

	}

	ir.Subscriptions[subIdx].URL = req.URL

	ir.Subscriptions[subIdx].NodeCount = res.NodeCount

	ir.Subscriptions[subIdx].UsedBytes = res.Upload + res.Download

	ir.Subscriptions[subIdx].TotalBytes = res.Total

	ir.Subscriptions[subIdx].ExpireAt = res.Expire

	ir.Subscriptions[subIdx].UpdatedAt = time.Now()
	clearSubErrorRecord(&ir.Subscriptions[subIdx])

	newProxies := make([]schema.ProxyNode, 0, len(ir.Proxies))

	for _, p := range ir.Proxies {

		if p.SubID != req.ID {

			newProxies = append(newProxies, p)

		}

	}

	for _, n := range res.Nodes {

		n.SubID = req.ID

		prefix := fmt.Sprintf("[%s]", ir.Subscriptions[subIdx].Name)

		if !strings.HasPrefix(n.Name, prefix) {

			n.Name = fmt.Sprintf("%s %s", prefix, n.Name)

		}

		applySubDisabledState(ir.Subscriptions[subIdx], &n)

		newProxies = append(newProxies, n)

	}

	ir.Proxies = newProxies

	schema.SyncAllStrategyGroups(ir)

	s.engMgr.UpdateIR(ir)

	resp := map[string]any{
		"ok":         true,
		"node_count": res.NodeCount,
		"name":       ir.Subscriptions[subIdx].Name,
		"url":        ir.Subscriptions[subIdx].URL,
	}
	s.reloadActiveEngineWithNotice("订阅链接已更新", resp)
	sendJSON(w, resp)

}


func (s *Server) handleCustomGroupDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Name string `json:"name"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	ir := s.engMgr.GetIR()

	newGroups := make([]schema.StrategyGroup, 0)

	for _, g := range ir.Groups {

		if g.Name != req.Name {

			newGroups = append(newGroups, g)

		}

	}

	ir.Groups = newGroups

	newRules := make([]schema.Rule, 0)

	for _, r := range ir.Rules {

		if r.Target != req.Name {

			newRules = append(newRules, r)

		}

	}

	ir.Rules = newRules

	s.UpdateIRAndReload(ir, 50*time.Millisecond)

	sendJSON(w, map[string]any{"ok": true, "deleted_group": req.Name})

}


func (s *Server) handleSubUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ID    string `json:"id"`
		Force bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.ID == "" {
		subsUpdated, totalNodes, failedItems, err := s.updateAllSubscriptionsWithFailures()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sendJSON(w, map[string]any{
			"ok":           true,
			"status":       "updated",
			"subs_updated": subsUpdated,
			"total_nodes":  totalNodes,
			"failed_count": len(failedItems),
			"failed_items": failedItems,
		})
		return
	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()
	if ir == nil {
		http.Error(w, "IR not initialized", http.StatusInternalServerError)
		return
	}

	fetcher := s.newSubFetcher()
	totalNodes := 0
	var updatedProxies []schema.ProxyNode
	nextSubs := make([]schema.Subscription, len(ir.Subscriptions))
	copy(nextSubs, ir.Subscriptions)

	oldSubNodes := collectSubProxies(ir.Proxies, req.ID)
	oldSubCount := len(oldSubNodes)
	entityMismatch := false
	for _, subItem := range nextSubs {
		if subItem.ID == req.ID && subItem.Enabled && subItem.NodeCount > 0 && oldSubCount == 0 {
			entityMismatch = true
			break
		}
	}
	if entityMismatch && s.logBuffer != nil {
		s.logBuffer.Add("INFO", "SUB_GUARD", fmt.Sprintf("检测到已启用订阅 (%s) 声明节点非空但实体为 0，已绕过防抖强制自愈补拉", req.ID))
	}
	for _, p := range ir.Proxies {
		if p.Type == "direct" || p.Type == "block" || p.Type == "reject" || p.SubID == "custom" || p.SubID != req.ID {
			updatedProxies = append(updatedProxies, p)
		}
	}

	var targetQuota sub.QuotaTelemetry
	subFound := false
	var singleFetchErr error
	var singleFailItem subSyncFailureItem
	var singleDropMsg string
	var pendingSnapshotSub *schema.Subscription

	for i := range nextSubs {
		if nextSubs[i].ID != req.ID {
			continue
		}
		subFound = true
		if !nextSubs[i].Enabled || nextSubs[i].URL == "" {
			continue
		}

		res, err := fetcher.FetchWithContext(r.Context(), nextSubs[i].URL)
		if err == nil && res != nil && res.NodeCount > 0 && len(res.Nodes) > 0 {
			if !req.Force && oldSubCount >= 10 && len(res.Nodes) < int(float64(oldSubCount)*0.30) {
				singleDropMsg = fmt.Sprintf("订阅「%s」节点异常暴跌 (%d -> %d)，已触发单订阅熔断并保留现有节点", nextSubs[i].Name, oldSubCount, len(res.Nodes))
				if s.logBuffer != nil {
					s.logBuffer.Add("WARN", "SUB_GUARD", singleDropMsg)
				}
				applySubCircuitBreakRecord(&nextSubs[i], singleDropMsg)
				for _, p := range oldSubNodes {
					updatedProxies = append(updatedProxies, p)
					totalNodes++
				}
			} else {
				prevSubCopy := ir.Subscriptions[i]
				pendingSnapshotSub = &prevSubCopy

				nextSubs[i].NodeCount = res.NodeCount
				nextSubs[i].UsedBytes = res.Upload + res.Download
				nextSubs[i].TotalBytes = res.Total
				nextSubs[i].ExpireAt = res.Expire
				nextSubs[i].UpdatedAt = time.Now()
				clearSubErrorRecord(&nextSubs[i])
			s.resetSubFetchFailure(nextSubs[i].ID)

				targetQuota = sub.QuotaTelemetry{
					Upload:   res.Upload,
					Download: res.Download,
					Total:    res.Total,
					Expire:   res.Expire,
				}

				prefix := fmt.Sprintf("[%s]", nextSubs[i].Name)
				for _, n := range res.Nodes {
					n.SubID = nextSubs[i].ID
					if !strings.HasPrefix(n.Name, prefix) {
						n.Name = fmt.Sprintf("%s %s", prefix, n.Name)
					}
					applySubDisabledState(nextSubs[i], &n)
					updatedProxies = append(updatedProxies, n)
				}
				totalNodes += res.NodeCount
			}
		} else {
			if err == nil {
				err = &sub.FetchError{Category: "empty_body", Domain: nextSubs[i].Name, Hint: sub.SuggestFetchHint("empty_body", 0, ""), Message: "far-end returned 0 valid nodes"}
			}
			singleFetchErr = err
			singleFailItem = applySubFetchErrorRecord(&nextSubs[i], err)
			s.recordSubFetchFailure(nextSubs[i].ID, nextSubs[i].Name, singleFailItem.Category)
			log.Printf("⚠️ [Sub] Failed to fetch sub '%s' (domain=%s, category=%s, http=%d, used_proxy=%v): %v. Preserving existing nodes.",
				nextSubs[i].Name, singleFailItem.Domain, singleFailItem.Category, singleFailItem.HTTPStatus, singleFailItem.UsedProxy, err)
			if s.logBuffer != nil {
				s.logBuffer.Add("WARN", "SUB", fmt.Sprintf("订阅「%s」拉取失败 (%s, 域名=%s): 已保留现有节点", nextSubs[i].Name, singleFailItem.Category, singleFailItem.Domain))
			}
			for _, p := range oldSubNodes {
				updatedProxies = append(updatedProxies, p)
				totalNodes++
			}
		}
		break
	}

	if !subFound {
		http.Error(w, "subscription not found", http.StatusNotFound)
		return
	}
	if singleDropMsg != "" {
		ir.Subscriptions = nextSubs
		s.engMgr.UpdateIR(ir)
		sendJSON(w, map[string]any{
			"ok":          true,
			"status":      "circuit_broken",
			"message":     singleDropMsg,
			"total_nodes": totalNodes,
		})
		return
	}
	if singleFetchErr != nil {
		ir.Subscriptions = nextSubs
		s.engMgr.UpdateIR(ir)
		sendJSON(w, map[string]any{
			"ok":             false,
			"status":         "fetch_failed",
			"error":          singleFetchErr.Error(),
			"error_category": singleFailItem.Category,
			"error_domain":   singleFailItem.Domain,
			"http_status":    singleFailItem.HTTPStatus,
			"error_hint":     singleFailItem.Hint,
			"used_proxy":     singleFailItem.UsedProxy,
			"total_nodes":    totalNodes,
		})
		return
	}

	outcomeStatus := "updated"
	msg := fmt.Sprintf("订阅更新完成，共加载 %d 个节点", totalNodes)

	if s.autoSyncGuard != nil {
		report, guardErr := s.autoSyncGuard.EvaluateAndSync(
			r.Context(),
			updatedProxies,
			targetQuota,
			req.Force || entityMismatch,
			func(ctx context.Context, validNodes []schema.ProxyNode) error {
				if pendingSnapshotSub != nil {
					snapshotSubBeforeReplace(s, *pendingSnapshotSub, oldSubNodes, "订阅更新前自动备份")
				}
				ir.Subscriptions = nextSubs
				ir.Proxies = validNodes
				s.invalidateChangedNodeHealth(ir)
				schema.SyncAllStrategyGroups(ir)
				s.engMgr.UpdateIR(ir)
				_, err := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
				return err
			},
		)
		if guardErr != nil {
			http.Error(w, guardErr.Error(), http.StatusInternalServerError)
			return
		}
		if report != nil {
			msg = report.Message
			switch report.Outcome {
			case sub.OutcomeCircuitBroken:
				outcomeStatus = "circuit_broken"
				s.logBuffer.Add("WARN", "SUB_GUARD", fmt.Sprintf("单订阅熔断保护: %s", report.Message))
			case sub.OutcomeSkippedUnchanged:
				outcomeStatus = "skipped_unchanged"
				s.logBuffer.Add("INFO", "SUB_GUARD", fmt.Sprintf("单订阅防抖静默跳过: %s", report.Message))
				ir.Subscriptions = nextSubs
				s.engMgr.UpdateIR(ir)
			case sub.OutcomeAppliedAndReload:
				outcomeStatus = "updated"
				s.logBuffer.Add("INFO", "SUB_GUARD", fmt.Sprintf("单订阅更新已平滑生效: %s", report.Message))
			}
		}
	}
	resp := map[string]any{
		"ok":          true,
		"status":      outcomeStatus,
		"message":     msg,
		"total_nodes": totalNodes,
	}
	if s.autoSyncGuard == nil {
		if pendingSnapshotSub != nil {
			snapshotSubBeforeReplace(s, *pendingSnapshotSub, oldSubNodes, "订阅更新前自动备份")
		}
		ir.Subscriptions = nextSubs
		ir.Proxies = updatedProxies
		s.invalidateChangedNodeHealth(ir)
		schema.SyncAllStrategyGroups(ir)
		s.engMgr.UpdateIR(ir)
		s.reloadActiveEngineWithNotice("订阅更新已保存", resp)
	}
	if outcomeStatus == "updated" {
		s.scheduleBackgroundSubNodesProbe([]string{req.ID})
	}

	runtime.GC()
	debug.FreeOSMemory()

	sendJSON(w, resp)
}

// UpdateAllSubscriptions fetches all active enabled subscriptions, updates node counts and metadata,
// re-syncs strategy groups, saves the IR to disk, and reloads the active proxy engine with AutoSyncGuard.
func (s *Server) UpdateAllSubscriptions() (int, int, error) {
	subsUpdated, totalNodes, _, err := s.updateAllSubscriptionsWithOptions(false)
	return subsUpdated, totalNodes, err
}

func (s *Server) updateAllSubscriptionsWithFailures() (int, int, []subSyncFailureItem, error) {
	return s.updateAllSubscriptionsWithOptions(false)
}

func (s *Server) updateAllSubscriptionsWithOptions(isAutoCron bool) (int, int, []subSyncFailureItem, error) {
	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	ir := s.engMgr.GetIR()
	if ir == nil {
		return 0, 0, nil, fmt.Errorf("IR not initialized")
	}
	prevSubs := make([]schema.Subscription, len(ir.Subscriptions))
	copy(prevSubs, ir.Subscriptions)
	prevProxies := make([]schema.ProxyNode, len(ir.Proxies))
	copy(prevProxies, ir.Proxies)
	rollbackSubState := func(reason string, reloadErr error) {
		ir.Subscriptions = prevSubs
		ir.Proxies = prevProxies
		s.invalidateChangedNodeHealth(ir)
		schema.SyncAllStrategyGroups(ir)
		s.engMgr.UpdateIR(ir)
		msg := fmt.Sprintf("订阅同步重载失败，已原子回滚至更新前可用节点: %v", reloadErr)
		if reason != "" {
			msg = fmt.Sprintf("订阅同步重载失败 (%s)，已原子回滚至更新前可用节点: %v", reason, reloadErr)
		}
		if s.logBuffer != nil {
			s.logBuffer.Add("WARN", "SUB_ROLLBACK", msg)
		}
		log.Printf("🛡️ [SubRollback] %s", msg)
		if s.webhookMgr != nil {
			s.webhookMgr.EmitAsync("sub_update_failed", "订阅更新重载失败已回滚", msg)
		}
	}

	fetcher := s.newSubFetcher()
	totalNodes := 0
	subsUpdated := 0
	var failedItems []subSyncFailureItem
	var updatedProxies []schema.ProxyNode
	nextSubs := make([]schema.Subscription, len(ir.Subscriptions))
	copy(nextSubs, ir.Subscriptions)

	oldBySub := make(map[string][]schema.ProxyNode, len(nextSubs))
	for _, p := range ir.Proxies {
		if p.Type == "direct" || p.Type == "block" || p.Type == "reject" || p.SubID == "custom" {
			updatedProxies = append(updatedProxies, p)
		} else if p.SubID != "" {
			oldBySub[p.SubID] = append(oldBySub[p.SubID], p)
		}
	}

	type pendingSnap struct {
		subMeta schema.Subscription
		nodes   []schema.ProxyNode
	}
	var snapsToWrite []pendingSnap
	var totalQuota sub.QuotaTelemetry
	entityMismatch := hasAnyEnabledSubEntityMismatch(nextSubs, oldBySub)
	if entityMismatch && s.logBuffer != nil {
		s.logBuffer.Add("INFO", "SUB_GUARD", "检测到存在已启用且声明有节点但本地实体缺失的订阅，自动同步将绕过防抖强制补拉自愈")
	}
	updatedSubIDs := make([]string, 0, len(nextSubs))

	for i := range nextSubs {
		if !nextSubs[i].Enabled || nextSubs[i].URL == "" {
			continue
		}
		if isAutoCron && !nextSubs[i].IsAutoUpdateEnabled() {
			for _, p := range oldBySub[nextSubs[i].ID] {
				updatedProxies = append(updatedProxies, p)
				totalNodes++
			}
			continue
		}

		res, err := fetcher.FetchWithContext(context.Background(), nextSubs[i].URL)
		oldNodes := oldBySub[nextSubs[i].ID]
		prevCount := len(oldNodes)
		if err == nil && res != nil && res.NodeCount > 0 && len(res.Nodes) > 0 {
			if prevCount >= 10 && len(res.Nodes) < int(float64(prevCount)*0.30) {
				msg := fmt.Sprintf("订阅「%s」节点数异常暴跌 (%d -> %d)，已自动保留原节点与元数据", nextSubs[i].Name, prevCount, len(res.Nodes))
				log.Printf("🛡️ [SubGuard] %s", msg)
				if s.logBuffer != nil {
					s.logBuffer.Add("WARN", "SUB_GUARD", msg)
				}
				applySubCircuitBreakRecord(&nextSubs[i], msg)
				failedItems = append(failedItems, subSyncFailureItem{
					ID:       nextSubs[i].ID,
					Name:     nextSubs[i].Name,
					Domain:   nextSubs[i].Name,
					Category: "circuit_broken",
					Error:    msg,
					Hint:     nextSubs[i].LastErrorHint,
				})
				for _, p := range oldNodes {
					updatedProxies = append(updatedProxies, p)
					totalNodes++
				}
				continue
			}

			snapsToWrite = append(snapsToWrite, pendingSnap{
				subMeta: ir.Subscriptions[i],
				nodes:   oldNodes,
			})

			nextSubs[i].NodeCount = res.NodeCount
			nextSubs[i].UsedBytes = res.Upload + res.Download
			nextSubs[i].TotalBytes = res.Total
			nextSubs[i].ExpireAt = res.Expire
			nextSubs[i].UpdatedAt = time.Now()
			clearSubErrorRecord(&nextSubs[i])
			s.resetSubFetchFailure(nextSubs[i].ID)

			totalQuota.Upload += res.Upload
			totalQuota.Download += res.Download
			totalQuota.Total += res.Total
			if res.Expire > totalQuota.Expire {
				totalQuota.Expire = res.Expire
			}

			prefix := fmt.Sprintf("[%s]", nextSubs[i].Name)
			for _, n := range res.Nodes {
				n.SubID = nextSubs[i].ID
				if !strings.HasPrefix(n.Name, prefix) {
					n.Name = fmt.Sprintf("%s %s", prefix, n.Name)
				}
				applySubDisabledState(nextSubs[i], &n)
				updatedProxies = append(updatedProxies, n)
			}
			totalNodes += res.NodeCount
			subsUpdated++
			updatedSubIDs = append(updatedSubIDs, nextSubs[i].ID)
		} else {
			if err == nil {
				err = &sub.FetchError{Category: "empty_body", Domain: nextSubs[i].Name, Hint: sub.SuggestFetchHint("empty_body", 0, ""), Message: "far-end returned 0 valid nodes"}
			}
			failItem := applySubFetchErrorRecord(&nextSubs[i], err)
			s.recordSubFetchFailure(nextSubs[i].ID, nextSubs[i].Name, failItem.Category)
			failedItems = append(failedItems, failItem)
			log.Printf("⚠️ [Sub] Failed to fetch sub '%s' (domain=%s, category=%s, http=%d): %v. Preserving existing nodes.",
				nextSubs[i].Name, failItem.Domain, failItem.Category, failItem.HTTPStatus, err)
			for _, p := range oldNodes {
				updatedProxies = append(updatedProxies, p)
				totalNodes++
			}
		}
	}

	writePendingSnaps := func() {
		for _, sn := range snapsToWrite {
			snapshotSubBeforeReplace(s, sn.subMeta, sn.nodes, "订阅更新前自动备份")
		}
	}

	if subsUpdated == 0 {
		ir.Subscriptions = nextSubs
		s.engMgr.UpdateIR(ir)
		runtime.GC()
		debug.FreeOSMemory()
		return subsUpdated, len(ir.Proxies), failedItems, nil
	}

	if s.autoSyncGuard != nil {
		report, guardErr := s.autoSyncGuard.EvaluateAndSync(
			context.Background(),
			updatedProxies,
			totalQuota,
			entityMismatch,
			func(ctx context.Context, validNodes []schema.ProxyNode) error {
				writePendingSnaps()
				ir.Subscriptions = nextSubs
				ir.Proxies = validNodes
				s.invalidateChangedNodeHealth(ir)
				schema.SyncAllStrategyGroups(ir)
				s.engMgr.UpdateIR(ir)
				_, err := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
				if err != nil {
					rollbackSubState("autoSyncGuard", err)
				}
				return err
			},
		)
		if guardErr != nil {
			return 0, len(ir.Proxies), failedItems, guardErr
		}
		if report != nil {
			switch report.Outcome {
			case sub.OutcomeCircuitBroken:
				s.logBuffer.Add("WARN", "SUB_GUARD", fmt.Sprintf("定时订阅触发熔断拦截: %s", report.Message))
				log.Printf("🛡️ [SubGuard] %s", report.Message)
				ir.Subscriptions = nextSubs
				s.engMgr.UpdateIR(ir)
				return subsUpdated, len(ir.Proxies), failedItems, nil
			case sub.OutcomeSkippedUnchanged:
				s.logBuffer.Add("INFO", "SUB_GUARD", fmt.Sprintf("定时订阅无变更防抖静默跳过: %s", report.Message))
				log.Printf("🛡️ [SubGuard] %s", report.Message)
				ir.Subscriptions = nextSubs
				s.engMgr.UpdateIR(ir)
				return subsUpdated, len(ir.Proxies), failedItems, nil
			case sub.OutcomeAppliedAndReload:
				s.logBuffer.Add("INFO", "SUB_GUARD", fmt.Sprintf("定时订阅更新平滑生效: %s", report.Message))
				log.Printf("✅ [SubGuard] %s", report.Message)
				s.scheduleBackgroundSubNodesProbe(updatedSubIDs)
			}
		}
	} else {
		writePendingSnaps()
		ir.Subscriptions = nextSubs
		ir.Proxies = updatedProxies
		s.invalidateChangedNodeHealth(ir)
		schema.SyncAllStrategyGroups(ir)
		s.engMgr.UpdateIR(ir)
		if _, reloadErr := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine()); reloadErr != nil {
			rollbackSubState("manualSync", reloadErr)
			return 0, len(ir.Proxies), failedItems, reloadErr
		}
		s.scheduleBackgroundSubNodesProbe(updatedSubIDs)
	}

	runtime.GC()
	debug.FreeOSMemory()
	return subsUpdated, totalNodes, failedItems, nil
}

func (s *Server) handleSubSnapshots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	subID := strings.TrimSpace(r.URL.Query().Get("id"))
	if subID == "" {
		counts := map[string]int{}
		if s.subSnapshots != nil {
			counts = s.subSnapshots.ListAllCounts()
		}
		sendJSON(w, map[string]any{
			"ok":     true,
			"counts": counts,
		})
		return
	}
	var list []sub.SnapshotSummary
	if s.subSnapshots != nil {
		items, err := s.subSnapshots.ListSummaries(subID)
		if err != nil {
			sendJSON(w, map[string]any{"ok": false, "error": err.Error(), "snapshots": []any{}})
			return
		}
		list = items
	}
	if list == nil {
		list = []sub.SnapshotSummary{}
	}
	sendJSON(w, map[string]any{
		"ok":        true,
		"id":        subID,
		"snapshots": list,
	})
}

func (s *Server) handleSubRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID         string `json:"id"`
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	req.SnapshotID = strings.TrimSpace(req.SnapshotID)
	if req.ID == "" {
		sendJSON(w, map[string]any{"ok": false, "error": "缺少订阅 ID"})
		return
	}

	s.subSyncMu.Lock()
	defer s.subSyncMu.Unlock()

	if s.subSnapshots == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "订阅快照服务未初始化"})
		return
	}
	snap, err := s.subSnapshots.GetSnapshot(req.ID, req.SnapshotID)
	if err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if len(snap.Nodes) == 0 {
		sendJSON(w, map[string]any{"ok": false, "error": "快照内不包含有效节点，已拒绝回退"})
		return
	}

	ir := s.engMgr.GetIR()
	if ir == nil {
		http.Error(w, "IR not initialized", http.StatusInternalServerError)
		return
	}

	subIdx := -1
	for i := range ir.Subscriptions {
		if ir.Subscriptions[i].ID == req.ID {
			subIdx = i
			break
		}
	}
	if subIdx == -1 {
		sendJSON(w, map[string]any{"ok": false, "error": "未找到目标订阅，可能已被删除"})
		return
	}

	// Retain other subscriptions & custom/builtin nodes while replacing target sub nodes
	newProxies := make([]schema.ProxyNode, 0, len(ir.Proxies)+len(snap.Nodes))
	for _, p := range ir.Proxies {
		if p.Type == "direct" || p.Type == "block" || p.Type == "reject" || p.SubID == "custom" || p.SubID != req.ID {
			newProxies = append(newProxies, p)
		}
	}
	subName := ir.Subscriptions[subIdx].Name
	prefix := fmt.Sprintf("[%s]", subName)
	for _, n := range snap.Nodes {
		n.SubID = req.ID
		if !strings.HasPrefix(n.Name, prefix) {
			n.Name = fmt.Sprintf("%s %s", prefix, n.Name)
		}
		applySubDisabledState(ir.Subscriptions[subIdx], &n)
		newProxies = append(newProxies, n)
	}

	ir.Subscriptions[subIdx].NodeCount = len(snap.Nodes)
	if snap.UsedBytes > 0 || snap.TotalBytes > 0 {
		ir.Subscriptions[subIdx].UsedBytes = snap.UsedBytes
		ir.Subscriptions[subIdx].TotalBytes = snap.TotalBytes
		ir.Subscriptions[subIdx].ExpireAt = snap.ExpireAt
	}
	if !snap.UpdatedAt.IsZero() {
		ir.Subscriptions[subIdx].UpdatedAt = snap.UpdatedAt
	} else {
		ir.Subscriptions[subIdx].UpdatedAt = time.Now()
	}
	clearSubErrorRecord(&ir.Subscriptions[subIdx])

	ir.Proxies = newProxies
	schema.SyncAllStrategyGroups(ir)
	s.engMgr.UpdateIR(ir)
	_, switchErr := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
	if s.autoSyncGuard != nil {
		s.autoSyncGuard.SetInitialState(ir.Proxies)
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "SUB_ROLLBACK", fmt.Sprintf("订阅「%s」已一键回退至 %s 快照（恢复 %d 个节点）", subName, snap.SavedAt, len(snap.Nodes)))
	}

	runtime.GC()
	debug.FreeOSMemory()

	resp := map[string]any{
		"ok":          true,
		"id":          req.ID,
		"snapshot_id": snap.SnapshotID,
		"saved_at":    snap.SavedAt,
		"node_count":  len(snap.Nodes),
		"message":     fmt.Sprintf("已将「%s」回退至 %s 快照（恢复 %d 个节点）", subName, snap.SavedAt, len(snap.Nodes)),
	}
	if switchErr != nil {
		resp["warning"] = switchErr.Error()
	}
	sendJSON(w, resp)
}

// startDailySubscriptionAutoUpdate runs a continuous background cron loop that triggers

// at exactly 00:00 (midnight local time) every day to keep all airport subscriptions fresh.


func (s *Server) startDailySubscriptionAutoUpdate() {
	SafeGo("DailySubCron", func() {

		for {

			now := time.Now()

			// Calculate next 12-hour sync time: either today 12:00:05 or tomorrow 00:00:05
			var nextSync time.Time
			todayNoon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 5, 0, now.Location())
			tomorrowMidnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 5, 0, now.Location())

			if now.Before(todayNoon) {
				nextSync = todayNoon
			} else {
				nextSync = tomorrowMidnight
			}

			durationUntil := nextSync.Sub(now)

			log.Printf("⏰ [Sub-Cron] 12小时高可用订阅自动同步就绪 (将在 %v 后触发，下次: %s)",

				durationUntil.Round(time.Second), nextSync.Format("2006-01-02 15:04:05"))

			s.logBuffer.Add("INFO", "SUB", fmt.Sprintf("定时任务: 12小时双周期订阅自动同步就绪 (下次触发: %s)", nextSync.Format("2006-01-02 15:04:05")))

			timer := time.NewTimer(durationUntil)
			select {

			case <-s.stopCh:

				timer.Stop()

				return

			case <-timer.C:

				log.Println("⏰ [Sub-Cron] 订阅同步周期已到达：正在全自动拉取更新所有订阅...")

				subsCount, nodesCount, _, err := s.updateAllSubscriptionsWithOptions(true)

				if err != nil {

					log.Printf("⚠️ [Sub-Cron] 每 12 小时 (00:00 / 12:00) 自动同步异常: %v", err)

					s.logBuffer.Add("WARN", "SUB", fmt.Sprintf("每 12 小时订阅自动同步异常: %v", err))

				} else {

					msg := fmt.Sprintf("每 12 小时 (00:00 / 12:00) 定时同步完成: 成功同步 %d 个订阅，装载 %d 个节点，引擎热重载完毕", subsCount, nodesCount)

					log.Println("✅ [Sub-Cron]", msg)

					s.logBuffer.Add("INFO", "SUB", msg)

				}

			}

		}

	})

}


type NodeDelayResult struct {
	Delay      int    `json:"delay"`
	Status     string `json:"status"`      // ok, timeout, dns_failed, conn_refused, resource_limit, tls_failed, conn_reset, error
	StatusText string `json:"status_text"` // 正常, 握手超时, DNS解析失败, 连接被拒, 系统资源受限, TLS握手异常, 连接重置, 连接异常
}


func classifyDelayError(errStr string, httpCode int) (string, string) {
	lower := strings.ToLower(errStr)
	if httpCode == http.StatusNotFound || strings.Contains(lower, "not found") || strings.Contains(lower, "not exist") {
		return "not_found", "未加载"
	}
	if strings.Contains(lower, "lookup") || strings.Contains(lower, "no such host") || strings.Contains(lower, "dns") || strings.Contains(lower, "name resolution") {
		return "dns_failed", "DNS解析失败"
	}
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") || httpCode == http.StatusGatewayTimeout {
		return "timeout", "握手超时"
	}
	if strings.Contains(lower, "connection refused") || strings.Contains(lower, "refused") {
		return "conn_refused", "连接被拒"
	}
	if strings.Contains(lower, "too many open files") || strings.Contains(lower, "resource temporarily unavailable") || strings.Contains(lower, "cannot assign requested address") || strings.Contains(lower, "socket: buffer") {
		return "resource_limit", "系统资源受限"
	}
	if strings.Contains(lower, "tls:") || strings.Contains(lower, "handshake") || strings.Contains(lower, "cert") || strings.Contains(lower, "bad record mac") || strings.Contains(lower, "first record does not look like a tls handshake") {
		return "tls_failed", "TLS握手异常"
	}
	if strings.Contains(lower, "reset by peer") || strings.Contains(lower, "broken pipe") || strings.Contains(lower, "eof") {
		return "conn_reset", "连接重置"
	}
	if lower != "" {
		return "error", "连接异常"
	}
	return "timeout", "握手超时"
}


func encodeClashProxyPath(name string) string {
	escaped := url.PathEscape(name)
	escaped = strings.ReplaceAll(escaped, "[", "%5B")
	escaped = strings.ReplaceAll(escaped, "]", "%5D")
	return escaped
}

func (s *Server) testNodeRealDelay(node schema.ProxyNode, clashPort int, clashSecret string) NodeDelayResult {
	return s.testNodeRealDelayWithOpts(node, clashPort, clashSecret, false)
}

func (s *Server) testNodeRealDelayFresh(node schema.ProxyNode, clashPort int, clashSecret string) NodeDelayResult {
	return s.testNodeRealDelayWithOpts(node, clashPort, clashSecret, true)
}

func (s *Server) testNodeRealDelayWithOpts(node schema.ProxyNode, clashPort int, clashSecret string, bypassCache bool) NodeDelayResult {
	if clashPort <= 0 || node.Name == "" {
		return NodeDelayResult{Delay: 0, Status: "error", StatusText: "节点未就绪"}
	}
	if node.Type == "direct" {
		return NodeDelayResult{Delay: 1, Status: "ok", StatusText: "直连"}
	}
	if node.Disabled {
		return NodeDelayResult{Delay: 0, Status: "disabled", StatusText: "已禁用"}
	}
	if node.Type == "block" || node.Type == "reject" {
		return NodeDelayResult{Delay: 0, Status: "block", StatusText: "阻断"}
	}

	// 1. 查询多策略组共享测速缓存 (仅复用 Delay > 0 的有效结果，失败结果绝不缓存；手动触发时跳过缓存)
	if !bypassCache {
		s.delayCacheMu.RLock()
		if c, ok := s.delayCache[node.Name]; ok && c.result.Delay > 0 && time.Since(c.testedAt) < 20*time.Second {
			s.delayCacheMu.RUnlock()
			return c.result
		}
		s.delayCacheMu.RUnlock()
	}

	// 2. In-Flight Singleflight 并发去重 (同节点多策略组共享同一物理探针)
	s.delaySFMu.Lock()
	if s.delaySFGroup == nil {
		s.delaySFGroup = make(map[string]*delayFlightCall)
	}
	if call, ok := s.delaySFGroup[node.Name]; ok {
		s.delaySFMu.Unlock()
		call.wg.Wait()
		return call.val
	}
	call := new(delayFlightCall)
	call.wg.Add(1)
	s.delaySFGroup[node.Name] = call
	s.delaySFMu.Unlock()

	defer func() {
		s.delaySFMu.Lock()
		delete(s.delaySFGroup, node.Name)
		s.delaySFMu.Unlock()
		call.wg.Done()
	}()

	res := s.executeNodeRealDelayProbe(node, clashPort, clashSecret)

	// 写入 EWMA 滑动窗口防抖评分引擎
	if s.ewmaMgr != nil {
		s.ewmaMgr.RecordSample(node.Name, res.Delay, res.Delay > 0)
	}

	// 仅缓存有效成功延迟 (Delay > 0)；失败/超时节点严禁写入 20s 缓存污染后续重试，并剔除陈旧缓存
	s.delayCacheMu.Lock()
	if res.Delay > 0 {
		s.setDelayCacheEntryLocked(node.Name, delayCacheEntry{
			result:      res,
			testedAt:    time.Now(),
			fingerprint: schema.ComputeNodeContentFingerprint(node),
		})
	} else if s.delayCache != nil {
		delete(s.delayCache, node.Name)
	}
	s.delayCacheMu.Unlock()
	if res.Delay > 0 {
		s.scheduleSavePersistentDelayCache()
	}

	call.val = res
	return res
}

func isPublicNodeServer(server string) bool {
	s := strings.TrimSpace(strings.ToLower(server))
	if s == "" || s == "localhost" || strings.HasSuffix(s, ".local") || strings.HasSuffix(s, ".lan") || strings.HasSuffix(s, ".internal") {
		return false
	}
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	ip := net.ParseIP(s)
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return false
		}
	} else if len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc {
		return false
	}
	return true
}

func probeSlashNodeFallback(client *http.Client, clashPort int, clashSecret string, node schema.ProxyNode) (NodeDelayResult, bool) {
	if !strings.Contains(node.Name, "/") || node.Server == "" || node.Port <= 0 {
		return NodeDelayResult{}, false
	}
	listURL := fmt.Sprintf("http://127.0.0.1:%d/proxies", clashPort)
	req, err := http.NewRequest(http.MethodGet, listURL, nil)
	if err != nil {
		return NodeDelayResult{}, false
	}
	if clashSecret != "" {
		req.Header.Set("Authorization", "Bearer "+clashSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return NodeDelayResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return NodeDelayResult{}, false
	}
	var data struct {
		Proxies map[string]json.RawMessage `json:"proxies"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data) != nil {
		return NodeDelayResult{}, false
	}
	if _, exists := data.Proxies[node.Name]; !exists {
		return NodeDelayResult{}, false
	}

	// Node is confirmed loaded in Clash core, but '/' in path triggered router 404; fall back to TCP handshake RTT
	start := time.Now()
	conn, dialErr := net.DialTimeout("tcp", net.JoinHostPort(node.Server, strconv.Itoa(node.Port)), 2500*time.Millisecond)
	if dialErr != nil {
		status, text := classifyDelayError(dialErr.Error(), 0)
		return NodeDelayResult{Delay: 0, Status: status, StatusText: text}, true
	}
	_ = conn.Close()
	rtt := int(time.Since(start).Milliseconds())
	if rtt < 1 {
		rtt = 1
	}
	return NodeDelayResult{Delay: rtt, Status: "ok_tcp_fallback", StatusText: "仅TCP握手"}, true
}

func (s *Server) executeNodeRealDelayProbe(node schema.ProxyNode, clashPort int, clashSecret string) NodeDelayResult {
	var irSnap *schema.ConfigIR
	if s.engMgr != nil {
		irSnap = s.engMgr.GetIR()
	}
	if isSelfLoopbackProxyTarget(node, clashPort, irSnap) {
		return NodeDelayResult{
			Delay:      0,
			Status:     "loopback_error",
			StatusText: "自身监听端口回环",
		}
	}
	escaped := encodeClashProxyPath(node.Name)

	// 兼容 Hysteria2 / TUIC / QUIC 与常规节点首次建连抖动：
	// QUIC 类协议给予 4500ms 窗口，其余协议给予 3500ms，并提供双 204 权威探针自动回退避免单点误判超时。
	timeoutMs := 3500
	lowerType := strings.ToLower(strings.TrimSpace(node.Type))
	if lowerType == "hysteria2" || lowerType == "hysteria" || lowerType == "tuic" || lowerType == "juicity" {
		timeoutMs = 4500
	}
	probes := []string{
		"http://www.gstatic.com/generate_204",
		"https://cp.cloudflare.com/generate_204",
	}

	tr := &http.Transport{
		DisableKeepAlives:   true,
		MaxIdleConns:        1,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     5 * time.Second,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   time.Duration(timeoutMs+1500) * time.Millisecond,
	}

	var lastStatus, lastText string
	for idx, probe := range probes {
		testURL := fmt.Sprintf("http://127.0.0.1:%d/proxies/%s/delay?url=%s&timeout=%d",
			clashPort, escaped, url.QueryEscape(probe), timeoutMs)
		req, err := http.NewRequest(http.MethodGet, testURL, nil)
		if err != nil {
			lastStatus, lastText = classifyDelayError(err.Error(), 0)
			continue
		}
		if clashSecret != "" {
			req.Header.Set("Authorization", "Bearer "+clashSecret)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastStatus, lastText = classifyDelayError(err.Error(), 0)
			continue
		}

		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()

		var result struct {
			Delay   int    `json:"delay"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(bodyBytes, &result)

		if resp.StatusCode == http.StatusOK && result.Delay > 0 {
			if result.Delay <= 3 && strings.ToLower(strings.TrimSpace(node.Type)) != "direct" && isPublicNodeServer(node.Server) {
				return NodeDelayResult{
					Delay:      result.Delay,
					Status:     "ok_suspect_low",
					StatusText: "疑似本地劫持/回环",
				}
			}
			return NodeDelayResult{
				Delay:      result.Delay,
				Status:     "ok",
				StatusText: "正常",
			}
		}

		errMsg := result.Message
		if errMsg == "" {
			errMsg = string(bodyBytes)
		}
		lastStatus, lastText = classifyDelayError(errMsg, resp.StatusCode)
		// If the node itself is missing or connection explicitly refused, fail fast without retrying alternate probe
		if idx == 0 && (lastStatus == "not_found" || lastStatus == "conn_refused") {
			if lastStatus == "not_found" {
				if fbRes, handled := probeSlashNodeFallback(client, clashPort, clashSecret, node); handled {
					return fbRes
				}
			}
			break
		}
	}

	if lastStatus == "" {
		lastStatus, lastText = "timeout", "握手超时"
	}
	if irSnap != nil && !irSnap.Network.IPv6 && lastStatus != "loopback_error" && lastStatus != "not_found" {
		if isDomainIPv6OnlyCached(node.Server) {
			lastStatus, lastText = "ipv6_only", "纯IPv6入口(未开启IPv6)"
		}
	}
	return NodeDelayResult{
		Delay:      0,
		Status:     lastStatus,
		StatusText: lastText,
	}
}

var (
	ipv6OnlyDNSCacheMu sync.Mutex
	ipv6OnlyDNSCache   = make(map[string]ipv6OnlyDNSCacheEntry)
)

type ipv6OnlyDNSCacheEntry struct {
	ipv6Only  bool
	expiresAt time.Time
}

// isDomainIPv6OnlyCached 查询域名是否仅存在 AAAA 记录且无任何 A 记录（带 3 分钟内存 TTL 缓存与上限控制）。
// 仅在关闭全局 IPv6 且节点测速失败后触发，避免影响正常节点零开销测速路径。
func isDomainIPv6OnlyCached(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if h == "" || net.ParseIP(h) != nil {
		return false
	}
	now := time.Now()
	ipv6OnlyDNSCacheMu.Lock()
	if ent, ok := ipv6OnlyDNSCache[h]; ok && now.Before(ent.expiresAt) {
		ipv6OnlyDNSCacheMu.Unlock()
		return ent.ipv6Only
	}
	ipv6OnlyDNSCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, h)
	if err != nil || len(addrs) == 0 {
		// Do not negative-cache transient DNS timeouts/failures for 3 minutes
		return false
	}
	hasV4 := false
	hasV6 := false
	for _, a := range addrs {
		if a.IP == nil {
			continue
		}
		if a.IP.To4() != nil {
			hasV4 = true
		} else if a.IP.To16() != nil {
			hasV6 = true
		}
	}
	ipv6Only := hasV6 && !hasV4

	ipv6OnlyDNSCacheMu.Lock()
	if len(ipv6OnlyDNSCache) >= 512 {
		for k, v := range ipv6OnlyDNSCache {
			if now.After(v.expiresAt) || len(ipv6OnlyDNSCache) >= 512 {
				delete(ipv6OnlyDNSCache, k)
				if len(ipv6OnlyDNSCache) < 512 {
					break
				}
			}
		}
	}
	ipv6OnlyDNSCache[h] = ipv6OnlyDNSCacheEntry{ipv6Only: ipv6Only, expiresAt: now.Add(3 * time.Minute)}
	ipv6OnlyDNSCacheMu.Unlock()
	return ipv6Only
}


func (s *Server) handleProxyDelay(w http.ResponseWriter, r *http.Request) {

	name := strings.TrimSpace(r.URL.Query().Get("name"))

	if name == "" {

		http.Error(w, "missing name parameter", http.StatusBadRequest)

		return

	}

	ir := s.engMgr.GetIR()

	var targetNode *schema.ProxyNode

	var targetIdx int = -1

	for i, p := range ir.Proxies {

		if p.Name == name {

			targetNode = &ir.Proxies[i]

			targetIdx = i

			break

		}

	}

	if targetNode == nil {
		sendJSON(w, map[string]any{
			"ok":          false,
			"name":        name,
			"delay":       0,
			"status":      "not_found",
			"status_text": "节点未找到",
			"error":       "node not found",
		})
		return
	}

	clashPort := 9090

	clashSecret := ""

	if ir.Network.ClashAPIPort > 0 {

		clashPort = ir.Network.ClashAPIPort

	}

	if ir.Network.ClashSecret != "" {

		clashSecret = ir.Network.ClashSecret

	}

	res := s.testNodeRealDelayFresh(*targetNode, clashPort, clashSecret)

	if targetIdx >= 0 {

		ir.Proxies[targetIdx].Delay = res.Delay
		ir.Proxies[targetIdx].DelayStatus = res.Status
		ir.Proxies[targetIdx].DelayText = res.StatusText

		s.engMgr.UpdateIR(ir)

	}

	sendJSON(w, map[string]any{

		"ok": true,

		"name": name,

		"delay": res.Delay,

		"status": res.Status,

		"status_text": res.StatusText,
	})

}


func (s *Server) handleSubSpeedTest(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	ir := s.engMgr.GetIR()

	type testItem struct {
		index int

		node schema.ProxyNode
	}

	var items []testItem

	for i, p := range ir.Proxies {

		if req.ID != "" && p.SubID != req.ID {

			continue

		}

		if p.Disabled || p.Type == "direct" || p.Type == "block" || p.Type == "reject" || p.Server == "" {

			continue

		}

		if schema.IsInformationalOrInvalidNode(p.Name) {

			continue

		}

		items = append(items, testItem{index: i, node: p})

	}

	if len(items) == 0 {

		sendJSON(w, map[string]any{

			"ok": true,

			"sub_id": req.ID,

			"tested_count": 0,

			"online_count": 0,

			"avg_delay": 0,
		})

		return

	}

	clashPort := 9090

	clashSecret := ""

	if ir.Network.ClashAPIPort > 0 {

		clashPort = ir.Network.ClashAPIPort

	}

	if ir.Network.ClashSecret != "" {

		clashSecret = ir.Network.ClashSecret

	}

	var wg sync.WaitGroup

	// Throttle to 16 concurrent tests to balance large-subscription latency and router memory
	semaphore := make(chan struct{}, 16)

	var mu sync.Mutex

	onlineCount := 0
	totalDelay := int64(0)
	diagnostics := make(map[string]NodeDelayResult)

	reqCtx := r.Context()
subSpeedLoop:
	for _, it := range items {
		select {
		case <-reqCtx.Done():
			break subSpeedLoop
		case semaphore <- struct{}{}:
		}
		wg.Add(1)
		item := it
		SafeGo("BatchNodeDelay", func() {
			defer wg.Done()
			defer func() { <-semaphore }()
			if reqCtx.Err() != nil {
				return
			}

			res := s.testNodeRealDelayFresh(item.node, clashPort, clashSecret)

			mu.Lock()
			if item.index >= 0 && item.index < len(ir.Proxies) {
				ir.Proxies[item.index].Delay = res.Delay
				ir.Proxies[item.index].DelayStatus = res.Status
				ir.Proxies[item.index].DelayText = res.StatusText
				diagnostics[item.node.Name] = res
				if res.Delay > 0 {
					onlineCount++
					totalDelay += int64(res.Delay)
				}
			}
			mu.Unlock()
		})

	}

	wg.Wait()

	// Immediate memory reclamation after sub test
	runtime.GC()
	debug.FreeOSMemory()

	avgDelay := 0
	if onlineCount > 0 {
		avgDelay = int(totalDelay / int64(onlineCount))
	}

	prevGroups := cloneStrategyGroupsSnapshot(ir.Groups)
	groupsChanged := s.syncGroupsAndReloadIfChanged(ir, prevGroups, "订阅批量测速刷新")

	resp := map[string]any{
		"ok":             true,
		"sub_id":         req.ID,
		"tested_count":   len(items),
		"online_count":   onlineCount,
		"avg_delay":      avgDelay,
		"groups_updated": groupsChanged,
		"diagnostics":    diagnostics,
	}
	if summary := summarizeSpeedTestZeroOnline(onlineCount, len(items), diagnostics); summary != "" {
		resp["error_summary"] = summary
	}
	sendJSON(w, resp)

}


func (s *Server) handleProxiesSpeedTest(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Names []string `json:"names"`

		Group string `json:"group"`

		SubID string `json:"sub_id"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	ir := s.engMgr.GetIR()

	type testItem struct {
		index int

		node schema.ProxyNode
	}

	var items []testItem

	nameSet := make(map[string]bool)

	for _, n := range req.Names {

		nameSet[n] = true

	}

	for i, p := range ir.Proxies {

		if len(req.Names) > 0 && !nameSet[p.Name] {

			continue

		}

		if req.SubID != "" && p.SubID != req.SubID {

			continue

		}

		if p.Disabled || p.Type == "direct" || p.Type == "block" || p.Type == "reject" || p.Server == "" {

			continue

		}

		if schema.IsInformationalOrInvalidNode(p.Name) {

			continue

		}

		items = append(items, testItem{index: i, node: p})

	}

	if len(items) == 0 {

		sendJSON(w, map[string]any{

			"ok": true,

			"tested_count": 0,

			"online_count": 0,

			"avg_delay": 0,

			"min_delay": 0,

			"results": map[string]int{},
		})

		return

	}

	clashPort := 9090

	clashSecret := ""

	if ir.Network.ClashAPIPort > 0 {

		clashPort = ir.Network.ClashAPIPort

	}

	if ir.Network.ClashSecret != "" {

		clashSecret = ir.Network.ClashSecret

	}

	var wg sync.WaitGroup

	// Throttle concurrency to 20 for high-speed batch testing without TLS socket exhaustion
	semaphore := make(chan struct{}, 20)

	var mu sync.Mutex

	onlineCount := 0

	totalDelay := int64(0)

	minDelay := 9999

	results := make(map[string]int)
	diagnostics := make(map[string]NodeDelayResult)

	reqCtx := r.Context()
proxiesSpeedLoop:
	for _, it := range items {
		select {
		case <-reqCtx.Done():
			break proxiesSpeedLoop
		case semaphore <- struct{}{}:
		}
		wg.Add(1)
		item := it
		SafeGo("SingleNodeDelay", func() {
			defer wg.Done()
			defer func() { <-semaphore }()
			if reqCtx.Err() != nil {
				return
			}

			res := s.testNodeRealDelayFresh(item.node, clashPort, clashSecret)

			mu.Lock()
			if item.index >= 0 && item.index < len(ir.Proxies) {
				ir.Proxies[item.index].Delay = res.Delay
				ir.Proxies[item.index].DelayStatus = res.Status
				ir.Proxies[item.index].DelayText = res.StatusText
			}
			results[item.node.Name] = res.Delay
			diagnostics[item.node.Name] = res
			if res.Delay > 0 {
				onlineCount++
				totalDelay += int64(res.Delay)
				if res.Delay < minDelay {
					minDelay = res.Delay
				}
			}
			mu.Unlock()
		})

	}

	wg.Wait()

	// Immediate memory reclamation after batch node test

	runtime.GC()

	debug.FreeOSMemory()

	avgDelay := 0

	if onlineCount > 0 {

		avgDelay = int(totalDelay / int64(onlineCount))

	} else {

		minDelay = 0

	}

	prevGroups := cloneStrategyGroupsSnapshot(ir.Groups)
	groupsChanged := s.syncGroupsAndReloadIfChanged(ir, prevGroups, "节点测速刷新")

	if req.Group != "" && ir.Network.ClashAPIPort > 0 {
		grp, port, secret := req.Group, ir.Network.ClashAPIPort, ir.Network.ClashSecret
		SafeGo("GroupDelayProbe", func() {
			escaped := encodeClashProxyPath(grp)
			u := fmt.Sprintf("http://127.0.0.1:%d/proxies/%s/delay?url=https://cp.cloudflare.com/generate_204&timeout=3000", port, escaped)
			reqProbe, reqErr := http.NewRequest(http.MethodGet, u, nil)
			if reqErr != nil {
				return
			}
			if secret != "" {
				reqProbe.Header.Set("Authorization", "Bearer "+secret)
			}
			client := http.Client{Timeout: 4200 * time.Millisecond}
			if resp, err := client.Do(reqProbe); err == nil && resp != nil {
				_ = resp.Body.Close()
			}
		})
	}

	resp := map[string]any{
		"ok":             true,
		"tested_count":   len(items),
		"online_count":   onlineCount,
		"avg_delay":      avgDelay,
		"min_delay":      minDelay,
		"groups_updated": groupsChanged,
		"results":        results,
		"diagnostics":    diagnostics,
	}
	if summary := summarizeSpeedTestZeroOnline(onlineCount, len(items), diagnostics); summary != "" {
		resp["error_summary"] = summary
	}
	sendJSON(w, resp)

}

func (s *Server) reloadActiveEngineWithNotice(action string, resp map[string]any) error {
	if s.engMgr == nil {
		return nil
	}
	_, err := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
	if err != nil {
		errSummary := summarizeTimelineErr(err)
		log.Printf("[Sub] %s engine reload error: %s", action, errSummary)
		if s.logBuffer != nil {
			s.logBuffer.Add("WARN", "ENGINE_RELOAD", fmt.Sprintf("%s后代理内核重载异常: %s", action, errSummary))
		}
		if resp != nil {
			resp["reload_error"] = errSummary
			resp["warning"] = fmt.Sprintf("%s，但代理内核重载异常: %s", action, errSummary)
		}
		return err
	}
	return nil
}

func summarizeSpeedTestZeroOnline(onlineCount, totalCount int, diagnostics map[string]NodeDelayResult) string {
	if onlineCount > 0 || totalCount == 0 || len(diagnostics) == 0 {
		return ""
	}
	counts := make(map[string]int)
	hintByLabel := map[string]string{
		"未加载":   "订阅节点尚未加载到当前内核（请查看日志中配置编译或内核重载异常）",
		"DNS解析失败": "节点域名 DNS 解析失败（请检查本机/宿主 DNS 防自环与上游 DNS）",
		"TLS握手异常": "TLS 握手失败或证书异常（请检查节点端口、SNI 或宿主机系统时间）",
		"连接被拒":  "目标节点端口拒绝连接（节点可能已下线或端口变更）",
		"握手超时":  "直连节点端口超时（节点可能被阻断或网络不可达）",
		"连接重置":  "TCP/TLS 连接被对端重置",
		"系统资源受限": "系统连接数或文件句柄受限，请稍后重试",
		"节点未就绪": "代理内核 API 未就绪，请先确认内核正常运行",
	}
	for _, res := range diagnostics {
		if res.Delay > 0 {
			continue
		}
		label := strings.TrimSpace(res.StatusText)
		if label == "" {
			label = "连接异常"
		}
		counts[label]++
	}
	topLabel := ""
	topCount := 0
	for label, c := range counts {
		if c > topCount || (c == topCount && label < topLabel) {
			topLabel = label
			topCount = c
		}
	}
	if topLabel == "" {
		return "全部节点均未测通（0 在线），请检查代理内核状态与节点配置。"
	}
	if hint, ok := hintByLabel[topLabel]; ok {
		return fmt.Sprintf("0/%d 在线（主因: %s，%d 个节点）— %s；若上级主路由曾开启 OpenClash / Nikki / ShellCrash 等透明代理插件，请先将其关闭或将 CubeX 本机 IP 加入直连绕过白名单，避免双重劫持导致全部节点测速归零", totalCount, topLabel, topCount, hint)
	}
	return fmt.Sprintf("0/%d 在线（主因: %s，%d 个节点），请查看系统错误日志；若上级主路由曾开启 OpenClash / Nikki / ShellCrash 等透明代理插件，请先将其关闭或将 CubeX 本机 IP 加入直连绕过白名单。", totalCount, topLabel, topCount)
}


func (s *Server) handleAdblockStats(w http.ResponseWriter, r *http.Request) {

	stats := s.adblockMgr.GetStats(true, 0)

	sendJSON(w, stats)

}


func (s *Server) handleAdblockConfig(w http.ResponseWriter, r *http.Request) {

	if r.Method == http.MethodGet {

		sendJSON(w, s.adblockMgr.GetFilterConfig())

		return

	}

	if r.Method == http.MethodPost {

		var cfg adblock.FilterConfig

		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {

			http.Error(w, err.Error(), http.StatusBadRequest)

			return

		}

		if err := s.adblockMgr.SaveFilterConfig(cfg); err != nil {

			sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

			return

		}

		s.syncAdblockToEngines()

		sendJSON(w, map[string]any{"ok": true, "config": s.adblockMgr.GetFilterConfig()})

		return

	}

	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

}


func (s *Server) handleAdblockToggle(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Enabled bool `json:"enabled"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	_ = s.adblockMgr.SetFilterEnabled(req.Enabled)

	s.syncAdblockToEngines()

	s.logBuffer.Add("INFO", "ADBLOCK", fmt.Sprintf("域名过滤总开关更新: %v", req.Enabled))

	sendJSON(w, map[string]any{"ok": true, "enabled": req.Enabled})

}


func (s *Server) handleAdblockSourceAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var src adblock.RuleSource

	if err := json.NewDecoder(r.Body).Decode(&src); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if err := s.adblockMgr.AddRuleSource(src); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.logBuffer.Add("INFO", "ADBLOCK", fmt.Sprintf("新增域名过滤规则源: %s (%s)", src.Name, src.URL))

	sendJSON(w, map[string]any{"ok": true, "config": s.adblockMgr.GetFilterConfig()})

}


func (s *Server) handleAdblockSourceUpdate(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var src adblock.RuleSource

	if err := json.NewDecoder(r.Body).Decode(&src); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if err := s.adblockMgr.UpdateRuleSource(src); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	sendJSON(w, map[string]any{"ok": true, "config": s.adblockMgr.GetFilterConfig()})

}


func (s *Server) handleAdblockSourceDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	_ = s.adblockMgr.DeleteRuleSource(req.ID)

	sendJSON(w, map[string]any{"ok": true, "config": s.adblockMgr.GetFilterConfig()})

}


func (s *Server) handleAdblockSourceToggle(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`

		Enabled bool `json:"enabled"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	_ = s.adblockMgr.ToggleRuleSource(req.ID, req.Enabled)

	s.syncAdblockToEngines()

	sendJSON(w, map[string]any{"ok": true, "config": s.adblockMgr.GetFilterConfig()})

}


func (s *Server) handleAdblockSourceRefresh(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	count, err := s.adblockMgr.RefreshRuleSource(req.ID)

	if err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error(), "rules_count": count})

		return

	}

	s.logBuffer.Add("INFO", "ADBLOCK", fmt.Sprintf("规则源 [%s] 更新完成，当前规则数: %d 条", req.ID, count))

	s.syncAdblockToEngines()

	sendJSON(w, map[string]any{"ok": true, "rules_count": count, "config": s.adblockMgr.GetFilterConfig()})

}


func (s *Server) handleAdblockWhitelistAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Domain string `json:"domain"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	validDomain, vErr := normalizeAndValidateRuleTarget(req.Domain)
	if vErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		sendJSON(w, map[string]any{"ok": false, "error": vErr.Error()})
		return
	}
	req.Domain = validDomain

	if err := s.adblockMgr.AddWhitelistDomain(req.Domain); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncAdblockToEngines()

	s.logBuffer.Add("INFO", "ADBLOCK", fmt.Sprintf("域名过滤新增放行白名单: %s", req.Domain))

	sendJSON(w, map[string]any{"ok": true, "whitelist": s.adblockMgr.GetWhitelistDomains()})

}


func (s *Server) handleAdblockWhitelistDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Domain string `json:"domain"`
	}

	_ = json.NewDecoder(r.Body).Decode(&req)

	_ = s.adblockMgr.DeleteWhitelistDomain(req.Domain)

	s.syncAdblockToEngines()

	s.logBuffer.Add("INFO", "ADBLOCK", fmt.Sprintf("域名过滤移除放行白名单: %s", req.Domain))

	sendJSON(w, map[string]any{"ok": true, "whitelist": s.adblockMgr.GetWhitelistDomains()})

}


func (s *Server) handleDNSRewriteConfig(w http.ResponseWriter, r *http.Request) {

	if r.Method == http.MethodGet {

		sendJSON(w, s.dnsRewriteMgr.GetConfig())

		return

	}

	if r.Method == http.MethodPost {

		var cfg dnsrewrite.Config

		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {

			http.Error(w, err.Error(), http.StatusBadRequest)

			return

		}

		if err := s.dnsRewriteMgr.SaveConfig(cfg); err != nil {

			sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

			return

		}

		s.syncDNSRewriteToEngines()

		sendJSON(w, map[string]any{"ok": true, "config": s.dnsRewriteMgr.GetConfig()})

		return

	}

	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

}


func (s *Server) handleDNSRewriteToggle(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		Enabled bool `json:"enabled"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	_ = s.dnsRewriteMgr.SetEnabled(req.Enabled)

	s.syncDNSRewriteToEngines()

	stateStr := "已启用"

	if !req.Enabled {

		stateStr = "已关闭"

	}

	s.logBuffer.Add("INFO", "DNS_REWRITE", fmt.Sprintf("DNS重写引擎全局开关: %s", stateStr))

	sendJSON(w, map[string]any{"ok": true, "enabled": req.Enabled, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleDNSRewriteRuleAdd(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req schema.DNSRewriteRule

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	rule, err := s.dnsRewriteMgr.AddRule(req.Domain, req.Type, req.Target, req.Comment)

	if err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncDNSRewriteToEngines()

	s.logBuffer.Add("INFO", "DNS_REWRITE", fmt.Sprintf("新增DNS重写规则: %s -> %s (%s)", req.Domain, req.Target, req.Type))

	sendJSON(w, map[string]any{"ok": true, "rule": rule, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleDNSRewriteRuleUpdate(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req schema.DNSRewriteRule

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if err := s.dnsRewriteMgr.UpdateRule(req.ID, req.Domain, req.Type, req.Target, req.Comment, req.Enabled); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncDNSRewriteToEngines()

	s.logBuffer.Add("INFO", "DNS_REWRITE", fmt.Sprintf("更新DNS重写规则: %s -> %s (%s)", req.Domain, req.Target, req.Type))

	sendJSON(w, map[string]any{"ok": true, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleDNSRewriteRuleDelete(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if err := s.dnsRewriteMgr.DeleteRule(req.ID); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncDNSRewriteToEngines()

	s.logBuffer.Add("INFO", "DNS_REWRITE", fmt.Sprintf("删除DNS重写规则: ID=%s", req.ID))

	sendJSON(w, map[string]any{"ok": true, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleDNSRewriteRuleToggle(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	var req struct {
		ID string `json:"id"`

		Enabled bool `json:"enabled"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {

		http.Error(w, err.Error(), http.StatusBadRequest)

		return

	}

	if err := s.dnsRewriteMgr.ToggleRule(req.ID, req.Enabled); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncDNSRewriteToEngines()

	sendJSON(w, map[string]any{"ok": true, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleDNSRewriteReset(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return

	}

	if err := s.dnsRewriteMgr.ResetDefaults(); err != nil {

		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})

		return

	}

	s.syncDNSRewriteToEngines()

	s.logBuffer.Add("INFO", "DNS_REWRITE", "DNS重写规则已恢复默认设置 (Google Play重写生效)")

	sendJSON(w, map[string]any{"ok": true, "config": s.dnsRewriteMgr.GetConfig()})

}


func (s *Server) handleFakeIPFilter(w http.ResponseWriter, r *http.Request) {
	ir := s.engMgr.GetIR()
	if ir == nil {
		sendJSON(w, map[string]any{"status": "error", "error": "IR not initialized"})
		return
	}

	defaults := []string{
		"+.zspace.com", "+.zspace.cn", "+.zspace.com.cn", "+.zspace.cc",
		"geosite:cn", "+.cn", "*.lan", "*.local", "localhost",
		"+.msftconnecttest.com", "+.msftncsi.com", "+.routeros.com", "+.mikrotik.com",
	}

	if r.Method == http.MethodGet {
		sendJSON(w, map[string]any{
			"status":   "ok",
			"filters":  ir.DNS.FakeIPFilter,
			"defaults": defaults,
		})
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Filters []string `json:"filters"`
		Add     string   `json:"add"`
		Remove  string   `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, map[string]any{"status": "error", "error": "invalid json: " + err.Error()})
		return
	}

	currentMap := make(map[string]bool)
	var newFilters []string

	if len(req.Filters) > 0 {
		for _, f := range req.Filters {
			t := strings.TrimSpace(f)
			if t != "" && !currentMap[t] {
				currentMap[t] = true
				newFilters = append(newFilters, t)
			}
		}
	} else {
		for _, f := range ir.DNS.FakeIPFilter {
			t := strings.TrimSpace(f)
			if t != "" && !currentMap[t] {
				currentMap[t] = true
				newFilters = append(newFilters, t)
			}
		}
		if req.Add != "" {
			t := strings.TrimSpace(req.Add)
			if t != "" && !currentMap[t] {
				currentMap[t] = true
				newFilters = append(newFilters, t)
			}
		}
		if req.Remove != "" {
			t := strings.TrimSpace(req.Remove)
			filtered := make([]string, 0, len(newFilters))
			for _, f := range newFilters {
				if f != t {
					filtered = append(filtered, f)
				}
			}
			newFilters = filtered
		}
	}

	ir.DNS.FakeIPFilter = newFilters
	s.engMgr.UpdateIR(ir)
	_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
	s.logBuffer.Add("INFO", "DNS", fmt.Sprintf("Fake-IP 白名单已更新并持久化，当前自定义项: %d", len(newFilters)))

	sendJSON(w, map[string]any{
		"status":   "ok",
		"filters":  ir.DNS.FakeIPFilter,
		"defaults": defaults,
	})
}



// Ring Log Buffer & Fully Desensitized Diagnostic Export

// ──────────────────────────────────────────────


func (s *Server) handleRuleOverrides(w http.ResponseWriter, r *http.Request) {
	if s.userOverrideMgr == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "user override manager not initialized"})
		return
	}
	if r.Method == http.MethodGet {
		spec := s.userOverrideMgr.GetSpec()
		sendJSON(w, map[string]any{
			"ok":   true,
			"data": spec,
		})
		return
	}
	if r.Method == http.MethodPost {
		var spec compiler.UserOverrideSpec
		if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.userOverrideMgr.UpdateSpec(spec); err != nil {
			sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		cleanSpec := s.userOverrideMgr.GetSpec()
		if s.engMgr != nil {
			if ir := s.engMgr.GetIR(); ir != nil {
				ir.UserOverrides = &schema.UserOverrideRules{
					ForceDirectDomains: cleanSpec.ForceDirectDomains,
					ForceProxyDomains:  cleanSpec.ForceProxyDomains,
					ForceRejectDomains: cleanSpec.ForceRejectDomains,
				}
				s.engMgr.UpdateIR(ir)
			}
		}
		SafeGo("UserOverridesSyncReload", func() {
			if s.engMgr != nil {
				_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
			}
		})
		s.logBuffer.Add("INFO", "USER_OVERRIDES", fmt.Sprintf("已原子更新自定义分流覆写规则 (直连:%d, 代理:%d, 屏蔽:%d)",
			len(cleanSpec.ForceDirectDomains), len(cleanSpec.ForceProxyDomains), len(cleanSpec.ForceRejectDomains)))
		sendJSON(w, map[string]any{
			"ok":   true,
			"data": cleanSpec,
		})
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func hasAnyEnabledSubEntityMismatch(subs []schema.Subscription, bySub map[string][]schema.ProxyNode) bool {
	for _, item := range subs {
		if item.Enabled && item.NodeCount > 0 && len(bySub[item.ID]) == 0 {
			return true
		}
	}
	return false
}

func isSelfLoopbackProxyTarget(node schema.ProxyNode, clashPort int, ir *schema.ConfigIR) bool {
	if node.Port <= 0 || strings.EqualFold(strings.TrimSpace(node.Type), "direct") {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(node.Server, "["), "]")))
	if host == "" {
		return false
	}
	isSelfHost := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if !isSelfHost {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			isSelfHost = true
		}
	}
	if !isSelfHost {
		if outbound := strings.ToLower(strings.TrimSpace(detectOutboundIP())); outbound != "" && host == outbound {
			isSelfHost = true
		}
	}
	if !isSelfHost {
		return false
	}
	if clashPort > 0 && node.Port == clashPort {
		return true
	}
	if ir != nil {
		if ir.Network.MixedPort > 0 && node.Port == ir.Network.MixedPort {
			return true
		}
		if ir.Network.TProxyPort > 0 && node.Port == ir.Network.TProxyPort {
			return true
		}
		if ir.Network.RedirPort > 0 && node.Port == ir.Network.RedirPort {
			return true
		}
		if ir.Network.DNSPort > 0 && node.Port == ir.Network.DNSPort {
			return true
		}
	}
	return false
}

func cloneStrategyGroupsSnapshot(groups []schema.StrategyGroup) []schema.StrategyGroup {
	if len(groups) == 0 {
		return nil
	}
	snap := make([]schema.StrategyGroup, len(groups))
	for i, g := range groups {
		cp := g
		cp.Proxies = append([]string(nil), g.Proxies...)
		cp.FilterKeywords = append([]string(nil), g.FilterKeywords...)
		cp.ExcludeKeywords = append([]string(nil), g.ExcludeKeywords...)
		snap[i] = cp
	}
	return snap
}

func computeStrategyGroupsDigest(groups []schema.StrategyGroup) string {
	type sigItem struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Now     string   `json:"now"`
		Proxies []string `json:"proxies"`
	}
	items := make([]sigItem, 0, len(groups))
	for _, g := range groups {
		items = append(items, sigItem{
			Name:    g.Name,
			Type:    g.Type,
			Now:     g.Now,
			Proxies: g.Proxies,
		})
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func (s *Server) syncGroupsAndReloadIfChanged(ir *schema.ConfigIR, prevGroups []schema.StrategyGroup, reason string) bool {
	if ir == nil {
		return false
	}
	prevDigest := computeStrategyGroupsDigest(prevGroups)
	schema.SyncAllStrategyGroups(ir)
	newDigest := computeStrategyGroupsDigest(ir.Groups)
	changed := prevDigest != newDigest

	if s != nil && s.engMgr != nil {
		if changed {
			if s.logBuffer != nil && reason != "" {
				s.logBuffer.Add("INFO", "ROUTING", fmt.Sprintf("%s: 策略组健康排序已实质变化，触发单次防抖平滑重载", reason))
			}
			s.UpdateIRAndReload(ir, 150*time.Millisecond)
		} else {
			s.engMgr.UpdateIR(ir)
		}
	}
	return changed
}

func (s *Server) scheduleBackgroundSubNodesProbe(subIDs []string) {
	if s == nil || s.engMgr == nil || len(subIDs) == 0 {
		return
	}
	idSet := make(map[string]bool, len(subIDs))
	for _, id := range subIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			idSet[trimmed] = true
		}
	}
	if len(idSet) == 0 {
		return
	}

	SafeGo("AsyncSubPostSyncProbe", func() {
		ir := s.engMgr.GetIR()
		if ir == nil {
			return
		}
		clashPort := ir.Network.ClashAPIPort
		if clashPort <= 0 {
			clashPort = 9090
		}
		clashSecret := ir.Network.ClashSecret

		// Fast-fail if active proxy core API is offline (e.g. unit tests or stopped core).
		conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", clashPort), 120*time.Millisecond)
		if dialErr != nil {
			return
		}
		_ = conn.Close()

		var targets []schema.ProxyNode
		for _, p := range ir.Proxies {
			if !p.Disabled && idSet[p.SubID] && p.Type != "direct" && p.Type != "block" && p.Type != "reject" && p.Server != "" && !schema.IsInformationalOrInvalidNode(p.Name) {
				targets = append(targets, p)
			}
		}
		if len(targets) == 0 {
			return
		}

		// Low-concurrency background probing (max 4 concurrent workers) to protect 256MB containers.
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		var mu sync.Mutex
		resultsByName := make(map[string]NodeDelayResult, len(targets))

		for _, node := range targets {
			sem <- struct{}{}
			wg.Add(1)
			targetNode := node
			SafeGo("AsyncSubNodeProbeWorker", func() {
				defer wg.Done()
				defer func() { <-sem }()
				res := s.testNodeRealDelay(targetNode, clashPort, clashSecret)
				mu.Lock()
				resultsByName[targetNode.Name] = res
				mu.Unlock()
			})
		}
		wg.Wait()

		s.subSyncMu.Lock()
		latestIR := s.engMgr.GetIR()
		if latestIR != nil && len(resultsByName) > 0 {
			prevGroups := cloneStrategyGroupsSnapshot(latestIR.Groups)
			for i := range latestIR.Proxies {
				if res, ok := resultsByName[latestIR.Proxies[i].Name]; ok {
					latestIR.Proxies[i].Delay = res.Delay
					latestIR.Proxies[i].DelayStatus = res.Status
					latestIR.Proxies[i].DelayText = res.StatusText
				}
			}
			s.syncGroupsAndReloadIfChanged(latestIR, prevGroups, "订阅后异步测速排序同步")
		}
		s.subSyncMu.Unlock()

		runtime.GC()
		debug.FreeOSMemory()
	})
}

func (s *Server) buildPortableSubPayload(r *http.Request) map[string]any {
	var cfg sub.PortableExportConfig
	if s.subCenter != nil && s.subCenter.AuthGuard() != nil {
		cfg = s.subCenter.AuthGuard().Snapshot()
	}
	scheme, host := sub.ResolveRequestSchemeAndHost(r)
	if host == "" {
		ip := detectOutboundIP()
		if ip == "" {
			ip = "127.0.0.1"
		}
		port := "2026"
		if envPort := strings.TrimSpace(os.Getenv("CUBEX_PORT")); envPort != "" {
			port = envPort
		}
		host = net.JoinHostPort(ip, port)
	}
	baseURL := scheme + "://" + host
	usableCount, filteredLocalCount := 0, 0
	if s.engMgr != nil {
		usableCount, filteredLocalCount = compiler.CountPortableFilteredProxies(s.engMgr.GetIR())
	}
	tokEsc := url.QueryEscape(cfg.Token)
	return map[string]any{
		"ok":                   true,
		"enabled":              cfg.Enabled,
		"token":                cfg.Token,
		"created_at":           cfg.CreatedAt,
		"rotated_at":           cfg.RotatedAt,
		"base_url":             baseURL,
		"non_lan_plain_http":   sub.IsNonLANPlainHTTPRequest(r),
		"usable_nodes":         usableCount,
		"filtered_local_nodes": filteredLocalCount,
		"urls": map[string]string{
			"mihomo":       fmt.Sprintf("%s/sub/clash?token=%s", baseURL, tokEsc),
			"singbox":      fmt.Sprintf("%s/sub/singbox?token=%s", baseURL, tokEsc),
			"karing":       fmt.Sprintf("%s/sub/karing?token=%s", baseURL, tokEsc),
			"shadowrocket": fmt.Sprintf("%s/sub/shadowrocket?token=%s", baseURL, tokEsc),
		},
	}
}

func (s *Server) handlePortableSubInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sendJSON(w, s.buildPortableSubPayload(r))
}

func (s *Server) handlePortableSubRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.subCenter == nil || s.subCenter.AuthGuard() == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "portable export manager not initialized"})
		return
	}
	if _, err := s.subCenter.AuthGuard().RotateToken(); err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.logBuffer.Add("INFO", "PORTABLE_SUB", "已轮换随身同源导出令牌，旧订阅链接与二维码已即时作废")
	sendJSON(w, s.buildPortableSubPayload(r))
}

func (s *Server) handlePortableSubToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.subCenter == nil || s.subCenter.AuthGuard() == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "portable export manager not initialized"})
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nextVal := !s.subCenter.AuthGuard().Snapshot().Enabled
	if req.Enabled != nil {
		nextVal = *req.Enabled
	}
	if _, err := s.subCenter.AuthGuard().SetEnabled(nextVal); err != nil {
		sendJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	stateText := "停用"
	if nextVal {
		stateText = "启用"
	}
	s.logBuffer.Add("INFO", "PORTABLE_SUB", "已在控制台"+stateText+"随身同源配置导出")
	sendJSON(w, s.buildPortableSubPayload(r))
}

