package race

import "sort"

// ---------- 派彩 ----------

// Bet 一筆下注：押第 Lane 號選手 Amount 金。
type Bet struct {
	Lane   int
	Amount int64
}

// Settlement 一組的派彩結果。金幣守恆：下注合計 ＋ FromFund = 派彩合計 ＋ Burned ＋ ToFund。
type Settlement struct {
	Payouts  []int64 // 與 bets 同順序（0 = 沒押中）
	Total    int64   // 下注合計 T
	Burned   int64   // 抽成裡銷毀的部分＋捨去的零頭
	ToFund   int64   // 放進保底基金（抽成的另一部分；沒有人押中時含整個獎池）
	FromFund int64   // 獎池不夠付保底時，從保底基金拿出來的錢
}

// Cut T 的抽成（無條件捨去）。
func (c *Config) Cut(total int64) int64 { return total * int64(c.CutPct) / 100 }

// minProfit 押中第 rank 名的保底獲利（至少 1 金，押中一定拿回比本金多）。
func (c *Config) minProfit(rank int, amount int64) int64 {
	return max(1, amount*int64(c.MinMult[rank-1]-100)/100)
}

// Settle 依名次派彩。rankOf[lane] 是名次（1 起算）；只有前三名有獎金。
//  1. 抽成 CutPct%：CutBurnPct% 銷毀，其餘進保底基金；剩下的是可分配的獎池 D。
//  2. 押中前三名的人先拿回本金，再拿保底獲利（第 1／2／3 名本金 × MinMult − 100%）。
//  3. 剩下的錢照「本金 × 名次權重」分配；不夠付保底時差額從保底基金補（FromFund）。
//  4. 沒有人押中時，D 全部進保底基金。每個人捨去到整數，零頭銷毀。
func (c *Config) Settle(bets []Bet, rankOf map[int]int) Settlement {
	s := Settlement{Payouts: make([]int64, len(bets))}
	for _, b := range bets {
		s.Total += b.Amount
	}
	cut := c.Cut(s.Total)
	burnCut := cut * int64(c.CutBurnPct) / 100
	s.Burned, s.ToFund = burnCut, cut-burnCut
	pool := s.Total - cut

	var stake, needMin, weight int64
	for _, b := range bets {
		if r := rankOf[b.Lane]; r >= 1 && r <= 3 {
			stake += b.Amount
			needMin += c.minProfit(r, b.Amount)
			weight += b.Amount * int64(c.Weights[r-1])
		}
	}
	if stake == 0 {
		s.ToFund += pool
		return s
	}
	rest := pool - stake - needMin
	if rest < 0 {
		s.FromFund = -rest
		rest = 0
	}
	var paid int64
	for i, b := range bets {
		r := rankOf[b.Lane]
		if r < 1 || r > 3 {
			continue
		}
		extra := int64(0)
		if rest > 0 && weight > 0 {
			extra = mulDiv(rest, b.Amount*int64(c.Weights[r-1]), weight)
		}
		s.Payouts[i] = b.Amount + c.minProfit(r, b.Amount) + extra
		paid += s.Payouts[i]
	}
	// 零頭：可分配的錢（含從基金補的）扣掉實際付出的
	s.Burned += pool + s.FromFund - paid
	return s
}

// mulDiv a × b ÷ c（無條件捨去），避免中間值溢位。
func mulDiv(a, b, c int64) int64 {
	q, r := a/c, a%c
	return q*b + r*b/c
}

// ---------- 下注當下的檢查 ----------

// Feasible 每隻選手被押的金額 totals（含這一筆）時，最壞情況下（被押最多的三隻剛好跑進前三，
// 而且被押越多的名次越前面）獎池加上這一組的保底基金額度 quota，付不付得出所有人的本金＋保底獲利。
func (c *Config) Feasible(totals []int64, quota int64) bool {
	sorted := append([]int64(nil), totals...)
	sort.Slice(sorted, func(a, b int) bool { return sorted[a] > sorted[b] })
	var total int64
	for _, v := range totals {
		total += v
	}
	var need int64 // 以「% × 金」為單位，避免小數
	for k := 0; k < 3 && k < len(sorted); k++ {
		need += sorted[k] * int64(c.MinMult[k])
	}
	return need <= (total-c.Cut(total)+quota)*100
}

// MaxBet 在 totals 的狀況下，第 idx 隻選手最多還能再押多少（0 = 不能再押；limit 是這個人的上限）。
func (c *Config) MaxBet(totals []int64, idx int, quota, limit int64) int64 {
	if limit <= 0 {
		return 0
	}
	try := append([]int64(nil), totals...)
	ok := func(x int64) bool {
		try[idx] = totals[idx] + x
		return c.Feasible(try, quota)
	}
	if ok(limit) {
		return limit
	}
	lo, hi := int64(0), limit // ok(lo) 未必成立（目前的狀況就付不出來時回傳 0）
	if !ok(0) {
		return 0
	}
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if ok(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}
