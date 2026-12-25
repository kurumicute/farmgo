package services

// 商隊貿易（Go 版新增，2026-12-11，Migration 0056；路線、費用、掉落表在 game/caravan）。
//
// 出發：扣貨物與金幣、把這趟的結果擲好存進 farm_caravans.result；回來後領取才公布並發放。
// 結果在出發時就決定，倉庫放不下而領取失敗時，不能靠一直重按來重抽。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/expansion"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/treasure"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/catalog"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
)

// CaravanCargo 一種貨物與數量（也是 farm_caravans.cargo 的格式）。
type CaravanCargo struct {
	Code string `json:"code"`
	Qty  int    `json:"qty"`
}

// CaravanGood 可以載的貨物（普通品質；稀有品質與金色、變異不會被載走，比照加工原料）。
type CaravanGood struct {
	Code  string
	Name  string
	Have  int
	Price int // 目前市價
}

// CaravanTrip 一趟還沒領取的商隊。Robbed 等結果要領取才公布，這裡不帶。
type CaravanTrip struct {
	ID       int64
	Slot     int
	Route    string
	Cargo    []CaravanCargo
	Value    int64
	Guard    int
	DepartAt time.Time
	ReturnAt time.Time
	Ready    bool
}

// CaravanView 商隊頁。
type CaravanView struct {
	Now      time.Time
	Enabled  bool
	Level    int
	MinLevel int
	Gold     int
	Wagon    int
	Capacity int
	Slots    int
	Trips    []CaravanTrip // 依商隊位排序
	Goods    []CaravanGood // 價值高的在前
	Names    map[string]string
	Demand   map[string][]string // 路線 → 本週需求的貨物代碼
	Storm    bool                // 今天出發會遇到暴風
	Last     *CaravanTrip        // 上一次出發的路線、貨物與護衛（「重複上次」用；沒有出發過是 nil）
}

// AutoLoad 一鍵裝貨（2026-12-25）：本週需求的貨物優先，其餘價值高的在前，裝滿為止；
// 最後拿掉多載了也不會多抽一次獎的貨物。沒有貨物時回傳空的。
func (v CaravanView) AutoLoad(route string) []CaravanCargo {
	goods := slices.Clone(v.Goods)
	slices.SortStableFunc(goods, func(a, b CaravanGood) int {
		ha, hb := slices.Contains(v.Demand[route], a.Code), slices.Contains(v.Demand[route], b.Code)
		switch {
		case ha == hb:
			return b.Price - a.Price
		case ha:
			return -1
		}
		return 1
	})
	left := v.Capacity
	var cargo []CaravanCargo
	for _, g := range goods {
		if n := min(g.Have, left); n > 0 {
			cargo = append(cargo, CaravanCargo{Code: g.Code, Qty: n})
			left -= n
		}
	}
	draws, least := v.Quote(route, cargo, 0).Draws, caravan.Current().MinValue(route)
	for i := len(cargo) - 1; i >= 0; i-- {
		for cargo[i].Qty > 0 {
			cargo[i].Qty--
			if q := v.Quote(route, cargo, 0); q.Draws < draws || q.Value < least {
				cargo[i].Qty++
				break
			}
		}
		if cargo[i].Qty > 0 {
			break // 再前面的都比較值錢，拿掉一定會少抽
		}
		cargo = cargo[:i]
	}
	return cargo
}

// FreeSlot 空著的商隊位（0 = 沒有）。
func (v CaravanView) FreeSlot() int {
	for n := 1; n <= v.Slots; n++ {
		if !slices.ContainsFunc(v.Trips, func(t CaravanTrip) bool { return t.Slot == n }) {
			return n
		}
	}
	return 0
}

// CaravanQuote 一批貨物的價值與費用。
type CaravanQuote struct {
	Pieces int
	Value  int64
	Toll   int64
	Guard  int64
	Draws  int
}

// Cost 路費＋護衛費。
func (q CaravanQuote) Cost() int64 { return q.Toll + q.Guard }

