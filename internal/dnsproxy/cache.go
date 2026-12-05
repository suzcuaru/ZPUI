//go:build windows

package dnsproxy

// Кэш ответов в памяти: ключ — нормализованный запрос (ID обнулён), значение —
// ответ с временем истечения по минимальному TTL (клампится в разумные рамки).
// Потолок размера — вытеснение простым проходом по просроченным, при переполнении
// записи стираются целиком (десктопная нагрузка делает проблему теоретической).

import (
	"sync"
	"time"
)

const (
	cacheMinTTL     = 10 * time.Second // ответы с TTL=0 не должны пробивать кэш каждый раз
	cacheMaxTTL     = 10 * time.Minute // консервативный потолок: свежесть важнее HIT-рейта
	cacheMaxEntries = 4096
)

type cacheEntry struct {
	resp   []byte
	expire time.Time
}

type dnsCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
	hits    uint64
	misses  uint64
}

func newDNSCache() *dnsCache {
	return &dnsCache{entries: make(map[string]cacheEntry, 64)}
}

// clampTTL — TTL ответа в рамки кэша.
func clampTTL(ttl uint32) time.Duration {
	d := time.Duration(ttl) * time.Second
	if d < cacheMinTTL {
		return cacheMinTTL
	}
	if d > cacheMaxTTL {
		return cacheMaxTTL
	}
	return d
}

// get — ответ из кэша (nil, miss).
func (c *dnsCache) get(key string) []byte {
	c.mu.RLock()
	e, ok := c.entries[key]
	if ok {
		if time.Now().Before(e.expire) {
			c.mu.RUnlock()
			c.mu.Lock()
			c.hits++
			c.mu.Unlock()
			return e.resp
		}
	}
	c.mu.RUnlock()
	c.mu.Lock()
	c.misses++
	if ok {
		delete(c.entries, key) // просроченный — снять при первой же встрече
	}
	c.mu.Unlock()
	return nil
}

// put — положить ответ (только успешные: NOERROR/NXDOMAIN; SERVFAIL не кэшируется).
func (c *dnsCache) put(key string, resp []byte) {
	rc := rcode(resp)
	if rc != 0 && rc != 3 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= cacheMaxEntries {
		c.evictLocked()
	}
	c.entries[key] = cacheEntry{
		resp:   append([]byte(nil), resp...),
		expire: time.Now().Add(clampTTL(responseMinTTL(resp))),
	}
}

// evictLocked — сначала снимаем просроченные; если всё ещё тесно — чистим целиком.
func (c *dnsCache) evictLocked() {
	now := time.Now()
	for k, e := range c.entries {
		if now.After(e.expire) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= cacheMaxEntries {
		c.entries = make(map[string]cacheEntry, 64)
	}
}

// size — число записей (для статуса).
func (c *dnsCache) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}
