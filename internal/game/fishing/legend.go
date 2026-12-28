package fishing

// 🌠 傳說海域與深海的魚群動向（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
//
// - 👁️ 魚影：拋竿前先看到大小（稀有度）和一句線索，用對的釣法才釣得到那條魚；正確的釣法就是魚的水層（HomeMethod）。
// - 🪝 引魚：選對釣法、拉竿之後，看反應選動作 2 次（傳說魚 3 次）。全對咬得很深、全錯魚影跑掉。
// - ✨ 絕招：選對釣法才有，每條魚 1 次（傳說魚 2 次）：🎈 順浪、⚓ 定錨、🎣 連抽。
// - 🌀 換層：稀有以上的魚，有幾次竄動改成換位置，要選對應的動作（提竿、沉竿、抽竿）；次數和竄動合在一起算，不會多加回合。
// - 🐟 深海的魚群動向：從出發開始每幾分鐘換一次，跟著換釣法比較划算（加成在 game/boat）。
// 答案（正確的釣法、反應、換層的方向）只留在後端，畫面只拿得到描述。

import (
	"time"

	"farmgm/internal/game/gameerr"
)

// ---------- 魚影 ----------

// HomeMethod 傳說海域的魚要用哪種釣法：上層浮釣、底層底釣、中層（正在追獵物）路亞。
func HomeMethod(layer string) string {
	switch layer {
	case "top":
		return MethodFloat
	case "bottom":
		return MethodBottom
	}
	return MethodLure
}

// ShadowSizes 魚影的大小（看得出稀有度）。
var ShadowSizes = map[string]string{"common": "小型", "rare": "中型", "epic": "大型", "legendary": "巨大"}

// ShadowClues 30 種幻想魚的魚影線索：只寫牠在做什麼，不直接寫釣法。
var ShadowClues = map[string]string{
	"cloud_puffer":          "一團白白的影子浮在浪上，像掉下來的雲",
	"stardust_flying_fish":  "一點一點的光在浪尖上跳",
	"aurora_saury":          "一道綠光貼著浪頭滑過去",
	"wind_chime_fish":       "浪花間傳來叮叮噹噹的聲音",
	"moon_rabbit_fish":      "圓圓的影子在月光裡一蹦一蹦",
	"rainbow_pegasus_fish":  "有東西踏著浪跑過，卻沒有濺起水花",
	"thundercloud_ray":      "一大片烏雲的影子，可是抬頭看不到雲",
	"phoenix_fish":          "水面冒著熱氣，一團火光在打轉",
	"sky_whale":             "船邊多了一座島的影子，可是那裡沒有島",
	"solar_dragon":          "半夜的浪忽然亮得像正午",
	"jewel_flounder":        "沙子裡有東西亮晶晶地眨眼",
	"stone_idol_fish":       "有塊石頭剛剛往旁邊挪了一步",
	"ancient_coin_bream":    "腳下傳來錢幣滾動的聲音",
	"clockwork_fish":        "很深的地方有滴答、滴答的聲音",
	"lava_eel":              "一條紅色的裂縫慢慢扭了一下",
	"ghost_captain_fish":    "沉船的窗戶亮起一盞燈，又熄了",
	"crystal_sturgeon":      "一排水晶在黑暗裡慢慢移動",
	"elder_tree_catfish":    "那片森林的樹根，剛剛動了一下",
	"black_tortoise":        "錨好像鉤到了什麼，整艘船被抬高了一點",
	"abyss_dragon_king":     "最暗的地方，睜開了兩盞燈",
	"silver_blade_fish":     "一道銀光追著小魚切過去",
	"shadow_mackerel":       "小魚後面多了一群黑影",
	"twin_headed_barracuda": "兩道影子併排衝刺，連轉彎都一起",
	"frostfang_wolffish":    "小魚忽然四散，水裡飄著碎冰",
	"phantom_marlin":        "長長的影子一閃，就換了位置",
	"thunderfang_shark":     "魚群被趕成一團，外圍有電光在繞",
	"griffin_fish":          "魚群正中央被一雙爪子抓出一個洞",
	"nine_tailed_fox_fish":  "九條尾巴似的影子，正在逗弄小魚",
	"leviathan":             "連大魚都在逃，後面的影子看不到盡頭",
	"star_eater_shark":      "海裡的星光，一顆一顆被吃掉了",
}