// Quote 依頁面上的價格試算（出發時伺服器會用當下的價格重算一次）。
func (v CaravanView) Quote(route string, cargo []CaravanCargo, guard int) CaravanQuote {
	prices := make(map[string]int, len(v.Goods))
	for _, g := range v.Goods {
		prices[g.Code] = g.Price
	}
	return caravanQuote(route, cargo, guard, prices, v.Demand[route])
}

func caravanQuote(route string, cargo []CaravanCargo, guard int, prices map[string]int, demand []string) CaravanQuote {
	c := caravan.Current()
	var q CaravanQuote
	for _, x := range cargo {
		q.Pieces += x.Qty
		q.Value += c.ItemValue(prices[x.Code], x.Qty, slices.Contains(demand, x.Code))
	}
	q.Toll, q.Guard, q.Draws = c.Toll(q.Value), c.GuardFee(q.Value, guard), c.Draws(route, q.Value)
	return q
}

// caravanLoadable 可以載的貨物：作物、動物產品、加工品；增益道具（幸運香包等）是商隊的獎勵，不能載去換。
func caravanLoadable(code string, prices map[string]int) bool {
	return prices[code] > 0 && !slices.Contains(balance.BoostOrder, code) && !inventory.IsMaterial(code)
}

type caravanRow struct {
	ID         int64      `db:"id"`
	FarmID     int64      `db:"farm_id"`
	Slot       int        `db:"slot"`
	Route      string     `db:"route"`
	Cargo      []byte     `db:"cargo"`
	CargoValue int64      `db:"cargo_value"`
	GuardLevel int        `db:"guard_level"`
	Cost       int64      `db:"cost"`
	DepartAt   time.Time  `db:"depart_at"`
	ReturnAt   time.Time  `db:"return_at"`
	ClaimedAt  *time.Time `db:"claimed_at"`
	Result     []byte     `db:"result"`
}

const caravanCols = `id, farm_id, slot::int AS slot, route, cargo, cargo_value, guard_level::int AS guard_level,
	cost, depart_at, return_at, claimed_at, result`

func openCaravans(ctx context.Context, t *db.Tx, farmID int64) ([]caravanRow, error) {
	return db.QueryStructs[caravanRow](ctx, t, "SELECT "+caravanCols+
		" FROM farm_caravans WHERE farm_id = $1 AND claimed_at IS NULL ORDER BY slot", farmID)
}

func (r caravanRow) view(now time.Time) (CaravanTrip, error) {
	v := CaravanTrip{ID: r.ID, Slot: r.Slot, Route: r.Route, Value: r.CargoValue, Guard: r.GuardLevel, DepartAt: r.DepartAt,
		ReturnAt: r.ReturnAt, Ready: !now.Before(r.ReturnAt)}
	return v, json.Unmarshal(r.Cargo, &v.Cargo)
}

// Caravan 商隊頁的資料。
func (r *RanchService) Caravan(ctx context.Context, playerID int64) (CaravanView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (CaravanView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return CaravanView{}, err
		}
		c, now := caravan.Current(), r.now()
		v := CaravanView{Now: now, Enabled: c.Enabled, Level: farm.Level, MinLevel: c.MinLevel, Gold: farm.Gold, Wagon: farm.WagonLevel,
			Capacity: c.Capacity(farm.WagonLevel), Slots: farm.CaravanSlots, Demand: map[string][]string{},
			Storm: weather.Today(now).Code == weather.Storm}
		for _, route := range caravan.RouteOrder {
			v.Demand[route] = caravan.Demand(route, now)
		}
		rows, err := openCaravans(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		for _, row := range rows {
			trip, err := row.view(now)
			if err != nil {
				return v, err
			}
			v.Trips = append(v.Trips, trip)
		}
		last, err := db.QueryStruct[caravanRow](ctx, t, "SELECT "+caravanCols+" FROM farm_caravans WHERE farm_id = $1 ORDER BY id DESC LIMIT 1", farm.ID)
		if err != nil {
			return v, err
		}
		if last != nil {
			trip, err := last.view(now)
			if err != nil {
				return v, err
			}
			v.Last = &trip
		}
		if v.Names, err = catalog.ItemNames(ctx, t); err != nil {
			return v, err
		}
		prices, err := r.unitSellPrices(ctx, t)
		if err != nil {
			return v, err
		}
		list, err := inventory.ListItems(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		have := map[string]int{}
		for _, it := range list {
			if it.Quality == "normal" && slices.Contains(CraftMutations, it.Mutation) && caravanLoadable(it.ItemCode, prices) {
				have[it.ItemCode] += it.Quantity
			}
		}
		for code, n := range have {
			v.Goods = append(v.Goods, CaravanGood{Code: code, Name: ItemName(code, v.Names), Have: n, Price: prices[code]})
		}
		slices.SortFunc(v.Goods, func(a, b CaravanGood) int {
			if a.Price != b.Price {
				return b.Price - a.Price
			}
			return strings.Compare(a.Code, b.Code)
		})
		return v, nil
	})
}

