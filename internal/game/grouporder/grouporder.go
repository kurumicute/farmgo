// Package grouporder 群組合作訂單（Go 版新增，2026-12-06 使用者要求「NPC 訂單多一個能多人完成的訂單」；Migration 0053）。
//
//   - 每個群組同時最多一張：客人要 Lines 種物品、數量很多，DurationHours 小時內大家一起交。交齊或逾時後
//     CooldownHours 小時，有人打開頁面時才產生下一張（不需要背景工作）。
//   - 物品從「大家都種得出來」的東西挑：當季、商店買得到種子的作物（呼叫端傳入 eligible：代碼 → 基準售價）。
//   - 總量依群組近 ActiveDays 天有玩的人數：每人 ValuePerMember 金幣的物品（人數以 MinMembers～MaxMembers 計），平均分給每一種。
//   - 交貨的條件是價值（2026-12-23 使用者要求）：優良以上的每個算比較多，馬上拿的金幣也比較多。
//   - 交貨：每交一個馬上拿它的價值 × PayPct%（記成 sell，和 NPC 訂單相同）。
//   - 交齊：有交貨的人各自領完成獎勵 = 自己交的基準價值 × BonusPct%，交的價值達 FlatMinValue 再加 FlatBonus
//     （記成 quest_reward，不算「淨賺金幣」）。ClaimDays 天內可以領。逾時沒交齊只有交貨時已拿的金幣。
//   - 只交自己的東西，不會把金幣或物品轉給別人，小號沒辦法拿來洗錢。
//   - 交齊後整個群組 BuffHours 小時有 BuffCount 種增益（數值同委託板的三種，由訂單 ID 決定哪幾種；2026-12-17 玩家建議，
//     2026-12-25 使用者要求 1 種 → 2 種，並且可以和委託板的同一種增益疊加）。前後兩張合作訂單的同一種只算一次。
//     不寫資料庫：由 group_orders 的 status = 'done' 與 ended_at 推算。
package grouporder

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/game/events"
	"farmgm/internal/game/questboard"
)

const (
	DurationHours  = 48 // 2026-12-25 使用者要求 24 → 48（102 張過期、只完成 38 張，過期的平均只有 2 人交貨）
	ActiveDays     = 7  // 人數只算近幾天有玩的成員（2026-12-25；以前連不玩的成員也算）
	NoticeHours    = 6  // 到期前幾小時還沒交齊就私訊提醒（reminder.KindCoop）
	CooldownHours  = 2
	Lines          = 3
	ValuePerMember = 1_200
	MinMembers     = 3
	MaxMembers     = 10
	MinQty         = 10
	MaxQty         = 999
	PayPct         = 120
	BonusPct       = 50
	FlatBonus      = 300
	FlatMinValue   = 300
	ClaimDays      = 7
	BuffHours      = 12
	BuffCount      = 2 // 交齊後給幾種增益（不重複）
)

// BuffTiers 訂單交齊後給群組的 BuffCount 種增益（questboard.Tiers 的難度，依該順序）：由 SHA-256(訂單 ID) 決定，
// 同一張訂單永遠相同。第一種和 2026-12-25 以前只給一種時相同，更新時還在生效的增益不會不見。
func BuffTiers(orderID int64) []string {
	sum := sha256.Sum256(fmt.Appendf(nil, "grouporder-buff-%d", orderID))
	left := slices.Clone(questboard.Tiers)
	var got []string
	for i := range min(BuffCount, len(left)) {
		j := int(binary.BigEndian.Uint64(sum[i*8:i*8+8]) % uint64(len(left)))
		got = append(got, left[j])
		left = slices.Delete(left, j, j+1)
	}
	slices.SortFunc(got, func(a, b string) int { return slices.Index(questboard.Tiers, a) - slices.Index(questboard.Tiers, b) })
	return got
}

// buffEventOffset 合作訂單增益的虛擬活動 ID = 委託板同一種的 ID - 3（-5～-7），所以兩邊的同一種會疊加。
const buffEventOffset = 3

// BuffEvent 增益的虛擬活動：數值和委託板的同一種相同。
func BuffEvent(tier string) *events.Event {
	e := questboard.Buffs[tier].Event(tier)
	e.ID -= buffEventOffset
	e.Name, e.CreatedBy = "合作訂單增益・"+questboard.TierNames[tier], "grouporder"
	return e
}

// BuffUntil 交齊（ended）後增益的結束時間。
func BuffUntil(ended time.Time) time.Time { return ended.Add(BuffHours * time.Hour) }

