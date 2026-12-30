package auth

import (
	"sync"
	"time"
)

// RateLimiter 按 key（用户名或 IP）的令牌桶限速，并发安全。
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // 每秒补充令牌数
	burst   float64
	buckets map[string]*bucket
	now     func() time.Time // 可注入时钟（测试用）
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter 构造限速器：ratePerSec 补充速率，burst 桶容量。
func NewRateLimiter(ratePerSec float64, burst int) *RateLimiter {
	return &RateLimiter{
		rate:    ratePerSec,
		burst:   float64(burst),
		buckets: make(map[string]*bucket),
		now:     time.Now,
	}
}

// NewLoginLimiter 契约：同用户名或 IP 5 次/分钟，超出 429。
func NewLoginLimiter() *RateLimiter {
	return NewRateLimiter(5.0/60.0, 5)
}

// Allow 消耗一个令牌；桶空返回 false。
func (rl *RateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.now()
	// 防无界增长：桶过多时清理闲置超 1 小时的 key
	if len(rl.buckets) > 4096 {
		for k, b := range rl.buckets {
			if now.Sub(b.last) > time.Hour {
				delete(rl.buckets, k)
			}
		}
	}

	b, ok := rl.buckets[key]
	if !ok {
		b = &bucket{tokens: rl.burst, last: now}
		rl.buckets[key] = b
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = min(rl.burst, b.tokens+elapsed*rl.rate)
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
