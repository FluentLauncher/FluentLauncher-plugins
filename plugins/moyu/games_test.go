package main

import (
	"math/rand"
	"strings"
	"testing"
)

func TestGameManagerSelectionAndPersistence(t *testing.T) {
	dir := t.TempDir()
	gm := NewGameManager(dir)
	if gm.ActiveGame() != GameID2048 {
		t.Fatalf("expected default active game 2048, got %s", gm.ActiveGame())
	}
	gm.SelectGame(GameIDXiuxian)
	gm2 := NewGameManager(dir)
	if gm2.ActiveGame() != GameIDXiuxian {
		t.Fatalf("expected persisted active game xiuxian, got %s", gm2.ActiveGame())
	}
}

func TestGame2048MergeUndoReset(t *testing.T) {
	dir := t.TempDir()
	gm := NewGameManager(dir)
	gm.rng = rand.New(rand.NewSource(42))

	// Deterministic merge test on slideLineLeft
	row, gained, changed := slideLineLeft([4]int{2, 2, 2, 2})
	if row != ([4]int{4, 4, 0, 0}) || gained != 8 || !changed {
		t.Fatalf("unexpected slideLineLeft: row=%v gained=%d changed=%v", row, gained, changed)
	}
	row2, gained2, changed2 := slideLineLeft([4]int{4, 2, 2, 0})
	if row2 != ([4]int{4, 4, 0, 0}) || gained2 != 4 || !changed2 {
		t.Fatalf("unexpected slideLineLeft #2: row=%v gained=%d changed=%v", row2, gained2, changed2)
	}

	// Set up explicit board for move + undo + persistence
	gm.mu.Lock()
	gm.state.G2048.Board = [4][4]int{
		{2, 2, 0, 0},
		{4, 0, 4, 0},
		{0, 0, 0, 0},
		{0, 0, 0, 0},
	}
	gm.state.G2048.Score = 0
	gm.state.G2048.Best = 0
	gm.state.G2048.CanUndo = false
	gm.mu.Unlock()

	msg := gm.Move2048("left")
	if !strings.Contains(msg, "12") {
		t.Fatalf("expected score gain message containing 12, got %q", msg)
	}
	board, status, score, best := gm.Render2048(langZhHans)
	if score != 12 || best != 12 || status == "" {
		t.Fatalf("unexpected render stats: score=%d best=%d status=%q", score, best, status)
	}
	if !strings.Contains(board, "┌") || !strings.Contains(board, "8") {
		t.Fatalf("unexpected board:\n%s", board)
	}

	// Undo restores previous board and score
	gm.Move2048("undo")
	_, _, scoreAfterUndo, bestAfterUndo := gm.Render2048(langZhHans)
	if scoreAfterUndo != 0 || bestAfterUndo != 12 {
		t.Fatalf("expected undo score=0 best=12, got score=%d best=%d", scoreAfterUndo, bestAfterUndo)
	}

	// Reset keeps best score
	gm.Move2048("reset")
	_, _, resetScore, resetBest := gm.Render2048(langZhHans)
	if resetScore != 0 || resetBest != 12 {
		t.Fatalf("expected reset score=0 best=12, got score=%d best=%d", resetScore, resetBest)
	}
}

