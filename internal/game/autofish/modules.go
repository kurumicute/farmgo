package autofish

// 自動釣魚機組件（2026-12-21 釣魚深化第 4 批，設計見「釣魚深化_流程圖.md」第 7 節）。
//
//   - 組件用零件（🔩 防鏽齒輪、⚙️ 防水馬達、💠 深海晶核，手動釣魚掉；有釣魚機時 NPC 訂單也會給，2026-12-23）＋金幣組裝，裝上就是永久的。
//   - 🧭 導航 I：可以去 🌊 海岸（速度照加速等級）；🧭 導航 II（要先有導航 I）：可以去 ⛵ 外海（還沒加速時 OffshoreMinutes 分鐘 1 條、
//     每條油錢 Fuel，不受出航冷卻限制，要裝深海誘餌以上）。釣魚機到不了深海。
//   - 海上（海岸、外海）釣到的魚售價只有 SeaPricePct%，❄️ 冷藏模組改成 ColdPricePct%；小溪照舊 100%。
//   - 🪱 省餌模組：每條 BaitSaverPct% 不消耗魚餌；🛢️ 省油模組：外海的油錢 −FuelSaverPct%。
//   - 裝了哪些組件、目前的釣點存在自動釣魚機 farm_tools.settings 的 modules、spot。

import (
	"slices"
	"time"

	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
)

// 組件代碼。
const (
	ModNav1      = "nav1"       // 🧭 導航模組 I：海岸
	ModBaitSaver = "bait_saver" // 🪱 省餌模組
	ModFuelSaver = "fuel_saver" // 🛢️ 省油模組
	ModNav2      = "nav2"       // 🧭 導航模組 II：外海
	ModCold      = "cold"       // ❄️ 冷藏模組
)

// ModuleOrder 組件的顯示順序（設定的各個清單也依這個順序）。
var ModuleOrder = []string{ModNav1, ModBaitSaver, ModFuelSaver, ModNav2, ModCold}

var moduleNames = map[string]string{
	ModNav1: "🧭 導航模組 I", ModBaitSaver: "🪱 省餌模組", ModFuelSaver: "🛢️ 省油模組", ModNav2: "🧭 導航模組 II", ModCold: "❄️ 冷藏模組",
}

// PartOrder 零件的顯示順序。
var PartOrder = []string{exploration.FishGearPart, exploration.FishMotor, exploration.FishCore}

var partEmoji = map[string]string{exploration.FishGearPart: "🔩", exploration.FishMotor: "⚙️", exploration.FishCore: "💠"}

// ModuleLabel 組件的表情＋名稱。
func ModuleLabel(code string) string { return moduleNames[code] }

// PartLabel 零件的表情＋名稱。
func PartLabel(code string) string { return partEmoji[code] + " " + exploration.Materials[code].Name }

// ModuleCost 組件的金幣與零件（零件依 PartOrder，數量 0 的不列）。
func ModuleCost(code string) (gold int, parts map[string]int) {
	i := slices.Index(ModuleOrder, code)
	if i < 0 {
		return 0, nil
	}
	c := Current()
	parts = map[string]int{}
	for j, n := range []int{c.ModuleGears[i], c.ModuleMotors[i], c.ModuleCores[i]} {
		if n > 0 {
			parts[PartOrder[j]] = n
		}
	}
	return c.ModulePrices[i], parts
}

// ModuleDesc 組件的效果（數值來自目前的設定）。
func ModuleDesc(code string) (format string, args []any) {
	c := Current()
	switch code {
	case ModNav1:
		return "釣魚機可以去 🌊 海岸", nil
	case ModBaitSaver:
		return "每條 %d%% 不消耗魚餌", []any{c.BaitSaverPct}
	case ModFuelSaver:
		return "外海的油錢 −%d%%", []any{c.FuelSaverPct}
	case ModNav2:
		return "釣魚機可以去 ⛵ 外海（每 %d 分鐘 1 條，加速滿級 %d 分鐘；每條油錢 %s）", []any{c.OffshoreMinutes,
			OffshoreFastest(), numfmt.Comma(c.Fuel)}
	case ModCold:
		return "海上釣到的魚售價 %d%% → %d%%", []any{c.SeaPricePct, c.ColdPricePct}
	}
	return "", nil
}

