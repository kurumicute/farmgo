// Package town 群組小鎮（Go 版新增，2026-11-29，設計見「群組小鎮_流程圖.md」）的純規則。
//
// 同一個主群組（farms.home_group_id）的玩家捐金幣蓋小鎮建築，建好後整個群組有加成（以虛擬活動加進生效中的活動，
// 和委託板、天氣相同，共用活動的加成上限）。建築靠「維護基金」每次扣一週維持運轉：剩不到 24 小時、基金夠就續一週；
// 到期時基金不夠就停工（加成消失），連續停工滿 StallDays 天降一級。捐出的金幣直接消失。
//
// 建造費依群組成員昨天的平均收入 B（2026-12-21 使用者要求，原本也看 S）、維護費依群組的基準銷售額 S
// （最近 7 天作物銷售額與最近 28 天週平均取大的，每週一結算）計算：
//
//	建造費（升到 Lv.n）= max(最低建造費 × 倍率^(n−1), B × 建造費率 × 倍率^(n−1))
//	維護費（每 7 天）  = max(最低建造費 × 倍率^(n−1) × 最低維護比例, S × 維護比例 × 該等級的加成) × 維護費倍率
//
// B = 主群組是這個群組的農場，昨天（台灣日期）「淨賺金幣」（farm_daily_stats.net_gold，負的算 0）的平均。
// 預設建造費率 9441（萬分比）：Lv.1～10 合計約 B × 107（使用者要求：讓收入最高的群組合計約 1,000 萬）。
//
// 維護基金從 2026-12-19（Migration 0059）起是整個小鎮共用一份（town_funds）：捐一次就給所有建築用，
// 每棟建築到期時各自從共用基金扣自己的維護費；上限是 FundWeeks 次「所有蓋好的建築維護費合計」。
//
// 數值可在管理網站「群組小鎮」調整（featurecfg key = ConfigKey）。
package town

import (
	"fmt"
	"math"
	"sort"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/events"
)

// 建築代碼（town_buildings.code 的 CHECK）。
const (
	Market   = "market"
	Windmill = "windmill"
	Lab      = "lab"
	Shrine   = "shrine"
	SeedLab  = "seedlab" // 種子實驗室（2026-12-19，Migration 0059）
)

// FundCode 捐進共用維護基金、每週自動捐款時記的代碼（town_donations.code、town_autopay.code；不是建築）。
const FundCode = "fund"

// FundName 共用維護基金的名稱（捐款紀錄、交易說明）。
const FundName = "維護基金"

// FundEmoji 共用維護基金的圖示。
const FundEmoji = "🔧"

// Label 捐款紀錄等處顯示的名稱與圖示：建築代碼或 FundCode。
func Label(code string) (name, emoji string) {
	if code == FundCode {
		return FundName, FundEmoji
	}
	d, _ := Find(code)
	return d.Name, d.Emoji
}

// MaxLevel 最高等級（資料庫 CHECK level BETWEEN 0 AND 10）。
const MaxLevel = 10

// RenewBefore 運轉剩下不到這麼久、基金又夠時就先續約，不會有空檔。
const RenewBefore = 24 * time.Hour

// 動態（town_logs.kind）。
const (
	LogBuilt     = "built"
	LogUpgrade   = "upgrade"
	LogStall     = "stall"
	LogRestart   = "restart"
	LogDowngrade = "downgrade"
	LogPause     = "pause"  // 投票暫停（2026-12-19）
	LogResume    = "resume" // 投票恢復
)

// 投票（town_votes.action）。
const (
	VotePause  = "pause"
	VoteResume = "resume"
)

// 捐款用途（town_donations.kind）。
const (
	KindUpgrade = "upgrade"
	KindUpkeep  = "upkeep"
)

// Def 一棟建築的定義。
type Def struct {
	Code, Name, Emoji string
	Effect            string // 對應的活動效果欄位（events.Effects）
	BP                bool   // 效果是萬分比（品質、突變）；否則是百分比
	EventID           int64  // 虛擬活動 ID（負數；委託板用 -2～-4）
	Plot              int    // 小鎮圖上的地皮（0～5，左上起由左到右）
}

