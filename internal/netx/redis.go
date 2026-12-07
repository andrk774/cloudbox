package netx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/redis/go-redis/v9"
	"time"
)

// RedisLimiter shares fixed-window counters across application processes.
// PostgreSQL remains the authority for sessions, identities and OIDC replay prevention.
type RedisLimiter struct {
	client *redis.Client
	prefix string
}

func NewRedisLimiter(raw, prefix string) (*RedisLimiter, error) {
	options, err := redis.ParseURL(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid Redis configuration")
	}
	options.DialTimeout = 2 * time.Second
	options.ReadTimeout = time.Second
	options.WriteTimeout = time.Second
	options.MaxRetries = -1
	if prefix == "" {
		prefix = "cloudbox:ratelimit:"
	}
	return &RedisLimiter{client: redis.NewClient(options), prefix: prefix}, nil
}
func (l *RedisLimiter) Close() error                   { return l.client.Close() }
func (l *RedisLimiter) Ping(ctx context.Context) error { return l.client.Ping(ctx).Err() }
func (l *RedisLimiter) Allow(ctx context.Context, key string, max int, window time.Duration) bool {
	hash := sha256.Sum256([]byte(key))
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := l.client.Eval(ctx, `local n=redis.call('INCR',KEYS[1]);if n==1 then redis.call('PEXPIRE',KEYS[1],ARGV[1]);end;return n`, []string{l.prefix + hex.EncodeToString(hash[:])}, window.Milliseconds()).Int64()
	// Never silently downgrade configured shared security controls during an outage.
	return err == nil && n <= int64(max)
}
