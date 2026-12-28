package boat

// ⛵ 組隊出航（Go 版新增，2026-12-22 使用者要求，設計見「組隊出航_流程圖.md」v3；資料庫的部分在 services/party.go）。
//
//   - 1～MaxCrew 人（含船長；傳說海域另外設定）搭同一艘船出航，不限群組（2026-12-25）；每個人都付出航費，農場等級要到（FarmLevel(NeedLevel)）。
//   - 船長要有能去的船（外海 Lv.3、深海 Lv.5、傳說海域 Lv.6，不用保養、不在整備中），或用 1 張 🎫 出航券。出航券用在組隊（一個人也能組隊），
//     無視出航冷卻（2026-12-27 使用者要求）；每天的次數照算。
//   - 單人、組隊共用每天次數與冷卻（沒有船的人也算在自己的漁船狀態裡）。
//   - 釣到的魚先進共用魚艙（容量看船長的魚艙等級），回航後結算：最貴的一條給釣到的人，其他賣掉，船員的 SharePct% 給船長。
//     船長開船時可以改收 ShareLowPct%（2026-12-27 使用者要求；只有這兩種可以選）。

import (
	"time"

	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/numfmt"
)

// 出航券的代碼（素材背包；不能買、不能上架）。來源：管理網站「調整背包」、每週拍賣的出航補給箱、週末釣魚大賽前三名（2026-12-27）。
const (
	ItemTicketOffshore = exploration.FishTicketOffshore
	ItemTicketAbyss    = exploration.FishTicketAbyss
	ItemTicketLegend   = exploration.FishTicketLegend // 🌠 傳說海域（2026-12-28）
)

// HoldItemCode 升級魚艙的交易紀錄 item_code（buy_item）。
const HoldItemCode = "boat_hold"

// PartyConfig 組隊出航設定（管理網站「釣魚深化」卡片調整）。
type PartyConfig struct {
	MaxCrew        int   // 一艘船最多幾個人（含船長）
	RecruitMinutes int   // 招募幾分鐘沒出發就自動解散
	GraceMinutes   int   // 回航後最多再等幾分鐘就結算（還有人在拉魚時）
	SharePct       int   // 船員賣魚的幾 % 給船長
	ShareLowPct    int   // 船長可以改選的低分成 %
	HoldBase       int   // 魚艙基礎容量
	HoldStep       int   // 魚艙每級多幾格
	HoldPrices     []int // 魚艙各級價格（長度 = 最高等級）
	ResultDays     int   // 結算畫面保留幾天
}

func partyDefaults() featurecfg.Value {
	return featurecfg.Value{"party_max_crew": 6, "party_recruit_minutes": 20, "party_grace_minutes": 5, "party_share_pct": 10, "party_share_low_pct": 1,
		"hold_base": 200, "hold_step": 50, "hold_prices": []int{50_000, 100_000, 200_000, 400_000, 800_000, 1_000_000},
		"party_result_days": 7}
}

func parseParty(merged featurecfg.Value) (PartyConfig, error) {
	var c PartyConfig
	var err error
	for _, f := range []intField{
		{"party_max_crew", "組隊出航最多幾個人（含船長）", 1, 10, &c.MaxCrew},
		{"party_recruit_minutes", "組隊招募幾分鐘沒出發就解散", 1, 1440, &c.RecruitMinutes},
		{"party_grace_minutes", "回航後最多再等幾分鐘就結算", 0, 60, &c.GraceMinutes},
		{"party_share_pct", "船員賣魚分給船長的 %", 0, 100, &c.SharePct},
		{"party_share_low_pct", "船長可以改選的低分成 %", 0, 100, &c.ShareLowPct},
		{"hold_base", "共用魚艙基礎容量", 1, 10_000, &c.HoldBase},
		{"hold_step", "共用魚艙每級多幾格", 0, 10_000, &c.HoldStep},
		{"party_result_days", "結算畫面保留幾天", 1, 90, &c.ResultDays},
	} {
		if *f.ptr, err = featurecfg.IntValue(merged[f.key], f.label, f.low, f.high); err != nil {
			return c, err
		}
	}
	c.HoldPrices, err = featurecfg.IntList(merged["hold_prices"], "共用魚艙各級價格", 1, priceMax, 1, 20)
	return c, err
}