// Defs 所有建築（顯示順序）。研究所、豐收祭壇、種子實驗室可以在設定關閉（open_lab／open_shrine／open_seedlab）。
// 種子實驗室的加成是育苗與雜交（不是活動效果），Effect 只用來區分，不會經 events.BonusOf 加總。
var Defs = []Def{
	{Market, "市集", "🏪", "sell_price_pct", false, -10, 0},
	{Windmill, "風車", "🌬️", "grow_reduction_pct", false, -11, 1},
	{Lab, "研究所", "🔬", "quality_bonus_bp", true, -12, 2},
	{Shrine, "豐收祭壇", "⛩️", "mutation_bonus_bp", true, -13, 3},
	{SeedLab, "種子實驗室", "🧪", "lab_clone_bp", true, -14, 4},
}

// Find 依代碼找建築。
func Find(code string) (Def, bool) {
	for _, d := range Defs {
		if d.Code == code {
			return d, true
		}
	}
	return Def{}, false
}

// Open 目前開放的建築（依顯示順序）。
func Open() []Def {
	c := Current()
	out := make([]Def, 0, len(Defs))
	for _, d := range Defs {
		if c.Buildings[d.Code].Open {
			out = append(out, d)
		}
	}
	return out
}

// IsOpen 這棟建築是否開放。
func IsOpen(code string) bool { return Current().Buildings[code].Open }

// EffectOf 這棟建築在 level 級的加成（百分比或萬分比；Lv.0 = 0）。
func EffectOf(code string, level int) int {
	if level <= 0 {
		return 0
	}
	b, ok := Current().Buildings[code]
	if !ok || len(b.Effects) == 0 {
		return 0
	}
	return b.Effects[min(level, len(b.Effects))-1]
}

// SeedLabCrossBP 種子實驗室 level 級的雜交成功率加成（萬分比）= 育苗加成 × SeedLabCrossPct%。
func SeedLabCrossBP(level int) int {
	return EffectOf(SeedLab, level) * Current().SeedLabCrossPct / 100
}

// SeedLabThreeBP、SeedLabFourBP 種子實驗室 level 級的育苗 3 顆以上、4 顆機率加成（萬分比）= 2 顆加成 × 設定的 %。
func SeedLabThreeBP(level int) int { return EffectOf(SeedLab, level) * Current().SeedLabThreePct / 100 }

func SeedLabFourBP(level int) int { return EffectOf(SeedLab, level) * Current().SeedLabFourPct / 100 }

// SeedLabTimePct 種子實驗室 level 級的研究時間縮短（%）= 等級 × SeedLabTimePerLevel。
func SeedLabTimePct(level int) int {
	return max(0, level) * Current().SeedLabTimePerLevel
}

// EffectText level 級加成的說明，例如「作物售價 +3%」「澆水後生長時間 -4%」「品質機率 +1%」（Lv.0 是 0）。
func EffectText(code string, level int) string {
	value := EffectOf(code, level)
	switch code {
	case SeedLab: // 一律用同一個句型（英文翻譯以整句比對）
		return fmt.Sprintf("育苗得到 2 顆以上 +%s%%、3 顆以上 +%s%%、4 顆 +%s%% 的機率，雜交成功率 +%s%%、育苗／雜交／突變研究時間 -%d%%",
			bpText(value), bpText(SeedLabThreeBP(level)), bpText(SeedLabFourBP(level)), bpText(SeedLabCrossBP(level)), SeedLabTimePct(level))
	case Market:
		return fmt.Sprintf("作物售價 +%d%%", value)
	case Windmill:
		return fmt.Sprintf("澆水後生長時間 -%d%%", value)
	case Lab:
		return fmt.Sprintf("種下的作物品質機率 +%s%%", bpText(value))
	case Shrine:
		return fmt.Sprintf("種下的作物突變機率 +%s%%", bpText(value))
	}
	return ""
}

func bpText(bp int) string {
	if bp%100 == 0 {
		return fmt.Sprint(bp / 100)
	}
	return fmt.Sprintf("%g", float64(bp)/100)
}

