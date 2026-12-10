package race

import "slices"

// ---------- 直播事件（57 個，設計文件 2-11「事件清單」） ----------
//
// 事件只影響直播的演出：位置暫時往前或往後，之後的回合會補回來，衝線時間不變，所以名次不會因為事件改變。
// 事件不會發放道具或金幣。旁白文字在播出時才用代碼組合（Text 的 %[1]s = 主角、%[2]s = 另一隻）。

// Effect 事件對位置的影響。
type Effect int

const (
	EffShow    Effect = iota // 🎭 純演出
	EffForward               // ⏩ 暫時加速
	EffPause                 // ⏸️ 原地停 1 回合
	EffSlow                  // 🐢 暫時減速
)

// Category 事件的類別（出現次數的規則不同）。
type Category int

const (
	CatNormal Category = iota
	CatWhim            // 🦄 天馬行空：每場 0～2 個
	CatRare            // 🌟 超稀有：每場 3%
)

// Bias 結果導向的事件（🎯）：+1 = 大多給最後進前三的選手，-1 = 大多給沒進前三的；各有 20% 當假線索。
type Bias int

// pickCtx 挑事件時需要知道的狀況。
type pickCtx struct {
	in     *ScriptInput
	rankOf []int // 每隻的最後名次（1 起算）
	avg    Stats // 這一組的平均能力
	popIdx int   // 被押最多的（-1 = 沒有人下注）
	lowIdx []int // 勝率最低的幾隻（黑馬、冷門）
}

func (c *pickCtx) e(i int) *Entrant { return &c.in.Entrants[i] }

func (c *pickCtx) lowCond(i int) bool { return c.e(i).Condition < 40 }

func (c *pickCtx) high(i int, stat string) bool {
	return c.e(i).Stats.Get(stat) > c.avg.Get(stat)
}

func (c *pickCtx) isLow(i int) bool { return slices.Contains(c.lowIdx, i) }

// EventDef 一個事件。
type EventDef struct {
	No       int
	Code     string
	Text     string
	From, To int // 可以出現的回合
	Effect   Effect
	All      bool // 全體一起
	Other    bool // 需要另一隻（位置最接近的）；HitOther = 影響落在另一隻身上
	HitOther bool
	Cat      Category
	Bias     Bias
	Cond     func(c *pickCtx, i int) bool // nil = 不限；All 事件的 i = -1
}

func kindIs(k string) func(c *pickCtx, i int) bool {
	return func(c *pickCtx, i int) bool { return c.e(i).Kind == k }
}

func styleIs(s ...string) func(c *pickCtx, i int) bool {
	return func(c *pickCtx, i int) bool {
		for _, x := range s {
			if c.e(i).Style == x {
				return true
			}
		}
		return false
	}
}

func hasGear(g string) func(c *pickCtx, i int) bool {
	return func(c *pickCtx, i int) bool { return c.e(i).Gear[g] > 0 }
}

