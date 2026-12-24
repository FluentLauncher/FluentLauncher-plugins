package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultHNBaseURL  = "https://hacker-news.firebaseio.com/v0"
	defaultV2EXHotURL = "https://www.v2ex.com/api/topics/hot.json"

	feedCacheTTL     = 10 * time.Minute
	feedHTTPTimeout  = 8 * time.Second
	feedMaxHNItems   = 15
	feedMaxV2EXItems = 20
	feedMaxRSSItems  = 30
	feedMaxBodyBytes = 4 << 20
	feedSummaryRunes = 180
)

var (
	reScriptOrStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reHTMLTag       = regexp.MustCompile(`(?s)<[^>]*>`)
	reWhitespace    = regexp.MustCompile(`\s+`)

	errFeedsOffline = errors.New("网络资讯源已关闭（当前为离线模式）")
)

type feedCacheEntry struct {
	items     []FeedItem
	fetchedAt time.Time
	urlsKey   string
}

// FeedManager fetches, caches, and serves Hacker News, V2EX, and custom RSS/Atom feeds.
type FeedManager struct {
	mu         sync.RWMutex
	cache      map[string]feedCacheEntry
	httpClient *http.Client
	hnBaseURL  string
	v2exHotURL string
}

// NewFeedManager returns a FeedManager configured with standard public endpoints and an 8s timeout.
func NewFeedManager() *FeedManager {
	return &FeedManager{
		cache:      make(map[string]feedCacheEntry),
		httpClient: &http.Client{Timeout: feedHTTPTimeout},
		hnBaseURL:  defaultHNBaseURL,
		v2exHotURL: defaultV2EXHotURL,
	}
}

// Fetch returns cached items if fresh, or fetches from the network when allowed.
func (m *FeedManager) Fetch(ctx context.Context, source string, cfg Config, force bool) ([]FeedItem, error) {
	source = normalizeFeedSource(source)
	if !cfg.EnableNetworkFeeds {
		return nil, errFeedsOffline
	}

	urlsKey := ""
	if source == feedSourceCustom {
		urlsKey = strings.Join(parseFeedURLs(cfg.CustomRssURLs), "\n")
	}

	if !force {
		m.mu.RLock()
		entry, ok := m.cache[source]
		m.mu.RUnlock()
		if ok && time.Since(entry.fetchedAt) < feedCacheTTL && entry.urlsKey == urlsKey {
			return cloneFeedItems(entry.items), nil
		}
	}

	fetchCtx := ctx
	if fetchCtx == nil {
		fetchCtx = context.Background()
	}
	if _, hasDeadline := fetchCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(fetchCtx, feedHTTPTimeout)
		defer cancel()
	}

	var items []FeedItem
	var err error
	switch source {
	case feedSourceHN:
		items, err = m.fetchHN(fetchCtx)
	case feedSourceV2EX:
		items, err = m.fetchV2EX(fetchCtx)
	case feedSourceCustom:
		urls := parseFeedURLs(cfg.CustomRssURLs)
		if len(urls) == 0 {
			return nil, errors.New("未配置有效的 RSS/Atom 订阅地址")
		}
		items, err = m.fetchCustomFeeds(fetchCtx, urls)
	default:
		return nil, fmt.Errorf("未知资讯源: %s", source)
	}
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.cache[source] = feedCacheEntry{
		items:     cloneFeedItems(items),
		fetchedAt: time.Now(),
		urlsKey:   urlsKey,
	}
	m.mu.Unlock()
	return items, nil
}

// Cached returns a defensive copy of the cached items and the time they were fetched.
func (m *FeedManager) Cached(source string) ([]FeedItem, time.Time) {
	source = normalizeFeedSource(source)
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.cache[source]
	if !ok {
		return nil, time.Time{}
	}
	return cloneFeedItems(entry.items), entry.fetchedAt
}

// CurrentTicker returns a single-line headline from the cached feed for rotating ticker bars.
func (m *FeedManager) CurrentTicker(source string, step int) string {
	source = normalizeFeedSource(source)
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.cache[source]
	if !ok || len(entry.items) == 0 {
		return ""
	}
	n := len(entry.items)
	idx := ((step % n) + n) % n
	title := cleanPlainText(entry.items[idx].Title, 120)
	if title == "" {
		return ""
	}
	switch source {
	case feedSourceHN:
		return "[HN] " + title
	case feedSourceV2EX:
		return "[V2EX] " + title
	default:
		return "[RSS] " + title
	}
}

func normalizeFeedSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case feedSourceV2EX:
		return feedSourceV2EX
	case feedSourceCustom:
		return feedSourceCustom
	default:
		return feedSourceHN
	}
}

func cloneFeedItems(in []FeedItem) []FeedItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]FeedItem, len(in))
	copy(out, in)
	return out
}

func (m *FeedManager) getBytes(ctx context.Context, targetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FluentLauncher-MoYuPlugin/1.0")
	req.Header.Set("Accept", "application/json, application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.5")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, feedMaxBodyBytes))
}

