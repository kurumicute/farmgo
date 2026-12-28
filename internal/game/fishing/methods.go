package fishing

// 釣法、潮汐與收尾（2026-12-21 釣魚深化 v9，第 7 批）。
//
// - 釣法：🎈 浮釣（上層的魚多）、⚓ 底釣（底層的魚多、巨物多、等比較久）、🎣 路亞（掠食魚多、不用魚餌、要裝假餌）。
//   釣法只改「同一個稀有度裡抽到哪種魚」，不改稀有度機率。
//   🌀 深海沒有上層的魚：浮釣改成懸在中層（中層的魚多；2026-12-28 之前深海不能浮釣）。魚群動向、傳說海域見 legend.go。
// - 潮汐：只有 🌊 海岸，依台灣時間每 3 小時換一次（0–3 點漲潮、3–6 點退潮…）。
// - 收尾：還要拉最後 1 下時，可以選 🥅 抄網（30 kg 以下，一定上岸、品相 +1）、🪝 魚鉤叉（30 kg 以上，一定上岸、品相 −1）
//   或 💪 直接拉起（品相不變、連竿 +2，重的魚可能掉）。都不多花回合。

import (
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/gameerr"
)

// 釣法代碼。
const (
	MethodFloat  = "float"
	MethodBottom = "bottom"
	MethodLure   = "lure"
)

var (
	Methods     = []string{MethodFloat, MethodBottom, MethodLure}
	MethodNames = map[string]string{MethodFloat: "🎈 浮釣", MethodBottom: "⚓ 底釣", MethodLure: "🎣 路亞"}
	// MethodHints 選單的說明。
	MethodHints = map[string]string{
		MethodFloat:  "上層的魚比較多；浮標最好判斷（深海是懸在中層釣）",
		MethodBottom: "底層的魚比較多、巨物比較多；上鉤比較慢，看竿尖判斷",
		MethodLure:   "掠食魚比較多、不用魚餌；要裝假餌，拉扯多 1 下",
	}
)

// ValidMethod 是不是釣法代碼（"" 當作浮釣）。
func ValidMethod(m string) bool { return m == "" || contains(Methods, m) }

// MethodOrDefault 沒選過釣法時用浮釣。
func MethodOrDefault(m string) string {
	if m == "" {
		return MethodFloat
	}
	return m
}

// MethodError 這個釣法在這個釣點、用這個魚餌能不能釣（"" 表示可以）。
func MethodError(method string, spot int, baitCode string) string {
	switch {
	case method == MethodLure && !IsLure(baitCode):
		return "🎣 路亞要裝假餌（🐟 路亞假餌或 🪝 鐵板假餌），請到釣具商店購買並裝備，或換回 🎈 浮釣、⚓ 底釣。"
	case method == MethodLure && baitCode == "lure_minnow" && spot >= SpotOffshore:
		return "出航用路亞要裝 🪝 鐵板假餌。"
	case method != MethodLure && IsLure(baitCode):
		return "假餌只能用 🎣 路亞釣法，請在釣魚中心切換釣法，或換回一般魚餌。"
	}
	return ""
}

// MethodConfig 釣法與潮汐的數值（管理網站「釣魚深化」可調，漁船設定的一部分）。
type MethodConfig struct {
	LayerWeight    int // 浮釣的上層魚、底釣的底層魚：權重倍數
	PredatorWeight int // 路亞的掠食魚：權重倍數
	LureOtherPct   int // 路亞的非掠食魚：權重 %
	BottomWaitPct  int // 底釣上鉤等待 +%
	LureWaitPct    int // 路亞上鉤等待 −%
	LurePulls      int // 路亞拉扯多幾下
	TideWeight     int // 漲潮魚、退潮魚在對的潮汐：權重倍數
	RisingRareBP   int // 漲潮：稀有 +（萬分比）
	RisingEpicBP   int // 漲潮：史詩 +（萬分比）
	FallingWaitPct int // 退潮：上鉤等待 −%
}