// Events 依編號排列（55～57 是衝線與公布時的固定旁白，不在一般事件裡抽）。
var Events = []EventDef{
	// 出閘（第 0 回合）
	{No: 1, Code: "start_perfect", Text: "🚀 %[1]s 完美起跑！閘門一開就衝了出去！", From: 0, To: 0, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.high(i, StatBurst) && c.e(i).Style == StyleLeader }},
	{No: 2, Code: "start_late", Text: "😵 %[1]s 出閘慢了一拍！", From: 0, To: 0, Effect: EffSlow,
		Cond: func(c *pickCtx, i int) bool { return c.lowCond(i) }},
	{No: 3, Code: "start_yawn", Text: "🥱 %[1]s 在閘門裡打了一個超大的哈欠，晚了半拍才出發", From: 0, To: 0, Effect: EffPause,
		Cond: func(c *pickCtx, i int) bool { return c.lowCond(i) }},
	{No: 4, Code: "start_slip", Text: "🦶 %[1]s 起跑時腳滑了一下，還好馬上站穩！", From: 0, To: 0, Effect: EffPause},
	{No: 5, Code: "start_flash", Text: "📸 攝影師的閃光燈一閃，%[1]s 嚇得直接起飛衝出去！", From: 0, To: 0, Effect: EffForward, Cond: kindIs(KindDuck)},
	// 序盤（1～4）
	{No: 6, Code: "early_lead", Text: "🏃 %[1]s 搶下領先位置，帶著整個集團跑！", From: 1, To: 3, Effect: EffForward, Cond: styleIs(StyleLeader)},
	{No: 7, Code: "early_inside", Text: "🧭 %[1]s 一開始就卡到最內側，跑的距離最短", From: 1, To: 4, Effect: EffForward},
	{No: 8, Code: "early_nervous", Text: "👀 %[1]s 太緊張了，一直回頭看後面……", From: 1, To: 4, Effect: EffSlow,
		Cond: func(c *pickCtx, i int) bool { return c.lowCond(i) }},
	{No: 9, Code: "early_chat", Text: "🤝 %[1]s 和 %[2]s 並肩跑，看起來好像在聊天", From: 1, To: 4, Effect: EffShow, Other: true},
	{No: 10, Code: "early_watch", Text: "🌀 %[1]s 的作戰：故意待在最後面觀察局勢", From: 1, To: 4, Effect: EffShow, Cond: styleIs(StyleCloser)},
	// 中盤（5～9）
	{No: 11, Code: "mid_boxed", Text: "🧱 %[1]s 被包夾在集團裡，前面沒有路！只好切到外側", From: 5, To: 9, Effect: EffPause,
		Cond: styleIs(StyleStalker, StyleCloser)},
	{No: 12, Code: "mid_draft", Text: "💨 %[1]s 躲在前面選手的後方節省體力", From: 5, To: 9, Effect: EffShow, Cond: styleIs(StyleStalker)},
	{No: 13, Code: "mid_tired", Text: "😮‍💨 %[1]s 體力開始不支……", From: 6, To: 9, Effect: EffSlow, Bias: -1,
		Cond: func(c *pickCtx, i int) bool { return !c.high(i, StatStamina) || c.in.Distance == DistLong }},
	{No: 14, Code: "mid_apple", Text: "🍎 %[1]s 被路邊的蘋果吸引了！", From: 5, To: 9, Effect: EffPause, Cond: kindIs(KindPig)},
	{No: 15, Code: "mid_glide", Text: "🪶 %[1]s 張開翅膀滑行！", From: 5, To: 9, Effect: EffForward, Cond: kindIs(KindDuck)},
	{No: 16, Code: "mid_mane", Text: "🐴 %[1]s 開心地甩起鬃毛，跑出一段漂亮的跳步！", From: 5, To: 9, Effect: EffForward, Cond: kindIs(KindPony)},
	{No: 17, Code: "mid_puddle", Text: "💦 %[1]s 踩到水坑，濺了 %[2]s 一身泥！", From: 5, To: 9, Effect: EffPause, Other: true, HitOther: true,
		Cond: func(c *pickCtx, i int) bool { return c.in.Weather == "rainy" || c.in.Weather == "storm" }},
	{No: 18, Code: "mid_shuffle", Text: "🔄 集團大洗牌！前段幾隻互相換了好幾次位置", From: 5, To: 9, Effect: EffShow, All: true},
	// 最終彎道（10～13）
	{No: 19, Code: "corner_wide", Text: "🌪️ %[1]s 從外側大幅超車！", From: 10, To: 13, Effect: EffForward, Bias: 1, Cond: styleIs(StyleCloser)},
	{No: 20, Code: "corner_cut", Text: "📐 %[1]s 彎道切得漂亮，一口氣超過兩隻！", From: 10, To: 13, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.high(i, StatSpeed) }},
	{No: 21, Code: "corner_swing", Text: "🫨 %[1]s 彎道太急，往外甩了一大圈！", From: 10, To: 13, Effect: EffSlow, Bias: -1,
		Cond: func(c *pickCtx, i int) bool { return c.high(i, StatSpeed) }},
	{No: 22, Code: "corner_focus", Text: "🔥 %[1]s 眼神變了！進入專注狀態！", From: 10, To: 13, Effect: EffForward, Bias: 1},
	{No: 23, Code: "corner_shoe", Text: "🧲 %[1]s 的輕量蹄鐵在彎道抓地力十足！", From: 10, To: 13, Effect: EffForward, Cond: hasGear(GearShoe)},
	// 最後直線（14～16）
	{No: 24, Code: "final_burst", Text: "⚡ %[1]s 爆發衝刺！", From: 14, To: 16, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.high(i, StatBurst) }},
	{No: 25, Code: "final_empty", Text: "😩 %[1]s 想要衝刺，但已經沒有力氣了……", From: 14, To: 16, Effect: EffSlow, Bias: -1,
		Cond: func(c *pickCtx, i int) bool { return !c.high(i, StatBurst) || !c.high(i, StatStamina) }},
	{No: 26, Code: "final_duel", Text: "🤜🤛 %[1]s 和 %[2]s 並排纏鬥，互不相讓！", From: 14, To: 16, Effect: EffShow, Other: true},
	{No: 27, Code: "final_bell", Text: "🔔 %[1]s 的加油鈴鐺噹噹作響！", From: 14, To: 16, Effect: EffForward, Cond: hasGear(GearBell)},
	{No: 28, Code: "final_darkhorse", Text: "🐎 後方殺出一匹黑馬！是 %[1]s！", From: 14, To: 16, Effect: EffForward, Bias: 1,
		Cond: func(c *pickCtx, i int) bool { return c.isLow(i) }},
	{No: 29, Code: "final_fade", Text: "🫠 %[1]s 領先太久，最後 100 公尺腳步一軟……", From: 14, To: 16, Effect: EffSlow, Bias: -1, Cond: styleIs(StyleLeader)},
	{No: 30, Code: "final_vest", Text: "🎽 %[1]s 的透氣背心發揮作用，到最後還是很有精神！", From: 14, To: 16, Effect: EffShow, Cond: hasGear(GearVest)},
	// 天氣與季節
	{No: 31, Code: "wx_mud_duck", Text: "🌧️ 場地泥濘，%[1]s 如魚得水！", From: 3, To: 14, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.in.Weather == "rainy" && c.e(i).Kind == KindDuck }},
	{No: 32, Code: "wx_sun_pony", Text: "☀️ 晴朗的好天氣，%[1]s 跑得特別輕快", From: 3, To: 14, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.in.Weather == "sunny" && c.e(i).Kind == KindPony }},
	{No: 33, Code: "wx_storm", Text: "⛈️ 一陣強風從正面吹來，所有選手都被擋住了！", From: 3, To: 13, Effect: EffPause, All: true,
		Cond: func(c *pickCtx, i int) bool { return c.in.Weather == "storm" }},
	{No: 34, Code: "wx_rainbow", Text: "🌈 天空出現一道彩虹，全場觀眾都拿起手機拍照", From: 2, To: 15, Effect: EffShow, All: true,
		Cond: func(c *pickCtx, i int) bool { return c.in.Rainbow }},
	{No: 35, Code: "wx_frost_pig", Text: "❄️ 跑道結了一層薄霜，%[1]s 乾脆用肚子滑行！", From: 3, To: 14, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.in.Season == "winter" && c.e(i).Kind == KindPig }},
	// 觀眾
	{No: 36, Code: "crowd_favorite", Text: "👥 觀眾席為人氣第 1 的 %[1]s 大聲加油！", From: 1, To: 16, Effect: EffShow,
		Cond: func(c *pickCtx, i int) bool { return i == c.popIdx }},
	{No: 37, Code: "crowd_wave", Text: "🌊 觀眾席掀起一波又一波的人浪！", From: 1, To: 16, Effect: EffShow, All: true},
	{No: 38, Code: "crowd_owner", Text: "📣 冷門選手 %[1]s 的主人在看台上激動到跳起來！", From: 6, To: 16, Effect: EffShow,
		Cond: func(c *pickCtx, i int) bool { return len(c.lowIdx) > 0 && i == c.lowIdx[0] }},
	{No: 39, Code: "crowd_popcorn", Text: "🍿 觀眾的爆米花灑了一地，%[1]s 忍不住低頭啄了一口", From: 2, To: 13, Effect: EffPause, Cond: kindIs(KindDuck)},
	// 農場彩蛋
	{No: 40, Code: "farm_bees", Text: "🐝 主人農場的蜜蜂追了過來，%[1]s 嚇得拔腿狂奔！", From: 2, To: 15, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.e(i).Beehive }},
	{No: 41, Code: "farm_pet", Text: "🐱 主人的寵物衝到場邊應援，%[1]s 精神一振！", From: 2, To: 15, Effect: EffForward,
		Cond: func(c *pickCtx, i int) bool { return c.e(i).Pet }},
	{No: 42, Code: "farm_mushroom", Text: "🍄 跑道邊冒出一朵發光的蘑菇，%[1]s 好奇地看了一眼", From: 2, To: 13, Effect: EffPause,
		Cond: func(c *pickCtx, i int) bool { return c.e(i).Cellar }},
	{No: 43, Code: "farm_scarecrow", Text: "🧑‍🌾 %[1]s 主人農場的稻草人在終點線旁邊揮手", From: 10, To: 16, Effect: EffShow,
		Cond: func(c *pickCtx, i int) bool { return c.e(i).Scarecrow }},
	{No: 44, Code: "farm_fish", Text: "🐟 %[1]s 看到水溝裡有魚在游，差點就跳下去了！", From: 2, To: 13, Effect: EffPause, Cond: kindIs(KindDuck)},
	// 🦄 天馬行空
	{No: 45, Code: "whim_ufo", Text: "🛸 一台 UFO 從賽場上空緩緩飛過，所有選手都抬頭看了一眼！", From: 3, To: 13, Effect: EffPause, All: true, Cat: CatWhim},
	{No: 46, Code: "whim_butterfly", Text: "🦋 一隻比臉還大的蝴蝶停在 %[1]s 頭上，牠完全沒發現，繼續狂奔", From: 2, To: 15, Effect: EffShow, Cat: CatWhim},
	{No: 47, Code: "whim_balloon", Text: "🎈 一顆氣球纏到 %[1]s 的尾巴上，好像整隻輕了起來！", From: 2, To: 15, Effect: EffForward, Cat: CatWhim},
	{No: 48, Code: "whim_boss", Text: "🐉 遠方傳來世界 Boss 的怒吼，全場安靜了一秒……", From: 3, To: 13, Effect: EffPause, All: true, Cat: CatWhim,
		Cond: func(c *pickCtx, i int) bool { return c.in.BossActive }},
	{No: 49, Code: "whim_meteor", Text: "🌠 一顆流星劃過天空，觀眾集體閉眼許願", From: 2, To: 15, Effect: EffShow, All: true, Cat: CatWhim,
		Cond: func(c *pickCtx, i int) bool { return c.in.Night }},
	{No: 50, Code: "whim_carrot", Text: "🥕 一根巨大的紅蘿蔔從天而降，掉在跑道旁！%[1]s 眼睛都亮了！", From: 2, To: 15, Effect: EffForward, Cat: CatWhim,
		Cond: kindIs(KindPony)},
	{No: 51, Code: "whim_chicken", Text: "🐔 一隻雞誤闖賽場，跟著 %[1]s 跑了半圈才被工作人員抓走", From: 2, To: 15, Effect: EffShow, Cat: CatWhim},
	{No: 52, Code: "whim_band", Text: "🎺 樂隊不小心提早演奏了勝利進行曲，全場一陣混亂！", From: 4, To: 15, Effect: EffShow, All: true, Cat: CatWhim},
	// 🌟 超稀有
	{No: 53, Code: "rare_gale", Text: "🌟 傳說中的「疾風之路」出現了！跑道發出金光，所有選手速度暴增！", From: 4, To: 14, Effect: EffForward, All: true, Cat: CatRare},
	{No: 54, Code: "rare_unicorn", Text: "🦄 一隻彩虹獨角獸在跑道外並跑了一段，然後消失在雲裡……", From: 2, To: 15, Effect: EffShow, All: true, Cat: CatRare},
}

// 衝線與公布（55～57）
const (
	TextPhotoFinish = "📸 太接近了！照片判定！"
	TextFeather     = "🪶 照片顯示：冠軍只贏了一根羽毛的距離！"
	TextPigRest     = "💤 %s 一衝過終點，就直接躺在地上休息了"
)

var eventByCode = func() map[string]*EventDef {
	m := map[string]*EventDef{}
	for i := range Events {
		m[Events[i].Code] = &Events[i]
	}
	return m
}()

// EventByCode 依代碼取事件（沒有時回傳 nil）。
func EventByCode(code string) *EventDef { return eventByCode[code] }
