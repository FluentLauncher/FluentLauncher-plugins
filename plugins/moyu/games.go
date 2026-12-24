package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	GameID2048    = "2048"
	GameIDXiuxian = "xiuxian"
	GameIDWordle  = "wordle"

	gamesFileName     = "games.json"
	wordleMaxAttempts = 6
	xiuxianMaxLogs    = 10
)

type game2048State struct {
	Board     [4][4]int `json:"board"`
	Score     int       `json:"score"`
	Best      int       `json:"best"`
	PrevBoard [4][4]int `json:"prevBoard"`
	PrevScore int       `json:"prevScore"`
	CanUndo   bool      `json:"canUndo"`
	Won       bool      `json:"won"`
	Over      bool      `json:"over"`
}

type xiuxianRealm struct {
	name   localizedText
	nextQi int
}

var xiuxianRealms = []xiuxianRealm{
	{name: localizedText{"炼气期", "煉氣期", "Qi Refining"}, nextQi: 100},
	{name: localizedText{"筑基期", "築基期", "Foundation"}, nextQi: 260},
	{name: localizedText{"金丹期", "金丹期", "Golden Core"}, nextQi: 560},
	{name: localizedText{"元婴期", "元嬰期", "Nascent Soul"}, nextQi: 1100},
	{name: localizedText{"化神期", "化神期", "Soul Formation"}, nextQi: 2000},
	{name: localizedText{"渡劫期", "渡劫期", "Tribulation"}, nextQi: 3500},
	{name: localizedText{"大乘期", "大乘期", "Mahayana"}, nextQi: 6000},
	{name: localizedText{"摸鱼仙尊", "摸魚仙尊", "Slacking Immortal"}, nextQi: 0},
}

type xiuxianEvent struct {
	desc  localizedText
	delta int
}

var xiuxianEvents = []xiuxianEvent{
	{desc: localizedText{"茶水间悟道：温水入喉，灵感涌现", "茶水間悟道：溫水入喉，靈感湧現", "Pantry enlightenment: warm water sparked fresh clarity"}, delta: 38},
	{desc: localizedText{"老板路过，默念隐匿心法，化险为夷", "老闆路過，默念隱匿心法，化險為夷", "Boss walked past; stealth aura held steady"}, delta: 25},
	{desc: localizedText{"PR 一次通过，天道赐下灵气甘霖", "PR 一次通過，天道賜下靈氣甘霖", "PR merged on the first try; heavens granted spirit rain"}, delta: 45},
	{desc: localizedText{"午休小憩误入秘境，得前辈残卷", "午休小憩誤入秘境，得前輩殘卷", "Power nap led to a hidden realm scroll"}, delta: 52},
	{desc: localizedText{"发现抽屉隐藏小饼干，丹药效用大增", "發現抽屜隱藏小餅乾，丹藥效用大增", "Found emergency desk cookies; energy restored"}, delta: 30},
	{desc: localizedText{"需求临时变更，遭遇心魔试炼，稳住道心", "需求臨時變更，遭遇心魔試煉，穩住道心", "Last-minute spec change! Inner demon trial cost a bit of qi"}, delta: -12},
	{desc: localizedText{"测试环境突然绿灯一片，心旷神怡", "測試環境突然綠燈一片，心曠神怡", "All CI checks turned green unexpectedly"}, delta: 40},
	{desc: localizedText{"戴上降噪耳机，结成隔音护体阵", "戴上降噪耳機，結成隔音護體陣", "Noise-canceling headphones formed a tranquility barrier"}, delta: 28},
	{desc: localizedText{"误点十条群消息，灵气略有散逸", "誤點十條群訊息，靈氣略有散逸", "Got sucked into a noisy chat thread; slight qi leak"}, delta: -10},
	{desc: localizedText{"编译三分钟趁机伸懒腰，打通任督二脉", "編譯三分鐘趁機伸懶腰，打通任督二脈", "Long build time enabled a legendary shoulder stretch"}, delta: 34},
	{desc: localizedText{"重构删掉三百行祖传代码，道体澄明", "重構刪掉三百行祖傳代碼，道體澄明", "Deleted 300 lines of legacy code; pure enlightenment"}, delta: 60},
	{desc: localizedText{"傍晚窗边晚霞如锦，心境大涨", "傍晚窗邊晚霞如錦，心境大漲", "Caught a golden sunset by the office window"}, delta: 32},
	{desc: localizedText{"帮同事解开一个诡异 Bug，功德 +1", "幫同事解開一個詭異 Bug，功德 +1", "Helped a teammate solve a tricky bug; karma +1"}, delta: 42},
	{desc: localizedText{"电梯刚好打开，今日气运极佳", "電梯剛好打開，今日氣運極佳", "Elevator doors opened right as you arrived"}, delta: 22},
	{desc: localizedText{"喝到第一口不烫嘴的咖啡，灵台清明", "喝到第一口不燙嘴的咖啡，靈台清明", "First sip of coffee was the exact right temperature"}, delta: 26},
	{desc: localizedText{"会议提前二十分钟散会，喜提秘宝时间", "會議提前二十分鐘散會，喜提秘寶時間", "Meeting ended 20 minutes early! Bonus time gained"}, delta: 55},
}

