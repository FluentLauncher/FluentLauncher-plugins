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
	defaultMissTTL        = 5 * time.Minute
	defaultMaxMissItems   = 2048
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

type pendingDiskWrite struct {
	dir       string
	namespace string
	fullKey   string
	record    cacheRecord
}

// Cache provides a thread-safe in-memory LRU cache with negative miss caching
// and optional asynchronous atomic JSON persistence in CacheDir.
type Cache struct {
	mu         sync.Mutex
	cacheDir   string
	maxItems   int
	ttl        time.Duration
	missTTL    time.Duration
	ll         *list.List
	items      map[string]*list.Element
	diskMisses map[string]time.Time
	negatives  map[string]time.Time

	asyncWrite   bool
	writerOnce   sync.Once
	writeWake    chan struct{}
	writePending map[string]pendingDiskWrite
	flushChs     []chan struct{}
	closed       bool
	stopCh       chan struct{}
	writerDone   chan struct{}
}

// NewCache creates a Cache rooted at cacheDir. If cacheDir is empty, only memory caching is used.
func NewCache(cacheDir string) *Cache {
	return &Cache{
		cacheDir: strings.TrimSpace(cacheDir),
		maxItems: defaultMaxMemoryItems,
		ttl:      defaultCacheTTL,
		missTTL:  defaultMissTTL,
		ll:         list.New(),
		items:      make(map[string]*list.Element),
		diskMisses: make(map[string]time.Time),
		negatives:  make(map[string]time.Time),
	}
}

// SetAsyncWrite enables or disables asynchronous background disk persistence.
// Memory updates remain synchronous and immediately visible to callers.
func (c *Cache) SetAsyncWrite(enabled bool) {
	c.mu.Lock()
	c.asyncWrite = enabled
	if enabled {
		if c.writePending == nil {
			c.writePending = make(map[string]pendingDiskWrite)
		}
		if c.writeWake == nil {
			c.writeWake = make(chan struct{}, 1)
		}
		if c.stopCh == nil {
			c.stopCh = make(chan struct{})
			c.writerDone = make(chan struct{})
		}
		c.writerOnce.Do(func() {
			go c.writeLoop()
		})
	}
	c.mu.Unlock()
}

// Flush waits for all queued asynchronous disk writes to complete.
func (c *Cache) Flush() {
	c.mu.Lock()
	if !c.asyncWrite || c.closed || (len(c.writePending) == 0 && c.writeWake == nil) {
		c.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	c.flushChs = append(c.flushChs, ch)
	wake := c.writeWake
	c.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
	<-ch
}

// Close flushes pending writes and stops the background writer goroutine if started.
func (c *Cache) Close() {
	c.Flush()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	stopCh := c.stopCh
	done := c.writerDone
	c.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if done != nil {
		<-done
	}
}

// SetCacheDir updates the backing directory for persistent cache reads/writes.
func (c *Cache) SetCacheDir(cacheDir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	trimmed := strings.TrimSpace(cacheDir)
	if trimmed != c.cacheDir {
		c.cacheDir = trimmed
		clear(c.diskMisses)
	}
}

// CacheDir returns the configured disk cache directory.
func (c *Cache) CacheDir() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cacheDir
}

// SetNegative records an explicit negative cache entry (e.g. remote 404) for ttl.
func (c *Cache) SetNegative(namespace, key string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = c.missTTL
	}
	fullKey := cacheHashKey(namespace, key)
	c.mu.Lock()
	putBoundedExpiry(&c.negatives, fullKey, time.Now().Add(ttl))
	c.mu.Unlock()
}

// IsNegative reports whether namespace/key is currently negatively cached.
func (c *Cache) IsNegative(namespace, key string) bool {
	fullKey := cacheHashKey(namespace, key)
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.negatives[fullKey]
	if !ok {
		return false
	}
	if now.Before(exp) {
		return true
	}
	delete(c.negatives, fullKey)
	return false
}

