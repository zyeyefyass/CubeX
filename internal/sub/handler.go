package sub

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

var safeRuleFilenameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.(mrs|srs)$`)

// Center handles universal multi-client subscription generation with token auth & portable compilation.
type Center struct {
	workDir    string
	irProvider func() *schema.ConfigIR
	authGuard  *PortableAuthGuard
}

// NewCenter creates a new subscription center (ephemeral in-memory high-entropy token guard).
func NewCenter(provider func() *schema.ConfigIR) *Center {
	return NewCenterWithWorkDir("", provider)
}

// NewCenterWithWorkDir creates a subscription center backed by persistent portable export token storage.
func NewCenterWithWorkDir(workDir string, provider func() *schema.ConfigIR) *Center {
	return &Center{
		workDir:    strings.TrimSpace(workDir),
		irProvider: provider,
		authGuard:  NewPortableAuthGuard(workDir),
	}
}

// AuthGuard returns the portable token & anti-brute-force guard manager.
func (c *Center) AuthGuard() *PortableAuthGuard {
	return c.authGuard
}

func (c *Center) authorizeRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	if c.authGuard == nil {
		http.Error(w, "portable auth guard not initialized", http.StatusInternalServerError)
		return "", false
	}
	dec := c.authGuard.VerifyRequest(r)
	if !dec.Allowed {
		if dec.RetryAfterSec > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(dec.RetryAfterSec))
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(dec.StatusCode)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": dec.Reason,
			"code":  dec.StatusCode,
		})
		return "", false
	}
	scheme, host := ResolveRequestSchemeAndHost(r)
	baseURL := ""
	if host != "" {
		baseURL = scheme + "://" + host
	}
	return baseURL, true
}

func (c *Center) portableOptions(baseURL string) compiler.PortableCompileOptions {
	tok := ""
	if c.authGuard != nil {
		tok = c.authGuard.Snapshot().Token
	}
	return compiler.PortableCompileOptions{
		RuleBaseURL: baseURL,
		ExportToken: tok,
	}
}

// HandleKaring generates a portable Mihomo/Karing compatible YAML profile.
func (c *Center) HandleKaring(w http.ResponseWriter, r *http.Request) {
	baseURL, ok := c.authorizeRequest(w, r)
	if !ok {
		return
	}
	ir := c.irProvider()
	data, err := compiler.BuildMihomoPortable(ir, c.portableOptions(baseURL))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// HandleSingBox generates a portable sing-box v1.14+ client JSON configuration.
func (c *Center) HandleSingBox(w http.ResponseWriter, r *http.Request) {
	baseURL, ok := c.authorizeRequest(w, r)
	if !ok {
		return
	}
	ir := c.irProvider()
	data, err := compiler.BuildSingBoxPortable(ir, c.portableOptions(baseURL))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// HandleClash generates portable Clash Meta / Mihomo compatible YAML.
func (c *Center) HandleClash(w http.ResponseWriter, r *http.Request) {
	c.HandleKaring(w, r)
}

// HandleShadowrocket generates a base64-encoded URI list filtered for roaming devices.
func (c *Center) HandleShadowrocket(w http.ResponseWriter, r *http.Request) {
	if _, ok := c.authorizeRequest(w, r); !ok {
		return
	}
	ir := c.irProvider()
	var links []string
	if ir != nil {
		filtered, _ := compiler.FilterProxiesForPortable(ir.Proxies)
		disabledSubs := make(map[string]bool)
		for _, s := range ir.Subscriptions {
			if !s.Enabled {
				disabledSubs[s.ID] = true
			}
		}
		for _, p := range filtered {
			if p.SubID != "" && disabledSubs[p.SubID] {
				continue
			}
			pt := strings.ToLower(strings.TrimSpace(p.Type))
			if pt == "direct" || pt == "block" || pt == "reject" || pt == "" || p.Server == "" || p.Port <= 0 {
				continue
			}
			if schema.IsInformationalOrInvalidNode(p.Name) {
				continue
			}
			tag := url.QueryEscape(p.Name)
			switch pt {
			case "shadowsocks", "ss":
				userinfo := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", p.Cipher, p.Password)))
				links = append(links, fmt.Sprintf("ss://%s@%s:%d#%s", userinfo, p.Server, p.Port, tag))
			case "trojan":
				q := url.Values{}
				if p.SNI != "" {
					q.Set("sni", p.SNI)
				}
				if p.SkipCertVerify {
					q.Set("allowInsecure", "1")
				}
				qs := q.Encode()
				if qs != "" {
					qs = "?" + qs
				}
				links = append(links, fmt.Sprintf("trojan://%s@%s:%d%s#%s", url.QueryEscape(p.Password), p.Server, p.Port, qs, tag))
			case "vless":
				q := url.Values{}
				q.Set("encryption", "none")
				if p.TLS {
					q.Set("security", "tls")
				}
				if p.SNI != "" {
					q.Set("sni", p.SNI)
				}
				if p.Network != "" {
					q.Set("type", p.Network)
				}
				if p.Path != "" {
					q.Set("path", p.Path)
				}
				if p.RawConfig != nil {
					if wsOpts, ok := p.RawConfig["ws-opts"].(map[string]any); ok {
						if hdrs, ok := wsOpts["headers"].(map[string]any); ok {
							if h, ok := hdrs["Host"].(string); ok && h != "" {
								q.Set("host", h)
							}
						}
					}
				}
				if p.SkipCertVerify {
					q.Set("allowInsecure", "1")
				}
				links = append(links, fmt.Sprintf("vless://%s@%s:%d?%s#%s", url.QueryEscape(p.UUID), p.Server, p.Port, q.Encode(), tag))
			case "vmess":
				wsHost := ""
				if p.RawConfig != nil {
					if wsOpts, ok := p.RawConfig["ws-opts"].(map[string]any); ok {
						if hdrs, ok := wsOpts["headers"].(map[string]any); ok {
							if h, ok := hdrs["Host"].(string); ok {
								wsHost = h
							}
						}
					}
				}
				payload := map[string]any{
					"v":    "2",
					"ps":   p.Name,
					"add":  p.Server,
					"port": p.Port,
					"id":   p.UUID,
					"aid":  0,
					"net":  p.Network,
					"host": wsHost,
					"path": p.Path,
				}
				if p.TLS {
					payload["tls"] = "tls"
				}
				if p.SNI != "" {
					payload["sni"] = p.SNI
				}
				if raw, err := json.Marshal(payload); err == nil {
					links = append(links, "vmess://"+base64.StdEncoding.EncodeToString(raw))
				}
			case "hysteria2", "hy2":
				q := url.Values{}
				if p.SNI != "" {
					q.Set("sni", p.SNI)
				}
				if p.SkipCertVerify {
					q.Set("insecure", "1")
				}
				qs := q.Encode()
				if qs != "" {
					qs = "?" + qs
				}
				links = append(links, fmt.Sprintf("hysteria2://%s@%s:%d%s#%s", url.QueryEscape(p.Password), p.Server, p.Port, qs, tag))
			case "tuic":
				q := url.Values{}
				if p.SNI != "" {
					q.Set("sni", p.SNI)
				}
				if p.SkipCertVerify {
					q.Set("allow_insecure", "1")
				}
				links = append(links, fmt.Sprintf("tuic://%s:%s@%s:%d?%s#%s", url.QueryEscape(p.UUID), url.QueryEscape(p.Password), p.Server, p.Port, q.Encode(), tag))
			case "socks", "socks5", "socks5h":
				links = append(links, fmt.Sprintf("socks5://%s:%d#%s", p.Server, p.Port, tag))
			case "http", "https":
				scheme := "http"
				if p.TLS {
					scheme = "https"
				}
				links = append(links, fmt.Sprintf("%s://%s:%d#%s", scheme, p.Server, p.Port, tag))
			}
		}
	}
	raw := strings.Join(links, "\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(encoded))
}

// HandleRuleFile 经 Token 校验后只读分发本地编译好的 .mrs / .srs 二进制规则集，供随身客户端同源拉取缓存。
func (c *Center) HandleRuleFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := c.authorizeRequest(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/sub/rules/")
	if name == "" || strings.ContainsAny(name, `/\`) || filepath.Base(name) != name || !safeRuleFilenameRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}

	candidates := []string{}
	if envStore := strings.TrimSpace(os.Getenv("CUBEX_STORE_DIR")); envStore != "" {
		candidates = append(candidates, filepath.Join(envStore, "etc", "rules", name))
	}
	if c.workDir != "" {
		candidates = append(candidates,
			filepath.Join(c.workDir, "etc", "rules", name),
			filepath.Join(c.workDir, "rules", name),
		)
	}
	candidates = append(candidates,
		filepath.Join("/app/store/etc/rules", name),
		filepath.Join("/opt/cubex/store/etc/rules", name),
		filepath.Join("/opt/CubeX/etc/rules", name),
		filepath.Join("/opt/cubex/etc/rules", name),
		filepath.Join("/app/etc/rules", name),
		filepath.Join("store", "etc", "rules", name),
		filepath.Join("etc", "rules", name),
		filepath.Join("rules", name),
	)

	var found string
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			found = p
			break
		}
	}
	if found == "" {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, found)
}
