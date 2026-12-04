package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"sync"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func (a *App) startUninstallDenialIngress(ctx context.Context) {
	if !platform.HasMachineUninstallPrivilege() {
		return
	}
	dir := a.config.IdentityDirPath()
	if dir == "" {
		return
	}
	if err := platform.SecurePrivateDir(dir); err != nil {
		a.logger.Warn("卸载拒绝事件存储目录无法保护", "error", err)
		return
	}
	listener, err := net.Listen("tcp4", agentruntime.UninstallDenialAddress)
	if err != nil {
		a.logger.Warn("本机卸载拒绝事件入口不可用", "error", err)
		return
	}
	server := &http.Server{
		Handler:     a.uninstallDenialHandler(listener.Addr().String(), filepath.Join(dir, agentruntime.UninstallDenialFile)),
		ReadTimeout: time.Second, WriteTimeout: time.Second, MaxHeaderBytes: 4096,
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = listener.Close() })
	go func() {
		defer stop()
		if err := server.Serve(listener); err != nil && ctx.Err() == nil {
			a.logger.Warn("本机卸载拒绝事件入口不可用", "error", err)
		}
	}()
}

func (a *App) uninstallDenialHandler(host, path string) http.Handler {
	var mu sync.Mutex
	var window time.Time
	var accepted int
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != agentruntime.UninstallDenialRoute || r.Host != host || r.Header.Get("Origin") != "" || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		if time.Since(window) >= time.Second {
			window = time.Now()
			accepted = 0
		}
		allowed := accepted < 20
		if allowed {
			accepted++
		}
		mu.Unlock()
		if !allowed {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var denial agentruntime.UninstallDenial
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&denial) != nil || decoder.Decode(new(any)) != io.EOF || !denial.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := agentruntime.AppendEventRecord(path, denial.Record()); err != nil {
			a.logger.Warn("写入卸载拒绝事件失败", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