// DepartCaravan 出發：扣貨物、路費與護衛費。maxCost 是玩家在畫面上看到的費用——市價剛好變動讓費用變貴時不出發，請玩家重新確認。
func (r *RanchService) DepartCaravan(ctx context.Context, playerID int64, route string, cargo []CaravanCargo, guard int, maxCost int64) (ActionResult, error) {
	if !slices.Contains(caravan.RouteOrder, route) {
		return ActionResult{}, gameerr.Validationf("沒有這條路線。")
	}
	if guard < 0 || guard > caravan.GuardMax {
		return ActionResult{}, gameerr.Validationf("護衛等級要是 0～%d。", caravan.GuardMax)
	}
	if len(cargo) == 0 {
		return ActionResult{}, gameerr.Validationf("還沒有選擇貨物。")
	}
	c := caravan.Current()
	pieces, seen := 0, map[string]bool{}
	for _, x := range cargo {
		if x.Qty < 1 || x.Qty > c.Capacity(caravan.WagonMaxLevel) || seen[x.Code] {
			return ActionResult{}, gameerr.Validationf("貨物的數量不正確。")
		}
		seen[x.Code] = true
		pieces += x.Qty
	}
	info := caravan.Routes[route]
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !c.Enabled {
			return ActionResult{}, gameerr.Validationf("商隊貿易目前暫停出發，已經出發的商隊仍然可以領取。")
		}
		if need := c.UnlockLevel(route); farm.Level < need {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能前往%s（目前 Lv.%d）。", need, info.Name, farm.Level)
		}
		if limit := c.Capacity(farm.WagonLevel); pieces > limit {
			return ActionResult{}, gameerr.Validationf("馬車最多載 %d 件貨物，目前選了 %d 件。", limit, pieces)
		}
		open, err := openCaravans(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		slot := 0
		for n := 1; n <= farm.CaravanSlots && slot == 0; n++ {
			if !slices.ContainsFunc(open, func(x caravanRow) bool { return x.Slot == n }) {
				slot = n
			}
		}
		if slot == 0 {
			return ActionResult{}, gameerr.Validationf("所有商隊都還沒回來或還沒領取。")
		}
		prices, err := r.unitSellPrices(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		parts := make([]string, len(cargo))
		for i, x := range cargo {
			if !caravanLoadable(x.Code, prices) {
				return ActionResult{}, gameerr.Validationf("這種物品不能當商隊的貨物。")
			}
			parts[i] = fmt.Sprintf("%s ×%d", txt(ctx, ItemName(x.Code, names)), x.Qty)
		}
		now := r.now()
		q := caravanQuote(route, cargo, guard, prices, caravan.Demand(route, now))
		if least := c.MinValue(route); q.Value < least {
			return ActionResult{}, gameerr.Validationf("貨物太少了：前往%s的貨物價值至少要 %s（目前 %s）。", info.Name, numfmt.Comma(int(least)), numfmt.Comma(int(q.Value)))
		}
		cost := int(q.Cost())
		if int64(cost) > maxCost {
			return ActionResult{}, gameerr.Validationf("市價剛剛變動，費用變成 %s 金幣，請重新確認後再出發。", numfmt.Comma(cost))
		}
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：路費與護衛費共 %s，目前只有 %s。", numfmt.Comma(cost), numfmt.Comma(farm.Gold))
		}
		cargoCodes := make([]string, len(cargo))
		for i, x := range cargo {
			cargoCodes[i] = x.Code
		}
		stacks, err := craftStacks(ctx, t, farm.ID, cargoCodes)
		if err != nil {
			return ActionResult{}, err
		}
		for _, x := range cargo {
			_, ok, err := removeStacks(ctx, t, farm.ID, stacks[x.Code], x.Qty)
			if err != nil {
				return ActionResult{}, err
			}
			if !ok {
				return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "倉庫裡的%s不夠 %d 個，請重新選擇貨物。", ItemName(x.Code, names), x.Qty)
			}
		}
		storm := weather.Today(now).Code == weather.Storm
		back := now.Add(c.Duration(route, storm))
		rawCargo, err := json.Marshal(cargo)
		if err != nil {
			return ActionResult{}, err
		}
		rawResult, err := json.Marshal(c.Roll(route, q.Value, guard, r.CaravanRng))
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, `INSERT INTO farm_caravans (farm_id, slot, route, cargo, cargo_value, guard_level, cost, depart_at, return_at, result)
			VALUES ($1, $2, $3, $4::json, $5, $6, $7, $8, $9, $10::json)`,
			farm.ID, slot, route, string(rawCargo), q.Value, guard, cost, now, back, string(rawResult)); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= cost
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvCaravanDepart,
			truncRunes(fmt.Sprintf("商隊出發前往%s：%d 件貨物（價值 %d），路費 %d、護衛 %d", info.Name, q.Pieces, q.Value, q.Toll, q.Guard), 200),
			rec{Quantity: q.Pieces, GoldDelta: -cost}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🐫 商隊出發前往%s，%s後回來。\n📦 %s", info.Emoji+txt(ctx, info.Name),
			DurationLang(i18n.LangOf(ctx), int(back.Sub(now).Seconds()), false), strings.Join(parts, txt(ctx, "、")))
		if storm {
			msg += txf(ctx, "\n⛈️ 今天有暴風，路程時間 +%d%%。", c.StormPct)
		}
		return result(msg+GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -cost), farm.Gold, -cost, "", 0), nil
	})
}

