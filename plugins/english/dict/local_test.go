package dict

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedLocalDictLookupAndPrefix(t *testing.T) {
	d := NewLocalDict()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Wait(ctx); err != nil {
		t.Fatalf("Wait embedded dict failed: %v", err)
	}
	if d.Count() < 50000 {
		t.Fatalf("expected >= 50000 embedded entries, got %d", d.Count())
	}

	res := d.Lookup("implement")
	if res.Exact == nil {
		t.Fatalf("expected exact match for 'implement'")
	}
	if res.Exact.Phonetic == "" {
		t.Fatalf("expected phonetic for 'implement'")
	}
	if res.Exact.Translation == "" {
		t.Fatalf("expected translation for 'implement'")
	}

	// Prefix completion should return relevant words quickly.
	start := time.Now()
	prefixes := d.PrefixSearch("implem", 5, false)
	elapsed := time.Since(start)
	if len(prefixes) == 0 {
		t.Fatalf("expected prefix matches for 'implem'")
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("prefix search too slow: %v", elapsed)
	}

	// Inflected form should resolve to base lemma.
	inflected := d.Lookup("implemented")
	if inflected.Exact == nil && inflected.Lemma == nil {
		t.Fatalf("expected exact or lemma match for 'implemented'")
	}
	if inflected.Lemma != nil && inflected.Lemma.Lower != "implement" {
		t.Fatalf("expected lemma 'implement', got %q", inflected.Lemma.Lower)
	}
}

func TestLocalDictRuleLemmatizationAndFormatting(t *testing.T) {
	tsv := strings.Join([]string{
		"apple\t'æpl\tn. 苹果\t\tZK GK CET4\ts:apples",
		"carry\t'kæri\tv. 携带；搬运\t\tZK GK CET4\tp:carried/d:carried/i:carrying/3:carries",
		"implement\t'implimənt\tn. 工具；器具\\nvt. 实施，执行\t\tCET4 CET6 IELTS\tp:implemented/d:implemented/i:implementing/3:implements",
		"run\trʌn\tv. 跑；运行\\nn. 奔跑\t\tZK GK\tp:ran/d:run/i:running/3:runs",
		"stop\tstɒp\tv. 停止\t\tZK\t",
	}, "\n")

	d, err := NewLocalDictFromReader(strings.NewReader(tsv), false)
	if err != nil {
		t.Fatalf("NewLocalDictFromReader: %v", err)
	}

	// Exchange-derived irregular lemma.
	if got := d.Lookup("ran"); got.Lemma == nil || got.Lemma.Word != "run" {
		t.Fatalf("expected 'ran' -> 'run', got %+v", got)
	}

	// Rule-based fallback (stopped -> stop via doubled consonant stripping).
	if got := d.Lookup("stopped"); got.Lemma == nil || got.Lemma.Word != "stop" {
		t.Fatalf("expected 'stopped' -> 'stop', got %+v", got)
	}

	// Prefix search excluding exact match.
	prefs := d.PrefixSearch("implement", 5, true)
	if len(prefs) != 0 {
		t.Fatalf("expected 0 non-exact matches for 'implement', got %d", len(prefs))
	}

	// POS parsing & compact summary.
	entry := d.Lookup("implement").Exact
	defs := ParseDefinitions(entry.Translation)
	if len(defs) != 2 || defs[0].POS != "n." || defs[1].POS != "vt." {
		t.Fatalf("unexpected definitions: %+v", defs)
	}
	summary := CompactSummary(entry.Translation, 30)
	if !strings.Contains(summary, "n. 工具") || !strings.Contains(summary, "vt. 实施") {
		t.Fatalf("unexpected summary: %q", summary)
	}

	ex := FormatExchange(entry.Exchange)
	if !strings.Contains(ex, "过去式 implemented") || !strings.Contains(ex, "现在分词 implementing") {
		t.Fatalf("unexpected exchange format: %q", ex)
	}

	kws := d.ExtractKeyWords("We implemented the apple strategy and stopped running.", 5)
	if len(kws) != 1 || kws[0].Lower != "implement" {
		t.Fatalf("expected ExtractKeyWords to pick CET6/IELTS 'implement', got %+v", kws)
	}
}