// Event 這棟建築在 level 級的加成（虛擬活動）。
func (d Def) Event(level int) *events.Event {
	v := EffectOf(d.Code, level)
	e := &events.Event{ID: d.EventID, Name: fmt.Sprintf("群組小鎮・%s Lv.%d", d.Name, level), Description: EffectText(d.Code, level),
		SellPricePct: 100, ScheduleType: "once", Enabled: true, CreatedBy: "town", TownLevel: level}
	switch d.Code {
	case Market:
		e.SellPricePct = 100 + v
	case Windmill:
		e.GrowReductionPct = v
	case Lab:
		e.QualityBonusBP = v
	case Shrine:
		e.MutationBonusBP = v
	case SeedLab:
		e.LabCloneBP, e.LabThreeBP, e.LabFourBP = v, SeedLabThreeBP(level), SeedLabFourBP(level)
		e.LabCrossBP, e.LabTimePct = SeedLabCrossBP(level), SeedLabTimePct(level)
	}
	return e
}

// ---------- 費用 ----------

func growth(level int) float64 {
	return math.Pow(float64(Current().GrowthPct)/100, float64(max(level, 1)-1))
}

func round(x float64) int { return int(math.Round(x)) }

// MinBuild 升到 level 級的最低建造費。
func MinBuild(level int) int { return round(float64(Current().MinBuild) * growth(level)) }

// BuildCost 升到 level 級的建造費（base：建造費基準 B，成員昨天的平均收入）。有設定建造費合計上限（MaxTotal）、
// 依 B 算出的 Lv.1～10 合計超過上限時，各級按比例壓低（不低於最低建造費）。
func BuildCost(code string, level int, base int) int {
	b := Current().Buildings[code]
	raw := func(l int) int { return max(MinBuild(l), round(float64(base)*float64(b.BuildBP)/10000*growth(l))) }
	cost := raw(level)
	if b.MaxTotal <= 0 {
		return cost
	}
	total := 0
	for l := 1; l <= MaxLevel; l++ {
		total += raw(l)
	}
	if total <= b.MaxTotal {
		return cost
	}
	return max(MinBuild(level), round(float64(cost)*float64(b.MaxTotal)/float64(total)))
}

// TotalBuildCost Lv.1～10 的建造費合計（依 B；含合計上限）。
func TotalBuildCost(code string, base int) int { return BuildCostUpTo(code, MaxLevel, base) }

// BuildCostUpTo Lv.1～level 的建造費合計（依 B；含合計上限）。
func BuildCostUpTo(code string, level, base int) int {
	total := 0
	for l := 1; l <= min(level, MaxLevel); l++ {
		total += BuildCost(code, l, base)
	}
	return total
}

// Upkeep level 級的維護費（每 RunDays 天；Lv.0 = 0）。
func Upkeep(code string, level int, sales int) int {
	if level <= 0 {
		return 0
	}
	c := Current()
	b := c.Buildings[code]
	unit := 100.0
	if d, _ := Find(code); d.BP {
		unit = 10000
	}
	floor := float64(MinBuild(level)) * float64(c.MinUpkeepPct) / 100
	cost := max(floor, float64(sales)*float64(b.UpkeepPct)/100*float64(EffectOf(code, level))/unit)
	return round(cost * float64(c.UpkeepScale) / 100)
}

// BaseSales 基準銷售額：最近 7 天作物銷售額與最近 28 天的週平均取大的。
func BaseSales(last7, last28 int) int { return max(last7, last28/4, 0) }

// ---------- 建築狀態 ----------

// Building 一棟建築目前的狀態（對應 town_buildings 的一列）。Target = 0 表示還沒開始募集。
type Building struct {
	GroupID     int64
	Code        string
	Level       int
	ActiveUntil *time.Time
	StallFrom   *time.Time
	Progress    int
	Target      int
	TargetUntil *time.Time
	BaseSales   int
	BaseWeek    *time.Time
	PausedAt    *time.Time // 投票暫停的時間（nil = 沒有暫停；2026-12-19）
	// BuildBase 建造費基準 B：成員昨天的平均淨賺金幣（2026-12-21）。不存資料庫，服務層讀取建築時填入。
	BuildBase int
}

