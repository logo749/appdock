package auth

import (
	"testing"
	"time"
)

func TestLoginLimiterBurstThenBlock(t *testing.T) {
	rl := NewLoginLimiter()
	clock := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	rl.now = func() time.Time { return clock }

	for i := 0; i < 5; i++ {
		if !rl.Allow("alice") {
			t.Fatalf("第 %d 次（桶容量内）应放行", i+1)
		}
	}
	if rl.Allow("alice") {
		t.Fatal("第 6 次应被限速（5 次/分钟契约）")
	}
}

func TestLoginLimiterRefill(t *testing.T) {
	rl := NewLoginLimiter()
	clock := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	rl.now = func() time.Time { return clock }

	for i := 0; i < 5; i++ {
		rl.Allow("bob")
	}
	if rl.Allow("bob") {
		t.Fatal("桶空应拒绝")
	}
	clock = clock.Add(12 * time.Second) // 5/60 * 12 = 1 个令牌
	if !rl.Allow("bob") {
		t.Fatal("补充 1 令牌后应放行 1 次")
	}
	if rl.Allow("bob") {
		t.Fatal("令牌耗尽应再次拒绝")
	}
}

func TestLimiterPerKeyIsolation(t *testing.T) {
	rl := NewLoginLimiter()
	for i := 0; i < 5; i++ {
		rl.Allow("carol")
	}
	if rl.Allow("carol") {
		t.Fatal("carol 应被限速")
	}
	if !rl.Allow("dave") {
		t.Fatal("不同 key 不应互相影响")
	}
}
