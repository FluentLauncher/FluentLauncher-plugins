package translate

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxMemoryItems = 512
	defaultCacheTTL       = 30 * 24 * time.Hour
)

type cacheRecord struct {
	CachedAt time.Time       `json:"cachedAt"`
	Payload  json.RawMessage `json:"payload"`
}

type lruNode struct {
	key      string
	record   cacheRecord
	accessed time.Time
}

// Cache provides a thread-safe in-memory LRU cache backed by atomic JSON files in CacheDir.
type Cache struct {
	mu       sync.Mutex
	cacheDir string
	maxItems int
	ttl      time.Duration
	ll       *list.List
	items    map[string]*list.Element
}

// NewCache creates a Cache rooted at cacheDir. If cacheDir is empty, only memory caching is used.
func NewCache(cacheDir string) *Cache {
	return &Cache{
		cacheDir: strings.TrimSpace(cacheDir),
		maxItems: defaultMaxMemoryItems,
		ttl:      defaultCacheTTL,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

// SetCacheDir updates the backing directory for persistent cache reads/writes.
func (c *Cache) SetCacheDir(cacheDir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cacheDir = strings.TrimSpace(cacheDir)
}

// CacheDir returns the configured disk cache directory.
func (c *Cache) CacheDir() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cacheDir
}

// Get decodes a cached JSON value under namespace/key into dst.
func (c *Cache) Get(namespace, key string, dst any) bool {
	fullKey := cacheHashKey(namespace, key)

	c.mu.Lock()
	if elem, ok := c.items[fullKey]; ok {
		node := elem.Value.(*lruNode)
		if time.Since(node.record.CachedAt) <= c.ttl {
			c.ll.MoveToFront(elem)
			node.accessed = time.Now()
			raw := append([]byte(nil), node.record.Payload...)
			c.mu.Unlock()
			return json.Unmarshal(raw, dst) == nil
		}
		c.ll.Remove(elem)
		delete(c.items, fullKey)
	}
	dir := c.cacheDir
	ttl := c.ttl
	c.mu.Unlock()

	if dir == "" {
		return false
	}

	diskPath := filepath.Join(dir, namespace, fullKey+".json")
	data, err := os.ReadFile(diskPath)
	if err != nil {
		return false
	}
	var rec cacheRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return false
	}
	if time.Since(rec.CachedAt) > ttl {
		_ = os.Remove(diskPath)
		return false
	}
	if err := json.Unmarshal(rec.Payload, dst); err != nil {
		return false
	}

	c.mu.Lock()
	c.putMemoryLocked(fullKey, rec)
	c.mu.Unlock()
	return true
}

// Set encodes val as JSON and writes it to memory and (if configured) disk.
func (c *Cache) Set(namespace, key string, val any) {
	payload, err := json.Marshal(val)
	if err != nil {
		return
	}
	rec := cacheRecord{
		CachedAt: time.Now(),
		Payload:  payload,
	}
	fullKey := cacheHashKey(namespace, key)

	c.mu.Lock()
	c.putMemoryLocked(fullKey, rec)
	dir := c.cacheDir
	c.mu.Unlock()

	if dir == "" {
		return
	}

	nsDir := filepath.Join(dir, namespace)
	if err := os.MkdirAll(nsDir, 0755); err != nil {
		return
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(nsDir, "cache-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	target := filepath.Join(nsDir, fullKey+".json")
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (c *Cache) putMemoryLocked(fullKey string, rec cacheRecord) {
	if elem, ok := c.items[fullKey]; ok {
		node := elem.Value.(*lruNode)
		node.record = rec
		node.accessed = time.Now()
		c.ll.MoveToFront(elem)
		return
	}
	elem := c.ll.PushFront(&lruNode{
		key:      fullKey,
		record:   rec,
		accessed: time.Now(),
	})
	c.items[fullKey] = elem
	for c.ll.Len() > c.maxItems {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.ll.Remove(back)
		delete(c.items, back.Value.(*lruNode).key)
	}
}

func cacheHashKey(namespace, key string) string {
	sum := sha256.Sum256([]byte(namespace + "\x00" + strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:16])
}
