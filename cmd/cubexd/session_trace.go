package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
)

const (
	sessionMaxDomains     = 256
	sessionPollInterval   = 1500 * time.Millisecond
	sessionDefaultSec     = 30
	sessionMaxSec         = 60
	sessionFetchTimeout   = 1500 * time.Millisecond
)

// domainPurposeInfo 描述常见基础设施域名的轻量中文用途与所属风控族（纯中立工程表述）。
type domainPurposeInfo struct {
	Label   string
	Cluster string
}

// 约 65 条高频基础设施后缀映射（无敏感词、无国旗 Emoji、极小内存开销）
var builtinDomainPurposeMap = map[string]domainPurposeInfo{
	// 身份认证与人机验证
	"auth0.com":             {Label: "统一登录认证", Cluster: "auth_captcha"},
	"okta.com":              {Label: "企业单点登录", Cluster: "auth_captcha"},
	"clerk.com":             {Label: "身份验证服务", Cluster: "auth_captcha"},
	"clerk.dev":             {Label: "身份验证服务", Cluster: "auth_captcha"},
	"challenges.cloudflare.com": {Label: "人机验证 (Turnstile)", Cluster: "auth_captcha"},
	"hcaptcha.com":          {Label: "人机验证 (hCaptcha)", Cluster: "auth_captcha"},
	"recaptcha.net":         {Label: "人机验证 (reCAPTCHA)", Cluster: "auth_captcha"},
	"arkoselabs.com":        {Label: "风控挑战验证", Cluster: "auth_captcha"},
	"turnstile.cloudflare.com": {Label: "人机验证 (Turnstile)", Cluster: "auth_captcha"},
	"intercom.io":           {Label: "在线客服组件", Cluster: "auth_captcha"},
	"intercomcdn.com":       {Label: "客服静态资源", Cluster: "auth_captcha"},
	// 支付与结算
	"stripe.com":            {Label: "支付结算网关", Cluster: "payment"},
	"stripe.network":        {Label: "支付风控网络", Cluster: "payment"},
	"stripecdn.com":         {Label: "支付前端资源", Cluster: "payment"},
	"paypal.com":            {Label: "国际支付网关", Cluster: "payment"},
	"paypalobjects.com":     {Label: "支付静态资源", Cluster: "payment"},
	"paddle.com":            {Label: "订阅结算平台", Cluster: "payment"},
	"adyen.com":             {Label: "收单支付网关", Cluster: "payment"},
	// AI 协同服务
	"openai.com":            {Label: "AI 对话主站", Cluster: "ai_service"},
	"chatgpt.com":           {Label: "AI 交互界面", Cluster: "ai_service"},
	"oaistatic.com":         {Label: "AI 静态资源", Cluster: "ai_service"},
	"oaiusercontent.com":    {Label: "AI 文件上传下载", Cluster: "ai_service"},
	"anthropic.com":         {Label: "AI 协同服务", Cluster: "ai_service"},
	"claude.ai":             {Label: "AI 对话界面", Cluster: "ai_service"},
	"gemini.google.com":     {Label: "AI 对话服务", Cluster: "ai_service"},
	"perplexity.ai":         {Label: "AI 检索服务", Cluster: "ai_service"},
	// Google 基础生态
	"google.com":            {Label: "Google 核心服务", Cluster: "google"},
	"googleapis.com":        {Label: "Google API 接口", Cluster: "google"},
	"gstatic.com":           {Label: "Google 静态资源", Cluster: "google"},
	"googleusercontent.com": {Label: "Google 用户内容", Cluster: "google"},
	"ggpht.com":             {Label: "Google 媒体缩略图", Cluster: "google"},
	"youtube.com":           {Label: "流媒体视频主站", Cluster: "google"},
	"googlevideo.com":       {Label: "视频分片 CDN", Cluster: "google"},
	"ytimg.com":             {Label: "视频封面资源", Cluster: "google"},
	// Apple 基础生态
	"apple.com":             {Label: "Apple 核心服务", Cluster: "apple"},
	"icloud.com":            {Label: "iCloud 云同步", Cluster: "apple"},
	"mzstatic.com":          {Label: "App Store 资源", Cluster: "apple"},
	"cdn-apple.com":         {Label: "Apple 分发 CDN", Cluster: "apple"},
	"apple-cloudkit.com":    {Label: "CloudKit 数据同步", Cluster: "apple"},
	// Microsoft 与开发协作
	"microsoft.com":         {Label: "Microsoft 核心服务", Cluster: "microsoft"},
	"live.com":              {Label: "Microsoft 账号", Cluster: "microsoft"},
	"microsoftonline.com":   {Label: "Microsoft 登录认证", Cluster: "microsoft"},
	"office.com":            {Label: "办公协作套件", Cluster: "microsoft"},
	"github.com":            {Label: "代码托管平台", Cluster: "dev_collab"},
	"githubusercontent.com": {Label: "代码与附件下载", Cluster: "dev_collab"},
	"githubassets.com":      {Label: "GitHub 前端资源", Cluster: "dev_collab"},
	"ghcr.io":               {Label: "容器镜像仓库", Cluster: "dev_collab"},
	"docker.io":             {Label: "容器镜像仓库", Cluster: "dev_collab"},
	"docker.com":            {Label: "容器平台服务", Cluster: "dev_collab"},
	"npmjs.org":             {Label: "NPM 软件包源", Cluster: "dev_collab"},
	// 通用 CDN 与网络基础设施
	"cloudflare.com":        {Label: "Cloudflare 控制台", Cluster: "infra"},
	"cloudflareclient.com":  {Label: "网络边缘节点", Cluster: "infra"},
	"cloudflareinsights.com":{Label: "性能遥测分析", Cluster: "infra"},
	"cloudfront.net":        {Label: "云分发 CDN", Cluster: "infra"},
	"amazonaws.com":         {Label: "AWS 云服务接口", Cluster: "infra"},
	"azureedge.net":         {Label: "Azure 边缘 CDN", Cluster: "infra"},
	"fastly.net":            {Label: "Fastly 加速 CDN", Cluster: "infra"},
	"akamaiedge.net":        {Label: "Akamai 加速 CDN", Cluster: "infra"},
	"jsdelivr.net":          {Label: "开源静态 CDN", Cluster: "infra"},
	"unpkg.com":             {Label: "前端包分发 CDN", Cluster: "infra"},
	// 社交与办公通讯
	"x.com":                 {Label: "国际社交平台", Cluster: "social"},
	"twitter.com":           {Label: "国际社交平台", Cluster: "social"},
	"twimg.com":             {Label: "社交图片与视频", Cluster: "social"},
	"discord.com":           {Label: "社区实时语音", Cluster: "social"},
	"discordapp.com":        {Label: "社区静态资源", Cluster: "social"},
	"slack.com":             {Label: "团队协作通讯", Cluster: "social"},
	"notion.so":             {Label: "在线知识库", Cluster: "social"},
	"linear.app":            {Label: "项目管理协作", Cluster: "social"},
	"bilibili.com":          {Label: "国内视频平台", Cluster: "domestic_media"},
	"hdslb.com":             {Label: "国内视频静态资源", Cluster: "domestic_media"},
	"bilivideo.com":         {Label: "国内视频分片 CDN", Cluster: "domestic_media"},
	"qq.com":                {Label: "腾讯基础服务", Cluster: "domestic_infra"},
	"weixin.qq.com":         {Label: "即时通讯服务", Cluster: "domestic_infra"},
	"alicdn.com":            {Label: "阿里静态 CDN", Cluster: "domestic_infra"},
	"taobao.com":            {Label: "国内电商服务", Cluster: "domestic_infra"},
	"douyin.com":            {Label: "国内短视频平台", Cluster: "domestic_media"},
	"sentry.io":             {Label: "前端错误上报", Cluster: "infra"},
	"datadoghq.com":         {Label: "运行指标遥测", Cluster: "infra"},
}

