package boat

// 道具（第 3 批，2026-12-21，設計見「釣魚深化_流程圖.md」第 5 節）。
//
//   - 商店買（漁船 Lv.1 起）：🍤 誘魚粉（接下來 PowderCasts 竿上鉤等待 −PowderPct%）、🔦 集魚燈（LampMinutes 分鐘史詩、傳說機率提高）、
//     🧊 冰鮮箱（IceMinutes 分鐘釣到的魚售價 +IcePct%）。集魚燈、冰鮮箱是限時道具：同時只能開 1 個，冷藏艙（Lv.4）可以開 2 個。
//     🧑‍🏫 釣魚師傅支援（2026-12-26 使用者要求）：接下來 MasterCasts 竿，無故脫鉤的機率降到 MasterSlipPct%。
//   - 只能從 🍾 漂流瓶開到（海岸每條魚 BottleCoastBP、出航每條魚 BottleTripBP 機率撿到，撿到時直接打開）：
//     🛟 保險扣（自動：魚斷線、逃走、脫鉤時救回來，算釣到；要救哪些稀有度玩家自己選，預設史詩、傳說）、🪝 三叉鉤（接下來 TridentCasts 竿，釣到時 TridentPct% 多 1 條）、
//     🌟 幸運浮標（下一竿至少是史詩）、🗺️ 海圖（出航冷卻立刻結束，還是算在每天的次數裡）。
//   - 道具只在海岸以上有效：在小溪拋竿不會扣次數、不會用掉幸運浮標，保險扣也不會用掉。
//   - 道具放素材背包（exploration.FishingItemOrder），不能在市集賣。

import (
	"slices"
	"time"

	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
)

// 道具代碼。
const (
	ItemPowder  = exploration.FishPowder
	ItemLamp    = exploration.FishLamp
	ItemIce     = exploration.FishIceBox
	ItemMaster  = exploration.FishMaster
	ItemClip    = exploration.FishClip
	ItemTrident = exploration.FishTrident
	ItemFloat   = exploration.FishFloat
	ItemChart   = exploration.FishChart
)

// ShopItems 商店買得到的道具（價格依序是 Config.ItemPrices）。
var ShopItems = []string{ItemPowder, ItemLamp, ItemIce, ItemMaster}

// BottleItems 漂流瓶開得到的道具（權重依序是 Config.BottleWeights）。
var BottleItems = []string{ItemClip, ItemTrident, ItemFloat, ItemChart}

// UseItems 可以在漁船頁「使用」的道具（保險扣是自動的）。
var UseItems = []string{ItemPowder, ItemLamp, ItemIce, ItemMaster, ItemTrident, ItemFloat, ItemChart}

var itemEmoji = map[string]string{
	ItemPowder: "🍤", ItemLamp: "🔦", ItemIce: "🧊", ItemMaster: "🧑‍🏫", ItemClip: "🛟", ItemTrident: "🪝", ItemFloat: "🌟", ItemChart: "🗺️",
	ItemTicketOffshore: "🎫", ItemTicketAbyss: "🎫", ItemTicketLegend: "🎫",
}

// ItemEmoji 道具的表情。
func ItemEmoji(code string) string { return itemEmoji[code] }

// ItemLabel 道具的表情＋名稱。
func ItemLabel(code string) string { return itemEmoji[code] + " " + exploration.Materials[code].Name }

// ItemMaxBuy 船上道具一次最多買幾個。
const ItemMaxBuy = 99

// ItemPrice 商店的價格（買不到的道具是 0）。
func ItemPrice(code string) int {
	for i, c := range ShopItems {
		if c == code {
			return Current().ItemPrices[i]
		}
	}
	return 0
}

// HasMerchant 現在這艘船上有 🧭 航海船商：出航中、船是 Lv.3 以上（組隊時看大家搭的那艘船）。
func (s State) HasMerchant(now time.Time) bool {
	return s.OnTrip(now) && s.ShipLevelNow(now) >= LevelMerchant
}

// MerchantCost 航海船商的價錢：原價 total ＋MerchantPct%，不滿 1 金的進位（一次買多個用總價算，便宜的魚餌才不會貴超過 MerchantPct%）。
func MerchantCost(total int) int { return (total*(100+Current().MerchantPct) + 99) / 100 }

// TimedSlots 集魚燈、冰鮮箱同時可以開幾個（冷藏艙 2 個）。
func TimedSlots(level int) int {
	if level >= LevelColdStore {
		return 2
	}
	return 1
}

// timedUntil 限時道具的結束時間（不是限時道具時 nil）。
func (s *State) timedUntil(code string) *time.Time {
	switch code {
	case ItemLamp:
		return &s.LampUntil
	case ItemIce:
		return &s.IceUntil
	}
	return nil
}

// TimedActive 現在開著幾個限時道具。
func (s State) TimedActive(now time.Time) int {
	n := 0
	for _, until := range []time.Time{s.LampUntil, s.IceUntil} {
		if now.Before(until) {
			n++
		}
	}
	return n
}