// layerClues 沒有自己線索的魚（管理員之後新增的）用水層的通用線索。
var layerClues = map[string]string{"top": "浪面上有東西在動", "bottom": "海底有什麼東西挪了一下", "mid": "小魚忽然往四面八方逃開"}

// ShadowClue 這條魚的魚影線索。
func ShadowClue(code, layer string) string {
	if c, ok := ShadowClues[code]; ok {
		return c
	}
	return layerClues[layer]
}

// ---------- 引魚 ----------

// 引魚的動作：逗牠、別動、把餌拉開。三種釣法各有自己的說法（TeaseNames）。
const (
	TeaseTempt = "tempt"
	TeaseStill = "still"
	TeaseDraw  = "draw"
)

var (
	TeaseActions = []string{TeaseTempt, TeaseStill, TeaseDraw}
	TeaseNames   = map[string]map[string]string{
		MethodFloat:  {TeaseTempt: "抖浮標", TeaseStill: "穩住", TeaseDraw: "順浪漂"},
		MethodBottom: {TeaseTempt: "敲海底", TeaseStill: "放著", TeaseDraw: "拖一段"},
		MethodLure:   {TeaseTempt: "快抽", TeaseStill: "停住", TeaseDraw: "慢收"},
	}
	TeaseEmoji = map[string]map[string]string{
		MethodFloat:  {TeaseTempt: "🎈", TeaseStill: "✋", TeaseDraw: "🌊"},
		MethodBottom: {TeaseTempt: "🔨", TeaseStill: "✋", TeaseDraw: "↔️"},
		MethodLure:   {TeaseTempt: "⚡", TeaseStill: "✋", TeaseDraw: "🐌"},
	}
)

// teaseCuesPer 每種反應有幾句描述。
const teaseCuesPer = 3

// TeaseCues 魚影的反應：依 TeaseActions 的順序，每種 teaseCuesPer 句。
var TeaseCues = []string{
	"牠停在遠處，看著餌", "牠繞了一圈又停下來，好像沒什麼興趣", "牠離得遠遠的，一動也不動",
	"牠靠過來，聞了聞餌", "牠的鼻子就在餌旁邊，輕輕碰了一下", "牠慢慢張開嘴，離餌只剩一點點",
	"牠轉過身，好像要走了", "牠的尾巴一甩，慢慢游開", "牠看了看別的地方，影子越來越淡",
}

// TeaseRounds 要引幾次：傳說魚 3 次，其他 2 次。
func TeaseRounds(rarity string) int {
	if rarity == "legendary" {
		return 3
	}
	return 2
}

// StartTease 拋竿時記下要引幾次，並決定第一個反應。引魚也算回合，所以無故脫鉤的回合往後延。
func (s *State) StartTease(rarity string, rng RNG) {
	s.Tease = TeaseRounds(rarity)
	s.TeaseCue = min(len(TeaseCues)-1, int(rng()*float64(len(TeaseCues))))
	if s.SlipTurn != nil {
		t := *s.SlipTurn + s.Tease
		s.SlipTurn = &t
	}
}

// Teasing 還在引魚（還不能拉扯）。
func (s State) Teasing() bool { return s.TeaseDone < s.Tease }

// TeaseText 魚影目前的反應（沒有在引魚時是 ""）。
func (s State) TeaseText() string {
	if !s.Teasing() || s.TeaseCue < 0 || s.TeaseCue >= len(TeaseCues) {
		return ""
	}
	return TeaseCues[s.TeaseCue]
}