type xiuxianState struct {
	RealmIdx          int      `json:"realmIdx"`
	Qi                int      `json:"qi"`
	TotalQi           int      `json:"totalQi"`
	BreakthroughFails int      `json:"breakthroughFails"`
	LastSlackingSec   int      `json:"lastSlackingSec"`
	MeditateCount     int      `json:"meditateCount"`
	ExploreCount      int      `json:"exploreCount"`
	Logs              []string `json:"logs"`
}

type wordleGuess struct {
	Word  string `json:"word"`
	Marks string `json:"marks"` // 'G', 'Y', 'B'
}

type wordleState struct {
	Target  string        `json:"target"`
	Guesses []wordleGuess `json:"guesses"`
	Won     bool          `json:"won"`
	Done    bool          `json:"done"`
}

type persistedGames struct {
	ActiveGame string        `json:"activeGame"`
	G2048      game2048State `json:"g2048"`
	Xiuxian    xiuxianState  `json:"xiuxian"`
	Wordle     wordleState   `json:"wordle"`
}

// 160+ common uppercase 5-letter English words for Wordle.
var wordleWords = []string{
	"ABOUT", "ABOVE", "ACTOR", "ACUTE", "ADMIT", "ADOPT", "ADULT", "AFTER", "AGAIN", "AGENT",
	"AGREE", "AHEAD", "ALARM", "ALBUM", "ALERT", "ALIEN", "ALIGN", "ALIKE", "ALIVE", "ALLOW",
	"ALONE", "ALONG", "ALTER", "AMBER", "AMONG", "ANGEL", "ANGER", "ANGLE", "ANGRY", "APART",
	"APPLE", "APPLY", "ARENA", "ARGUE", "ARISE", "ARRAY", "ASIDE", "ASSET", "AUDIO", "AUDIT",
	"AVOID", "AWAKE", "AWARD", "AWARE", "BADGE", "BASIC", "BEACH", "BEARD", "BEAST", "BEGIN",
	"BENCH", "BIRTH", "BLACK", "BLADE", "BLAME", "BLANK", "BLAST", "BLEND", "BLESS", "BLIND",
	"BLOCK", "BLOOD", "BOARD", "BOOST", "BRAIN", "BRAND", "BRAVE", "BREAD", "BREAK", "BRICK",
	"BRIEF", "BRING", "BROAD", "BROWN", "BRUSH", "BUILD", "BUNCH", "BURST", "BUYER", "CABIN",
	"CABLE", "CAMEL", "CANDY", "CARGO", "CARRY", "CATCH", "CAUSE", "CHAIN", "CHAIR", "CHALK",
	"CHARM", "CHART", "CHASE", "CHEAP", "CHECK", "CHESS", "CHEST", "CHIEF", "CHILD", "CHINA",
	"CHOSE", "CIVIL", "CLAIM", "CLASS", "CLEAN", "CLEAR", "CLERK", "CLICK", "CLIMB", "CLOCK",
	"CLOSE", "CLOUD", "COACH", "COAST", "COLOR", "COUNT", "COURT", "COVER", "CRAFT", "CRANE",
	"CRASH", "CRAZY", "CREAM", "CRIME", "CROSS", "CROWD", "CROWN", "CURVE", "CYCLE", "DAILY",
	"DANCE", "DATED", "DEALT", "DEBUG", "DELAY", "DEPTH", "DIARY", "DIGIT", "DOUBT", "DRAFT",
	"DRAIN", "DRAMA", "DREAM", "DRESS", "DRINK", "DRIVE", "EAGER", "EARLY", "EARTH", "EMPTY",
	"ENEMY", "ENJOY", "ENTER", "ENTRY", "EQUAL", "ERROR", "EVENT", "EXACT", "EXTRA", "FAITH",
	"FALSE", "FAULT", "FIBER", "FIELD", "FINAL", "FLAME", "FLASH", "FLEET", "FLOAT", "FLOOR",
	"FOCUS", "FORCE", "FRAME", "FRESH", "FRONT", "FRUIT", "FUNNY", "GHOST", "GIANT", "GLASS",
	"GLOBE", "GRACE", "GRADE", "GRAIN", "GRAND", "GRANT", "GRAPE", "GRAPH", "GRASP", "GRASS",
	"GREAT", "GREEN", "GROUP", "GUARD", "GUESS", "GUIDE", "HABIT", "HAPPY", "HEART", "HEAVY",
	"HONEY", "HORSE", "HOTEL", "HOUSE", "HUMAN", "HUMOR", "IDEAL", "IMAGE", "INDEX", "INNER",
	"INPUT", "ISSUE", "JOINT", "JUDGE", "JUICE", "LABEL", "LARGE", "LASER", "LATER", "LAUGH",
	"LAYER", "LEARN", "LEAST", "LEAVE", "LEGAL", "LEMON", "LEVEL", "LIGHT", "LIMIT", "LOCAL",
	"LOGIC", "LUCKY", "LUNCH", "MAGIC", "MAJOR", "MAKER", "MARCH", "MATCH", "MAYBE", "MEDIA",
	"METAL", "METER", "MIGHT", "MINOR", "MODEL", "MONEY", "MONTH", "MORAL", "MOTOR", "MOUNT",
	"MOUSE", "MOUTH", "MOVIE", "MUSIC", "NERVE", "NEVER", "NIGHT", "NOBLE", "NOISE", "NORTH",
	"NOVEL", "NURSE", "OCEAN", "OFFER", "OFTEN", "OLIVE", "ORDER", "OTHER", "OWNER", "PAINT",
	"PANEL", "PAPER", "PARTY", "PAUSE", "PEACE", "PHASE", "PHONE", "PHOTO", "PIANO", "PIECE",
	"PILOT", "PITCH", "PLACE", "PLAIN", "PLANE", "PLANT", "PLATE", "POINT", "POWER", "PRESS",
	"PRICE", "PRIDE", "PRIME", "PRINT", "PRIOR", "PRIZE", "PROOF", "PROUD", "QUIET", "QUICK",
	"RADIO", "RAISE", "RANGE", "RAPID", "RATIO", "REACH", "READY", "REALM", "RELAX", "REPLY",
	"RIGHT", "RIVER", "ROBOT", "ROUTE", "ROYAL", "SCALE", "SCENE", "SCOPE", "SCORE", "SENSE",
	"SERVE", "SHADE", "SHAPE", "SHARE", "SHARP", "SHEET", "SHELF", "SHELL", "SHIFT", "SHINE",
	"SHIRT", "SHORT", "SIGHT", "SKILL", "SLEEP", "SLICE", "SLIDE", "SMART", "SMILE", "SMOKE",
	"SOLID", "SOLVE", "SOUND", "SOUTH", "SPACE", "SPARE", "SPEAK", "SPEED", "SPEND", "SPORT",
	"STACK", "STAGE", "STAND", "START", "STATE", "STEAM", "STEEL", "STICK", "STILL", "STONE",
	"STORE", "STORM", "STORY", "STUDY", "STYLE", "SUGAR", "SUPER", "SWEET", "TABLE", "TASTE",
	"TEACH", "THANK", "THEME", "THICK", "THINK", "THROW", "TIGER", "TITLE", "TODAY", "TOPIC",
	"TOTAL", "TOUCH", "TOWER", "TRACE", "TRACK", "TRADE", "TRAIN", "TREND", "TRIAL", "TRUST",
	"TRUTH", "TWICE", "UNCLE", "UNION", "UNITY", "UPPER", "URBAN", "USAGE", "VALUE", "VIDEO",
	"VISIT", "VITAL", "VOICE", "WATCH", "WATER", "WHEEL", "WHERE", "WHITE", "WHOLE", "WORLD",
	"WORRY", "WORTH", "WRITE", "WRONG", "YOUTH",
}