type hnItemDTO struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Text        string `json:"text"`
	By          string `json:"by"`
	Score       int    `json:"score"`
	Descendants int    `json:"descendants"`
	Time        int64  `json:"time"`
	Deleted     bool   `json:"deleted"`
	Dead        bool   `json:"dead"`
}

func (m *FeedManager) fetchHN(ctx context.Context) ([]FeedItem, error) {
	base := strings.TrimRight(m.hnBaseURL, "/")
	rawIDs, err := m.getBytes(ctx, base+"/topstories.json")
	if err != nil {
		return nil, fmt.Errorf("HN 榜单拉取失败: %w", err)
	}
	var ids []int64
	if err := json.Unmarshal(rawIDs, &ids); err != nil {
		return nil, fmt.Errorf("HN 榜单解析失败: %w", err)
	}
	if len(ids) > feedMaxHNItems {
		ids = ids[:feedMaxHNItems]
	}
	if len(ids) == 0 {
		return nil, nil
	}

	results := make([]*FeedItem, len(ids))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, itemID int64) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			body, err := m.getBytes(ctx, fmt.Sprintf("%s/item/%d.json", base, itemID))
			if err != nil {
				return
			}
			var dto hnItemDTO
			if json.Unmarshal(body, &dto) != nil || dto.Deleted || dto.Dead {
				return
			}
			title := cleanPlainText(dto.Title, 160)
			if title == "" {
				return
			}
			itemURL := strings.TrimSpace(dto.URL)
			if itemURL == "" {
				itemURL = fmt.Sprintf("https://news.ycombinator.com/item?id=%d", itemID)
			}
			meta := fmt.Sprintf("%d pts · %d comments", dto.Score, dto.Descendants)
			if dto.By != "" {
				meta += " · by " + dto.By
			}
			summary := cleanPlainText(dto.Text, feedSummaryRunes)
			if summary == "" {
				if u, err := url.Parse(itemURL); err == nil && u.Host != "" {
					summary = u.Host
				}
			}
			var pub time.Time
			if dto.Time > 0 {
				pub = time.Unix(dto.Time, 0)
			}
			results[idx] = &FeedItem{
				ID:          fmt.Sprintf("hn-%d", itemID),
				Source:      feedSourceHN,
				Title:       title,
				Summary:     summary,
				URL:         itemURL,
				Meta:        meta,
				PublishedAt: pub,
			}
		}(i, id)
	}
	wg.Wait()

	items := make([]FeedItem, 0, len(results))
	for _, r := range results {
		if r != nil {
			items = append(items, *r)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("HN 榜单暂无可用条目")
	}
	return items, nil
}

type v2exTopicDTO struct {
	ID              int64  `json:"id"`
	Title           string `json:"title"`
	URL             string `json:"url"`
	Content         string `json:"content"`
	ContentRendered string `json:"content_rendered"`
	Replies         int    `json:"replies"`
	Created         int64  `json:"created"`
	Node            struct {
		Title string `json:"title"`
		Name  string `json:"name"`
	} `json:"node"`
	Member struct {
		Username string `json:"username"`
	} `json:"member"`
}

func (m *FeedManager) fetchV2EX(ctx context.Context) ([]FeedItem, error) {
	body, err := m.getBytes(ctx, m.v2exHotURL)
	if err != nil {
		return nil, fmt.Errorf("V2EX 热榜拉取失败: %w", err)
	}
	var topics []v2exTopicDTO
	if err := json.Unmarshal(body, &topics); err != nil {
		return nil, fmt.Errorf("V2EX 热榜解析失败: %w", err)
	}
	if len(topics) > feedMaxV2EXItems {
		topics = topics[:feedMaxV2EXItems]
	}
	items := make([]FeedItem, 0, len(topics))
	for _, t := range topics {
		title := cleanPlainText(t.Title, 160)
		if title == "" {
			continue
		}
		summarySource := t.Content
		if strings.TrimSpace(summarySource) == "" {
			summarySource = t.ContentRendered
		}
		nodeName := t.Node.Title
		if nodeName == "" {
			nodeName = t.Node.Name
		}
		metaParts := make([]string, 0, 3)
		if nodeName != "" {
			metaParts = append(metaParts, nodeName)
		}
		metaParts = append(metaParts, fmt.Sprintf("%d 回复", t.Replies))
		if t.Member.Username != "" {
			metaParts = append(metaParts, t.Member.Username)
		}
		var pub time.Time
		if t.Created > 0 {
			pub = time.Unix(t.Created, 0)
		}
		items = append(items, FeedItem{
			ID:          fmt.Sprintf("v2ex-%d", t.ID),
			Source:      feedSourceV2EX,
			Title:       title,
			Summary:     cleanPlainText(summarySource, feedSummaryRunes),
			URL:         strings.TrimSpace(t.URL),
			Meta:        strings.Join(metaParts, " · "),
			PublishedAt: pub,
		})
	}
	return items, nil
}

