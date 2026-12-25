package services

// 加工品的品質（Go 版新增，2026-12-23 使用者要求，Migration 0068）：各品質的作物都可以加工，成品的品質和原料相同，
// 售價依品質加成（和作物同一組倍率 QualityPricePct）。
//
//   - 有品質的原料：作物，以及用作物做的加工品（麵粉、果醬、蛋糕…）。動物產品、菇類、蜂蜜、山洞素材沒有品質，
//     和哪一種品質一起做都可以；配方裡沒有任何有品質的原料（起司、奶油…）時，成品只有普通品質。
//   - 做某個品質時，有品質的原料要用這個品質以上的（先扣品質低的），所以湊不滿一份時也能用更好的補，成品照選的品質。

import (
	"context"
	"slices"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/craftprice"
	"farmgm/internal/game/exploration"
	"farmgm/internal/repositories/inventory"
)

// craftedQuality 成品有沒有品質（原料裡有作物，或有品質的加工品）。
var craftedQuality = func() map[string]bool {
	recipeOf := map[string]balance.Recipe{}
	for _, rc := range balance.Recipes {
		recipeOf[rc.Output] = rc
	}
	out := map[string]bool{}
	var has func(code string, depth int) bool
	has = func(code string, depth int) bool {
		rc, crafted := recipeOf[code]
		if !crafted {
			return inputCrops[code]
		}
		if depth > 10 { // 防止配方循環
			return false
		}
		return slices.ContainsFunc(rc.InputOrder, func(in string) bool { return has(in, depth+1) })
	}
	for code := range recipeOf {
		out[code] = has(code, 0)
	}
	return out
}()

// GoodHasQuality 這個加工品有沒有品質之分。
func GoodHasQuality(code string) bool { return craftedQuality[code] }

// inputHasQuality 這個加工原料有沒有品質之分（只用來判斷配方裡的原料）。
func inputHasQuality(code string) bool {
	if craftprice.IsCrafted(code) {
		return craftedQuality[code]
	}
	return inputCrops[code]
}

// inputCrops 配方裡的作物原料（不是加工品、菇類、蜂蜜、山洞素材、動物產品的）。
var inputCrops = func() map[string]bool {
	products := map[string]bool{}
	for _, a := range balance.InitialAnimals {
		products[a.ProductCode] = true
	}
	out := map[string]bool{}
	for _, rc := range balance.Recipes {
		for _, in := range rc.InputOrder {
			_, good := balance.Goods[in]
			_, material := exploration.Materials[in]
			if !good && !material && !products[in] {
				out[in] = true
			}
		}
	}
	return out
}()

// inputQuality 做 quality 品質的訂單時，這個原料退回時的品質。
func inputQuality(code, quality string) string {
	if inputHasQuality(code) {
		return quality
	}
	return "normal"
}

// QualityPrice 普通品質的單價 → 這個品質的單價。
func QualityPrice(price int, quality string, s balance.GeneticsSettings) int {
	if quality == "" || quality == "normal" {
		return price
	}
	return price * s.QualityPricePct[quality] / 100
}

// stacksFrom 做 quality 品質時可以用的原料：有品質的原料只留這個品質以上的，沒有品質的原料不變。
func stacksFrom(stacks map[string][]inventory.Stack, quality string) map[string][]inventory.Stack {
	least := slices.Index(models.QualityCodes, quality)
	return filterStacks(stacks, func(q string) bool { return slices.Index(models.QualityCodes, q) >= least })
}

// stacksOnly 只用剛好是 quality 品質的原料（自動加工機：不會拿更好的來補）。
func stacksOnly(stacks map[string][]inventory.Stack, quality string) map[string][]inventory.Stack {
	return filterStacks(stacks, func(q string) bool { return q == quality })
}

func filterStacks(stacks map[string][]inventory.Stack, keep func(quality string) bool) map[string][]inventory.Stack {
	out := make(map[string][]inventory.Stack, len(stacks))
	for code, list := range stacks {
		if !inputHasQuality(code) {
			out[code] = list
			continue
		}
		for _, s := range list {
			if keep(s.Quality) {
				out[code] = append(out[code], s)
			}
		}
	}
	return out
}

// recipeCount 這些原料最多能做幾份（不套用單張訂單上限）。
func recipeCount(rc balance.Recipe, stacks map[string][]inventory.Stack) int {
	n := -1
	for _, item := range rc.InputOrder {
		if m := stackTotal(stacks[item]) / rc.Inputs[item]; n < 0 || m < n {
			n = m
		}
	}
	return max(0, n)
}