// GameManager manages 2048, Xiuxian (idle cultivation), and Wordle with JSON persistence.
type GameManager struct {
	mu      sync.Mutex
	dataDir string
	rng     *rand.Rand
	state   persistedGames
}

// NewGameManager initializes the mini-game manager and loads saved state from <dataDir>/games.json.
func NewGameManager(dataDir string) *GameManager {
	m := &GameManager{
		dataDir: strings.TrimSpace(dataDir),
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	m.loadLocked()
	return m
}

// SetDataDir switches the persistence directory and reloads saved game progress.
func (m *GameManager) SetDataDir(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir = strings.TrimSpace(dir)
	if dir == m.dataDir {
		return
	}
	m.dataDir = dir
	m.loadLocked()
}

// ActiveGame returns the currently selected mini-game ID.
func (m *GameManager) ActiveGame() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.ActiveGame
}

// SelectGame selects the active mini-game ("2048", "xiuxian", or "wordle").
func (m *GameManager) SelectGame(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch strings.ToLower(strings.TrimSpace(id)) {
	case GameID2048:
		m.state.ActiveGame = GameID2048
	case GameIDXiuxian:
		m.state.ActiveGame = GameIDXiuxian
	case GameIDWordle:
		m.state.ActiveGame = GameIDWordle
	default:
		return
	}
	m.saveLocked()
}

