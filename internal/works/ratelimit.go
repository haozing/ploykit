package works

import (
	"sync"
	"time"
)

// rateLimiter 是进程内固定窗口限频器（remix 幂等限频 + 举报 1/min/IP）。
// 单实例语义：多实例部署时各进程独立计数——works 域单二进制起步，与 sticker
// 常驻池同构；需要全局限频时 V2 换 Redis 令牌桶（quota 域同款思路）。
// now 注入时钟：测试拨钟驱动窗口推进，不真 sleep。
type rateLimiter struct {
	mu  sync.Mutex
	hit map[string]time.Time
	now func() time.Time
}

func newRateLimiter(now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{hit: make(map[string]time.Time), now: now}
}

// allow 报告 key 是否为 window 内首次到达（true = 放行并占用窗口；窗口内
// 后续到达一律 false——「拒绝重复」而非排队）。
func (l *rateLimiter) allow(key string, window time.Duration) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	// 惰性清理：条目数超阈值时整表扫一遍过期键，防长尾 IP/组合键撑爆内存。
	if len(l.hit) > 4096 {
		for k, t := range l.hit {
			if now.Sub(t) >= window {
				delete(l.hit, k)
			}
		}
	}
	if t, ok := l.hit[key]; ok && now.Sub(t) < window {
		return false
	}
	l.hit[key] = now
	return true
}