// Log 結算或捐款時發生的動態（寫進 town_logs）。
type Log struct {
	Code, Kind string
	Level      int
	At         time.Time
}

// Active 是否運轉中（有加成）。
func (b *Building) Active(now time.Time) bool {
	return b.Level > 0 && b.ActiveUntil != nil && b.ActiveUntil.After(now)
}

// Paused 是否已投票暫停：已經付過的運轉期照常運轉，到期後不續約（不扣維護費），也不會停工降級。
func (b *Building) Paused() bool { return b.PausedAt != nil }

// Stalled 是否停工中（蓋好了但沒有運轉，而且不是投票暫停的）。
func (b *Building) Stalled(now time.Time) bool { return b.Level > 0 && !b.Active(now) && !b.Paused() }

// Upkeep 目前等級的維護費。
func (b *Building) Upkeep() int { return Upkeep(b.Code, b.Level, b.BaseSales) }

// Pause 投票通過暫停：之後不續約；停工中的建築不再往降級倒數。
func (b *Building) Pause(now time.Time) Log {
	b.PausedAt, b.StallFrom = ptrTime(now), nil
	return Log{b.Code, LogPause, b.Level, now}
}

// Resume 投票通過恢復：已經不在運轉的建築從現在開始算（基金夠就馬上續約，不夠就從現在開始停工倒數）。
func (b *Building) Resume(now time.Time) Log {
	b.PausedAt, b.StallFrom = nil, nil
	if !b.Active(now) {
		b.ActiveUntil = ptrTime(now)
	}
	return Log{b.Code, LogResume, b.Level, now}
}

// VoteAction 現在對這棟建築投票的用途：暫停中投「恢復」，否則投「暫停」。
func (b *Building) VoteAction() string {
	if b.Paused() {
		return VoteResume
	}
	return VotePause
}

// VotesNeeded 投票通過需要的票數：設定的票數，小鎮成員（主群組是這個群組的農場）比較少時全部成員都投就通過。
func VotesNeeded(members int) int { return max(1, min(Current().VoteNeeded, members)) }

// ---------- 共用維護基金 ----------

// TotalUpkeep 所有蓋好、沒有暫停的建築每 RunDays 天的維護費合計。
func TotalUpkeep(list []*Building) int {
	total := 0
	for _, b := range list {
		if !b.Paused() {
			total += b.Upkeep() // Lv.0 是 0
		}
	}
	return total
}

// FundCap 共用維護基金的上限：FundWeeks 次所有蓋好的建築維護費合計（沒有蓋好的建築時 0）。
func FundCap(list []*Building) int { return Current().FundWeeks * TotalUpkeep(list) }

// FundRoom 共用維護基金還能存多少。
func FundRoom(list []*Building, fund int) int { return max(0, FundCap(list)-fund) }

// Ordered 依顯示順序排好的建築（map 裡沒有的略過）。
func Ordered(m map[string]*Building) []*Building {
	out := make([]*Building, 0, len(m))
	for _, d := range Defs {
		if b := m[d.Code]; b != nil {
			out = append(out, b)
		}
	}
	return out
}

// SettleAll 依顯示順序結算多棟建築（共用同一份基金；基金不夠時排前面的先續約）。
func SettleAll(list []*Building, fund *int, now time.Time) []Log {
	var logs []Log
	for _, b := range list {
		logs = append(logs, Settle(b, fund, now)...)
	}
	return logs
}

// AddFund 捐進共用維護基金：回傳實際收下的金額（超過上限的部分不收）與結算後的動態（停工的建築可能恢復運轉）。
func AddFund(list []*Building, fund *int, amount int, now time.Time) (int, []Log) {
	took := min(max(0, amount), FundRoom(list, *fund))
	*fund += took
	return took, SettleAll(list, fund, now)
}