// 公共后缀与共享云托管后缀保护集：禁止一键「取后缀」把整段公共域写入分流规则
var protectedPublicAndSharedSuffixes = map[string]struct{}{
	"com": {}, "net": {}, "org": {}, "io": {}, "ai": {}, "dev": {}, "app": {},
	"cn": {}, "hk": {}, "tw": {}, "jp": {}, "sg": {}, "uk": {}, "us": {}, "de": {},
	"fr": {}, "nl": {}, "ru": {}, "kr": {}, "au": {}, "ca": {}, "me": {}, "tv": {},
	"cc": {}, "co": {}, "info": {}, "biz": {}, "xyz": {}, "top": {}, "cloud": {},
	"co.uk": {}, "org.uk": {}, "ac.uk": {}, "gov.uk": {},
	"com.cn": {}, "net.cn": {}, "org.cn": {}, "gov.cn": {}, "edu.cn": {},
	"com.hk": {}, "org.hk": {}, "edu.hk": {},
	"com.tw": {}, "org.tw": {}, "net.tw": {},
	"co.jp": {}, "ne.jp": {}, "or.jp": {},
	"com.sg": {}, "com.au": {}, "net.au": {}, "co.kr": {}, "co.nz": {},
	"com.br": {}, "com.mx": {}, "co.in": {},
	// 共享云托管与多租户平台后缀（按租户隔离，严禁整段覆盖）
	"cloudfront.net":        {},
	"amazonaws.com":         {},
	"azureedge.net":         {},
	"azurewebsites.net":     {},
	"googleusercontent.com": {},
	"googleapis.com":        {},
	"github.io":             {},
	"githubusercontent.com": {},
	"pages.dev":             {},
	"workers.dev":           {},
	"vercel.app":            {},
	"netlify.app":           {},
	"fly.dev":               {},
	"onrender.com":          {},
	"herokuapp.com":         {},
	"akamaiedge.net":        {},
	"fastly.net":            {},
	"cloudflare.net":        {},
	"cdn.jsdelivr.net":      {},
	"trycloudflare.com":     {},
	"duckdns.org":           {},
	"dynv6.net":             {},
	"myqcloud.com":          {},
	"aliyuncs.com":          {},
}

