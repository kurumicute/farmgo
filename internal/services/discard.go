package services

// 丟棄背包裡的東西（Go 版新增，2026-12-25 使用者要求）：種子、農產品、動物產品與加工品、道具、素材、賭場獎品都可以丟，
// 用來空出倉庫與素材背包。丟棄不退金幣也不能復原；工具、釣具不在背包的庫存裡，特殊種子（種子庫）與魚（魚簍）有自己的頁面。

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/inventory"
)

// MaxDiscardStacks 一次最多丟棄幾種東西（Discord 選單一次最多勾 25 項）。
const MaxDiscardStacks = 25

// 可以丟棄的分類（依背包頁的順序）。
const (
	DiscardSeeds     = "seeds"
	DiscardProduce   = "produce"
	DiscardGoods     = "goods"
	DiscardItems     = "items"
	DiscardPrizes    = "prizes"
	DiscardMaterials = "materials"
)

// DiscardStack 背包裡可以丟棄的一疊東西（同一物品、品質、突變）。
type DiscardStack struct {
	Key               string // 物品代碼|品質|突變；賭場獎品是「prize|編號」
	Group             string
	Code              string // 作物或物品代碼（顯示圖示用）
	Name              string
	Quality, Mutation string
	Multiplier        int // 賭場獎品的價值倍率（其他是 0）
	Quantity          int
	Price             int // 一個可以換到的金幣（農產品、動物產品、加工品、賭場獎品、假幣）；不能換錢的是 0
	item              string
	prizeID           int64
}

// DiscardStacks 背包裡可以丟棄的東西，依背包頁的順序。
func (b Backpack) DiscardStacks() []DiscardStack {
	var out []DiscardStack
	add := func(group string, lines []BackpackLine) {
		for _, x := range lines {
			s := DiscardStack{Group: group, Code: x.Code, Name: x.Name, Quality: x.Quality, Mutation: x.Mutation, Quantity: x.Quantity, item: x.Code}
			switch {
			case group == DiscardSeeds: // 種子的 Code 是作物代碼、Price 是買價，種子不能賣
				s.item = rules.SeedItemCode(x.Code)
			case group == DiscardProduce, group == DiscardGoods, x.Code == exploration.FakeCoin:
				s.Price = x.Price
			}
			s.Key = s.item + "|" + s.Quality + "|" + s.Mutation
			out = append(out, s)
		}
	}
	add(DiscardSeeds, b.Seeds)
	add(DiscardProduce, b.Produce)
	add(DiscardGoods, b.Goods)
	add(DiscardItems, b.Consumables)
	for _, x := range b.Prizes {
		out = append(out, DiscardStack{Key: fmt.Sprintf("prize|%d", x.ID), Group: DiscardPrizes, Code: x.CropCode,
			Name:       strings.TrimSuffix(x.Name, GeneticsLabel(x.Quality, x.Mutation)), // 品質與突變由 Label 加上（才能翻譯）
			Multiplier: x.Multiplier, Quantity: x.Quantity, Price: x.UnitPrice, item: x.ItemCode, prizeID: x.ID, Quality: x.Quality, Mutation: x.Mutation})
	}
	add(DiscardMaterials, b.Materials)
	return out
}

// DiscardPick 要丟棄的東西與數量。
type DiscardPick struct {
	Key      string
	Quantity int
}

// Discard 丟棄背包裡的東西：全部成功或全部不動。每一種記一筆 use_item 交易（說明寫「丟棄」，不動金幣；
// 這個類型不計入任務、競賽、成就與排行，不需要 Migration）。
func (s *GameService) Discard(ctx context.Context, playerID int64, picks []DiscardPick) (ActionResult, error) {
	if len(picks) == 0 {
		return ActionResult{}, gameerr.Validationf("請先勾選要丟棄的東西。")
	}
	if len(picks) > MaxDiscardStacks {
		return ActionResult{}, gameerr.Validationf("一次最多丟棄 %d 種東西。", MaxDiscardStacks)
	}
	seen := map[string]bool{}
	for _, p := range picks {
		if p.Quantity <= 0 { // 不限單次上限：最多就是背包裡有的數量
			return ActionResult{}, gameerr.Validationf("數量必須大於 0。")
		}
		if seen[p.Key] {
			return ActionResult{}, gameerr.Validationf("同一種東西重複勾選了，請重新勾選。")
		}
		seen[p.Key] = true
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		bp, err := BuildBackpack(ctx, t, farm, s.now(), nil)
		if err != nil {
			return ActionResult{}, err
		}
		stacks := bp.DiscardStacks()
		type done struct {
			DiscardStack
			n int
		}
		var list []done
		for _, p := range picks {
			i := slices.IndexFunc(stacks, func(x DiscardStack) bool { return x.Key == p.Key })
			if i < 0 {
				return ActionResult{}, gameerr.NotFoundf("背包裡已經沒有其中一種東西了（可能賣掉或用掉了），請重新勾選。")
			}
			x := stacks[i]
			ok := true
			if x.prizeID != 0 {
				tag, err := t.Exec(ctx, "UPDATE gamble_prizes SET quantity = quantity - $3, updated_at = now() WHERE id = $1 AND farm_id = $2 AND quantity >= $3",
					x.prizeID, farm.ID, p.Quantity)
				if err != nil {
					return ActionResult{}, err
				}
				ok = tag.RowsAffected() == 1
			} else if ok, err = inventory.Remove(ctx, t, farm.ID, x.item, p.Quantity, x.Quality, x.Mutation); err != nil {
				return ActionResult{}, err
			}
			if !ok {
				return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s", txf(ctx, "%s只剩 %d 個，請重新選擇數量。", x.Label(ctx), x.Quantity))
			}
			list = append(list, done{x, p.Quantity})
		}
		total := 0
		var names []string
		err = t.Bulk(ctx, func() error { // 交易紀錄合併成一次寫入
			for _, d := range list {
				total += d.n
				if len(names) < 10 {
					names = append(names, fmt.Sprintf("%s ×%d", d.Label(ctx), d.n))
				}
				if err := s.record(ctx, t, farm, rules.EvUseItem, truncRunes(fmt.Sprintf("丟棄 %s ×%d", d.Label(i18n.WithLang(ctx, i18n.Default)), d.n), 200),
					rec{ItemCode: d.item, Quantity: d.n, Quality: d.Quality, Mutation: d.Mutation}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🗑️ 已丟棄 %d 種、共 %d 個：%s", len(list), total, strings.Join(names, txt(ctx, "、")))
		if more := len(list) - len(names); more > 0 {
			msg += txf(ctx, "…還有 %d 種", more)
		}
		return result(msg, farm.Gold, 0, "", total), nil
	})
}

// Label 名稱加上品質、突變與賭場獎品的倍率，例如「小麥【稀有】」「西瓜（賭場 ×5）」。
func (x DiscardStack) Label(ctx context.Context) string {
	name := txt(ctx, x.Name) + GeneticsLabelLang(i18n.LangOf(ctx), x.Quality, x.Mutation)
	if x.Multiplier > 0 {
		name = txf(ctx, "%s（賭場 ×%d）", name, x.Multiplier)
	}
	return name
}