// NextTarget 下一級的募集目標：已鎖定就用鎖定的，否則依目前的 B 計算（已是最高等級時回傳 0）。
func (b *Building) NextTarget() int {
	if b.Level >= MaxLevel {
		return 0
	}
	if b.Target > 0 {
		return b.Target
	}
	return BuildCost(b.Code, b.Level+1, b.BuildBase)
}

// UpgradeRoom 升級募集還差多少。
func (b *Building) UpgradeRoom() int { return max(0, b.NextTarget()-b.Progress) }

// DowngradeAt 停工中時，下一次降級的時間（不是停工中時回傳 nil）。
func (b *Building) DowngradeAt(now time.Time) *time.Time {
	if !b.Stalled(now) {
		return nil
	}
	from := now
	if b.StallFrom != nil {
		from = *b.StallFrom
	} else if b.ActiveUntil != nil {
		from = *b.ActiveUntil
	}
	at := from.Add(time.Duration(Current().StallDays) * 24 * time.Hour)
	return &at
}

func ptrTime(t time.Time) *time.Time { return &t }

func runFor() time.Duration { return time.Duration(Current().RunDays) * 24 * time.Hour }

// complete 升級募集達標：等級 +1、清除募集，運轉至少到 now + RunDays（不疊加），清除停工。
func (b *Building) complete(now time.Time) Log {
	b.Level++
	b.Progress = max(0, b.Progress-b.Target)
	b.Target, b.TargetUntil = 0, nil
	until := now.Add(runFor())
	if b.ActiveUntil == nil || b.ActiveUntil.Before(until) {
		b.ActiveUntil = ptrTime(until)
	}
	b.StallFrom = nil
	kind := LogUpgrade
	if b.Level == 1 {
		kind = LogBuilt
	}
	return Log{b.Code, kind, b.Level, now}
}

// lockTarget 依目前的 B 鎖定下一級的目標 LockDays 天。
func (b *Building) lockTarget(now time.Time) {
	b.Target = BuildCost(b.Code, b.Level+1, b.BuildBase)
	b.TargetUntil = ptrTime(now.Add(time.Duration(Current().LockDays) * 24 * time.Hour))
}

// Settle 依時間結算（不含自動捐款）：續約（從共用基金 fund 扣這棟的維護費）、停工、降級、目標鎖定到期重算。可以重複呼叫。
func Settle(b *Building, fund *int, now time.Time) []Log {
	c := Current()
	var logs []Log
	for range 4 * MaxLevel { // 每一輪只做一件事；上限只是防呆
		if b.Level > 0 && !b.Paused() { // 投票暫停的建築不續約、不停工、不降級
			upkeep := b.Upkeep()
			active := b.Active(now)
			if *fund >= upkeep && (b.ActiveUntil == nil || b.ActiveUntil.Sub(now) < RenewBefore) {
				start := now
				if active {
					start = *b.ActiveUntil
				} else {
					logs = append(logs, Log{b.Code, LogRestart, b.Level, now})
				}
				*fund -= upkeep
				b.ActiveUntil, b.StallFrom = ptrTime(start.Add(runFor())), nil
				continue
			}
			if !active {
				if b.StallFrom == nil {
					from := now
					if b.ActiveUntil != nil {
						from = *b.ActiveUntil
					}
					b.StallFrom = ptrTime(from)
					logs = append(logs, Log{b.Code, LogStall, b.Level, from})
					continue
				}
				if at := b.StallFrom.Add(time.Duration(c.StallDays) * 24 * time.Hour); !at.After(now) {
					b.Level--
					b.Target, b.TargetUntil = 0, nil // 目標的等級不同了，下次捐款再依新的等級鎖定（進度保留）
					logs = append(logs, Log{b.Code, LogDowngrade, b.Level, at})
					if b.Level == 0 {
						b.ActiveUntil, b.StallFrom = nil, nil
					} else {
						b.StallFrom = ptrTime(at)
					}
					continue
				}
			}
		}
		if b.Target > 0 && b.TargetUntil != nil && !b.TargetUntil.After(now) {
			b.lockTarget(now) // 鎖定期限到了還沒蓋完：依新的 B 重算（進度保留）
			if b.Progress >= b.Target {
				logs = append(logs, b.complete(now))
			}
			continue
		}
		break
	}
	return logs
}

