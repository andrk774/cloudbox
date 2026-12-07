package netx

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestRedisSharedLimiter(t *testing.T) {
	raw := os.Getenv("CB_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("CB_TEST_REDIS_URL not set")
	}
	prefix := "cloudbox:test:" + time.Now().Format("150405.000000000") + ":"
	a, e := NewRedisLimiter(raw, prefix)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	b, e := NewRedisLimiter(raw, prefix)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	ctx := context.Background()
	if !a.Allow(ctx, "login", 1, 200*time.Millisecond) {
		t.Fatal("first denied")
	}
	if b.Allow(ctx, "login", 1, 200*time.Millisecond) {
		t.Fatal("cross instance bypass")
	}
	time.Sleep(250 * time.Millisecond)
	if !b.Allow(ctx, "login", 1, 200*time.Millisecond) {
		t.Fatal("TTL not expired")
	}
	a.Close()
	if a.Allow(ctx, "another", 10, time.Second) {
		t.Fatal("outage failed open")
	}
}