// TeaseStep 引魚 1 次；lost = true 表示全部選錯，魚影跑掉（呼叫端換成普通魚）。
func TeaseStep(state State, action string, rng RNG) (next State, lost bool, err error) {
	if !contains(TeaseActions, action) {
		return state, false, gameerr.Validationf("沒有這個操作。")
	}
	if !state.Teasing() {
		return state, false, gameerr.Validationf("魚已經上鉤了，照提示拉扯。")
	}
	s := state
	s.Turn++
	s.TeaseDone++
	good := TeaseActions[s.TeaseCue/teaseCuesPer] == action
	text := "😟 不太對，牠有點猶豫。"
	if good {
		s.TeaseGood++
		text = "👍 有效！牠更想咬了。"
	}
	switch {
	case s.Teasing(): // 下一個反應：不和這次用同一句
		s.TeaseCue = (s.TeaseCue + 1 + min(len(TeaseCues)-2, int(rng()*float64(len(TeaseCues)-1)))) % len(TeaseCues)
	case s.TeaseGood == 0:
		return s, true, nil
	case s.TeaseGood == s.Tease:
		s.Deep, s.SlipTurn = true, nil
		text = "🎯 咬得很深！不會脫鉤，品相 +1 ⭐"
	default:
		text = "🪝 上鉤了！開始拉扯！"
	}
	s.Last = &Last{Action: action, Text: text}
	return s, false, nil
}

// ---------- 換層 ----------

// 換層的動作：依釣法的順序（Methods）對應提竿、沉竿、抽竿。
const (
	ShiftRise   = "rise"
	ShiftSink   = "sink"
	ShiftTwitch = "twitch"
)

var (
	ShiftActions = []string{ShiftRise, ShiftSink, ShiftTwitch}
	ShiftNames   = map[string]string{ShiftRise: "提竿", ShiftSink: "沉竿", ShiftTwitch: "抽竿"}
	ShiftEmoji   = map[string]string{ShiftRise: "🎈", ShiftSink: "⚓", ShiftTwitch: "🎣"}
	// ShiftCues 魚換到哪裡的描述（海面、海底、追別的魚），每種 3 句。
	ShiftCues = map[string][]string{
		ShiftRise:   {"線越來越鬆，水面冒出一大片泡泡", "牠越游越上面，背鰭劃開了浪", "船邊忽然炸開一大片水花"},
		ShiftSink:   {"線軸轉個不停，四周暗了下來", "竿尖直直往下彎，牠鑽向最深的地方", "線筆直地沉下去，碰到了海底的石頭"},
		ShiftTwitch: {"牠丟下你，轉頭去追旁邊的小魚", "一群小魚嚇得亂竄，牠跟了上去", "黑影在魚群裡穿梭，忙著追別的東西"},
	}
	// ShiftCount 各稀有度有幾次竄動改成換層。
	ShiftCount = map[string]int{"common": 0, "rare": 1, "epic": 2, "legendary": 3}
)

// pickShifts 從竄動的進度裡抽 n 個改成換層（n <= 0 時不用亂數，其他釣點的結果和以前一樣）。
func pickShifts(dodgeAt []int, n int, rng RNG) []int {
	if n <= 0 || len(dodgeAt) == 0 {
		return nil
	}
	left := append([]int(nil), dodgeAt...)
	var out []int
	for range min(n, len(left)) {
		i := min(len(left)-1, int(rng()*float64(len(left))))
		out = append(out, left[i])
		left = append(left[:i], left[i+1:]...)
	}
	return out
}