func lookupDomainPurpose(domain string) (string, string) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if d == "" {
		return "", ""
	}
	if info, ok := builtinDomainPurposeMap[d]; ok {
		return info.Label, info.Cluster
	}
	// 最长后缀匹配
	bestLen := 0
	var best domainPurposeInfo
	for suffix, info := range builtinDomainPurposeMap {
		if strings.HasSuffix(d, "."+suffix) && len(suffix) > bestLen {
			bestLen = len(suffix)
			best = info
		}
	}
	return best.Label, best.Cluster
}

// extractSafeRuleSuffix 返回用于一键改分流的安全后缀；若提取结果落入公共/共享云托管后缀则退回完整域名。
func extractSafeRuleSuffix(domain string) (suffix string, fellBackExact bool) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if d == "" || net.ParseIP(d) != nil {
		return d, true
	}
	if _, bad := protectedPublicAndSharedSuffixes[d]; bad {
		return d, true
	}
	parts := strings.Split(d, ".")
	if len(parts) <= 2 {
		return d, true
	}
	// 检查末两段是否为常见双段公共/共享后缀（如 co.uk / com.cn / cloudfront.net / github.io）
	last2 := strings.Join(parts[len(parts)-2:], ".")
	if _, isPub2 := protectedPublicAndSharedSuffixes[last2]; isPub2 {
		if len(parts) >= 3 {
			cand3 := strings.Join(parts[len(parts)-3:], ".")
			if _, isPub3 := protectedPublicAndSharedSuffixes[cand3]; isPub3 {
				// 仍命中三级共享后缀（例如 cdn.jsdelivr.net），回退完整域名
				return d, true
			}
			return cand3, false
		}
		return d, true
	}
	return last2, false
}