func encodeParty(c PartyConfig, out featurecfg.Value) {
	out["party_max_crew"], out["party_recruit_minutes"], out["party_grace_minutes"] = c.MaxCrew, c.RecruitMinutes, c.GraceMinutes
	out["party_share_pct"], out["party_share_low_pct"], out["party_result_days"] = c.SharePct, c.ShareLowPct, c.ResultDays
	out["hold_base"], out["hold_step"], out["hold_prices"] = c.HoldBase, c.HoldStep, c.HoldPrices
}

// Share 船長選的分成 %：平常是 SharePct，low 是比較低的那一種（不會比 SharePct 高）。
func (c PartyConfig) Share(low bool) int {
	if low {
		return min(c.ShareLowPct, c.SharePct)
	}
	return c.SharePct
}

// ---------- 船與出航券 ----------

// NeedLevel 出航到這個釣點要的漁船等級（出航券算同樣的等級）。
func NeedLevel(spot int) int {
	switch spot {
	case fishing.SpotAbyss:
		return LevelAbyss
	case fishing.SpotLegend:
		return LevelLegend
	}
	return LevelOffshore
}

// CaptainFarmLevel 當船長要的農場等級（就是那一級漁船要的農場等級，和單人出航相同）。
func CaptainFarmLevel(spot int) int { return FarmLevel(NeedLevel(spot)) }

// CrewLevelCut 上別人的船時，農場等級門檻比船長低幾級（2026-12-22 使用者要求；單人出航、船長不變）。
const CrewLevelCut = 2

// CrewFarmLevel 上別人的船要的農場等級：船長的門檻減 CrewLevelCut（最低 Lv.1）；傳說海域另外設定（2026-12-28 使用者要求 Lv.13）。
func CrewFarmLevel(spot int) int {
	if spot == fishing.SpotLegend {
		return min(CaptainFarmLevel(spot), Current().Legend.CrewLevel)
	}
	return max(1, CaptainFarmLevel(spot)-CrewLevelCut)
}

// Ticket 這個釣點的出航券代碼。
func Ticket(spot int) string {
	switch spot {
	case fishing.SpotAbyss:
		return ItemTicketAbyss
	case fishing.SpotLegend:
		return ItemTicketLegend
	}
	return ItemTicketOffshore
}

// OwnBoatReady 自己的船現在能不能開去這個釣點（等級夠、不用保養、不在整備中）。
func (s State) OwnBoatReady(spot int, now time.Time) bool {
	return SpotUnlocked(s.Level, spot) && !s.NeedsService() && !s.Cooling(now)
}

// CaptainShip 船長這次開的船：能用自己的船就用（ticket = false），不行（沒船、要保養、整備中）但有出航券時用券；
// 兩個都沒有時回傳錯誤。
func (s State) CaptainShip(spot, tickets int, now time.Time) (level int, ticket bool, err error) {
	need := NeedLevel(spot)
	switch {
	case s.OwnBoatReady(spot, now):
		return s.Level, false, nil
	case tickets > 0: // 出航券的船至少是 need 級；船長自己的船更好（只是要保養、整備中）時，全船照船長的船算（2026-12-26）
		return max(need, s.Level), true, nil
	case SpotUnlocked(s.Level, spot) && s.Cooling(now):
		return 0, false, s.coolingError(now)
	case SpotUnlocked(s.Level, spot):
		return 0, false, gameerr.Validationf("🔧 漁船出航 %d 次了，要先保養（%s 金幣）才能再出航。", s.TripsSinceService, numfmt.Comma(s.ServiceFee()))
	}
	return 0, false, gameerr.Validationf("當船長去%s要漁船 %s，或 1 張%s。", fishing.SpotLabel(spot), Label(need), ItemLabel(Ticket(spot)))
}

// CrewError 能不能上船（船另外看 CaptainShip）：農場等級、次數、冷卻、魚餌、出航費。
// 船員（captain = false）的農場等級門檻低 CrewLevelCut 級，而且自己的漁船還在整備（冷卻）也能上別人的船；
// 每天的次數照算（2026-12-22 使用者要求）。船長有這個釣點的出航券（tickets）時也不看整備（2026-12-27 使用者要求）。
func (s State) CrewError(spot, farmLevel int, bait string, gold int, now time.Time, captain bool, tickets int) error {
	if !IsSea(spot) {
		return gameerr.Validationf("只有外海、深海、傳說海域要出航。")
	}
	need := CrewFarmLevel(spot)
	if captain {
		need = CaptainFarmLevel(spot)
	}
	if farmLevel < need {
		if captain {
			return gameerr.Validationf("當船長要農場 Lv.%d 才能去%s（目前 Lv.%d）。", need, fishing.SpotLabel(spot), farmLevel)
		}
		return gameerr.Validationf("去%s要農場 Lv.%d（目前 Lv.%d）。", fishing.SpotLabel(spot), need, farmLevel)
	}
	return s.tripCheck(spot, bait, gold, now, captain && tickets <= 0)
}