func (m *GameManager) gamesPathLocked() string {
	if m.dataDir == "" {
		return ""
	}
	return filepath.Join(m.dataDir, gamesFileName)
}

func (m *GameManager) loadLocked() {
	m.state = persistedGames{ActiveGame: GameID2048}
	if p := m.gamesPathLocked(); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var loaded persistedGames
			if json.Unmarshal(raw, &loaded) == nil {
				m.state = loaded
			}
		}
	}
	m.ensureDefaultsLocked()
}

func (m *GameManager) ensureDefaultsLocked() {
	switch m.state.ActiveGame {
	case GameID2048, GameIDXiuxian, GameIDWordle:
	default:
		m.state.ActiveGame = GameID2048
	}
	if isBoardEmpty(m.state.G2048.Board) {
		m.reset2048Locked(true)
	}
	if m.state.Xiuxian.RealmIdx < 0 || m.state.Xiuxian.RealmIdx >= len(xiuxianRealms) {
		m.state.Xiuxian.RealmIdx = 0
	}
	if m.state.Xiuxian.Qi < 0 {
		m.state.Xiuxian.Qi = 0
	}
	if len(m.state.Xiuxian.Logs) == 0 {
		m.state.Xiuxian.Logs = []string{"踏入职场仙途，从炼气期开始静心摸鱼修仙。"}
	}
	if !isValidWordleTarget(m.state.Wordle.Target) {
		m.resetWordleLocked()
	}
}