// classifyExitBucket 将顶层策略组或出口归一化为风控比较桶，避免同一海外出口组下不同子组误报分裂。
func classifyExitBucket(topGroup, leafNode string) string {
	tg := strings.ToUpper(strings.TrimSpace(topGroup))
	ln := strings.ToUpper(strings.TrimSpace(leafNode))
	raw := tg + " " + ln
	if tg == "REJECT" || ln == "REJECT" || tg == "BLOCK" || ln == "BLOCK" || strings.Contains(raw, "广告拦截") {
		return "reject"
	}
	if tg == "DIRECT" || ln == "DIRECT" || strings.Contains(raw, "国内流量") || strings.Contains(raw, "全球直连") || strings.Contains(raw, "直连") {
		return "direct"
	}
	if strings.Contains(raw, "香港") || strings.Contains(raw, "HK") || strings.Contains(raw, "澳门") || strings.Contains(raw, "MO") || strings.Contains(raw, "港澳") {
		return "hk_mo"
	}
	return "overseas_proxy"
}

type sessionDomainEntry struct {
	Domain         string `json:"domain"`
	TopGroup       string `json:"top_group"`
	LeafNode       string `json:"leaf_node"`
	Rule           string `json:"rule"`
	RulePayload    string `json:"rule_payload"`
	Purpose        string `json:"purpose"`
	Cluster        string `json:"cluster"`
	SuggestedRule  string `json:"suggested_rule"`
	ExactFallback  bool   `json:"exact_fallback"`
	HitCount       int    `json:"hit_count"`
	IsFakeIP        bool   `json:"is_fakeip"`
	RiskSplit       bool   `json:"risk_split"`
	WhitelistDirect bool   `json:"whitelist_direct,omitempty"`
	Attribution     string `json:"attribution,omitempty"`
	ExitBucket      string `json:"exit_bucket"`
	FirstSeenUnix  int64  `json:"first_seen_unix"`
	LastSeenUnix   int64  `json:"last_seen_unix"`
}

type sessionRiskSplit struct {
	Cluster string   `json:"cluster"`
	Label   string   `json:"label"`
	Buckets []string `json:"buckets"`
	Domains []string `json:"domains"`
	Message string   `json:"message"`
}

type sessionGroupSummary struct {
	TopGroup string               `json:"top_group"`
	Count    int                  `json:"count"`
	Domains  []sessionDomainEntry `json:"domains"`
}

type activeTraceSession struct {
	mu          sync.Mutex
	active      bool
	srcIP       string
	durationSec int
	startedAt   time.Time
	expiresAt   time.Time
	cancel      context.CancelFunc
	seenConnIDs map[string]struct{}
	domains     map[string]*sessionDomainEntry
	totalSeen   int
	truncated   bool
}

var (
	clusterDisplayNames = map[string]string{
		"ai_service":   "AI 服务与验证链路",
		"auth_captcha": "登录认证与人机验证",
		"payment":      "支付结算与风控",
		"google":       "Google 基础生态",
		"apple":        "Apple 基础生态",
		"microsoft":    "Microsoft 服务",
		"dev_collab":   "开发协作与镜像源",
	}
	bucketDisplayNames = map[string]string{
		"direct":         "直连/国内",
		"hk_mo":          "港澳节点",
		"overseas_proxy": "海外代理",
		"reject":         "广告拦截",
	}
)

func (s *Server) stopSessionTraceLocked(clearData bool) {
	if s.traceSess == nil {
		return
	}
	if s.traceSess.cancel != nil {
		s.traceSess.cancel()
		s.traceSess.cancel = nil
	}
	s.traceSess.active = false
	if clearData {
		s.traceSess.seenConnIDs = nil
		s.traceSess.domains = nil
		s.traceSess.totalSeen = 0
		s.traceSess.truncated = false
		s.traceSess.srcIP = ""
	}
}

func (s *Server) isSrcBlockedByWhitelist(srcIP string) bool {
	if s.engMgr == nil {
		return false
	}
	ir := s.engMgr.GetIR()
	if !compiler.IsDeviceWhitelistActive(ir) {
		return false
	}
	wlCIDRs := compiler.CollectWhitelistDeviceCIDRs(ir)
	if len(wlCIDRs) == 0 {
		return true
	}
	p := net.ParseIP(strings.TrimSpace(srcIP))
	if p == nil || p.IsLoopback() {
		return false
	}
	for _, c := range wlCIDRs {
		if _, n, err := net.ParseCIDR(c); err == nil && n.Contains(p) {
			return false
		}
	}
	return true
}

