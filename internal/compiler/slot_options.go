package compiler

// SlotCompileOptions 定义 Make-Before-Break 双槽热切时的瞬态覆盖参数（绝不回写或污染持久化 config.ir.json）
type SlotCompileOptions struct {
	Enabled          bool   // 启用双槽隔离编译
	SlotName         string // 槽位标识 ("a" / "b")，用于隔离 cache_file 防并行 bbolt 锁碰撞
	TunInterface     string // 如 "cubex-tun-a" / "cubex-tun-b"
	TunIPv4          string // 如 "172.19.0.1/30" / "172.19.0.5/30"
	DisableAutoRoute bool   // true 时禁止内核自动写全局路由表，改由 cubexd 探测就绪后原子 ip route replace
	DNSPort          int    // 如 15301 / 15302（仅绑定 127.0.0.1）
	MixedPort        int    // 如 17891 / 17892（仅绑定 127.0.0.1，避免与前置 :7890 冲突）
	ClashAPIPort     int    // 如 19091 / 19092（仅绑定 127.0.0.1，避免与前置 :9090 冲突）
	DisableTProxy    bool   // true 时在双槽并行期屏蔽 redir/tproxy 端口避免端口撞车
	PortableMode     bool   // 随身同源便携导出模式：剥离网关 tproxy/redir/cubex-tun/0.0.0.0:53/私网DNS/探测槽/本地回环节点
	RuleBaseURL      string // 随身同源规则集拉取基址（如 "https://gw.example.com"）
	ExportToken      string // 随身同源规则集只读 Token
}

// DefaultSlotOptions 返回指定槽位 ("a" / "b") 的标准隔离参数
func DefaultSlotOptions(slot string) SlotCompileOptions {
	if slot == "b" {
		return SlotCompileOptions{
			Enabled:          true,
			SlotName:         "b",
			TunInterface:     "cubex-tun-b",
			TunIPv4:          "172.19.0.5/30",
			DisableAutoRoute: true,
			DNSPort:          15302,
			MixedPort:        17892,
			ClashAPIPort:     19092,
			DisableTProxy:    true,
		}
	}
	return SlotCompileOptions{
		Enabled:          true,
		SlotName:         "a",
		TunInterface:     "cubex-tun-a",
		TunIPv4:          "172.19.0.1/30",
		DisableAutoRoute: true,
		DNSPort:          15301,
		MixedPort:        17891,
		ClashAPIPort:     19091,
		DisableTProxy:    true,
	}
}