// Client 下合作訂單的客人。
type Client struct {
	Code, Emoji, Name, Line string
}

// ClientOrder 客人的順序（依 rng 挑選）。
var ClientOrder = []string{"chief", "school", "captain", "festival"}

var Clients = map[string]Client{
	"chief":    {"chief", "👴", "村長 阿德", "村裡要辦豐收祭，糧食不夠，大家一起幫忙吧！"},
	"school":   {"school", "👩‍🏫", "小學老師 美玲", "全校的營養午餐要用的食材，拜託各位農夫了！"},
	"captain":  {"captain", "🧔", "船長 老錨", "遠洋航行要帶大量補給，靠你們了！"},
	"festival": {"festival", "🎪", "市集主辦人 小晴", "週末大市集的攤位都在等貨，一起把它填滿！"},
}

// Line 一種物品：要多少（以普通品質計的數量）、已經交了多少。
type Line struct {
	Code      string `json:"code"`
	Qty       int    `json:"qty"`
	Delivered int    `json:"delivered"` // 實際交了幾個（所有品質）
	// Points 已經交的價值，以「百分之一個普通品質」計（普通 100、優良 120…；2026-12-23 條件從數量改成價值）。
	// 之前交的沒有記，讀取用 Progress。
	Points int `json:"points,omitempty"`
}

// Progress 已經交的價值（百分之一個普通品質）；2026-12-23 之前交的每個以普通品質計。
func (l Line) Progress() int {
	if l.Points == 0 {
		return l.Delivered * 100
	}
	return l.Points
}

// Left 還差多少價值（百分之一個普通品質）。
func (l Line) Left() int { return max(0, l.Qty*100-l.Progress()) }

// Add 交了 units 個、價值 points。
func (l *Line) Add(units, points int) {
	l.Points = l.Progress() + points
	l.Delivered += units
}

// Done 全部交齊。
func Done(lines []Line) bool {
	return len(lines) > 0 && !slices.ContainsFunc(lines, func(l Line) bool { return l.Left() > 0 })
}

// Find 物品在第幾項（-1 = 不需要）。
func Find(lines []Line, code string) int {
	return slices.IndexFunc(lines, func(l Line) bool { return l.Code == code })
}

func pick(n int, u float64) int { return min(n-1, max(0, int(u*float64(n)))) }

// Generate 產生一張訂單的客人與物品；eligible 是可以要的物品 → 基準售價，members 是近 ActiveDays 天有玩的人數。
// 可以要的物品不到 1 種時回傳 false。
func Generate(eligible map[string]int, members int, rng func() float64) (string, []Line, bool) {
	var codes []string
	for code, price := range eligible {
		if price > 0 {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return "", nil, false
	}
	slices.Sort(codes) // map 的順序不固定，先排序，相同的亂數才會得到相同的結果
	client := ClientOrder[pick(len(ClientOrder), rng())]
	n := min(Lines, len(codes))
	perLine := ValuePerMember * min(MaxMembers, max(MinMembers, members)) / n
	var lines []Line
	for range n {
		i := pick(len(codes), rng())
		code := codes[i]
		codes = slices.Delete(codes, i, i+1)
		price := eligible[code]
		qty := min(MaxQty, max(MinQty, (perLine+price-1)/price))
		lines = append(lines, Line{Code: code, Qty: qty})
	}
	return client, lines, true
}

// Value 價值 points（百分之一個普通品質）換算成金幣。
func Value(price, points int) int { return price * points / 100 }

// Pay 交出價值 points（百分之一個普通品質；基準售價 price）馬上拿到的金幣。
func Pay(price, points int) int { return price * points * PayPct / 10_000 }

// Bonus 交齊後的完成獎勵（value = 自己交的基準價值）。
func Bonus(value int) int {
	if value <= 0 {
		return 0
	}
	b := value * BonusPct / 100
	if value >= FlatMinValue {
		b += FlatBonus
	}
	return b
}

// Expires 訂單的到期時間。
func Expires(created time.Time) time.Time { return created.Add(DurationHours * time.Hour) }

// NextAt 上一張結束後，下一張最早出現的時間。
func NextAt(ended time.Time) time.Time { return ended.Add(CooldownHours * time.Hour) }

// Claimable 交齊的訂單在 ended 之後還能不能領獎。
func Claimable(ended, now time.Time) bool { return now.Before(ended.AddDate(0, 0, ClaimDays)) }