func (s *Server) recordSessionSnapshot(sess *activeTraceSession, conns []engineConnItem) {
	nowUnix := time.Now().Unix()
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if !sess.active {
		return
	}
	for _, c := range conns {
		if sess.srcIP != "" && c.SrcIP != sess.srcIP {
			continue
		}
		dom := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(c.Host), "."))
		if dom == "" {
			dom = strings.TrimSpace(c.DstIP)
		}
		if dom == "" {
			continue
		}
		// 按 conn.ID 去重计数
		if c.ID != "" {
			if _, seen := sess.seenConnIDs[c.ID]; seen {
				continue
			}
			if len(sess.seenConnIDs) < sessionMaxDomains*8 {
				sess.seenConnIDs[c.ID] = struct{}{}
			}
		}
		sess.totalSeen++
		top := strings.TrimSpace(c.TopGroup)
		if top == "" {
			top = strings.TrimSpace(c.Outbound)
		}
		if top == "" {
			top = "UNKNOWN"
		}
		leaf := strings.TrimSpace(c.LeafNode)
		if leaf == "" {
			leaf = top
		}
		entry, ok := sess.domains[dom]
		if !ok {
			if len(sess.domains) >= sessionMaxDomains {
				sess.truncated = true
				continue
			}
			purpose, cluster := lookupDomainPurpose(dom)
			sug, exactFB := extractSafeRuleSuffix(dom)
			entry = &sessionDomainEntry{
				Domain:        dom,
				TopGroup:      top,
				LeafNode:      leaf,
				Rule:          c.Rule,
				RulePayload:   c.RulePayload,
				Purpose:       purpose,
				Cluster:       cluster,
				SuggestedRule: sug,
				ExactFallback: exactFB,
				IsFakeIP:      c.IsFakeIP,
				ExitBucket:    classifyExitBucket(top, leaf),
				FirstSeenUnix: nowUnix,
			}
			if s.isSrcBlockedByWhitelist(c.SrcIP) && classifyExitBucket(top, leaf) == "direct" {
				entry.WhitelistDirect = true
				entry.Attribution = "白名单兜底直连"
			}
			sess.domains[dom] = entry
		}
		entry.HitCount++
		entry.LastSeenUnix = nowUnix
		entry.TopGroup = top
		entry.LeafNode = leaf
		entry.ExitBucket = classifyExitBucket(top, leaf)
		if c.Rule != "" {
			entry.Rule = c.Rule
			entry.RulePayload = c.RulePayload
		}
		if c.IsFakeIP {
			entry.IsFakeIP = true
		}
	}
}