// CaravanOutcome 領取的結果：ActionResult 加上畫面要用的狀態。
type CaravanOutcome struct {
	ActionResult
	Route  string
	Robbed bool
}

// ClaimCaravan 領取回來的商隊：倉庫與素材背包都放得下才一次發放，放不下時商隊保持「已回來」。
func (f *FishingService) ClaimCaravan(ctx context.Context, playerID, tripID int64) (CaravanOutcome, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (CaravanOutcome, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return CaravanOutcome{}, err
		}
		row, err := db.QueryStruct[caravanRow](ctx, t, "SELECT "+caravanCols+" FROM farm_caravans WHERE id = $1 AND farm_id = $2 FOR UPDATE", tripID, farm.ID)
		if err != nil {
			return CaravanOutcome{}, err
		}
		if row == nil {
			return CaravanOutcome{}, gameerr.NotFoundf("找不到這支商隊。")
		}
		if row.ClaimedAt != nil {
			return CaravanOutcome{}, gameerr.Validationf("這支商隊已經領取過了。")
		}
		now := f.now()
		if now.Before(row.ReturnAt) {
			return CaravanOutcome{}, gameerr.Validationf("商隊還沒回來，還需要 %s。", rules.FormatDuration(rules.RemainingSeconds(&row.ReturnAt, now)))
		}
		var res caravan.Result
		if err := json.Unmarshal(row.Result, &res); err != nil {
			return CaravanOutcome{}, err
		}
		material, warehouse := 0, 0
		for _, it := range res.Items {
			if it.Code == caravan.Fragment || caravan.Baits[it.Code] != "" {
				continue
			}
			if inventory.IsMaterial(it.Code) {
				material += it.Qty
			} else {
				warehouse += it.Qty
			}
		}
		if err := f.caravanSpace(ctx, t, farm, material, warehouse); err != nil {
			return CaravanOutcome{}, err
		}
		parts, total := make([]string, 0, len(res.Items)), 0
		for _, it := range res.Items {
			if err := f.grantCaravanReward(ctx, t, farm, it, now); err != nil {
				return CaravanOutcome{}, err
			}
			total += it.Qty
			parts = append(parts, fmt.Sprintf("%s ×%d", txt(ctx, caravan.RewardName(it.Code)), it.Qty))
		}
		if _, err := t.Exec(ctx, "UPDATE farm_caravans SET claimed_at = $2 WHERE id = $1", row.ID, now); err != nil {
			return CaravanOutcome{}, err
		}
		if err := f.saveFarm(ctx, t, farm); err != nil {
			return CaravanOutcome{}, err
		}
		info := caravan.Routes[row.Route]
		plain := make([]string, len(res.Items))
		for i, it := range res.Items {
			plain[i] = fmt.Sprintf("%s ×%d", caravan.RewardName(it.Code), it.Qty)
		}
		note := ""
		if res.Robbed {
			note = "（遇到盜賊）"
		}
		if err := f.record(ctx, t, farm, rules.EvCaravanReward, truncRunes("商隊從"+info.Name+"回來"+note+"："+strings.Join(plain, "、"), 200),
			rec{Quantity: total}); err != nil {
			return CaravanOutcome{}, err
		}
		msg := txf(ctx, "🐫 商隊從%s平安回來了！", info.Emoji+txt(ctx, info.Name))
		if res.Robbed {
			msg = txf(ctx, "🦝 商隊從%s回來的路上遇到盜賊！獎勵少了約 %d%%（抽獎 %d 次 → %d 次）。", info.Emoji+txt(ctx, info.Name), res.LossPct, res.Planned, res.Draws)
		}
		msg += txf(ctx, "\n🎁 %s", strings.Join(parts, txt(ctx, "、")))
		return CaravanOutcome{ActionResult: result(msg, farm.Gold, 0, "", total), Route: row.Route, Robbed: res.Robbed}, nil
	})
}

