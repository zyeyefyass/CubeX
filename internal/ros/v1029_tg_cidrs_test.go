package ros

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1029_ROSTelegramCIDRs_ApplyDisableAndRemove(t *testing.T) {
	var mu sync.Mutex
	var routes []map[string]any
	var addrLists []map[string]any
	var mangles []map[string]any
	var rRules []map[string]any
	seq := 1

	nextID := func() string {
		s := "*" + string(rune('A'+seq%26)) + string(rune('0'+seq%10))
		seq++
		return s
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		p := strings.TrimPrefix(r.URL.Path, "/rest")
		switch {
		case p == "/ip/route" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(routes)
		case p == "/ip/route" && r.Method == http.MethodPut:
			var item map[string]any
			_ = json.NewDecoder(r.Body).Decode(&item)
			item[".id"] = nextID()
			routes = append(routes, item)
			_ = json.NewEncoder(w).Encode(item)
		case strings.HasPrefix(p, "/ip/route/") && r.Method == http.MethodDelete:
			id := strings.TrimPrefix(p, "/ip/route/")
			for i := range routes {
				if routes[i][".id"] == id {
					routes = append(routes[:i], routes[i+1:]...)
					break
				}
			}
			w.WriteHeader(http.StatusOK)
		case p == "/ip/firewall/address-list" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(addrLists)
		case p == "/ip/firewall/address-list" && r.Method == http.MethodPut:
			var item map[string]any
			_ = json.NewDecoder(r.Body).Decode(&item)
			item[".id"] = nextID()
			addrLists = append(addrLists, item)
			_ = json.NewEncoder(w).Encode(item)
		case strings.HasPrefix(p, "/ip/firewall/address-list/") && r.Method == http.MethodDelete:
			id := strings.TrimPrefix(p, "/ip/firewall/address-list/")
			for i := range addrLists {
				if addrLists[i][".id"] == id {
					addrLists = append(addrLists[:i], addrLists[i+1:]...)
					break
				}
			}
			w.WriteHeader(http.StatusOK)
		case p == "/ip/firewall/mangle" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(mangles)
		case p == "/ip/firewall/mangle" && r.Method == http.MethodPut:
			var item map[string]any
			_ = json.NewDecoder(r.Body).Decode(&item)
			item[".id"] = nextID()
			mangles = append(mangles, item)
			_ = json.NewEncoder(w).Encode(item)
		case strings.HasPrefix(p, "/ip/firewall/mangle/") && r.Method == http.MethodDelete:
			id := strings.TrimPrefix(p, "/ip/firewall/mangle/")
			for i := range mangles {
				if mangles[i][".id"] == id {
					mangles = append(mangles[:i], mangles[i+1:]...)
					break
				}
			}
			w.WriteHeader(http.StatusOK)
		case p == "/routing/rule" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(rRules)
		case p == "/routing/rule" && r.Method == http.MethodPut:
			var item map[string]any
			_ = json.NewDecoder(r.Body).Decode(&item)
			item[".id"] = nextID()
			rRules = append(rRules, item)
			_ = json.NewEncoder(w).Encode(item)
		case strings.HasPrefix(p, "/routing/rule/") && r.Method == http.MethodDelete:
			id := strings.TrimPrefix(p, "/routing/rule/")
			for i := range rRules {
				if rRules[i][".id"] == id {
					rRules = append(rRules[:i], rRules[i+1:]...)
					break
				}
			}
			w.WriteHeader(http.StatusOK)
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	mgr := NewManager(t.TempDir())
	mgr.httpClient = ts.Client()
	_ = mgr.SaveConfig(map[string]any{
		"host": u.Hostname(), "port": u.Port(), "scheme": "http", "user": "admin", "password": "pw",
	})

	res := &ApplyResult{}
	mgr.syncROSTelegramCIDRs("192.168.50.253", routes, res)
	mu.Lock()
	if len(routes) != len(schema.TelegramOfficialIPv4CIDRs) || len(addrLists) != len(schema.TelegramOfficialIPv4CIDRs) {
		mu.Unlock()
		t.Fatalf("expected %d TG routes & address-lists, got routes=%d lists=%d", len(schema.TelegramOfficialIPv4CIDRs), len(routes), len(addrLists))
	}
	if len(mangles) != 1 || len(rRules) != len(schema.TelegramOfficialIPv4CIDRs) {
		mu.Unlock()
		t.Fatalf("expected 1 mangle & %d routing rules, got mangles=%d rules=%d", len(schema.TelegramOfficialIPv4CIDRs), len(mangles), len(rRules))
	}
	mu.Unlock()

	// Disable switch -> cleanly purge TG entries
	_ = mgr.SaveConfig(map[string]any{"route_telegram_cidrs": false})
	res2 := &ApplyResult{}
	mu.Lock()
	snapRoutes := append([]map[string]any(nil), routes...)
	mu.Unlock()
	mgr.syncROSTelegramCIDRs("192.168.50.253", snapRoutes, res2)
	mu.Lock()
	if len(routes) != 0 || len(addrLists) != 0 || len(mangles) != 0 || len(rRules) != 0 {
		mu.Unlock()
		t.Fatalf("expected all TG entries purged when disabled, got r=%d l=%d m=%d rr=%d", len(routes), len(addrLists), len(mangles), len(rRules))
	}
	mu.Unlock()
}