func buildSessionSnapshotPayload(sess *activeTraceSession, now time.Time) map[string]any {
	if sess == nil {
		return map[string]any{
			"ok":            true,
			"active":        false,
			"remaining_sec": 0,
			"src_ip":        "",
			"total_seen":    0,
			"domain_count":  0,
			"truncated":     false,
			"groups":        []sessionGroupSummary{},
			"risk_splits":   []sessionRiskSplit{},
		}
	}
	sess.mu.Lock()
	active := sess.active && now.Before(sess.expiresAt)
	if sess.active && !active {
		sess.active = false
		if sess.cancel != nil {
			sess.cancel()
			sess.cancel = nil
		}
	}
	remSec := 0
	if active {
		remSec = int(sess.expiresAt.Sub(now).Seconds() + 0.5)
		if remSec < 0 {
			remSec = 0
		}
	}
	srcIP := sess.srcIP
	totalSeen := sess.totalSeen
	truncated := sess.truncated
	durSec := sess.durationSec
	entries := make([]sessionDomainEntry, 0, len(sess.domains))
	for _, e := range sess.domains {
		cp := *e
		cp.RiskSplit = false
		entries = append(entries, cp)
	}
	sess.mu.Unlock()

	// 计算跨出口风控分裂：同族域名或 AI 主站与认证/支付跨不同出口桶
	clusterBuckets := make(map[string]map[string]struct{})
	clusterDomains := make(map[string][]string)
	hasAI := false
	aiBuckets := make(map[string]struct{})
	for _, e := range entries {
		if e.Cluster == "" {
			continue
		}
		if _, ok := clusterBuckets[e.Cluster]; !ok {
			clusterBuckets[e.Cluster] = make(map[string]struct{})
		}
		clusterBuckets[e.Cluster][e.ExitBucket] = struct{}{}
		clusterDomains[e.Cluster] = append(clusterDomains[e.Cluster], e.Domain)
		if e.Cluster == "ai_service" {
			hasAI = true
			aiBuckets[e.ExitBucket] = struct{}{}
		}
	}
	// AI + 认证/支付联动风控检测：若 AI 服务走海外代理，而 auth_captcha/payment 落入直连或港澳
	splitClusters := make(map[string]bool)
	riskSplits := make([]sessionRiskSplit, 0, 4)
	if hasAI && len(aiBuckets) > 0 {
		combinedBuckets := make(map[string]struct{})
		combinedDoms := make([]string, 0, 8)
		for b := range aiBuckets {
			combinedBuckets[b] = struct{}{}
		}
		combinedDoms = append(combinedDoms, clusterDomains["ai_service"]...)
		for _, dep := range []string{"auth_captcha", "payment"} {
			if bs, ok := clusterBuckets[dep]; ok {
				for b := range bs {
					combinedBuckets[b] = struct{}{}
				}
				combinedDoms = append(combinedDoms, clusterDomains[dep]...)
			}
		}
		if len(combinedBuckets) > 1 {
			splitClusters["ai_service"] = true
			splitClusters["auth_captcha"] = true
			splitClusters["payment"] = true
			bNames := make([]string, 0, len(combinedBuckets))
			for b := range combinedBuckets {
				if lbl, ok := bucketDisplayNames[b]; ok {
					bNames = append(bNames, lbl)
				} else {
					bNames = append(bNames, b)
				}
			}
			sort.Strings(bNames)
			sort.Strings(combinedDoms)
			if len(combinedDoms) > 8 {
				combinedDoms = combinedDoms[:8]
			}
			riskSplits = append(riskSplits, sessionRiskSplit{
				Cluster: "ai_service",
				Label:   "AI 主站 / 登录验证 / 支付跨出口分裂",
				Buckets: bNames,
				Domains: combinedDoms,
				Message: "检测到关联服务分散在多个出口（" + strings.Join(bNames, " / ") + "），易触发风控验证，建议一键统一出口。",
			})
		}
	}
	for cl, bs := range clusterBuckets {
		if splitClusters[cl] || len(bs) <= 1 {
			continue
		}
		label, ok := clusterDisplayNames[cl]
		if !ok {
			continue
		}
		splitClusters[cl] = true
		bNames := make([]string, 0, len(bs))
		for b := range bs {
			if lbl, ok := bucketDisplayNames[b]; ok {
				bNames = append(bNames, lbl)
			} else {
				bNames = append(bNames, b)
			}
		}
		sort.Strings(bNames)
		doms := clusterDomains[cl]
		sort.Strings(doms)
		if len(doms) > 8 {
			doms = doms[:8]
		}
		riskSplits = append(riskSplits, sessionRiskSplit{
			Cluster: cl,
			Label:   label,
			Buckets: bNames,
			Domains: doms,
			Message: label + "存在跨出口分流（" + strings.Join(bNames, " / ") + "），建议核对并统一策略。",
		})
	}

	groupMap := make(map[string][]sessionDomainEntry)
	for i := range entries {
		if entries[i].Cluster != "" && splitClusters[entries[i].Cluster] {
			entries[i].RiskSplit = true
		}
		groupMap[entries[i].TopGroup] = append(groupMap[entries[i].TopGroup], entries[i])
	}
	groups := make([]sessionGroupSummary, 0, len(groupMap))
	for tg, list := range groupMap {
		sort.Slice(list, func(i, j int) bool {
			if list[i].RiskSplit != list[j].RiskSplit {
				return list[i].RiskSplit
			}
			if list[i].HitCount != list[j].HitCount {
				return list[i].HitCount > list[j].HitCount
			}
			return list[i].Domain < list[j].Domain
		})
		groups = append(groups, sessionGroupSummary{
			TopGroup: tg,
			Count:    len(list),
			Domains:  list,
		})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		return groups[i].TopGroup < groups[j].TopGroup
	})

	return map[string]any{
		"ok":            true,
		"active":        active,
		"duration_sec":  durSec,
		"remaining_sec": remSec,
		"src_ip":        srcIP,
		"total_seen":    totalSeen,
		"domain_count":  len(entries),
		"truncated":     truncated,
		"groups":        groups,
		"risk_splits":   riskSplits,
	}
}