// nextDodge 魚要竄動了：這個進度是換層時換位置，其他時候往左或往右。
func (s *State) nextDodge(rng RNG) {
	for _, at := range s.DodgeAt {
		if at > s.Progress {
			continue
		}
		if containsInt(s.ShiftAt, at) {
			dir := ShiftActions[min(len(ShiftActions)-1, int(rng()*float64(len(ShiftActions))))]
			s.ShiftCue = min(len(ShiftCues[dir])-1, int(rng()*float64(len(ShiftCues[dir]))))
			s.Dodge = &dir
			return
		}
		break // DodgeAt 由小到大：只看第一個還沒壓過的
	}
	s.Dodge = strPtr(dodgeDirection(rng))
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Shifting 魚正在換層（要按提竿、沉竿、抽竿）。
func (s State) Shifting() bool { return contains(ShiftActions, s.DodgeDir()) }

// ShiftText 換層的描述（沒有換層時是 ""）。
func (s State) ShiftText() string {
	cues := ShiftCues[s.DodgeDir()]
	if len(cues) == 0 {
		return ""
	}
	return cues[max(0, min(len(cues)-1, s.ShiftCue))]
}

// ---------- 絕招 ----------

// ActionSkill 拉扯時使用絕招。
const ActionSkill = "skill"

// AnchorTurns 定錨：這回合之外，接下來幾回合魚也很平靜。
const AnchorTurns = 2

var (
	SkillNames = map[string]string{MethodFloat: "順浪", MethodBottom: "定錨", MethodLure: "連抽"}
	SkillHints = map[string]string{
		MethodFloat:  "張力回到最低，再收 1 下",
		MethodBottom: "接下來 3 回合魚都很平靜",
		MethodLure:   "收線 1 次算 2 下",
	}
	// SkillResult 用了絕招的結果。
	SkillResult = map[string]string{
		MethodFloat:  "🌊 順浪！線一鬆，順勢收了 1 下。",
		MethodBottom: "⚓ 定錨！接下來 3 回合魚都很平靜。",
		MethodLure:   "🎣 連抽！一口氣收了 2 下。",
	}
)

// SkillUses 選對釣法時，這條魚能用幾次絕招：傳說魚 2 次，其他 1 次。
func SkillUses(rarity string) int {
	if rarity == "legendary" {
		return 2
	}
	return 1
}

// CanSkill 現在能不能用絕招：魚正在竄動、換層、出招，或只剩最後 1 下時不行（連抽會留下最後 1 下，照樣可以收尾）。
func (s State) CanSkill() bool {
	keep := 1
	if s.Method == MethodLure {
		keep = 2
	}
	return s.Skills > 0 && s.CalmLeft == 0 && s.Dodge == nil && s.Move == "" && !s.CoilTwice && !s.Teasing() && PullsLeft(s) > keep
}

// anchor 定錨：不花回合（無故脫鉤的回合跟著往後延），魚平靜下來。
func (s *State) anchor() {
	s.Intent, s.CalmLeft, s.Inked = "calm", AnchorTurns, false
	if s.SlipTurn != nil {
		t := *s.SlipTurn + 1
		s.SlipTurn = &t
	}
	s.Last = &Last{Action: ActionSkill, Intent: "calm", Text: SkillResult[MethodBottom]}
}

// ---------- 深海的魚群動向 ----------

// SchoolText 深海的魚群在哪裡（適合的釣法 → 畫面文字）。
var SchoolText = map[string]string{MethodFloat: "懸在中層", MethodBottom: "沉在海底", MethodLure: "正在追獵物"}

// SchoolAt 深海現在的魚群動向（適合的釣法）和下一次換地方的時間。只看出發時間，同一艘船看到的都一樣；不會連續兩次相同。
func SchoolAt(start, now time.Time, every time.Duration) (string, time.Time) {
	n := 0
	if every > 0 && now.After(start) {
		n = int(now.Sub(start) / every)
	}
	seed := uint64(start.UnixMilli())
	at := int(mix(seed) % uint64(len(Methods)))
	for i := 1; i <= n; i++ {
		at = (at + 1 + int(mix(seed+uint64(i))%uint64(len(Methods)-1))) % len(Methods)
	}
	return Methods[at], start.Add(time.Duration(n+1) * every)
}

// mix 把種子打散（splitmix64）。
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
