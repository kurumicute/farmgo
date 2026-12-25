package services

// 丟棄背包裡的東西（2026-12-25）：扣對庫存、不動金幣、全部成功或全部不動、不計入任務與排行、同時操作不會變負數。

import (
	"strings"
	"sync"
	"testing"

	"farmgm/internal/game/gameerr"
)

func (e *env) discardable(pid int64) map[string]DiscardStack {
	e.t.Helper()
	out := map[string]DiscardStack{}
	for _, x := range must[Backpack](e.t)(e.s.GetBackpack(e.ctx, pid)).DiscardStacks() {
		if _, dup := out[x.Key]; dup {
			e.t.Fatal("代碼重複", x.Key)
		}
		out[x.Key] = x
	}
	return out
}

func TestDiscard(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.exec("DELETE FROM inventory_items")
	e.giveStack(pid, "seed_wheat", "normal", "none", 30)
	e.giveStack(pid, "wheat", "normal", "none", 10)
	e.giveStack(pid, "wheat", "rare", "golden", 4)
	e.giveStack(pid, "bread", "good", "none", 3)
	e.giveStack(pid, "egg", "normal", "none", 5)
	e.giveStack(pid, "fertilizer", "normal", "none", 7)
	e.giveStack(pid, "stone", "normal", "none", 50)
	e.giveStack(pid, "fake_coin", "normal", "none", 2)
	e.exec(`INSERT INTO gamble_prizes (farm_id, item_code, quality, mutation, multiplier, quantity)
		SELECT id, 'wheat', 'rare', 'none', 5, 6 FROM farms WHERE player_id = $1`, pid)

	got := e.discardable(pid)
	prize := ""
	for k, x := range got {
		if x.Group == DiscardPrizes {
			prize = k
		}
	}
	for key, group := range map[string]string{"seed_wheat|normal|none": DiscardSeeds, "wheat|normal|none": DiscardProduce,
		"wheat|rare|golden": DiscardProduce, "bread|good|none": DiscardGoods, "egg|normal|none": DiscardGoods,
		"fertilizer|normal|none": DiscardItems, "stone|normal|none": DiscardMaterials, "fake_coin|normal|none": DiscardMaterials, prize: DiscardPrizes} {
		if got[key].Group != group {
			t.Errorf("%s 的分類是 %q", key, got[key].Group)
		}
	}
	if len(got) != 9 {
		t.Fatalf("%+v", got)
	}
	// 只有能換錢的才寫價錢
	for key, x := range got {
		sells := x.Group == DiscardProduce || x.Group == DiscardGoods || x.Group == DiscardPrizes || strings.HasPrefix(key, "fake_coin")
		if (x.Price > 0) != sells {
			t.Errorf("%s 價錢 %d", key, x.Price)
		}
	}

	gold := e.gold(pid)
	r := must[ActionResult](t)(e.s.Discard(e.ctx, pid, []DiscardPick{{"stone|normal|none", 45}, {"wheat|rare|golden", 4}, {prize, 2}, {"seed_wheat|normal|none", 30}}))
	for _, want := range []string{"已丟棄 4 種、共 81 個", "石塊 ×45", "小麥【稀有・黃金作物】 ×4", "（賭場 ×5） ×2", "小麥種子 ×30"} {
		if !strings.Contains(r.Message, want) {
			t.Errorf("沒有 %q：%s", want, r.Message)
		}
	}
	got = e.discardable(pid)
	if got["stone|normal|none"].Quantity != 5 || got[prize].Quantity != 4 || got["wheat|normal|none"].Quantity != 10 || len(got) != 7 {
		t.Fatalf("%+v", got)
	}
	if e.gold(pid) != gold {
		t.Fatal("丟棄不動金幣")
	}
	if n := e.scalar("SELECT count(*) FROM game_transactions WHERE event_type = 'use_item' AND description LIKE '丟棄 %' AND gold_delta = 0"); n != 4 {
		t.Fatal("每一種記一筆", n)
	}

	// 全部成功或全部不動：第二種數量不夠時，第一種也不丟
	for name, picks := range map[string][]DiscardPick{
		"數量不夠": {{"egg|normal|none", 1}, {"stone|normal|none", 6}},
		"獎品不夠": {{"egg|normal|none", 1}, {prize, 5}},
		"沒有這種": {{"egg|normal|none", 1}, {"iron_ore|normal|none", 1}},
		"數量 0": {{"egg|normal|none", 1}, {"stone|normal|none", 0}},
		"負數":   {{"egg|normal|none", 1}, {"stone|normal|none", -5}},
		"重複":   {{"egg|normal|none", 1}, {"egg|normal|none", 1}},
		"沒有勾選": {},
		"太多種":  make([]DiscardPick, MaxDiscardStacks+1),
	} {
		if _, err := e.s.Discard(e.ctx, pid, picks); err == nil {
			t.Errorf("%s：應該失敗", name)
		} else if _, ok := gameerr.As(err); !ok {
			t.Errorf("%s：要給玩家看得懂的原因：%v", name, err)
		}
	}
	if now := e.discardable(pid); now["egg|normal|none"].Quantity != 5 || now["stone|normal|none"].Quantity != 5 || now[prize].Quantity != 4 {
		t.Fatalf("失敗時全部不動 %+v", now)
	}

	// 別人的賭場獎品丟不到
	other := e.player()
	if _, err := e.s.Discard(e.ctx, other, []DiscardPick{{prize, 1}}); err == nil {
		t.Fatal("不能丟別人的東西")
	}
	e.invariant()
}

// 同時按好幾次（或同時販售）不會變成負數。
func TestDiscardConcurrent(t *testing.T) {
	e := setup(t)
	pid := e.rich()
	e.giveStack(pid, "stone", "normal", "none", 10)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.s.Discard(e.ctx, pid, []DiscardPick{{"stone|normal|none", 4}}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if left := e.discardable(pid)["stone|normal|none"].Quantity; ok != 2 || left != 2 {
		t.Fatal("成功", ok, "次，剩", left)
	}
}