func (m *FeedManager) fetchCustomFeeds(ctx context.Context, urls []string) ([]FeedItem, error) {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		all  []FeedItem
		errs []string
	)
	for _, feedURL := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			body, err := m.getBytes(ctx, u)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", u, err))
				mu.Unlock()
				return
			}
			parsed, err := parseRSSOrAtom(body, u)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", u, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			all = append(all, parsed...)
			mu.Unlock()
		}(feedURL)
	}
	wg.Wait()

	if len(all) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("订阅解析失败: %s", strings.Join(errs, "; "))
	}

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].PublishedAt.IsZero() && all[j].PublishedAt.IsZero() {
			return false
		}
		if all[i].PublishedAt.IsZero() {
			return false
		}
		if all[j].PublishedAt.IsZero() {
			return true
		}
		return all[i].PublishedAt.After(all[j].PublishedAt)
	})
	if len(all) > feedMaxRSSItems {
		all = all[:feedMaxRSSItems]
	}
	return all, nil
}

type rssDoc struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	GUID        string `xml:"guid"`
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	Author      string `xml:"author"`
}

type atomDoc struct {
	Title   string      `xml:"title"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Links   []atomLink `xml:"link"`
	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
	Updated string     `xml:"updated"`
	PubDate string     `xml:"published"`
	Author  struct {
		Name string `xml:"name"`
	} `xml:"author"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

func parseRSSOrAtom(data []byte, feedURL string) ([]FeedItem, error) {
	// Detect root XML element name to route cleanly between RSS 2.0 and Atom 1.0.
	var root struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, err
	}

	switch strings.ToLower(root.XMLName.Local) {
	case "rss":
		var doc rssDoc
		if err := xml.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		channelTitle := cleanPlainText(doc.Channel.Title, 40)
		items := make([]FeedItem, 0, len(doc.Channel.Items))
		for i, it := range doc.Channel.Items {
			title := cleanPlainText(it.Title, 160)
			if title == "" {
				continue
			}
			id := strings.TrimSpace(it.GUID)
			if id == "" {
				id = strings.TrimSpace(it.Link)
			}
			if id == "" {
				id = fmt.Sprintf("%s#%d", feedURL, i)
			}
			meta := channelTitle
			if a := cleanPlainText(it.Author, 40); a != "" {
				if meta != "" {
					meta += " · " + a
				} else {
					meta = a
				}
			}
			items = append(items, FeedItem{
				ID:          "rss-" + id,
				Source:      feedSourceCustom,
				Title:       title,
				Summary:     cleanPlainText(it.Description, feedSummaryRunes),
				URL:         strings.TrimSpace(it.Link),
				Meta:        meta,
				PublishedAt: parseFeedTime(it.PubDate),
			})
		}
		return items, nil

	case "feed":
		var doc atomDoc
		if err := xml.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		feedTitle := cleanPlainText(doc.Title, 40)
		items := make([]FeedItem, 0, len(doc.Entries))
		for i, en := range doc.Entries {
			title := cleanPlainText(en.Title, 160)
			if title == "" {
				continue
			}
			link := pickAtomLink(en.Links)
			id := strings.TrimSpace(en.ID)
			if id == "" {
				id = link
			}
			if id == "" {
				id = fmt.Sprintf("%s#%d", feedURL, i)
			}
			rawSummary := en.Summary
			if strings.TrimSpace(rawSummary) == "" {
				rawSummary = en.Content
			}
			meta := feedTitle
			if a := cleanPlainText(en.Author.Name, 40); a != "" {
				if meta != "" {
					meta += " · " + a
				} else {
					meta = a
				}
			}
			ts := en.PubDate
			if strings.TrimSpace(ts) == "" {
				ts = en.Updated
			}
			items = append(items, FeedItem{
				ID:          "atom-" + id,
				Source:      feedSourceCustom,
				Title:       title,
				Summary:     cleanPlainText(rawSummary, feedSummaryRunes),
				URL:         link,
				Meta:        meta,
				PublishedAt: parseFeedTime(ts),
			})
		}
		return items, nil

	default:
		return nil, fmt.Errorf("不支持的订阅格式: <%s>", root.XMLName.Local)
	}
}

func pickAtomLink(links []atomLink) string {
	for _, l := range links {
		if (l.Rel == "" || l.Rel == "alternate") && strings.TrimSpace(l.Href) != "" {
			return strings.TrimSpace(l.Href)
		}
	}
	for _, l := range links {
		if strings.TrimSpace(l.Href) != "" {
			return strings.TrimSpace(l.Href)
		}
	}
	return ""
}

func parseFeedURLs(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		u := strings.TrimSpace(p)
		if u == "" || seen[u] {
			continue
		}
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func parseFeedTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func cleanPlainText(raw string, maxRunes int) string {
	if raw == "" {
		return ""
	}
	s := reScriptOrStyle.ReplaceAllString(raw, " ")
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reWhitespace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}