// DepartParty 組隊出發：每個人都算 1 次出航、開始冷卻；ownBoat 是開自己的船的船長（只有這個人要累計保養次數）。
func (s *State) DepartParty(spot int, storm bool, now time.Time, party int64, shipLevel int, ownBoat bool) {
	service := s.TripsSinceService
	s.Depart(spot, storm, now)
	if !ownBoat {
		s.TripsSinceService = service
	}
	s.Party, s.ShipLevel, s.PendingParty = party, shipLevel, 0
}

// OnParty 現在是不是組隊出航中（回傳隊伍編號；不是時為 0）。
func (s State) OnParty(now time.Time) int64 {
	if s.Party != 0 && s.OnTrip(now) {
		return s.Party
	}
	return 0
}

// LeaveTrip 提早下船：這次出航到現在為止（冷卻、今天的次數照算）。
func (s *State) LeaveTrip() { s.LeftTrip = s.TripStart }

// ShipLevelNow 現在用的船的等級：組隊出航中是自己的船和這艘船較高的那個。
func (s State) ShipLevelNow(now time.Time) int {
	if s.OnParty(now) != 0 {
		return max(s.Level, s.ShipLevel)
	}
	return s.Level
}

// ---------- 魚艙 ----------

// HoldMax 魚艙最高等級。
func HoldMax() int { return len(Current().Party.HoldPrices) }

// HoldCapacity 魚艙某一級的容量。
func HoldCapacity(level int) int {
	c := Current().Party
	return c.HoldBase + c.HoldStep*min(max(0, level), HoldMax())
}

// HoldPrice 升到 level 的價格（超出範圍時是 0）。
func HoldPrice(level int) int {
	if level < 1 || level > HoldMax() {
		return 0
	}
	return Current().Party.HoldPrices[level-1]
}

// HoldFarmLevel 買魚艙要的農場等級（能去外海的等級；不用有船，用出航券也用得到）。
func HoldFarmLevel() int { return CaptainFarmLevel(fishing.SpotOffshore) }

// HoldEnough 幾個人出航大約要多少格（設計文件的模擬：6 人約 360～465 條），給船長參考。
func HoldEnough(crew int) int { return crew * 70 }

// ---------- 分錢 ----------

// HoldFish 魚艙裡的一條魚（結算用）。
type HoldFish struct {
	ID     int64
	Farm   int64
	Price  int
	Weight int
}

// Share 一個人的結算。
type Share struct {
	Sold   int // 賣出（自己釣到、不含帶走的那條）
	Cut    int // 給船長的錢（船長是收到的合計）
	Payout int // 實拿
}

// BestFish 最貴的一條：價格最高；同價比重量，再同就比誰先釣到（編號小）。沒有魚時回傳 nil。
func BestFish(fish []HoldFish) *HoldFish {
	var best *HoldFish
	for i := range fish {
		f := &fish[i]
		if best == nil || f.Price > best.Price || f.Price == best.Price && (f.Weight > best.Weight ||
			f.Weight == best.Weight && f.ID < best.ID) {
			best = f
		}
	}
	return best
}

// Split 結算：最貴的一條不賣、不抽成；其他各算各的，船員的 pct%（這一趟船長選的 % 數，小數捨去）給船長。
func Split(fish []HoldFish, captain int64, pct int) (best *HoldFish, shares map[int64]Share) {
	best = BestFish(fish)
	shares = map[int64]Share{captain: {}}
	for _, f := range fish {
		s := shares[f.Farm]
		if best == nil || f.ID != best.ID {
			s.Sold += f.Price
		}
		shares[f.Farm] = s
	}
	boss := shares[captain]
	for farm, s := range shares {
		if farm == captain {
			continue
		}
		s.Cut = s.Sold * pct / 100
		s.Payout = s.Sold - s.Cut
		boss.Cut += s.Cut
		shares[farm] = s
	}
	boss.Payout = boss.Sold + boss.Cut
	shares[captain] = boss
	return best, shares
}