// MethodLabel 釣法在這個釣點的名稱：深海的浮釣是懸在中層，叫「懸浮釣」。
func MethodLabel(method string, spot int) string {
	if spot == SpotLegend {
		return BetNames[method]
	}
	if method == MethodFloat && spot == SpotAbyss {
		return "🎈 懸浮釣"
	}
	return MethodNames[method]
}

// FloatLayer 浮釣釣的水層：深海懸在中層，其他地方是上層。
func FloatLayer(spot int) string {
	if spot == SpotAbyss {
		return "mid"
	}
	return "top"
}

// FishWeight 同一個稀有度裡這條魚被抽到的權重（釣法、潮汐）。
func FishWeight(c MethodConfig, spot int, method, tide, layer string, predator bool, fishTide *string) float64 {
	w := 1.0
	switch method {
	case MethodFloat, "":
		if layer == FloatLayer(spot) {
			w *= float64(c.LayerWeight)
		}
	case MethodBottom:
		if layer == "bottom" {
			w *= float64(c.LayerWeight)
		}
	case MethodLure:
		if predator {
			w *= float64(c.PredatorWeight)
		} else {
			w *= float64(c.LureOtherPct) / 100
		}
	}
	if tide != "" && fishTide != nil && *fishTide == tide {
		w *= float64(c.TideWeight)
	}
	return w
}

// PickFishWeighted 同 PickFish，但同一個稀有度裡依權重抽（weigh 為 nil 時等於 PickFish，亂數用法也一樣）。
func PickFishWeighted[T any](fishByRarity map[string][]T, rarity string, rng RNG, weigh func(T) float64) (T, bool) {
	if weigh == nil {
		return PickFish(fishByRarity, rarity, rng)
	}
	idx := 0
	for i, r := range Rarities {
		if r == rarity {
			idx = i
		}
	}
	var order []string
	for i := idx; i >= 0; i-- {
		order = append(order, Rarities[i])
	}
	order = append(order, Rarities[idx+1:]...)
	for _, r := range order {
		pool := fishByRarity[r]
		if len(pool) == 0 {
			continue
		}
		total := 0.0
		for _, f := range pool {
			total += max(0, weigh(f))
		}
		if total <= 0 {
			return pool[min(len(pool)-1, int(rng()*float64(len(pool))))], true
		}
		point := rng() * total
		for _, f := range pool {
			point -= max(0, weigh(f))
			if point < 0 {
				return f, true
			}
		}
		return pool[len(pool)-1], true
	}
	var zero T
	return zero, false
}

// ---------- 潮汐 ----------

const (
	TideRising  = "rising"
	TideFalling = "falling"
	TideHours   = 3
)

// TideAt 海岸現在的潮汐與這次潮汐結束的時間（台灣時間 0–3、6–9、12–15、18–21 點漲潮，其他退潮）。
func TideAt(now time.Time) (string, time.Time) {
	local := now.In(clock.TaipeiTZ)
	block := local.Hour() / TideHours
	y, m, d := local.Date()
	end := time.Date(y, m, d, (block+1)*TideHours, 0, 0, 0, clock.TaipeiTZ)
	if block%2 == 0 {
		return TideRising, end
	}
	return TideFalling, end
}

// NextRising 下一次漲潮開始的時間（現在是漲潮時回傳這次結束後的下一次）。
func NextRising(now time.Time) time.Time {
	tide, end := TideAt(now)
	if tide == TideRising {
		return end.Add(TideHours * time.Hour)
	}
	return end
}

// TideLabel 潮汐的表情＋名稱。
func TideLabel(tide string) string {
	switch tide {
	case TideRising:
		return "🌊 漲潮"
	case TideFalling:
		return "🏖️ 退潮"
	}
	return ""
}

// ---------- 浮標判讀的畫面（依釣法） ----------

