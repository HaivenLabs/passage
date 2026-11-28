package passage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type RateLimiter interface {
	Allow(ctx context.Context, scope, key string) (bool, error)
}

type memoryRateBucket struct {
	count int
	start time.Time
}

type memoryRateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	maxEntries int
	entries    map[string]memoryRateBucket
	now        func() time.Time
}

func newMemoryRateLimiter(limit int, window time.Duration, maxEntries int) *memoryRateLimiter {
	return &memoryRateLimiter{limit: limit, window: window, maxEntries: maxEntries, entries: make(map[string]memoryRateBucket), now: time.Now}
}

func (l *memoryRateLimiter) Allow(_ context.Context, scope, key string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	combined := scope + ":" + key
	bucket, exists := l.entries[combined]
	if exists && now.Sub(bucket.start) >= l.window {
		delete(l.entries, combined)
		exists = false
	}
	if !exists && len(l.entries) >= l.maxEntries {
		for entryKey, entry := range l.entries {
			if now.Sub(entry.start) >= l.window {
				delete(l.entries, entryKey)
			}
		}
		if len(l.entries) >= l.maxEntries {
			return false, nil
		}
	}
	if !exists {
		l.entries[combined] = memoryRateBucket{count: 1, start: now}
		return true, nil
	}
	if bucket.count >= l.limit {
		return false, nil
	}
	bucket.count++
	l.entries[combined] = bucket
	return true, nil
}

type PostgresRateLimiter struct {
	db      *pgxpool.Pool
	limit   int
	window  time.Duration
	cleanup sync.Mutex
	lastGC  time.Time
}

func NewPostgresRateLimiter(db *pgxpool.Pool, limit int, window time.Duration) *PostgresRateLimiter {
	return &PostgresRateLimiter{db: db, limit: limit, window: window}
}

func (l *PostgresRateLimiter) Allow(ctx context.Context, scope, key string) (bool, error) {
	now := time.Now().UTC()
	windowStarted := now.Truncate(l.window)
	expires := windowStarted.Add(l.window)
	keyHash := sha256.Sum256([]byte(key))
	var count int
	err := l.db.QueryRow(ctx, `
		INSERT INTO rate_limit_buckets(scope,key_hash,window_started_at,request_count,expires_at)
		VALUES($1,$2,$3,1,$4)
		ON CONFLICT(scope,key_hash,window_started_at)
		DO UPDATE SET request_count=rate_limit_buckets.request_count+1
		RETURNING request_count`, scope, keyHash[:], windowStarted, expires).Scan(&count)
	if err != nil {
		return false, err
	}
	l.cleanupExpired(ctx, now)
	return count <= l.limit, nil
}

func (l *PostgresRateLimiter) cleanupExpired(ctx context.Context, now time.Time) {
	l.cleanup.Lock()
	defer l.cleanup.Unlock()
	if now.Sub(l.lastGC) < time.Minute {
		return
	}
	if _, err := l.db.Exec(ctx, `DELETE FROM rate_limit_buckets WHERE expires_at < now()`); err == nil {
		l.lastGC = now
	}
}

func normalizedIP(value string) net.IP {
	value = strings.Trim(strings.TrimSpace(value), "\"")
	host, _, err := net.SplitHostPort(value)
	if err == nil {
		value = host
	} else {
		value = strings.Trim(value, "[]")
	}
	ip := net.ParseIP(value)
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

func parseTrustedProxies(values []string) ([]*net.IPNet, error) {
	out := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		_, block, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", value, err)
		}
		out = append(out, block)
	}
	return out, nil
}

func isTrustedProxy(ip net.IP, trusted []*net.IPNet) bool {
	for _, block := range trusted {
		if block.Contains(ip) {
			return true
		}
	}
	return false
}

func forwardedIPs(r *http.Request) []net.IP {
	var result []net.IP
	if raw := r.Header.Get("Forwarded"); raw != "" {
		for _, hop := range strings.Split(raw, ",") {
			for _, parameter := range strings.Split(hop, ";") {
				keyValue := strings.SplitN(strings.TrimSpace(parameter), "=", 2)
				if len(keyValue) == 2 && strings.EqualFold(keyValue[0], "for") {
					if ip := normalizedIP(keyValue[1]); ip != nil {
						result = append(result, ip)
					}
					break
				}
			}
		}
		if len(result) > 0 {
			return result
		}
	}
	for _, value := range strings.Split(r.Header.Get("X-Forwarded-For"), ",") {
		if ip := normalizedIP(value); ip != nil {
			result = append(result, ip)
		}
	}
	return result
}

func clientIP(r *http.Request, trusted []*net.IPNet) string {
	remote := normalizedIP(r.RemoteAddr)
	if remote == nil {
		return "unknown"
	}
	if !isTrustedProxy(remote, trusted) {
		return remote.String()
	}
	chain := append(forwardedIPs(r), remote)
	for index := len(chain) - 1; index >= 0; index-- {
		if !isTrustedProxy(chain[index], trusted) {
			return chain[index].String()
		}
	}
	if len(chain) > 0 {
		return chain[0].String()
	}
	return remote.String()
}
