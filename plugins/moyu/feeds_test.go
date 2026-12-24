package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFeedManagerOffline(t *testing.T) {
	fm := NewFeedManager()
	cfg := DefaultConfig()
	cfg.EnableNetworkFeeds = false

	items, err := fm.Fetch(context.Background(), feedSourceHN, cfg, true)
	if err == nil {
		t.Fatalf("expected offline error when EnableNetworkFeeds is false")
	}
	if len(items) != 0 {
		t.Fatalf("expected empty items, got %d", len(items))
	}
}

func TestFeedManagerHNAndCache(t *testing.T) {
	var topCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/topstories.json":
			topCalls.Add(1)
			fmt.Fprint(w, `[101, 102, 103]`)
		case "/item/101.json":
			fmt.Fprint(w, `{"id":101,"title":"Go 1.27 Released","url":"https://go.dev/doc","by":"gopher","score":300,"descendants":90,"time":1700000100}`)
		case "/item/102.json":
			fmt.Fprint(w, `{"id":102,"title":"Deleted Story","deleted":true}`)
		case "/item/103.json":
			fmt.Fprint(w, `{"id":103,"title":"Ask HN: Best Break Tips?","text":"Drink <b>water</b> &amp; stretch.","by":"alice","score":88,"descendants":21,"time":1700000200}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	fm := NewFeedManager()
	fm.hnBaseURL = srv.URL
	cfg := DefaultConfig()
	cfg.EnableNetworkFeeds = true

	items, err := fm.Fetch(context.Background(), feedSourceHN, cfg, false)
	if err != nil {
		t.Fatalf("HN fetch failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 valid items (1 deleted skipped), got %d", len(items))
	}
	if items[0].Title != "Go 1.27 Released" || items[0].Summary != "go.dev" {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if !strings.Contains(items[1].URL, "news.ycombinator.com/item?id=103") {
		t.Fatalf("expected fallback HN URL, got %s", items[1].URL)
	}
	if items[1].Summary != "Drink water & stretch." {
		t.Fatalf("expected cleaned HTML summary, got %q", items[1].Summary)
	}

	// Second fetch should hit cache without calling server.
	_, err = fm.Fetch(context.Background(), feedSourceHN, cfg, false)
	if err != nil {
		t.Fatalf("cached fetch failed: %v", err)
	}
	if topCalls.Load() != 1 {
		t.Fatalf("expected 1 network call due to cache, got %d", topCalls.Load())
	}

	// Ticker wraps safely for negative & large steps.
	if got := fm.CurrentTicker(feedSourceHN, 0); got != "[HN] Go 1.27 Released" {
		t.Fatalf("unexpected ticker[0]: %q", got)
	}
	if got := fm.CurrentTicker(feedSourceHN, 3); got != "[HN] Ask HN: Best Break Tips?" {
		t.Fatalf("unexpected ticker[3]: %q", got)
	}
	if got := fm.CurrentTicker(feedSourceHN, -1); got != "[HN] Ask HN: Best Break Tips?" {
		t.Fatalf("unexpected ticker[-1]: %q", got)
	}

	cached, fetchedAt := fm.Cached(feedSourceHN)
	if len(cached) != 2 || fetchedAt.IsZero() {
		t.Fatalf("expected cached snapshot, got len=%d time=%v", len(cached), fetchedAt)
	}
}

func TestFeedManagerV2EX(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{
				"id": 999,
				"title": "今天下午吃什么？",
				"url": "https://www.v2ex.com/t/999",
				"content": "",
				"content_rendered": "<p>推荐一下附近的<strong>轻食</strong>。</p>",
				"replies": 42,
				"created": 1700000500,
				"node": {"title": "生活", "name": "life"},
				"member": {"username": "bob"}
			}
		]`)
	}))
	defer srv.Close()

	fm := NewFeedManager()
	fm.v2exHotURL = srv.URL
	cfg := DefaultConfig()
	cfg.EnableNetworkFeeds = true

	items, err := fm.Fetch(context.Background(), feedSourceV2EX, cfg, true)
	if err != nil {
		t.Fatalf("V2EX fetch failed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 V2EX item, got %d", len(items))
	}
	if items[0].Summary != "推荐一下附近的 轻食 。" && !strings.Contains(items[0].Summary, "轻食") {
		t.Fatalf("unexpected summary: %q", items[0].Summary)
	}
	if !strings.Contains(items[0].Meta, "生活") || !strings.Contains(items[0].Meta, "42 回复") {
		t.Fatalf("unexpected meta: %q", items[0].Meta)
	}
}

func TestFeedManagerCustomRSSAndAtom(t *testing.T) {
	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Test RSS</title>
    <item>
      <guid>r1</guid>
      <title>RSS Entry One</title>
      <link>https://example.com/rss/1</link>
      <description><![CDATA[<style>.x{color:red}</style><p>Hello <b>RSS</b> &amp; friends!</p>]]></description>
      <pubDate>Wed, 11 Mar 2026 10:00:00 GMT</pubDate>
      <author>editor</author>
    </item>
  </channel>
</rss>`

	atomXML := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Test Atom</title>
  <entry>
    <id>a1</id>
    <title>Atom Entry Newer</title>
    <link rel="alternate" href="https://example.com/atom/1"/>
    <summary type="html">&lt;div&gt;Fresh &lt;em&gt;Atom&lt;/em&gt; digest&lt;/div&gt;</summary>
    <published>2026-03-12T08:00:00Z</published>
    <author><name>alice</name></author>
  </entry>
</feed>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			fmt.Fprint(w, rssXML)
		case "/atom.xml":
			w.Header().Set("Content-Type", "application/atom+xml")
			fmt.Fprint(w, atomXML)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	fm := NewFeedManager()
	cfg := DefaultConfig()
	cfg.EnableNetworkFeeds = true
	cfg.CustomRssURLs = srv.URL + "/rss.xml,\n" + srv.URL + "/atom.xml"

	items, err := fm.Fetch(context.Background(), feedSourceCustom, cfg, true)
	if err != nil {
		t.Fatalf("custom feeds fetch failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 merged entries, got %d", len(items))
	}
	// Atom entry is newer so it should sort first.
	if items[0].Title != "Atom Entry Newer" {
		t.Fatalf("expected Atom entry first, got %q", items[0].Title)
	}
	if !strings.Contains(items[0].Summary, "Fresh Atom digest") {
		t.Fatalf("unexpected atom summary: %q", items[0].Summary)
	}
	if items[1].Title != "RSS Entry One" || strings.Contains(items[1].Summary, "color:red") {
		t.Fatalf("unexpected rss item: %+v", items[1])
	}
}