// Get decodes a cached JSON value under namespace/key into dst.
func (c *Cache) Get(namespace, key string, dst any) bool {
	fullKey := cacheHashKey(namespace, key)
	now := time.Now()

	c.mu.Lock()
	if elem, ok := c.items[fullKey]; ok {
		node := elem.Value.(*lruNode)
		if now.Sub(node.record.CachedAt) <= c.ttl {
			c.ll.MoveToFront(elem)
			node.accessed = now
			raw := append([]byte(nil), node.record.Payload...)
			c.mu.Unlock()
			return json.Unmarshal(raw, dst) == nil
		}
		c.ll.Remove(elem)
		delete(c.items, fullKey)
	}
	if exp, ok := c.diskMisses[fullKey]; ok {
		if now.Before(exp) {
			c.mu.Unlock()
			return false
		}
		delete(c.diskMisses, fullKey)
	}
	dir := c.cacheDir
	ttl := c.ttl
	missTTL := c.missTTL
	c.mu.Unlock()

	if dir == "" {
		return false
	}

	diskPath := filepath.Join(dir, namespace, fullKey+".json")
	data, err := os.ReadFile(diskPath)
	if err != nil {
		c.mu.Lock()
		putBoundedExpiry(&c.diskMisses, fullKey, time.Now().Add(missTTL))
		c.mu.Unlock()
		return false
	}
	var rec cacheRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		c.mu.Lock()
		putBoundedExpiry(&c.diskMisses, fullKey, time.Now().Add(missTTL))
		c.mu.Unlock()
		return false
	}
	if time.Since(rec.CachedAt) > ttl {
		_ = os.Remove(diskPath)
		c.mu.Lock()
		putBoundedExpiry(&c.diskMisses, fullKey, time.Now().Add(missTTL))
		c.mu.Unlock()
		return false
	}
	if err := json.Unmarshal(rec.Payload, dst); err != nil {
		return false
	}

	c.mu.Lock()
	delete(c.diskMisses, fullKey)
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
	delete(c.diskMisses, fullKey)
	delete(c.negatives, fullKey)
	c.putMemoryLocked(fullKey, rec)
	dir := c.cacheDir
	async := c.asyncWrite && !c.closed
	var wake chan struct{}
	if async && dir != "" {
		c.writePending[fullKey] = pendingDiskWrite{
			dir:       dir,
			namespace: namespace,
			fullKey:   fullKey,
			record:    rec,
		}
		wake = c.writeWake
	}
	c.mu.Unlock()

	if dir == "" {
		return
	}
	if async {
		select {
		case wake <- struct{}{}:
		default:
		}
		return
	}
	writeCacheRecordToDisk(dir, namespace, fullKey, rec)
}

func (c *Cache) writeLoop() {
	defer close(c.writerDone)
	for {
		select {
		case <-c.writeWake:
			c.drainWrites()
		case <-c.stopCh:
			c.drainWrites()
			return
		}
	}
}

func (c *Cache) drainWrites() {
	for {
		c.mu.Lock()
		if len(c.writePending) == 0 {
			flushes := c.flushChs
			c.flushChs = nil
			c.mu.Unlock()
			for _, ch := range flushes {
				close(ch)
			}
			return
		}
		batch := make([]pendingDiskWrite, 0, len(c.writePending))
		for k, item := range c.writePending {
			batch = append(batch, item)
			delete(c.writePending, k)
		}
		c.mu.Unlock()

		for _, item := range batch {
			writeCacheRecordToDisk(item.dir, item.namespace, item.fullKey, item.record)
		}
	}
}

func writeCacheRecordToDisk(dir, namespace, fullKey string, rec cacheRecord) {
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

func putBoundedExpiry(table *map[string]time.Time, fullKey string, expires time.Time) {
	if *table == nil {
		*table = make(map[string]time.Time)
	}
	m := *table
	if len(m) >= defaultMaxMissItems {
		now := time.Now()
		for k, exp := range m {
			if !now.Before(exp) {
				delete(m, k)
			}
		}
		if len(m) >= defaultMaxMissItems {
			clear(m)
		}
	}
	m[fullKey] = expires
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
