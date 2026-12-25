package market

// 收購單與每日官方收購（Go 版新增，2026-12-25 使用者要求，Migration 0070）。

import (
	"hash/fnv"
	"strconv"
)

const (
	// OfficialMinQty、OfficialMaxQty 官方收購一張的數量範圍：太貴的（總價買不到 OfficialMinQty 個）不收，便宜的最多收這麼多。
	OfficialMinQty = 4
	OfficialMaxQty = 200
)

// OfficialItem 官方收購可以收的物品與參考價。
type OfficialItem struct {
	Kind, Code string
	Ref        int
}

// OfficialOrder 一張官方收購。
type OfficialOrder struct {
	Slot, Qty, Price int
	Item             OfficialItem
}

// OfficialPrice 官方收購的單價（無條件進位）。
func (c *Config) OfficialPrice(ref int) int { return max(1, (ref*c.OfficialPct+99)/100) }

// OfficialOrders 這一天（day：台灣日期 2026-12-25）的官方收購：依序從 pools（例如作物、加工品、素材）各挑一種，同一天不重複。
// 只由日期決定，重算結果一樣。pools 內的順序要固定。
func (c *Config) OfficialOrders(day string, pools ...[]OfficialItem) []OfficialOrder {
	var out []OfficialOrder
	used := map[string]bool{}
	for slot := range c.OfficialCount {
		if len(pools) == 0 {
			break
		}
		var pool []OfficialItem
		for _, x := range pools[slot%len(pools)] {
			if x.Ref > 0 && !used[x.Code] && c.OfficialValue/c.OfficialPrice(x.Ref) >= OfficialMinQty {
				pool = append(pool, x)
			}
		}
		if len(pool) == 0 {
			continue
		}
		h := fnv.New64a()
		h.Write([]byte(day + "|" + strconv.Itoa(slot)))
		x := pool[int(h.Sum64()%uint64(len(pool)))]
		used[x.Code] = true
		price := c.OfficialPrice(x.Ref)
		out = append(out, OfficialOrder{Slot: slot, Item: x, Price: price, Qty: min(OfficialMaxQty, c.OfficialValue/price)})
	}
	return out
}

// OfficialShare 官方收購每人最多交幾個（無條件進位，至少 1 個）。
func (c *Config) OfficialShare(total int) int { return max(1, (total*c.OfficialSharePct+99)/100) }