// caravanSpace 素材背包與倉庫都要放得下；不夠時說明各自還差多少。
func (r *RanchService) caravanSpace(ctx context.Context, t *db.Tx, farm *models.Farm, material, warehouse int) error {
	var lack []string
	if material > 0 {
		used, err := inventory.MaterialQuantity(ctx, t, farm.ID)
		if err != nil {
			return err
		}
		if n := used + material - expansion.MaterialBagCapacity(farm.MaterialBagLevel, exploration.BagCapacity()); n > 0 {
			lack = append(lack, txf(ctx, "素材背包還差 %d 格", n))
		}
	}
	if warehouse > 0 {
		used, err := inventory.TotalQuantity(ctx, t, farm.ID)
		if err != nil {
			return err
		}
		if n := used + warehouse - farm.WarehouseCapacity; n > 0 {
			lack = append(lack, txf(ctx, "倉庫還差 %d 格", n))
		}
	}
	if len(lack) > 0 {
		return gameerr.New(gameerr.WarehouseFull, "空間不足：%s。清出空間後再來領取，商隊的貨物會一直保留。", strings.Join(lack, txt(ctx, "、")))
	}
	return nil
}

func (f *FishingService) grantCaravanReward(ctx context.Context, t *db.Tx, farm *models.Farm, it caravan.Reward, now time.Time) error {
	switch {
	case it.Code == caravan.Fragment:
		for range it.Qty {
			if _, err := f.addPiece(ctx, t, farm, treasure.RandomPiece(f.TreasureRng()), now); err != nil {
				return err
			}
		}
		return nil
	case caravan.Baits[it.Code] != "":
		if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 和購買魚餌相同：自動釣魚機先用原本的魚餌結算到現在
			return err
		}
		owned, err := fishrepo.GetOwned(ctx, t, farm.ID, it.Code, true)
		if err != nil {
			return err
		}
		if owned != nil {
			_, err := db.UpdateByID(ctx, t, models.TableFarmFishingGear, owned.ID, db.C("quantity", owned.Quantity+it.Qty))
			return err
		}
		gear, err := fishrepo.GetGear(ctx, t, it.Code, false)
		if err != nil {
			return err
		}
		if gear == nil {
			return gameerr.NotFoundf("找不到釣具「%s」，請聯絡管理員。", caravan.Baits[it.Code])
		}
		_, err = fishrepo.AddOwned(ctx, t, farm.ID, *gear, it.Qty, now, false)
		return err
	}
	return inventory.Add(ctx, t, farm.ID, it.Code, it.Qty, "normal", "none")
}

