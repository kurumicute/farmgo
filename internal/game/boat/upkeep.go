package boat

// 🔧 漁船保養（2026-12-21 釣魚深化 v10，第 9 批，設計第 22 節）：每出航 ServiceEvery 次（外海、深海、傳說海域一起算）
// 要保養一次才能再出航；費用看最後一次出航去哪裡（外海、深海）。保養費寫交易紀錄 buy_item。

import (
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
)

// 交易紀錄的 item_code（釣魚經濟儀表板分開統計，第 10 批）。
const (
	TripItemCode    = "fishing_trip" // 出航費（fishing_buy）
	ServiceItemCode = "boat_service" // 保養費（buy_item）
)

// UpkeepConfig 保養設定（管理網站「釣魚深化」卡片調整）。
type UpkeepConfig struct {
	Every int   // 每出航幾次要保養（0 = 不用保養）
	Fees  []int // 保養費：外海、深海
}

func upkeepDefaults() featurecfg.Value {
	return featurecfg.Value{"service_every": 10, "service_fees": []int{25_000, 75_000}}
}

func parseUpkeep(merged featurecfg.Value) (UpkeepConfig, error) {
	var u UpkeepConfig
	var err error
	if u.Every, err = featurecfg.IntValue(merged["service_every"], "每出航幾次要保養（0 = 不用保養）", 0, 1_000); err != nil {
		return u, err
	}
	u.Fees, err = featurecfg.IntList(merged["service_fees"], "保養費（外海、深海）", 0, 1_000_000_000, 2, 2)
	return u, err
}

func encodeUpkeep(u UpkeepConfig, out featurecfg.Value) {
	out["service_every"], out["service_fees"] = u.Every, u.Fees
}

// NeedsService 出航次數到了，要保養才能再出航。
func (s State) NeedsService() bool {
	every := Current().Upkeep.Every
	return every > 0 && s.TripsSinceService >= every
}

// ServiceFee 這次保養的費用（最後一次出航去深海、傳說海域就付深海的價錢）。
func (s State) ServiceFee() int {
	fees := Current().Upkeep.Fees
	if s.TripSpot == fishing.SpotAbyss || s.TripSpot == fishing.SpotLegend {
		return fees[1]
	}
	return fees[0]
}

// TripsBeforeService 還能出航幾次就要保養（0 = 不用保養）。
func (s State) TripsBeforeService() int {
	every := Current().Upkeep.Every
	if every <= 0 {
		return 0
	}
	return max(0, every-s.TripsSinceService)
}