func (m *GameManager) saveLocked() {
	p := m.gamesPathLocked()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

// ---------- 2048 ----------

// Move2048 performs a 2048 action: "up", "down", "left", "right", "undo", or "reset".
func (m *GameManager) Move2048(dir string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	g := &m.state.G2048
	switch strings.ToLower(strings.TrimSpace(dir)) {
	case "reset", "new", "restart":
		m.reset2048Locked(true)
		m.saveLocked()
		return "已开启新一局 2048"
	case "undo":
		if !g.CanUndo {
			return "当前无法撤回"
		}
		g.Board = g.PrevBoard
		g.Score = g.PrevScore
		g.CanUndo = false
		g.Over = !canMove2048(g.Board)
		g.Won = hasTileAtLeast(g.Board, 2048)
		m.saveLocked()
		return "已撤回上一步"
	case "left", "a":
		return m.applyMove2048Locked(moveLeft)
	case "right", "d":
		return m.applyMove2048Locked(moveRight)
	case "up", "w":
		return m.applyMove2048Locked(moveUp)
	case "down", "s":
		return m.applyMove2048Locked(moveDown)
	default:
		return "无效指令（支持 up/down/left/right/undo/reset）"
	}
}

func (m *GameManager) applyMove2048Locked(moveFn func([4][4]int) ([4][4]int, int, bool)) string {
	g := &m.state.G2048
	next, gained, changed := moveFn(g.Board)
	if !changed {
		if !canMove2048(g.Board) {
			g.Over = true
			m.saveLocked()
			return "无路可走，游戏结束"
		}
		return "该方向无法移动"
	}
	g.PrevBoard = g.Board
	g.PrevScore = g.Score
	g.CanUndo = true

	g.Board = next
	g.Score += gained
	if g.Score > g.Best {
		g.Best = g.Score
	}
	m.spawnTile2048Locked(&g.Board)
	if hasTileAtLeast(g.Board, 2048) {
		g.Won = true
	}
	g.Over = !canMove2048(g.Board)
	m.saveLocked()

	if g.Over {
		return fmt.Sprintf("游戏结束，最终得分 %d", g.Score)
	}
	if gained > 0 {
		return fmt.Sprintf("合并 +%d，当前 %d 分", gained, g.Score)
	}
	return "已移动"
}

func (m *GameManager) reset2048Locked(keepBest bool) {
	best := 0
	if keepBest {
		best = m.state.G2048.Best
	}
	var b [4][4]int
	m.spawnTile2048Locked(&b)
	m.spawnTile2048Locked(&b)
	m.state.G2048 = game2048State{
		Board: b,
		Best:  best,
	}
}

func (m *GameManager) spawnTile2048Locked(b *[4][4]int) bool {
	type pos struct{ r, c int }
	empties := make([]pos, 0, 16)
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			if b[r][c] == 0 {
				empties = append(empties, pos{r, c})
			}
		}
	}
	if len(empties) == 0 {
		return false
	}
	p := empties[m.rng.Intn(len(empties))]
	val := 2
	if m.rng.Intn(10) == 0 {
		val = 4
	}
	b[p.r][p.c] = val
	return true
}

// Render2048 returns a monospace grid, localized status line, current score, and best score.
func (m *GameManager) Render2048(lang langCode) (board string, status string, score int, best int) {
	m.mu.Lock()
	g := m.state.G2048
	m.mu.Unlock()

	var sb strings.Builder
	sb.WriteString("┌──────┬──────┬──────┬──────┐\n")
	for r := 0; r < 4; r++ {
		sb.WriteString("│")
		for c := 0; c < 4; c++ {
			v := g.Board[r][c]
			if v == 0 {
				sb.WriteString("      │")
			} else {
				sb.WriteString(fmt.Sprintf("%5d │", v))
			}
		}
		sb.WriteString("\n")
		if r < 3 {
			sb.WriteString("├──────┼──────┼──────┼──────┤\n")
		}
	}
	sb.WriteString("└──────┴──────┴──────┴──────┘")

	switch {
	case g.Over:
		status = tr(lang, "无路可走，点击重置再战一局", "無路可走，點擊重置再戰一局", "Game over — reset to play again")
	case g.Won:
		status = tr(lang, "已达成 2048！可继续挑战更高分", "已達成 2048！可繼續挑戰更高分", "You hit 2048! Keep going for a higher score")
	default:
		status = tr(lang, "进行中 · 合并相同数字冲击 2048", "進行中 · 合併相同數字衝擊 2048", "Playing · merge matching tiles toward 2048")
	}
	return sb.String(), status, g.Score, g.Best
}

func slideLineLeft(line [4]int) ([4]int, int, bool) {
	var compact [4]int
	idx := 0
	for _, v := range line {
		if v != 0 {
			compact[idx] = v
			idx++
		}
	}
	var out [4]int
	outIdx := 0
	score := 0
	for i := 0; i < idx; i++ {
		if i+1 < idx && compact[i] == compact[i+1] {
			merged := compact[i] * 2
			out[outIdx] = merged
			score += merged
			i++
		} else {
			out[outIdx] = compact[i]
		}
		outIdx++
	}
	return out, score, out != line
}

func moveLeft(b [4][4]int) ([4][4]int, int, bool) {
	var out [4][4]int
	total := 0
	changed := false
	for r := 0; r < 4; r++ {
		row, s, ch := slideLineLeft(b[r])
		out[r] = row
		total += s
		if ch {
			changed = true
		}
	}
	return out, total, changed
}

