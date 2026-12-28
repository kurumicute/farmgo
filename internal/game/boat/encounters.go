package boat

// 🎲 遭遇（2026-12-28 使用者要求「釣魚的時候加一些事件，不要太無聊」）：釣到魚之後偶爾出現、要玩家自己選的小事件。
// 和 events.go 的隨機事件不同：隨機事件直接發生，遭遇要看描述選一個做法。下一竿之前有效，不選就直接釣下一竿，沒有損失。
//   - 小溪也有（漂流箱、章魚、水獺、老漁夫）；其他的好處只在海岸以上有用。
//   - 🌠 傳說海域只出現要動腦的：章魚、老漁夫、起霧，加上 5 種謎題（puzzles.go）；碰運氣的不會出現。
//   - 章魚、起霧的描述就是提示，看懂就選得對；正確答案只留在後端。

import (
	"strconv"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// 遭遇代碼（EncounterOrder 的順序對應設定的 encounter_weights）。
const (
	EnCrates  = "crates"  // 📦 三個漂流箱：選 1 個
	EnOctopus = "octopus" // 🐙 章魚猜拳：看牠的腳猜牠要出什麼
	EnOtter   = "otter"   // 🦦 水獺換石頭：用魚餌換
	EnDare    = "dare"    // 🧓 老漁夫的挑戰：付賭金，下一竿釣出 ⭐⭐⭐ 就贏
	EnFog     = "fog"     // 🌫️ 起霧：看描述選左邊、右邊
	EnTurtle  = "turtle"  // 🐢 受困的海龜：慢慢解開或剪斷網子
	EnSiren   = "siren"   // 🧜 遠處的歌聲：靠過去或離開
	EnMeteor  = "meteor"  // 🌠 流星：許一個願望
	// 🧠 謎題（只在傳說海域，puzzles.go）
	EnChests = "chests" // 🗝️ 會說話的寶箱：推理誰說真話
	EnGate   = "gate"   // 🗿 石門的密碼：數字的規律
	EnScale  = "scale"  // ⚖️ 海神的天秤：排輕重
	EnWhale  = "whale"  // 🐋 鯨魚的歌：下一個音
	EnGhost  = "ghost"  // 👻 幽靈船長的珍珠：哪一袋最划算
)

var EncounterOrder = []string{EnCrates, EnOctopus, EnOtter, EnDare, EnFog, EnTurtle, EnSiren, EnMeteor,
	EnChests, EnGate, EnScale, EnWhale, EnGhost}

// EncountersEnabled 測試預設關閉（見 svctest）。
var EncountersEnabled = true

// EncounterChoice 一個選項。
type EncounterChoice struct{ Code, Emoji, Name string }

// 在哪裡會遇到。
const (
	atCreek  = 1 << iota // 小溪
	atSea                // 海岸、外海、深海
	atLegend             // 傳說海域
)

type encounterDef struct {
	emoji, name, text string
	at                int
	choices           []EncounterChoice // 謎題的選項每次不同（Encounter.Choices）
}

var encounters = map[string]encounterDef{
	EnCrates: {"📦", "三個漂流箱", "三個箱子漂過來，只來得及撈 1 個", atCreek | atSea,
		[]EncounterChoice{{"left", "⬅️", "左邊的箱子"}, {"middle", "⬆️", "中間的箱子"}, {"right", "➡️", "右邊的箱子"}}},
	EnOctopus: {"🐙", "章魚猜拳", "章魚抓住釣線，要跟你猜拳！", atCreek | atSea | atLegend,
		[]EncounterChoice{{"rock", "✊", "出石頭"}, {"scissors", "✌️", "出剪刀"}, {"paper", "🖐️", "出布"}}},
	EnOtter: {"🦦", "水獺換石頭", "水獺捧著一顆亮亮的石頭，想跟你換 2 個魚餌", atCreek | atSea,
		[]EncounterChoice{{"trade", "🤝", "跟牠換"}, {"no", "👋", "不換"}}},
	EnDare: {"🧓", "老漁夫的挑戰", "老漁夫不相信你下一竿能釣出 ⭐⭐⭐", atCreek | atSea | atLegend,
		[]EncounterChoice{{"accept", "🔥", "接受挑戰"}, {"no", "👋", "下次吧"}}},
	EnFog: {"🌫️", "起霧了", "四周都是霧，要往哪邊走？", atSea | atLegend,
		[]EncounterChoice{{"left", "⬅️", "往左邊"}, {"right", "➡️", "往右邊"}, {"wait", "⚓", "等霧散"}}},
	EnTurtle: {"🐢", "受困的海龜", "海龜被漁網纏住了", atSea,
		[]EncounterChoice{{"untie", "🤲", "慢慢解開"}, {"cut", "✂️", "剪斷網子"}}},
	EnSiren: {"🧜", "遠處的歌聲", "遠處傳來好聽的歌聲，讓人想靠過去", atSea,
		[]EncounterChoice{{"follow", "🎵", "靠過去"}, {"leave", "🙉", "摀住耳朵離開"}}},
	EnMeteor: {"🌠", "流星劃過", "快許一個願望！", atSea,
		[]EncounterChoice{{"gold", "💰", "想要金幣"}, {"fish", "🐟", "想要大魚"}, {"gift", "🎁", "想要寶物"}}},
	EnChests: {"🗝️", "會說話的寶箱", "三個寶箱搶著說話", atLegend, nil},
	EnGate:   {"🗿", "石門的密碼", "海中升起一道石門", atLegend, nil},
	EnScale:  {"⚖️", "海神的天秤", "海神請你幫忙排順序", atLegend, nil},
	EnWhale:  {"🐋", "鯨魚的歌", "鯨魚唱到一半忘詞了", atLegend, nil},
	EnGhost:  {"👻", "幽靈船長的珍珠", "幽靈船長要考你算術", atLegend, nil},
}

// octopusCues 章魚要出什麼 → 牠的樣子。
var octopusCues = map[string][]string{
	"rock":     {"牠把八隻腳縮成一團", "牠的身體鼓起來，變得又圓又硬"},
	"scissors": {"牠伸出兩隻腳，開開合合", "牠只剩兩隻腳露在水面上，像兔子耳朵"},
	"paper":    {"牠把腳全部攤開，像一把傘", "牠平平地貼在水面上"},
}

// octopusBeat 贏牠要出什麼。
var octopusBeat = map[string]string{"rock": "paper", "scissors": "rock", "paper": "scissors"}

// OctopusName 章魚出的拳（結果文字用）。
var OctopusName = map[string]string{"rock": "✊ 石頭", "scissors": "✌️ 剪刀", "paper": "🖐️ 攤開的布"}

// 起霧：有魚的那一邊、沒有魚的那一邊的描述。
var (
	fogGood = []string{"有海鳥一直往水裡衝", "水面上小魚跳個不停", "傳來大魚拍水的聲音"}
	fogBad  = []string{"有浪打在礁石上的聲音", "安靜得連風聲都沒有", "漂著一片一片透明的東西"}
)

// 結果的數值（機率 %、金幣是這個釣點「遭遇金幣」的 %）。
const (
	CrateSmallPct   = 40  // 漂流箱小獎
	OctopusGoldPct  = 60  // 猜拳贏
	OctopusBait     = 2   // 猜拳輸：抱走幾個魚餌
	OtterBait       = 2   // 換石頭要幾個魚餌
	OtterWinPct     = 60  // 是寶石的機率
	OtterGoldPct    = 120 // 寶石
	DareStakePct    = 30  // 賭金
	DarePrizeMul    = 3   // 做到時拿回賭金的幾倍
	TurtleSlow      = 2   // 慢慢解開：幾竿上鉤變慢
	TurtleGoldPct   = 40  // 剪斷網子
	SirenWinPct     = 55  // 遇到大魚的機率
	SirenBait       = 3   // 迷路掉幾個魚餌
	MeteorGoldPct   = 50
	MeteorGiftPct   = 35 // 許願寶物拿到道具的機率
	EncounterJelly  = 3  // 選錯時幾竿上鉤變慢
	PuzzleGoldPct   = 80 // 石門、幽靈船長答對
	PuzzleResonance = 2  // 天秤答對：共鳴多幾格
	encounterSpots  = 4  // 遭遇金幣：小溪、海岸、外海、深海與傳說海域
	encounterGoldNo = encounterSpots * 2
)

// Encounter 正在等玩家選的遭遇（存在漁船狀態；下一竿前有效）。
type Encounter struct {
	Code    string `json:"code"`
	Session int64  `json:"session"`          // 在哪一竿之後遇到的
	Answer  string `json:"answer,omitempty"` // 正確的選項（章魚、起霧；不給畫面）
	Cue     int    `json:"cue,omitempty"`    // 描述用第幾句
	Cue2    int    `json:"cue2,omitempty"`   // 起霧另一邊的描述
	Stake   int    `json:"stake,omitempty"`  // 老漁夫的賭金
	Seed    uint32 `json:"seed,omitempty"`   // 謎題的種子
}

func encounterDefaults() featurecfg.Value {
	return featurecfg.Value{
		"encounter_bp":      []int{400, 500, 600, 1_000},
		"encounter_weights": []int{12, 14, 10, 14, 14, 10, 12, 8, 16, 16, 16, 16, 16},
		"encounter_gold":    []int{100, 300, 600, 1_800, 3_000, 8_000, 6_000, 14_000},
	}
}

func parseEncounters(merged featurecfg.Value, e *EventConfig) error {
	var err error
	if e.EncounterBP, err = featurecfg.IntList(merged["encounter_bp"], "遭遇機率（小溪、海岸、外海與深海、傳說海域，萬分比）", 0, 10_000, 4, 4); err != nil {
		return err
	}
	if e.EncounterWeights, err = featurecfg.IntList(merged["encounter_weights"], "遭遇權重（13 個）", 0, 10_000, len(EncounterOrder), len(EncounterOrder)); err != nil {
		return err
	}
	if e.EncounterGold, err = featurecfg.IntList(merged["encounter_gold"], "遭遇金幣（小溪、海岸、外海、深海的最少與最多）", 0, priceMax, encounterGoldNo, encounterGoldNo); err != nil {
		return err
	}
	for i := 0; i < encounterGoldNo; i += 2 {
		if e.EncounterGold[i] > e.EncounterGold[i+1] {
			return gameerr.Validationf("遭遇金幣的最少不能比最多大。")
		}
	}
	return nil
}

// EncounterLabel 表情＋名稱；沒有這種遭遇時是 ""。
func EncounterLabel(code string) string {
	d, ok := encounters[code]
	if !ok {
		return ""
	}
	return d.emoji + " " + d.name
}

// EncounterText 遭遇的說明；EncounterChoices 選項。
func EncounterText(code string) string               { return encounters[code].text }
func EncounterChoices(code string) []EncounterChoice { return encounters[code].choices }

// EncounterAt 這個釣點會不會遇到。
func EncounterAt(code string, spot int) bool {
	at := atSea
	switch spot {
	case fishing.SpotCreek:
		at = atCreek
	case fishing.SpotLegend:
		at = atLegend
	}
	return encounters[code].at&at != 0
}

// Choices 這一次的選項（謎題每次不同）。
func (e Encounter) Choices() []EncounterChoice {
	if IsPuzzle(e.Code) {
		return NewPuzzle(e.Code, e.Seed).Choices
	}
	return EncounterChoices(e.Code)
}

// EncounterGold 遭遇的金幣：這個釣點的範圍抽一個，再乘 pct%。
func EncounterGold(spot, pct int, rng func() float64) int {
	g := Current().Events.EncounterGold
	i := 2 * min(encounterSpots-1, max(0, spot))
	return (g[i] + int(rng()*float64(g[i+1]-g[i]+1))) * pct / 100
}

// RollEncounter 釣到魚時擲遭遇：沒遇到是 nil。不會連續兩次一樣；can 是現在能不能遇到這一種（例如沒有魚餌可以換）。
func (s *State) RollEncounter(spot int, session int64, can func(code string) bool, rng func() float64) *Encounter {
	c := Current().Events
	at := 0 // 小溪、海岸、外海與深海、傳說海域
	switch {
	case spot == fishing.SpotLegend:
		at = 3
	case IsSea(spot):
		at = 2
	case spot == fishing.SpotCoast:
		at = 1
	}
	if rng()*10_000 >= float64(c.EncounterBP[at]) {
		return nil
	}
	weights, total := make([]int, len(EncounterOrder)), 0
	for i, code := range EncounterOrder {
		if code == s.LastEncounter || !EncounterAt(code, spot) || !can(code) {
			continue
		}
		weights[i] = c.EncounterWeights[i]
		total += weights[i]
	}
	if total <= 0 {
		return nil
	}
	r, code := rng()*float64(total), ""
	for i, w := range weights {
		if r < float64(w) {
			code = EncounterOrder[i]
			break
		}
		r -= float64(w)
	}
	if code == "" {
		return nil
	}
	pick := func(n int) int { return min(n-1, int(rng()*float64(n))) }
	e := &Encounter{Code: code, Session: session}
	switch code {
	case EnOctopus:
		hand := []string{"rock", "scissors", "paper"}[pick(3)]
		e.Answer, e.Cue = octopusBeat[hand], pick(len(octopusCues[hand]))
	case EnFog:
		e.Answer = []string{"left", "right"}[pick(2)]
		e.Cue, e.Cue2 = pick(len(fogGood)), pick(len(fogBad))
	case EnDare:
		e.Stake = max(1, EncounterGold(spot, DareStakePct, rng))
	case EnChests, EnGate, EnScale, EnWhale, EnGhost:
		e.Seed = uint32(rng() * (1 << 32))
		e.Answer = NewPuzzle(code, e.Seed).Answer
	}
	s.Encounter, s.LastEncounter = e, code
	return e
}

// OctopusHand 章魚要出的拳。
func (e Encounter) OctopusHand() string {
	for hand, beat := range octopusBeat {
		if beat == e.Answer {
			return hand
		}
	}
	return ""
}

// OctopusCue 章魚的樣子。
func (e Encounter) OctopusCue() string {
	cues := octopusCues[e.OctopusHand()]
	if e.Cue < 0 || e.Cue >= len(cues) {
		return ""
	}
	return cues[e.Cue]
}

// FogCues 起霧時左邊、右邊的描述。
func (e Encounter) FogCues() (left, right string) {
	good, bad := fogGood[min(len(fogGood)-1, max(0, e.Cue))], fogBad[min(len(fogBad)-1, max(0, e.Cue2))]
	if e.Answer == "right" {
		return bad, good
	}
	return good, bad
}

// Prize 老漁夫的獎金（拿回的總數，包含賭金）。
func (e Encounter) Prize() int { return e.Stake * DarePrizeMul }

// Has 有沒有這個選項。
func (e Encounter) Has(choice string) bool {
	for _, c := range e.Choices() {
		if c.Code == choice {
			return true
		}
	}
	return false
}

// EndEncounter 拋下一竿：沒選的遭遇結束；接受過的挑戰算在這一竿，回傳獎金（0 = 沒有）。
func (s *State) EndEncounter() int {
	prize := s.Dare
	s.Encounter, s.Dare = nil, 0
	return prize
}

// BPText 萬分比寫成 %（不含 % 符號）：500 → 5、150 → 1.5。
func BPText(bp int) string { return strconv.FormatFloat(float64(bp)/100, 'f', -1, 64) }
