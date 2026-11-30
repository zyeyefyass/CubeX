package main

import (
	"context"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/deployer/drivers"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/webui"
)

func (s *Server) registerDeployerRoutes(mux *http.ServeMux) {
	s.deployerOnce.Do(func() {
		reg := drivers.RegisterAll(deployer.NewRegistry(), s.workDir, nil)
		orch := deployer.NewOrchestrator(s.workDir, version, reg)
		// 集成模式下复用 cubexd 自身的 ConsoleAuthManager 中间件鉴权
		s.deployerHandler = deployer.NewHTTPHandler(orch, nil, false, false)
		s.deployerHandler.SetConsoleAuthChecker(func() bool {
			return s.authMgr != nil && s.authMgr.IsEnabled()
		})
	})
	if s.deployerHandler != nil {
		s.deployerHandler.RegisterRoutes(mux)
	}
}

func hasEmbeddedFile(efs fs.FS, name string) bool {
	if efs == nil {
		return false
	}
	if _, err := fs.Stat(efs, name); err == nil {
		return true
	}
	if _, err := fs.Stat(efs, name+".gz"); err == nil {
		return true
	}
	return false
}

// runStandaloneDeployer 以零代理内核、零特权依赖的极简独立向导模式启动 Web 部署器 (架构决议 1A)
func runStandaloneDeployer(workDir, listenAddr string) error {
	reg := drivers.RegisterAll(deployer.NewRegistry(), workDir, nil)
	orch := deployer.NewOrchestrator(workDir, version, reg)

	presetToken := strings.TrimSpace(os.Getenv("CUBEX_DEPLOYER_TOKEN"))
	enforceAuth := os.Getenv("CUBEX_DEPLOYER_NO_AUTH") != "1"
	guard, err := deployer.NewTokenGuard(presetToken)
	if err != nil {
		return err
	}

	handler := deployer.NewHTTPHandler(orch, guard, true, enforceAuth)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","healthy":true,"mode":"deployer"}`))
	})
	handler.RegisterRoutes(mux)

	efs := getEmbeddedFS()
	hasDeployHTML := hasEmbeddedFile(efs, "deploy.html")
	precompressedServer := webui.NewPrecompressedFileServer(efs)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/deploy" || r.URL.Path == "/deploy/" || strings.HasSuffix(r.URL.Path, ".html") {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
		}
		if hasDeployHTML && (r.URL.Path == "/" || r.URL.Path == "/deploy" || r.URL.Path == "/deploy/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/deploy.html"
			precompressedServer.ServeHTTP(w, r2)
			return
		}
		precompressedServer.ServeHTTP(w, r)
	})

	ln, actualAddr, err := bindWithFallback(listenAddr)
	if err != nil {
		return err
	}

	topo := netenv.DetectHostTopology("", "")
	hostHint := topo.LocalIP
	if hostHint == "" {
		hostHint = "127.0.0.1"
	}
	portPart := actualAddr
	if idx := strings.LastIndex(actualAddr, ":"); idx >= 0 {
		portPart = actualAddr[idx:]
	}
	log.Printf("CubeX v10 Standalone Web Deployer [%s] listening on %s\n", version, actualAddr)
	log.Printf("  -> Web 部署向导访问地址: http://%s%s/deploy\n", hostHint, portPart)
	if enforceAuth {
		log.Printf("  -> 一次性高熵启动令牌 (Session Token): %s\n", guard.BootToken())
	}

	httpServer := &http.Server{
		Handler:           recoveryMiddleware(gzipMiddleware(corsMiddleware(mux))),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	SafeGo("DeployerSignalSupervisor", func() {
		<-sigCh
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	})

	return httpServer.Serve(ln)
}