func moveRight(b [4][4]int) ([4][4]int, int, bool) {
	var out [4][4]int
	total := 0
	changed := false
	for r := 0; r < 4; r++ {
		rev := [4]int{b[r][3], b[r][2], b[r][1], b[r][0]}
		row, s, ch := slideLineLeft(rev)
		out[r] = [4]int{row[3], row[2], row[1], row[0]}
		total += s
		if ch {
			changed = true
		}
	}
	return out, total, changed
}

func moveUp(b [4][4]int) ([4][4]int, int, bool) {
	var out [4][4]int
	total := 0
	changed := false
	for c := 0; c < 4; c++ {
		col := [4]int{b[0][c], b[1][c], b[2][c], b[3][c]}
		res, s, ch := slideLineLeft(col)
		for r := 0; r < 4; r++ {
			out[r][c] = res[r]
		}
		total += s
		if ch {
			changed = true
		}
	}
	return out, total, changed
}

func moveDown(b [4][4]int) ([4][4]int, int, bool) {
	var out [4][4]int
	total := 0
	changed := false
	for c := 0; c < 4; c++ {
		col := [4]int{b[3][c], b[2][c], b[1][c], b[0][c]}
		res, s, ch := slideLineLeft(col)
		for r := 0; r < 4; r++ {
			out[3-r][c] = res[r]
		}
		total += s
		if ch {
			changed = true
		}
	}
	return out, total, changed
}

func isBoardEmpty(b [4][4]int) bool {
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			if b[r][c] != 0 {
				return false
			}
		}
	}
	return true
}

func hasTileAtLeast(b [4][4]int, target int) bool {
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			if b[r][c] >= target {
				return true
			}
		}
	}
	return false
}

func canMove2048(b [4][4]int) bool {
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			v := b[r][c]
			if v == 0 {
				return true
			}
			if r+1 < 4 && b[r+1][c] == v {
				return true
			}
			if c+1 < 4 && b[r][c+1] == v {
				return true
			}
		}
	}
	return false
}

// ---------- Xiuxian (摸鱼修仙) ----------

// XiuxianAction performs a cultivation action: "meditate", "breakthrough", "explore", or "reset".
func (m *GameManager) XiuxianAction(action string, slackingSec int) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	x := &m.state.Xiuxian
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "reset":
		m.state.Xiuxian = xiuxianState{
			RealmIdx: 0,
			Logs:     []string{"散尽旧修为，重归炼气期再战仙途。"},
		}
		m.saveLocked()
		return "已重修，回到炼气期"

	case "meditate":
		gain := 18 + m.rng.Intn(18) + x.RealmIdx*6
		slackBonus := 0
		if slackingSec > x.LastSlackingSec {
			delta := slackingSec - x.LastSlackingSec
			slackBonus = delta / 15
			if slackBonus > 120 {
				slackBonus = 120
			}
			x.LastSlackingSec = slackingSec
		} else if slackingSec < x.LastSlackingSec {
			x.LastSlackingSec = slackingSec
		}
		totalGain := gain + slackBonus
		x.Qi += totalGain
		x.TotalQi += totalGain
		x.MeditateCount++
		msg := fmt.Sprintf("闭目打坐，灵气 +%d", gain)
		if slackBonus > 0 {
			msg = fmt.Sprintf("闭目打坐，灵气 +%d（含带薪摸鱼加成 +%d）", totalGain, slackBonus)
		}
		x.appendLog(msg)
		m.saveLocked()
		return msg

	case "breakthrough":
		if x.RealmIdx >= len(xiuxianRealms)-1 {
			msg := "已登临摸鱼仙尊之位，无需再渡劫！"
			x.appendLog(msg)
			m.saveLocked()
			return msg
		}
		need := xiuxianRealms[x.RealmIdx].nextQi
		if x.Qi < need {
			return fmt.Sprintf("灵气不足（当前 %d / %d）", x.Qi, need)
		}
		chance := 72 + x.BreakthroughFails*10
		if chance > 100 {
			chance = 100
		}
		roll := m.rng.Intn(100)
		if roll < chance {
			x.Qi -= need
			x.RealmIdx++
			x.BreakthroughFails = 0
			realmName := xiuxianRealms[x.RealmIdx].name.zhHans
			msg := fmt.Sprintf("雷劫散尽，成功突破至「%s」！", realmName)
			x.appendLog(msg)
			m.saveLocked()
			return msg
		}
		loss := need * 15 / 100
		if loss > x.Qi {
			loss = x.Qi
		}
		x.Qi -= loss
		x.BreakthroughFails++
		msg := fmt.Sprintf("渡劫稍有偏差，损耗灵气 %d（下次突破率 +10%%）", loss)
		x.appendLog(msg)
		m.saveLocked()
		return msg

	case "explore":
		ev := xiuxianEvents[m.rng.Intn(len(xiuxianEvents))]
		x.ExploreCount++
		if ev.delta >= 0 {
			x.Qi += ev.delta
			x.TotalQi += ev.delta
		} else {
			x.Qi += ev.delta
			if x.Qi < 0 {
				x.Qi = 0
			}
		}
		sign := "+"
		if ev.delta < 0 {
			sign = ""
		}
		msg := fmt.Sprintf("%s（灵气 %s%d）", ev.desc.zhHans, sign, ev.delta)
		x.appendLog(msg)
		m.saveLocked()
		return msg

	default:
		return "未知修仙指令（支持 meditate/breakthrough/explore/reset）"
	}
}