// UseError 現在能不能使用這個道具（have = 持有數量；可以時回傳 nil）。
func (s State) UseError(code string, have int, now time.Time) error {
	if s.Level < LevelCoast {
		return gameerr.Validationf("要先有漁船才能使用船上道具。")
	}
	if code == ItemClip {
		return gameerr.Validationf("🛟 保險扣不用按：在海岸以上，選好的稀有度的魚斷線、逃走、脫鉤時會自動用掉 1 個，把魚救回來。")
	}
	found := false
	for _, c := range UseItems {
		found = found || c == code
	}
	if !found {
		return gameerr.Validationf("這不是可以使用的船上道具。")
	}
	if have <= 0 {
		return gameerr.New(gameerr.InsufficientItems, "%s用完了。", ItemLabel(code))
	}
	switch code {
	case ItemLamp, ItemIce:
		if until := *s.timedUntil(code); !now.Before(until) && s.TimedActive(now) >= TimedSlots(s.Level) {
			if s.Level >= LevelColdStore {
				return gameerr.Validationf("集魚燈、冰鮮箱已經都開著了。")
			}
			return gameerr.Validationf("限時道具同時只能開 1 個（漁船升到 ❄️ 冷藏艙可以同時開 2 個），等目前的用完再開。")
		}
	case ItemFloat:
		if s.LuckyFloat {
			return gameerr.Validationf("已經裝上幸運浮標了，下一竿（海岸以上）至少是史詩。")
		}
		if s.SpotAt(now) == fishing.SpotLegend && !s.ShadowUpgradable() {
			return gameerr.Validationf("現在的魚影已經是史詩以上了，先釣牠，幸運浮標留到之後再用。")
		}
	case ItemChart:
		switch end := s.CooldownEnd(); {
		case s.Level < LevelOffshore:
			return gameerr.Validationf("海圖要有 ⛵ 專業漁船、可以出航時才用得到。")
		case s.OnTrip(now):
			return gameerr.Validationf("出航中不能用海圖，回來後漁船整備時再用。")
		case end.IsZero() || !now.Before(end):
			return gameerr.Validationf("漁船現在不用整備，可以直接出航，不用海圖。")
		case s.TripsLeft(now) <= 0:
			return gameerr.Validationf("今天的出航次數用完了，用海圖也不能再出航（台灣時間 00:00 重置）。")
		}
	}
	return nil
}

// Use 使用道具（呼叫端已檢查 UseError、扣掉 1 個）：次數型道具累加，限時道具還開著時延長。
func (s *State) Use(code string, now time.Time) {
	c := Current()
	switch code {
	case ItemPowder:
		s.PowderLeft += c.PowderCasts
	case ItemMaster:
		s.MasterLeft += c.MasterCasts
	case ItemTrident:
		s.TridentLeft += c.TridentCasts
	case ItemFloat:
		s.LuckyFloat = true
	case ItemChart:
		s.ChartTrip = s.TripStart
	case ItemLamp, ItemIce:
		minutes := c.LampMinutes
		if code == ItemIce {
			minutes = c.IceMinutes
		}
		until := s.timedUntil(code)
		start := now
		if now.Before(*until) {
			start = *until
		}
		*until = start.Add(time.Duration(minutes) * time.Minute)
	}
}

// CastItems 這一竿用到的道具效果。
type CastItems struct {
	BitePct  int  // 誘魚粉：上鉤等待 −%
	EpicBP   int  // 集魚燈
	LegendBP int  // 集魚燈（海上改加到史詩）
	Float    bool // 幸運浮標：至少史詩
	Trident  bool // 三叉鉤：釣到時有機會多 1 條
	Master   bool // 釣魚師傅支援：無故脫鉤的機率降到 MasterSlipPct%
	IcePct   int  // 冰鮮箱：售價 +%（漁市大盤商的加成也加在這裡）
	// 隨機事件（第 5-1 批）
	RareBP  int  // 魚群經過
	Gull    bool // 海鷗指路：至少稀有
	Rainbow bool // 彩虹：品相 ⭐⭐⭐
	// 顯示用：這一竿用到哪些效果
	Powder, Lamp, Ice, Dolphin, Jelly, School, Dealer bool
}

