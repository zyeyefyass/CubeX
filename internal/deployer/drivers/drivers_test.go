package drivers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ikuai"
	"github.com/zyeyefyass/CubeX/internal/openwrt"
)

type fakeSSH struct {
	probeInfo map[string]any
	probeErr  error
	commands  []string
	replyFn   func(cmd string) (string, error)
}

func (f *fakeSSH) Probe(_ context.Context, _ host.HostConfig) (map[string]any, error) {
	if f.probeErr != nil {
		return nil, f.probeErr
	}
	if f.probeInfo != nil {
		return f.probeInfo, nil
	}
	return map[string]any{"arch": "x86_64", "os_name": "Debian 12"}, nil
}

func (f *fakeSSH) Run(_ context.Context, _ host.HostConfig, cmd string) (string, error) {
	f.commands = append(f.commands, cmd)
	if f.replyFn != nil {
		return f.replyFn(cmd)
	}
	return "OK", nil
}

type fakeROSCtrl struct {
	applied    bool
	rolledBack bool
}

func (f *fakeROSCtrl) ProbeSystem(_ context.Context, _ string, _ int, _, _ string) (string, string, bool, bool, error) {
	return "arm64", "7.16.2", true, true, nil
}

func (f *fakeROSCtrl) ApplyBypassAndNetwatch(_ context.Context, _ string, _ int, _, _, _ string, _ bool) ([]string, error) {
	f.applied = true
	return []string{"table cubex ok", "netwatch ok"}, nil
}

func (f *fakeROSCtrl) RemoveBypass(_ context.Context, _ string, _ int, _, _, _, _ string) ([]string, error) {
	f.rolledBack = true
	return []string{"removed bypass"}, nil
}

type fakeIKuaiCtrl struct {
	applied    bool
	rolledBack bool
}

func (f *fakeIKuaiCtrl) ProbeAndInspect(_ context.Context, _ ikuai.Config, _ string) (string, bool, bool, error) {
	return "iKuai 4.0.2", false, false, nil
}

func (f *fakeIKuaiCtrl) ApplySymbiosis(_ context.Context, _ ikuai.Config, _ string) ([]string, error) {
	f.applied = true
	return []string{"static_rt added", "dhcp option6 updated"}, nil
}

func (f *fakeIKuaiCtrl) RemoveSymbiosis(_ context.Context, _ ikuai.Config, _, _ string) ([]string, error) {
	f.rolledBack = true
	return []string{"removed ikuai bypass"}, nil
}

type fakeOpenWrtCtrl struct {
	applied    bool
	rolledBack bool
}

func (f *fakeOpenWrtCtrl) Probe(_ context.Context, _ openwrt.Config) (*openwrt.SystemInfo, error) {
	return &openwrt.SystemInfo{
		Release:      "iStoreOS 22.03",
		Kernel:       "5.15",
		FirewallVer:  "firewall4",
		MemoryFreeMB: 512,
	}, nil
}

func (f *fakeOpenWrtCtrl) ApplySymbiosis(_ context.Context, _ openwrt.Config, _ string, _ bool) ([]string, error) {
	f.applied = true
	return []string{"uci route committed", "nftables offload exemption applied"}, nil
}

func (f *fakeOpenWrtCtrl) RemoveSymbiosis(_ context.Context, _ openwrt.Config, _ string) ([]string, error) {
	f.rolledBack = true
	return []string{"uci route deleted"}, nil
}

type noopSink struct{}

func (noopSink) OnPhase(deployer.JobPhase, string)    {}
func (noopSink) OnStepStart(string, string)           {}
func (noopSink) OnStepDone(string, string)            {}
func (noopSink) OnStepSkipped(string, string)         {}
func (noopSink) OnStepFailed(string, error)           {}
func (noopSink) Logf(string, string, ...any)          {}
func (noopSink) SetProgress(int)                      {}

func TestSuggestIsolatedPrivateSubnet_ZeroOverlapAndZeroHardcode(t *testing.T) {
	firstCIDR := (&net.IPNet{IP: net.IPv4(172, 30, 26, 0), Mask: net.CIDRMask(24, 32)}).String()
	sub, gw, ct := SuggestIsolatedPrivateSubnet(firstCIDR)
	if sub == firstCIDR {
		t.Fatalf("expected non-overlapping subnet when %s is occupied, got %s", firstCIDR, sub)
	}
	if gw == "" || ct == "" || gw == ct {
		t.Fatalf("invalid gateway/container IP pair: gw=%s ct=%s", gw, ct)
	}
}