func (x *xiuxianState) appendLog(entry string) {
	x.Logs = append([]string{entry}, x.Logs...)
	if len(x.Logs) > xiuxianMaxLogs {
		x.Logs = x.Logs[:xiuxianMaxLogs]
	}
}

// RenderXiuxian returns localized cultivation summary, recent log text, realm name, current qi, and next threshold.
func (m *GameManager) RenderXiuxian(lang langCode) (summary string, logText string, realm string, qi int, nextQi int) {
	m.mu.Lock()
	x := m.state.Xiuxian
	logs := make([]string, len(x.Logs))
	copy(logs, x.Logs)
	m.mu.Unlock()

	r := xiuxianRealms[x.RealmIdx]
	realm = r.name.get(lang)
	qi = x.Qi
	nextQi = r.nextQi

	var bar string
	if nextQi <= 0 {
		bar = "██████████ MAX"
	} else {
		ratio := clampFloat(float64(qi)/float64(nextQi), 0, 1)
		filled := int(ratio * 10)
		bar = strings.Repeat("█", filled) + strings.Repeat("░", 10-filled)
	}

	if nextQi <= 0 {
		summary = fmt.Sprintf(tr(lang, "%s · 灵气 %d [%s]\n打坐 %d 次 · 历练 %d 次 · 累计灵气 %d",
			"%s · 靈氣 %d [%s]\n打坐 %d 次 · 歷練 %d 次 · 累計靈氣 %d",
			"%s · Qi %d [%s]\nMeditate %d · Explore %d · Total %d"),
			realm, qi, bar, x.MeditateCount, x.ExploreCount, x.TotalQi)
	} else {
		hint := ""
		if qi >= nextQi {
			hint = tr(lang, " · 可突破！", " · 可突破！", " · Ready!")
		}
		summary = fmt.Sprintf(tr(lang, "%s · 灵气 %d/%d [%s]%s\n打坐 %d 次 · 历练 %d 次 · 累计灵气 %d",
			"%s · 靈氣 %d/%d [%s]%s\n打坐 %d 次 · 歷練 %d 次 · 累計靈氣 %d",
			"%s · Qi %d/%d [%s]%s\nMeditate %d · Explore %d · Total %d"),
			realm, qi, nextQi, bar, hint, x.MeditateCount, x.ExploreCount, x.TotalQi)
	}
	logText = strings.Join(logs, "\n")
	return summary, logText, realm, qi, nextQi
}

// ---------- Wordle ----------