// Cast 拋竿時套用道具並扣掉次數（小溪沒有效果、不扣次數）。
// 🌠 傳說海域的稀有度在抽魚影時就決定了：幸運浮標、魚群經過、海鷗指路在那時候才用掉（RollShadowRarity）。
func (s *State) Cast(spot int, now time.Time) CastItems {
	var out CastItems
	if spot == fishing.SpotCreek {
		return out
	}
	c := Current()
	legend := spot == fishing.SpotLegend
	if s.PowderLeft > 0 {
		if s.DolphinLeft == 0 { // 海豚帶路期間多半已經到上鉤加速的上限：誘魚粉照常有效，但不扣次數（2026-12-28）
			s.PowderLeft--
		}
		out.BitePct, out.Powder = c.PowderPct, true
	}
	if now.Before(s.LampUntil) {
		out.EpicBP, out.LegendBP, out.Lamp = c.LampEpicBP, c.LampLegendBP, true
	}
	if now.Before(s.IceUntil) {
		out.IcePct, out.Ice = c.IcePct, true
	}
	if s.MasterLeft > 0 {
		s.MasterLeft--
		out.Master = true
	}
	if s.TridentLeft > 0 {
		s.TridentLeft--
		out.Trident = true
	}
	if s.LuckyFloat && !legend {
		s.LuckyFloat = false
		out.Float = true
	}
	// 隨機事件的效果（第 5-1 批）
	e := c.Events
	if s.DolphinLeft > 0 {
		s.DolphinLeft--
		out.BitePct += e.DolphinPct
		out.Dolphin = true
	}
	if s.JellyLeft > 0 {
		s.JellyLeft--
		out.BitePct -= e.JellyPct
		out.Jelly = true
	}
	if s.SchoolLeft > 0 && !out.Float && !legend { // 幸運浮標已經保證史詩：魚群經過留到下一竿（2026-12-28）
		s.SchoolLeft--
		out.RareBP += e.SchoolRareBP
		out.EpicBP += e.SchoolEpicBP
		out.School = true
	}
	if s.GullNext && !out.Float && !legend { // 幸運浮標已經保證史詩：海鷗指路（至少稀有）留到下一竿，不會白白用掉（2026-12-22）
		s.GullNext = false
		out.Gull = true
	}
	if s.RainbowNext {
		s.RainbowNext = false
		out.Rainbow = true
	}
	if now.Before(s.DealerUntil) {
		out.IcePct += e.DealerPct
		out.Dealer = true
	}
	s.TouristFish, s.TouristPrice = 0, 0 // 觀光客只等到下一竿
	return out
}

// KeepSchool 這一竿不用魚群經過，次數留到之後（大漁汛期間；2026-12-28）：沒有普通魚可以換掉時，
// 魚群加的稀有魚會擠掉史詩、傳說的機率。
func (s *State) KeepSchool(ci *CastItems) {
	if !ci.School {
		return
	}
	e := Current().Events
	s.SchoolLeft++
	ci.RareBP -= e.SchoolRareBP
	ci.EpicBP -= e.SchoolEpicBP
	ci.School = false
}

// Effects 把集魚燈的稀有度加成加到魚餌、天氣等加成上（回傳新的 map）。
func (ci CastItems) Effects(effects fishing.Effects) fishing.Effects {
	if ci.EpicBP == 0 && ci.LegendBP == 0 && ci.RareBP == 0 {
		return effects
	}
	out := fishing.Effects{}
	for k, v := range effects {
		out[k] = v
	}
	out["rare_bp"] += ci.RareBP
	out["epic_bp"] += ci.EpicBP
	out["legendary_bp"] += ci.LegendBP
	return out
}

// FloatRarity 幸運浮標：普通、稀有改成史詩（傳說維持）。
func FloatRarity(rarity string) string {
	if rarity == "common" || rarity == "rare" {
		return "epic"
	}
	return rarity
}

// RollBottle 釣到魚時擲漂流瓶（海岸、出航；小溪沒有）：撿到時回傳開出的道具代碼，沒撿到為 ""。
func RollBottle(spot int, rng func() float64) string {
	c := Current()
	bp := c.BottleCoastBP
	switch {
	case spot == fishing.SpotCreek:
		return ""
	case IsSea(spot):
		bp = c.BottleTripBP
	}
	if rng()*10_000 >= float64(bp) {
		return ""
	}
	return OpenBottle(rng)
}

// OpenBottle 打開一個漂流瓶：依權重開出道具代碼（漁會委託的獎勵也用這個）。
func OpenBottle(rng func() float64) string {
	c := Current()
	total := 0
	for _, w := range c.BottleWeights {
		total += w
	}
	r := rng() * float64(total)
	for i, w := range c.BottleWeights {
		if r < float64(w) {
			return BottleItems[i]
		}
		r -= float64(w)
	}
	return BottleItems[len(BottleItems)-1]
}

// RescueStatuses 保險扣救得回來的失敗（自己失誤或脫鉤；沒拉竿、放棄不算）。
var RescueStatuses = []string{"line_broken", "escaped", "slipped"}

// RescueRarities 玩家沒有選過時，保險扣只救這些稀有度的魚（2026-12-24：普通、稀有魚跑掉不會用掉）。
var RescueRarities = []string{"epic", "legendary"}

// ClipRarities 保險扣現在要救哪些稀有度（2026-12-27 使用者要求可以自己選；空的 = 都不救）。
func (s State) ClipRarities() []string {
	if s.ClipFor == nil {
		return RescueRarities
	}
	return s.ClipFor
}

// SetClipRarities 選保險扣要救哪些稀有度：依稀有度排好、去掉重複；有不認得的稀有度時回傳 false、不改。
func (s *State) SetClipRarities(rarities []string) bool {
	picked := []string{}
	for _, r := range fishing.Rarities {
		if slices.Contains(rarities, r) {
			picked = append(picked, r)
		}
	}
	for _, r := range rarities {
		if !slices.Contains(picked, r) {
			return false
		}
	}
	s.ClipFor = picked
	return true
}