// ApplyUpgrade 升級募集的捐款（金額已經檢查過、扣過金幣之前呼叫）：回傳實際收下的金額（超過剩餘目標的部分不收）與動態。
// 維護基金的捐款用 AddFund。
func ApplyUpgrade(b *Building, fund *int, amount int, now time.Time) (int, []Log) {
	if b.Level >= MaxLevel {
		return 0, nil
	}
	var logs []Log
	if b.Target == 0 {
		b.lockTarget(now)
	}
	took := min(amount, max(0, b.Target-b.Progress))
	b.Progress += took
	if b.Progress >= b.Target {
		logs = append(logs, b.complete(now))
	}
	return took, append(logs, Settle(b, fund, now)...)
}

// ---------- 自動捐款 ----------

// Split 依每人的額度比例分攤 need（caps：每人這次最多能扣多少，已取本週剩餘額度與身上金幣的較小值）。
// 額度總和不夠時每人扣滿；否則依比例分攤，餘數給小數部分最大的人（同分時排前面的優先），每人不超過額度。
func Split(need int, caps []int) []int {
	out := make([]int, len(caps))
	total := 0
	for _, c := range caps {
		total += max(c, 0)
	}
	if need <= 0 || total == 0 {
		return out
	}
	if total <= need {
		for i, c := range caps {
			out[i] = max(c, 0)
		}
		return out
	}
	type rem struct{ i, frac int }
	var rems []rem
	used := 0
	for i, c := range caps {
		if c <= 0 {
			continue
		}
		share := need * c / total
		out[i] = share
		used += share
		rems = append(rems, rem{i, need*c - share*total})
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].frac > rems[b].frac })
	for k := 0; used < need && k < len(rems)*2; k++ {
		r := rems[k%len(rems)]
		if out[r.i] < caps[r.i] {
			out[r.i]++
			used++
		}
	}
	return out
}

// ---------- 建設點 ----------

// DefaultRedeemItems 建設點商店預設可以換的道具（顯示順序；管理網站可以改）。
var DefaultRedeemItems = []string{balance.ItemFertilizer, balance.ItemEarthworm, balance.ItemHourglass,
	balance.ItemStormGuard, balance.ItemSprinkler, balance.ItemFishFeed}

// RedeemItems 建設點商店目前可以換的道具（顯示順序）。
func RedeemItems() []string { return Current().RedeemItems }

// Points 可用的建設點。
func Points(donatedTotal, bonus, spent int) int {
	return max(0, donatedTotal/max(1, Current().GoldPerPoint)+bonus-spent)
}

// Bundle 一份兌換：要幾點、換幾個。商店價不超過 1 點的價值時 1 點換多個；否則換 1 個要多點。
func Bundle(price int) (points, qty int) {
	value := Current().PointValue
	if price <= 0 {
		return 1, 1
	}
	if price <= value {
		return 1, value / price
	}
	return (price + value - 1) / value, 1
}

// RankBonusPct 繁榮榜第 rank 名的建設點加碼（%；沒有加碼時 0）。
func RankBonusPct(rank int) int {
	c := Current()
	switch rank {
	case 1:
		return c.RankBonus[0]
	case 2:
		return c.RankBonus[1]
	case 3:
		return c.RankBonus[2]
	}
	return 0
}

// ---------- 時間 ----------

// WeekStart now 所在的台灣週一 00:00。
func WeekStart(now time.Time) time.Time {
	local := now.In(clock.TaipeiTZ)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// Complete 募集達標升一級（2026-12-21 建造費改價的一次性調整用；一般捐款經 ApplyUpgrade）。
func (b *Building) Complete(now time.Time) Log { return b.complete(now) }

// LockTarget 依目前的 B 鎖定下一級的目標 LockDays 天（2026-12-21 建造費改價的一次性調整用）。
func (b *Building) LockTarget(now time.Time) { b.lockTarget(now) }