func resolveClientIPFromReq(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return ""
}

func (s *Server) handleSessionTraceStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SrcIP       string `json:"src_ip"`
		DurationSec int    `json:"duration_sec"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	srcIP := strings.TrimSpace(req.SrcIP)
	if srcIP != "" && !strings.EqualFold(srcIP, "all") {
		if ip := net.ParseIP(srcIP); ip == nil {
			w.WriteHeader(http.StatusBadRequest)
			sendJSON(w, map[string]any{"ok": false, "error": "设备 IP 格式无效"})
			return
		} else {
			srcIP = ip.String()
		}
	} else if strings.EqualFold(srcIP, "all") {
		srcIP = ""
	} else {
		srcIP = resolveClientIPFromReq(r)
	}

	durSec := req.DurationSec
	if durSec != sessionMaxSec {
		durSec = sessionDefaultSec
	}

	now := time.Now()
	pollCtx, cancel := context.WithTimeout(context.Background(), time.Duration(durSec)*time.Second)

	s.traceSessMu.Lock()
	if s.traceSess == nil {
		s.traceSess = &activeTraceSession{}
	} else {
		s.stopSessionTraceLocked(true)
	}
	sess := &activeTraceSession{
		active:      true,
		srcIP:       srcIP,
		durationSec: durSec,
		startedAt:   now,
		expiresAt:   now.Add(time.Duration(durSec) * time.Second),
		cancel:      cancel,
		seenConnIDs: make(map[string]struct{}),
		domains:     make(map[string]*sessionDomainEntry),
	}
	s.traceSess = sess
	s.traceSessMu.Unlock()

	// 立即采一次快照，再按 1.5s 周期轮询直至到期/关闭/服务退出
	SafeGo("SessionTraceRecorder", func() {
		defer cancel()
		if conns, err := s.fetchClashConnectionsRaw(pollCtx, sessionFetchTimeout); err == nil {
			s.recordSessionSnapshot(sess, conns)
		}
		tk := time.NewTicker(sessionPollInterval)
		defer tk.Stop()
		for {
			select {
			case <-pollCtx.Done():
				sess.mu.Lock()
				sess.active = false
				sess.cancel = nil
				sess.mu.Unlock()
				return
			case <-s.stopCh:
				sess.mu.Lock()
				sess.active = false
				sess.cancel = nil
				sess.mu.Unlock()
				return
			case <-tk.C:
				if conns, err := s.fetchClashConnectionsRaw(pollCtx, sessionFetchTimeout); err == nil {
					s.recordSessionSnapshot(sess, conns)
				}
			}
		}
	})

	sendJSON(w, buildSessionSnapshotPayload(sess, now))
}

func (s *Server) handleSessionTraceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.traceSessMu.Lock()
	sess := s.traceSess
	s.traceSessMu.Unlock()
	sendJSON(w, buildSessionSnapshotPayload(sess, time.Now()))
}

func (s *Server) handleSessionTraceStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clearData := r.URL.Query().Get("clear") == "1"
	s.traceSessMu.Lock()
	s.stopSessionTraceLocked(clearData)
	sess := s.traceSess
	s.traceSessMu.Unlock()
	sendJSON(w, buildSessionSnapshotPayload(sess, time.Now()))
}