// NibbleTextFor 試探的畫面：浮釣看浮標、底釣看竿尖（文字比較像，比較難判斷）；路亞沒有試探。
func NibbleTextFor(method string, n int) string {
	if method == MethodBottom {
		if n <= 1 {
			return "📳 竿尖抖了一下…"
		}
		return "📳 竿尖又抖了一下…"
	}
	return NibbleText(n)
}

// BiteTextFor 真的咬住的畫面。
func BiteTextFor(method, bite string) string {
	switch method {
	case MethodBottom:
		return "📳 竿尖被拉彎了！"
	case MethodLure:
		return "✋ 手上一沉！"
	}
	return BiteText(bite)
}

// ---------- 收尾 ----------

const (
	FinishNet  = "net"  // 🥅 抄網
	FinishGaff = "gaff" // 🪝 魚鉤叉
	FinishHaul = "haul" // 💪 直接拉起
	NetMaxG    = 30_000 // 抄網裝得下的最大重量
)

var (
	FinishActions = []string{FinishNet, FinishGaff, FinishHaul}
	FinishNames   = map[string]string{FinishNet: "抄網", FinishGaff: "魚鉤叉", FinishHaul: "直接拉起"}
	FinishEmoji   = map[string]string{FinishNet: "🥅", FinishGaff: "🪝", FinishHaul: "💪"}
)

// HaulSlipPct 直接拉起時掉魚的機率：2 kg 以下 0%、10 kg 以下 10%、更重 30%。
func HaulSlipPct(weightG int) int {
	switch {
	case weightG <= 2_000:
		return 0
	case weightG <= 10_000:
		return 10
	}
	return 30
}

// CanFinish 現在能不能收尾：只剩最後 1 下、沒有竄動、沒有招式進行中。
func CanFinish(s State) bool {
	return s.Need > 0 && PullsLeft(s) == 1 && s.Shift == 0 && s.Dodge == nil && s.Move == "" && !s.CoilTwice
}

// FinishOptions 收尾可以選的方式（依重量：30 kg 以下抄網，以上魚鉤叉；都可以直接拉起）。
func FinishOptions(weightG int) []string {
	if weightG <= NetMaxG {
		return []string{FinishNet, FinishHaul}
	}
	return []string{FinishGaff, FinishHaul}
}

// FinishStars 收尾對品相的影響：抄網 +1、魚鉤叉 −1（1～3 顆）。
func FinishStars(stars int, finish string) int {
	switch finish {
	case FinishNet:
		return min(3, stars+1)
	case FinishGaff:
		return max(1, stars-1)
	}
	return stars
}

// Finish 最後 1 下收尾：抄網、魚鉤叉一定上岸；直接拉起依重量可能掉魚（算自己失誤）。
func Finish(state State, action string, weightG int, rng RNG) (State, string, error) {
	if !contains(FinishActions, action) || !contains(FinishOptions(weightG), action) {
		return state, "", gameerr.Validationf("現在不能這樣收尾。")
	}
	if !CanFinish(state) {
		return state, "", gameerr.Validationf("還沒到最後 1 下，先照提示拉扯。")
	}
	s := state
	s.DodgeAt = append([]int(nil), s.DodgeAt...)
	s.Turn++
	s.Finish = action
	if action == FinishHaul && rng()*100 < float64(HaulSlipPct(weightG)) {
		s.Mistakes++
		s.Last = &Last{Action: action, Intent: s.Intent, Text: "💪 直接拉起時魚甩了一下，掉回水裡了！"}
		return s, "slipped", nil
	}
	s.Progress = s.Need
	s.Distance = 0
	text := map[string]string{FinishNet: "🥅 用抄網穩穩撈起來了！", FinishGaff: "🪝 用魚鉤叉把大魚拉上來了！",
		FinishHaul: "💪 一口氣直接拉起來了！"}[action]
	s.Last = &Last{Action: action, Intent: s.Intent, Text: text}
	return s, "landed", nil
}