func TestGameXiuxianProgression(t *testing.T) {
	dir := t.TempDir()
	gm := NewGameManager(dir)
	gm.rng = rand.New(rand.NewSource(1)) // deterministic rolls

	msg := gm.XiuxianAction("meditate", 150) // +10 slacking bonus
	if !strings.Contains(msg, "灵气") {
		t.Fatalf("unexpected meditate msg: %s", msg)
	}
	_, _, realm, qi, nextQi := gm.RenderXiuxian(langZhHans)
	if realm != "炼气期" || qi <= 10 || nextQi != 100 {
		t.Fatalf("unexpected xiuxian state: realm=%s qi=%d next=%d", realm, qi, nextQi)
	}

	// Passing the same slackingSec should not double-count bonus.
	prevQi := qi
	gm.XiuxianAction("meditate", 150)
	_, _, _, qi2, _ := gm.RenderXiuxian(langZhHans)
	if qi2-prevQi > 40 {
		t.Fatalf("expected no double-counted slacking bonus, delta=%d", qi2-prevQi)
	}

	// Force sufficient qi & guaranteed breakthrough (fails=3 -> 100%).
	gm.mu.Lock()
	gm.state.Xiuxian.Qi = 200
	gm.state.Xiuxian.BreakthroughFails = 3
	gm.mu.Unlock()
	bt := gm.XiuxianAction("breakthrough", 150)
	if !strings.Contains(bt, "筑基期") {
		t.Fatalf("expected breakthrough to 筑基期, got %q", bt)
	}

	exp := gm.XiuxianAction("explore", 150)
	if !strings.Contains(exp, "灵气") {
		t.Fatalf("unexpected explore message: %q", exp)
	}

	summary, logs, realmAfter, _, _ := gm.RenderXiuxian(langEn)
	if realmAfter != "Foundation" || !strings.Contains(summary, "Foundation") || logs == "" {
		t.Fatalf("unexpected english xiuxian render: realm=%s summary=%q logs=%q", realmAfter, summary, logs)
	}

	gm.XiuxianAction("reset", 0)
	_, _, rReset, qiReset, _ := gm.RenderXiuxian(langZhHans)
	if rReset != "炼气期" || qiReset != 0 {
		t.Fatalf("expected reset to 炼气期 qi=0, got %s %d", rReset, qiReset)
	}
}

func TestGameWordleDictionaryAndEvaluation(t *testing.T) {
	if len(wordleWords) < 120 {
		t.Fatalf("expected at least 120 wordle words, got %d", len(wordleWords))
	}
	seen := make(map[string]bool, len(wordleWords))
	for _, w := range wordleWords {
		if !isFiveASCIIAlpha(w) {
			t.Fatalf("invalid wordle word in dictionary: %q", w)
		}
		if seen[w] {
			t.Fatalf("duplicate wordle word: %q", w)
		}
		seen[w] = true
	}

	// Duplicate letter handling: target "APPLE", guess "PAPAL" -> Y Y G B Y
	if got := evaluateWordleGuess("PAPAL", "APPLE"); got != "YYGBY" {
		t.Fatalf("unexpected duplicate eval: got %s want YYGBY", got)
	}
	if got := evaluateWordleGuess("CRANE", "CRANE"); got != "GGGGG" {
		t.Fatalf("unexpected exact eval: %s", got)
	}

	dir := t.TempDir()
	gm := NewGameManager(dir)
	gm.mu.Lock()
	gm.state.Wordle = wordleState{Target: "CLOUD"}
	gm.mu.Unlock()

	// Invalid input does not consume attempt.
	bad := gm.GuessWordle("ab1")
	if !strings.Contains(bad, "5") {
		t.Fatalf("expected invalid input prompt, got %q", bad)
	}
	_, _, attempts, maxAtt, done := gm.RenderWordle(langZhHans)
	if attempts != 0 || maxAtt != 6 || done {
		t.Fatalf("invalid guess should not consume attempt: attempts=%d done=%v", attempts, done)
	}

	// Case-insensitive guess
	miss := gm.GuessWordle("crane")
	if !strings.Contains(miss, "CRANE") || !strings.Contains(miss, "🟩") {
		t.Fatalf("unexpected miss feedback: %q", miss)
	}
	win := gm.GuessWordle("cloud")
	if !strings.Contains(win, "猜对") {
		t.Fatalf("expected win message, got %q", win)
	}
	board, status, attempts, _, done := gm.RenderWordle(langEn)
	if !done || attempts != 2 || !strings.Contains(status, "CLOUD") || !strings.Contains(board, "🟩🟩🟩🟩🟩") {
		t.Fatalf("unexpected final wordle render: done=%v attempts=%d status=%q board=\n%s", done, attempts, status, board)
	}

	gm.ResetWordle()
	_, _, attReset, _, doneReset := gm.RenderWordle(langZhHans)
	if attReset != 0 || doneReset {
		t.Fatalf("expected reset wordle state, got att=%d done=%v", attReset, doneReset)
	}
}