// AssembleError 現在能不能組裝這個組件（have：零件的持有數量；可以時回傳 nil）。
func AssembleError(code string, installed []string, gold int, have map[string]int) error {
	if !slices.Contains(ModuleOrder, code) {
		return gameerr.Validationf("這不是可以組裝的組件。")
	}
	if slices.Contains(installed, code) {
		return gameerr.New(gameerr.AlreadyExists, "%s已經裝上了。", ModuleLabel(code))
	}
	if code == ModNav2 && !slices.Contains(installed, ModNav1) {
		return gameerr.Validationf("要先裝 🧭 導航模組 I 才能裝導航模組 II。")
	}
	price, parts := ModuleCost(code)
	for _, p := range PartOrder {
		if have[p] < parts[p] {
			return gameerr.New(gameerr.InsufficientItems, "%s不夠：要 %d 個，目前 %d 個。", PartLabel(p), parts[p], have[p])
		}
	}
	if gold < price {
		return gameerr.New(gameerr.InsufficientGold, "金幣不足：要 %s，目前只有 %s。", numfmt.Comma(price), numfmt.Comma(gold))
	}
	return nil
}

// NeededParts 還沒裝的組件需要的零件（全部裝好的零件就不再掉）。
func NeededParts(installed []string) map[string]bool {
	need := map[string]bool{}
	for _, m := range ModuleOrder {
		if slices.Contains(installed, m) {
			continue
		}
		_, parts := ModuleCost(m)
		for p := range parts {
			need[p] = true
		}
	}
	return need
}

// OrderParts NPC 訂單給的零件（2026-12-23）：機率 OrderPartPct%，一次 OrderPartMin～OrderPartMax 個同一種零件。
// 只給還沒裝的組件用得到、而且還沒湊齊的（have：持有數量），缺越多的越容易給；都湊齊了就不再給。沒給時回傳 ""。
func OrderParts(installed []string, have map[string]int, rng func() float64) (string, int) {
	c := Current()
	lack := map[string]int{}
	total := 0
	for _, m := range ModuleOrder {
		if slices.Contains(installed, m) {
			continue
		}
		_, parts := ModuleCost(m)
		for p, n := range parts {
			lack[p] += n
		}
	}
	for _, p := range PartOrder {
		lack[p] = max(0, lack[p]-have[p])
		total += lack[p]
	}
	if total == 0 || int(rng()*100) >= c.OrderPartPct {
		return "", 0
	}
	n := c.OrderPartMin + min(c.OrderPartMax-c.OrderPartMin, int(rng()*float64(c.OrderPartMax-c.OrderPartMin+1)))
	at := min(total-1, int(rng()*float64(total)))
	for _, p := range PartOrder {
		if at < lack[p] {
			return p, min(n, lack[p])
		}
		at -= lack[p]
	}
	return "", 0
}

// SpotUnlocked 這些組件能不能讓釣魚機去這個釣點（小溪一定可以；深海不行）。
func SpotUnlocked(installed []string, spot int) bool {
	switch spot {
	case fishing.SpotCreek:
		return true
	case fishing.SpotCoast:
		return slices.Contains(installed, ModNav1)
	case fishing.SpotOffshore:
		return slices.Contains(installed, ModNav2)
	}
	return false
}

// SpotInterval 釣魚機在這個釣點多久釣 1 條：外海以 OffshoreMinutes 為準，照加速等級同比例縮短（取整數分鐘；
// 2026-12-24 之前固定不變，加速滿級時還不如海岸）。
func SpotInterval(spot, speedLevel int) time.Duration {
	normal := Interval(speedLevel)
	if spot != fishing.SpotOffshore {
		return normal
	}
	c := Current()
	minutes := numfmt.Round(float64(c.OffshoreMinutes) * normal.Minutes() / float64(c.IntervalMinutes))
	return time.Duration(max(1, minutes)) * time.Minute
}

// OffshoreFastest 加速滿級時，外海幾分鐘 1 條。
func OffshoreFastest() int {
	return int(SpotInterval(fishing.SpotOffshore, len(Current().SpeedIntervals)).Minutes())
}

// PricePct 釣魚機在這個釣點釣到的魚售價 %（小溪 100）。
func PricePct(installed []string, spot int) int {
	if spot == fishing.SpotCreek {
		return 100
	}
	if slices.Contains(installed, ModCold) {
		return Current().ColdPricePct
	}
	return Current().SeaPricePct
}

// FuelPerFish 這個釣點每條的油錢（只有外海）。
func FuelPerFish(installed []string, spot int) int {
	if spot != fishing.SpotOffshore {
		return 0
	}
	fuel := Current().Fuel
	if slices.Contains(installed, ModFuelSaver) {
		fuel = numfmt.Round(float64(fuel) * float64(100-Current().FuelSaverPct) / 100)
	}
	return fuel
}

// BaitSaverPct 每條不消耗魚餌的機率 %（沒裝省餌模組時 0）。
func BaitSaverPct(installed []string) int {
	if slices.Contains(installed, ModBaitSaver) {
		return Current().BaitSaverPct
	}
	return 0
}
