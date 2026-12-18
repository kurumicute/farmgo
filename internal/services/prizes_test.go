package services

// 賭場獎品的販售（原本對應 Python tests/test_gamble.py；賭場 2026-12-18 移除，下注的測試一起刪掉，只留獎品）。

import (
	"testing"

	"farmgm/internal/game/gameerr"
)

func (e *env) prizes(pid int64) []PrizeView {
	e.t.Helper()
	return must[[]PrizeView](e.t)(e.a.ListPrizes(e.ctx, pid))
}

func TestSellPrizePriceAndOwnership(t *testing.T) {
	e := setup(t)
	pid := e.player()
	home := e.home(pid).ID
	// 賭場移除後不能再贏獎品：直接放一疊原本比大小贏到的獎品（稀有小麥 ×2 倍率 4 個）
	e.exec(`INSERT INTO gamble_prizes (farm_id, item_code, quality, mutation, multiplier, quantity)
		SELECT id, 'wheat', 'rare', 'none', 2, 4 FROM farms WHERE player_id = $1`, pid)
	prize := e.prizes(pid)[0]
	other := e.farmer("別人", home)
	_, err := e.a.SellPrize(e.ctx, other, prize.ID, 1) // 不能賣別人的獎品
	wantKind(t, err, gameerr.NotFound)
	gold := e.gold(pid)
	r := e.ok(e.a.SellPrize(e.ctx, pid, prize.ID, 3))
	if r.GoldDelta != 3*44 || e.gold(pid) != gold+132 {
		t.Fatalf("%+v", r)
	}
	if q := e.prizes(pid)[0].Quantity; q != 1 {
		t.Fatal(q)
	}
	_, err = e.a.SellPrize(e.ctx, pid, prize.ID, 2)
	wantKind(t, err, gameerr.InsufficientItems)
	e.invariant()
}
