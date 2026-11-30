package drivers

import (
	"net/http"

	"github.com/zyeyefyass/CubeX/internal/deployer"
)

// RegisterAll 向 Registry 一次性注册全部 6 大受支持底座编排驱动
func RegisterAll(reg *deployer.Registry, workDir string, httpClient *http.Client) *deployer.Registry {
	if reg == nil {
		reg = deployer.NewRegistry()
	}
	sshExec := NewHostSSHExecutor(workDir)
	reg.Register(NewLinuxDriver(workDir, sshExec, httpClient))
	reg.Register(NewPVELXCDriver(workDir, sshExec, httpClient))
	reg.Register(NewRouterOSDriver(workDir, nil, httpClient))
	reg.Register(NewIKuaiDriver(workDir, nil, httpClient))
	reg.Register(NewOpenWrtDriver(workDir, nil, httpClient))
	reg.Register(NewFnOSDriver(workDir, sshExec, httpClient))
	return reg
}