// GuessWordle submits a 5-letter English guess (case-insensitive) and returns feedback text.
func (m *GameManager) GuessWordle(word string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	w := &m.state.Wordle
	if !isValidWordleTarget(w.Target) {
		m.resetWordleLocked()
	}
	if w.Done {
		return "本局已结束，请点击重置开启新单词"
	}

	guess := strings.ToUpper(strings.TrimSpace(word))
	if !isFiveASCIIAlpha(guess) {
		return "请输入恰好 5 个英文字母"
	}

	marks := evaluateWordleGuess(guess, w.Target)
	w.Guesses = append(w.Guesses, wordleGuess{
		Word:  guess,
		Marks: marks,
	})
	if guess == w.Target {
		w.Won = true
		w.Done = true
		m.saveLocked()
		return fmt.Sprintf("猜对啦！答案就是 %s（共 %d/%d 次）", w.Target, len(w.Guesses), wordleMaxAttempts)
	}
	if len(w.Guesses) >= wordleMaxAttempts {
		w.Done = true
		m.saveLocked()
		return fmt.Sprintf("次数已用完，正确答案是 %s", w.Target)
	}
	m.saveLocked()
	return fmt.Sprintf("%s %s（第 %d/%d 次）", marksToEmoji(marks), guess, len(w.Guesses), wordleMaxAttempts)
}

// ResetWordle picks a fresh 5-letter target word and clears guesses.
func (m *GameManager) ResetWordle() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetWordleLocked()
	m.saveLocked()
}

func (m *GameManager) resetWordleLocked() {
	prev := m.state.Wordle.Target
	target := wordleWords[m.rng.Intn(len(wordleWords))]
	if len(wordleWords) > 1 && target == prev {
		target = wordleWords[(m.rng.Intn(len(wordleWords)-1)+1)%len(wordleWords)]
	}
	m.state.Wordle = wordleState{Target: target}
}

// RenderWordle returns the emoji grid, localized status, attempts used, max attempts, and done flag.
func (m *GameManager) RenderWordle(lang langCode) (board string, status string, attempts int, maxAttempts int, done bool) {
	m.mu.Lock()
	w := m.state.Wordle
	guesses := make([]wordleGuess, len(w.Guesses))
	copy(guesses, w.Guesses)
	m.mu.Unlock()

	var sb strings.Builder
	for i := 0; i < wordleMaxAttempts; i++ {
		if i > 0 {
			sb.WriteString("\n")
		}
		if i < len(guesses) {
			g := guesses[i]
			sb.WriteString(marksToEmoji(g.Marks))
			sb.WriteString("  ")
			sb.WriteString(g.Word)
		} else {
			sb.WriteString("⬜⬜⬜⬜⬜  _ _ _ _ _")
		}
	}

	attempts = len(guesses)
	maxAttempts = wordleMaxAttempts
	done = w.Done
	switch {
	case w.Won:
		status = fmt.Sprintf(tr(lang, "恭喜猜中 %s（%d/%d）", "恭喜猜中 %s（%d/%d）", "Solved %s (%d/%d)!"), w.Target, attempts, maxAttempts)
	case w.Done:
		status = fmt.Sprintf(tr(lang, "未猜中，答案：%s", "未猜中，答案：%s", "Out of tries — word: %s"), w.Target)
	default:
		status = fmt.Sprintf(tr(lang, "请输入 5 字母英文单词（%d/%d）", "請輸入 5 字母英文單字（%d/%d）", "Enter a 5-letter English word (%d/%d)"), attempts, maxAttempts)
	}
	return sb.String(), status, attempts, maxAttempts, done
}

func evaluateWordleGuess(guess, target string) string {
	marks := [5]byte{'B', 'B', 'B', 'B', 'B'}
	var remaining [26]int
	for i := 0; i < 5; i++ {
		if guess[i] == target[i] {
			marks[i] = 'G'
		} else {
			remaining[target[i]-'A']++
		}
	}
	for i := 0; i < 5; i++ {
		if marks[i] == 'G' {
			continue
		}
		idx := guess[i] - 'A'
		if remaining[idx] > 0 {
			marks[i] = 'Y'
			remaining[idx]--
		}
	}
	return string(marks[:])
}

func marksToEmoji(marks string) string {
	var sb strings.Builder
	for i := 0; i < len(marks); i++ {
		switch marks[i] {
		case 'G':
			sb.WriteString("🟩")
		case 'Y':
			sb.WriteString("🟨")
		default:
			sb.WriteString("⬜")
		}
	}
	return sb.String()
}

func isFiveASCIIAlpha(s string) bool {
	if len(s) != 5 {
		return false
	}
	for i := 0; i < 5; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func isValidWordleTarget(s string) bool {
	return isFiveASCIIAlpha(s)
}
