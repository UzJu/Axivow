package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// startUserSpoolReclaim 由 per-user helper 启动：主服务在 Linux 上带
// ProtectHome=read-only，其他平台也可能因挂载/ACL 无法写用户 spool。守护进程
// 成功转存后写入回收游标，helper 以用户身份按游标删除已读完的 .1 段。活动段
// 不截断，交给写者轮转，避免并发追加竞争。
func startUserSpoolReclaim(ctx context.Context, cfg config.Config) {
	stateDir := filepath.Dir(cfg.PolicyCachePath())
	base := cfg.EventSpoolPath()
	if stateDir == "" || stateDir == "." || base == "" {
		return
	}
	interval := time.Duration(cfg.Runtime.EventPollSeconds) * time.Second
	if interval <= 0 {
		interval = 2 * time.Second
	}
	segment := base + runtime.EventSegmentSuffix
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var lastErr time.Time
		for {
			if _, err := runtime.ReclaimUserSpoolSegment(stateDir, segment); err != nil {
				if time.Since(lastErr) >= 5*time.Minute {
					lastErr = time.Now()
					fmt.Fprintf(os.Stderr, "Axivow Helper：回收用户事件 spool 失败（%s）：%v\n", filepath.Base(segment), err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
