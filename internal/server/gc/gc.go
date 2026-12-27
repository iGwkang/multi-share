package gc

import (
	"context"
	"log/slog"
	"time"

	"github.com/multi-share/multi-share/internal/storage/serverdb"
)

// Callbacks 定义 GC 过期清理后的联动回调（广播 share.expired 与吊销 access_ticket）。
type Callbacks struct {
	ActiveDomains func() map[string]bool
	OnExpired     func(items []serverdb.ExpiredShareInfo)
}

// Runner 定时运行两阶段过期墓碑 GC 与长期无人活跃域回收。
type Runner struct {
	db               *serverdb.DB
	interval         time.Duration
	tombstoneTTLDays int
	cb               Callbacks
}

func NewRunner(db *serverdb.DB, interval time.Duration, tombstoneTTLDays int, cb Callbacks) *Runner {
	return &Runner{
		db:               db,
		interval:         interval,
		tombstoneTTLDays: tombstoneTTLDays,
		cb:               cb,
	}
}

// RunOnce 立即执行一次 GC（同时便于测试直接调用）。
func (r *Runner) RunOnce(ctx context.Context, nowMs int64) ([]serverdb.ExpiredShareInfo, int64, error) {
	var active map[string]bool
	if r.cb.ActiveDomains != nil {
		active = r.cb.ActiveDomains()
	}
	expired, dropped, err := r.db.RunGC(ctx, nowMs, r.tombstoneTTLDays, active)
	if err != nil {
		return nil, 0, err
	}
	if len(expired) > 0 && r.cb.OnExpired != nil {
		r.cb.OnExpired(expired)
	}
	return expired, dropped, nil
}

// Start 在后台协程周期执行 GC，直到 ctx 取消。
func (r *Runner) Start(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			expired, dropped, err := r.RunOnce(ctx, time.Now().UnixMilli())
			if err != nil {
				slog.Warn("后台 GC 执行失败", "err", err)
			} else if len(expired) > 0 || dropped > 0 {
				slog.Info("后台 GC 完成", "expired_shares", len(expired), "dropped_domains", dropped)
			}
		}
	}
}