func TestAllSixDrivers_PreflightPlanExecuteRollbackVerify(t *testing.T) {
	// 启动本地回环三灯模拟探针服务（127.0.0.1 随机空闲端口，100% 无外网/无代理依赖）
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/three-light":
			_, _ = w.Write([]byte(`{"domestic":{"ok":true,"latency_ms":5,"detail":"ok"},"proxy":{"ok":true,"latency_ms":18,"detail":"ok"},"dns":{"ok":true,"latency_ms":2,"detail":"ok"}}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer panelSrv.Close()

	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(panelSrv.URL, "http://"))
	var testPort int
	for i := 0; i < len(portStr); i++ {
		testPort = testPort*10 + int(portStr[i]-'0')
	}
	loopbackHost := net.IPv4(127, 0, 0, 1).String()

	workDir := t.TempDir()
	sshMock := &fakeSSH{
		replyFn: func(cmd string) (string, error) {
			if strings.Contains(cmd, "pvesh get /cluster/nextid") {
				return "208", nil
			}
			if strings.Contains(cmd, "pct status") {
				return "FREE", nil
			}
			if strings.Contains(cmd, "command -v pct") {
				return "pve-manager/8.2", nil
			}
			return "TUN_OK|DOCKER_OK", nil
		},
	}
	rosMock := &fakeROSCtrl{}
	ikuaiMock := &fakeIKuaiCtrl{}
	owMock := &fakeOpenWrtCtrl{}

	cases := []struct {
		name string
		drv  deployer.Driver
		spec deployer.TargetSpec
	}{
		{
			name: "linux",
			drv:  NewLinuxDriver(workDir, sshMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformLinux, Host: loopbackHost, ListenPort: testPort, Username: "root", Password: "pw"},
		},
		{
			name: "pve_lxc",
			drv:  NewPVELXCDriver(workDir, sshMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformPVELXC, Host: loopbackHost, ContainerIP: loopbackHost, ListenPort: testPort},
		},
		{
			name: "routeros",
			drv:  NewRouterOSDriver(workDir, rosMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformRouterOS, Host: loopbackHost, ContainerIP: loopbackHost, ListenPort: testPort, EnableIPv6: true},
		},
		{
			name: "ikuai",
			drv:  NewIKuaiDriver(workDir, ikuaiMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformIKuai, Host: loopbackHost, ContainerIP: loopbackHost, ListenPort: testPort},
		},
		{
			name: "openwrt",
			drv:  NewOpenWrtDriver(workDir, owMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformOpenWrt, Host: loopbackHost, ContainerIP: loopbackHost, ListenPort: testPort},
		},
		{
			name: "fnos",
			drv:  NewFnOSDriver(workDir, sshMock, panelSrv.Client()),
			spec: deployer.TargetSpec{Platform: deployer.PlatformFnOS, Host: loopbackHost, ListenPort: testPort},
		},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := tc.drv.Preflight(ctx, tc.spec)
			if err != nil {
				t.Fatalf("Preflight error: %v", err)
			}
			for _, c := range rep.Checks {
				if c.Severity == deployer.SeverityBlocker {
					t.Fatalf("unexpected preflight blocker in %s: %+v", tc.name, c)
				}
			}

			plan, err := tc.drv.BuildPlan(ctx, tc.spec, rep)
			if err != nil || len(plan.Actions) == 0 {
				t.Fatalf("BuildPlan failed: err=%v actions=%d", err, len(plan.Actions))
			}

			rcp, err := tc.drv.Execute(ctx, tc.spec, plan, noopSink{})
			if err != nil || rcp == nil {
				t.Fatalf("Execute failed: err=%v rcp=%+v", err, rcp)
			}

			vRep, err := tc.drv.Verify(ctx, tc.spec, noopSink{})
			if err != nil || vRep == nil || !vRep.AllGreen {
				t.Fatalf("Verify failed: err=%v vRep=%+v", err, vRep)
			}

			if err := tc.drv.Rollback(ctx, tc.spec, rcp, noopSink{}); err != nil {
				t.Fatalf("Rollback failed: %v", err)
			}
		})
	}

	if !rosMock.applied || !rosMock.rolledBack || !ikuaiMock.applied || !ikuaiMock.rolledBack || !owMock.applied || !owMock.rolledBack {
		t.Fatal("expected RouterOS, iKuai, and OpenWrt controllers to execute both Apply and Rollback")
	}
}

func TestPVELXCDriver_RefusesExistingCTID(t *testing.T) {
	sshMock := &fakeSSH{
		replyFn: func(cmd string) (string, error) {
			if strings.Contains(cmd, "command -v pct") {
				return "pve-manager/8.2", nil
			}
			if strings.Contains(cmd, "pct status 107") {
				return "EXISTS", nil
			}
			return "", errors.New("unexpected command")
		},
	}
	drv := NewPVELXCDriver(t.TempDir(), sshMock, nil)
	rep, err := drv.Preflight(context.Background(), deployer.TargetSpec{
		Platform:     deployer.PlatformPVELXC,
		Host:         net.IPv4(127, 0, 0, 1).String(),
		ExtraOptions: map[string]string{"ctid": "107"},
	})
	if err != nil {
		t.Fatal(err)
	}
	hasBlocker := false
	for _, c := range rep.Checks {
		if c.ID == "pve_ctid" && c.Severity == deployer.SeverityBlocker {
			hasBlocker = true
		}
	}
	if !hasBlocker {
		t.Fatalf("expected PVE driver to block overwriting an existing CTID, got %+v", rep.Checks)
	}
}