// UpgradeWagon 馬車升一級（每級多 CapPerLevel 件）。target 必須是下一級，避免舊畫面重複按。
func (r *RanchService) UpgradeWagon(ctx context.Context, playerID int64, target int) (ActionResult, error) {
	c := caravan.Current()
	return r.caravanPurchase(ctx, playerID, func(farm *models.Farm) (int, string, db.Col, string, error) {
		price, ok := c.WagonUpgrade(farm.WagonLevel)
		if !ok {
			return 0, "", db.Col{}, "", gameerr.Validationf("馬車已經是最高等級 Lv.%d。", farm.WagonLevel)
		}
		if target != farm.WagonLevel+1 {
			return 0, "", db.Col{}, "", gameerr.Validationf("馬車目前是 Lv.%d，請重新整理後再升級。", farm.WagonLevel)
		}
		return price, fmt.Sprintf("馬車升到 Lv.%d", target), db.C("wagon_level", target),
			txf(ctx, "🛒 馬車升到 Lv.%d，載貨量 %d 件。", target, c.Capacity(target)), nil
	}, func(farm *models.Farm) { farm.WagonLevel = target })
}

// BuyCaravanSlot 購買第 2 支商隊。
func (r *RanchService) BuyCaravanSlot(ctx context.Context, playerID int64) (ActionResult, error) {
	c := caravan.Current()
	return r.caravanPurchase(ctx, playerID, func(farm *models.Farm) (int, string, db.Col, string, error) {
		if farm.CaravanSlots >= caravan.MaxSlots {
			return 0, "", db.Col{}, "", gameerr.Validationf("已經有 %d 支商隊了。", farm.CaravanSlots)
		}
		return c.SlotPrice, "購買第 2 支商隊", db.C("caravan_slots", caravan.MaxSlots),
			txf(ctx, "🐫 買下第 %d 支商隊，現在可以同時派 %d 支商隊出門。", caravan.MaxSlots, caravan.MaxSlots), nil
	}, func(farm *models.Farm) { farm.CaravanSlots = caravan.MaxSlots })
}

// caravanPurchase 商隊的永久升級：檢查開放、等級、金幣，扣款並記錄。
func (r *RanchService) caravanPurchase(ctx context.Context, playerID int64,
	quote func(*models.Farm) (price int, desc string, col db.Col, msg string, err error), apply func(*models.Farm)) (ActionResult, error) {
	c := caravan.Current()
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !c.Enabled {
			return ActionResult{}, gameerr.Validationf("商隊貿易目前暫停出發，已經出發的商隊仍然可以領取。")
		}
		if farm.Level < c.MinLevel {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能使用商隊（目前 Lv.%d）。", c.MinLevel, farm.Level)
		}
		price, desc, col, msg, err := quote(farm)
		if err != nil {
			return ActionResult{}, err
		}
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %s，目前只有 %s。", numfmt.Comma(price), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= price
		apply(farm)
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold), col); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvCaravanUpgrade, desc, rec{GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		return result(msg+GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -price), farm.Gold, -price, "", 0), nil
	})
}