// RecipeQuality 一個配方可以做的一種品質。
type RecipeQuality struct {
	Quality string
	CanMake int // 最多幾份（單張訂單上限內）
	Pct     int // 售價與原料價值的倍率（%，普通 100）
}

// recipeQualities 這個配方現在值得列出的品質（由低到高）：有剛好這個品質的原料能做 1 份，
// 或用更好的補才湊得出來（只有更高品質的原料時，只列更高的品質，不會讓玩家誤做成低品質）。
func recipeQualities(rc balance.Recipe, stacks map[string][]inventory.Stack, s balance.GeneticsSettings) []RecipeQuality {
	var out []RecipeQuality
	for i, q := range models.QualityCodes {
		n := recipeCount(rc, stacksFrom(stacks, q))
		if n == 0 {
			break
		}
		if !GoodHasQuality(rc.Output) {
			return []RecipeQuality{{"normal", min(n, balance.CraftMaxQuantity), 100}}
		}
		better := 0
		if i+1 < len(models.QualityCodes) {
			better = recipeCount(rc, stacksFrom(stacks, models.QualityCodes[i+1]))
		}
		if recipeCount(rc, stacksOnly(stacks, q)) > 0 || n > better {
			pct := 100
			if q != "normal" {
				pct = s.QualityPricePct[q]
			}
			out = append(out, RecipeQuality{q, min(n, balance.CraftMaxQuantity), pct})
		}
	}
	return out
}

// usedAbove 依序扣 quantity 個時，會用到幾個比 quality 更好的。
func usedAbove(stacks []inventory.Stack, quantity int, quality string) int {
	base, n := slices.Index(models.QualityCodes, quality), 0
	for _, s := range stacks {
		take := min(s.Quantity, quantity)
		quantity -= take
		if slices.Index(models.QualityCodes, s.Quality) > base {
			n += take
		}
	}
	return n
}

// ---------- 貨單的價值（NPC 訂單、群組合作訂單；2026-12-23 使用者要求條件從數量改成價值） ----------
//
// 需要的價值 = 數量 × 普通品質的單價；交出去的每一個依品質倍率算價值，所以品質越好，需要的個數越少。
// 內部以「百分之一個普通品質」計（普通 100、優良 120、稀有 150、傳說 200），和浮動的單價無關：
// 之前產生的訂單不用轉換，交到一半時換價也不會少算。

// orderPile 一種物品可以拿來交貨的庫存（依扣除順序：品質低的先）。
type orderPile struct {
	stacks []inventory.Stack
	pct    map[string]int
}

func (p orderPile) worth(quality string) int { return max(1, p.pct[quality]) }

func (p orderPile) count() int { return stackTotal(p.stacks) }

// points 全部的價值（百分之一個普通品質）。
func (p orderPile) points() int { return p.pointsOf(p.count()) }

// pointsOf 依序交 units 個的價值。
func (p orderPile) pointsOf(units int) int {
	total := 0
	for _, s := range p.stacks {
		take := min(units, s.Quantity)
		total += take * p.worth(s.Quality)
		units -= take
	}
	return total
}

// prices 依序每一個的價值（金幣；price 是普通品質的單價），大鍋菜用。
func (p orderPile) prices(price int) []int {
	out := make([]int, 0, p.count())
	for _, s := range p.stacks {
		out = append(out, slices.Repeat([]int{price * p.worth(s.Quality) / 100}, s.Quantity)...)
	}
	return out
}

// unitsFor 依序要交幾個才會達到 need；全部交了還不夠時回傳全部的數量。
func (p orderPile) unitsFor(need int) int {
	units := 0
	for _, s := range p.stacks {
		if need <= 0 {
			break
		}
		w := p.worth(s.Quality)
		take := min(s.Quantity, (need+w-1)/w)
		units += take
		need -= take * w
	}
	return units
}

// orderPiles 每種物品可以拿來交貨的庫存（所有品質、orderMutations）。
func (r *RanchService) orderPiles(ctx context.Context, t *db.Tx, farmID int64, codes []string) (map[string]orderPile, error) {
	settings, err := r.geneticsSettings(ctx, t)
	if err != nil {
		return nil, err
	}
	stacks, err := itemStacks(ctx, t, farmID, codes, models.QualityCodes, orderMutations)
	if err != nil {
		return nil, err
	}
	out := make(map[string]orderPile, len(codes))
	for _, code := range codes {
		out[code] = orderPile{stacks[code], settings.QualityPricePct}
	}
	return out, nil
}
