package services

// 市集收購單與每日官方收購（Go 版新增，2026-12-25 使用者要求，Migration 0070；規則見 game/market/orders.go）。
//   - 收購單：貼「收什麼、幾個、每個多少」，金幣先扣住（EvMarketOrder −）；取消、到期退回剩下的（＋）。
//     別人不用開店就能交貨，馬上拿到金幣（扣成交手續費）；東西先放在「待領取」（market_trades.pending_qty），買家自己領。
//   - 額度和一般購買共用（都記在 market_trades）：買家每天買入總額、同一對玩家每天成交總額、買到的東西 24 小時內不能轉賣。
//   - 官方收購：每天 OfficialCount 張（farm_id 是 NULL），由日期決定收什麼；品質越好付越多，每人有上限，不收手續費。
//   - 鎖定順序：農場依 farm_id 由小到大，再鎖收購單（和購買相同，避免死結）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/expansion"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/market"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
)

// itemKey 一種庫存（代碼、品質、突變）。
type itemKey struct{ Code, Quality, Mutation string }

// boughtRecently since 之後在市集買到、已經在倉庫裡的數量（收購單收到還沒領取的不算；特殊種子另外用 market_bought_at 判斷）。
func boughtRecently(ctx context.Context, t *db.Tx, farmID int64, since time.Time) (map[itemKey]int, error) {
	type row struct {
		Code     string `db:"item_code"`
		Quality  string `db:"quality"`
		Mutation string `db:"mutation"`
		Qty      int    `db:"qty"`
	}
	rows, err := db.QueryStructs[row](ctx, t, `SELECT item_code, quality, mutation, sum(qty - pending_qty)::int AS qty FROM market_trades
		WHERE buyer_farm_id = $1 AND kind <> 'seed' AND created_at > $2 GROUP BY 1, 2, 3`, farmID, since)
	if err != nil {
		return nil, err
	}
	out := make(map[itemKey]int, len(rows))
	for _, r := range rows {
		out[itemKey{r.Code, r.Quality, r.Mutation}] = r.Qty
	}
	return out, nil
}

// MarketWant 一張收購單。
type MarketWant struct {
	ID        int64
	Official  bool   // 每日官方收購
	Buyer     string // 買家的農場名稱（官方收購是空字串）
	Kind      string
	ItemCode  string
	Quality   string // 最低品質
	Name      string // 含「優良以上」這類品質條件
	QtyTotal  int
	QtyLeft   int
	UnitPrice int // 官方收購是普通品質的單價
	Ref       int // 參考價（這個品質）
	ExpiresAt time.Time
	Have      int // 自己有幾個符合條件（扣掉 24 小時內在市集買到的）
	Can       int // 現在最多能交幾個（剩下的量、持有的量、額度）
	Share     int // 官方收購：每人最多交幾個
	Delivered int // 官方收購：自己已經交了幾個
	farmID    int64
	stock     []inventory.Stack // 可以交的庫存（品質低的先交）
	settings  balance.GeneticsSettings
}

// PayFor 交 qty 個可以拿到的金幣（一般收購單已扣手續費；官方收購依品質加價、不收手續費）。
func (w MarketWant) PayFor(qty int) int {
	if !w.Official {
		total := w.UnitPrice * qty
		return total - market.Current().TradeFee(total)
	}
	pay := 0
	for _, x := range w.stock {
		n := min(x.Quantity, qty)
		pay += n * QualityPrice(w.UnitPrice, x.Quality, w.settings)
		if qty -= n; qty == 0 {
			break
		}
	}
	return pay
}

// MarketWantsView 收購單頁。
type MarketWantsView struct {
	Enabled  bool
	Blocked  string // 不能交貨的原因（等級、天數；空字串 = 可以）
	Gold     int
	Wants    []MarketWant // 官方在前，再來是現在能交的，其餘依新到舊
	MineOpen int          // 自己開著幾張收購單
	Slots    int
	Pending  int // 自己的收購單收到、還沒領取的數量
}

// MarketPending 收購單收到、還沒領取的一種東西。
type MarketPending struct {
	Name string
	Qty  int
}

// MyBuyOrdersView 我的收購單。
type MyBuyOrdersView struct {
	Enabled bool
	Blocked string
	Gold    int
	Slots   int
	Hours   int
	Orders  []MarketWant // 開著的
	Pending []MarketPending
	Escrow  int // 還扣住的金幣
}

// MarketOrderable 可以貼收購單的一種東西。
type MarketOrderable struct {
	Kind, Code, Name string
	HasQuality       bool           // 可以指定最低品質
	Refs             map[string]int // 品質 → 參考價
	Cheapest         int            // 市集目前最低價（0 = 沒人賣）
	Have             int
}

// ---------- 官方收購 ----------

// officialItems 官方收購可以收的東西：當季的一般作物、加工品與動物產品（不含增益道具）、山洞素材。
func (s *GameService) officialItems(ctx context.Context, t *db.Tx, cat *marketCatalog, now time.Time) (crop, good, material []market.OfficialItem, err error) {
	list, err := crops.ListAll(ctx, t, true)
	if err != nil {
		return nil, nil, nil, err
	}
	add := func(dst *[]market.OfficialItem, kind, code string) {
		if _, ref, ok := cat.item(kind, code, "normal", "none"); ok {
			*dst = append(*dst, market.OfficialItem{Kind: kind, Code: code, Ref: ref})
		}
	}
	for _, c := range list {
		// 夜間限定的作物當天也種得到，只看季節
		if c.ShopBuyable && !seedlab.IsHybrid(c.Code) && seasons.Available(c.Seasons, nil, nil, now) {
			add(&crop, models.MarketKindCrop, c.Code)
		}
	}
	for _, code := range marketGoodOrder() {
		if code != balance.ItemLuckySachet && code != balance.ItemPetTreat {
			add(&good, models.MarketKindGood, code)
		}
	}
	for _, code := range market.MaterialOrder {
		add(&material, models.MarketKindMaterial, code)
	}
	return crop, good, material, nil
}

// marketGoodOrder 加工品、菇類、動物產品的固定順序。
func marketGoodOrder() []string {
	var out []string
	for _, code := range balance.RecipeOrder {
		out = append(out, balance.Recipes[code].Output)
	}
	out = append(out, mushroom.SpeciesOrder...)
	for _, a := range balance.InitialAnimals {
		out = append(out, a.ProductCode)
	}
	return out
}

// ensureOfficialOrders 建立今天的官方收購（已經有就不動；管理網站改了張數，隔天才生效）。
func (s *GameService) ensureOfficialOrders(ctx context.Context, t *db.Tx, now time.Time) error {
	cfg := market.Current()
	if !cfg.Enabled || cfg.OfficialCount == 0 {
		return nil
	}
	day := db.DateParam(taipeiDay(now))
	exists, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM market_buy_orders WHERE official_day = $1)", day)
	if err != nil || exists {
		return err
	}
	cat, err := s.marketCatalog(ctx, t, now)
	if err != nil {
		return err
	}
	crop, good, material, err := s.officialItems(ctx, t, cat, now)
	if err != nil {
		return err
	}
	end := taipeiDayStart(now).Add(24 * time.Hour)
	for _, o := range cfg.OfficialOrders(day.Format("2006-01-02"), crop, good, material) {
		if _, err := t.Exec(ctx, `INSERT INTO market_buy_orders (kind, item_code, quality, qty_total, qty_left, unit_price, status,
				official_day, official_slot, created_at, expires_at)
			VALUES ($1, $2, 'normal', $3, $3, $4, 'open', $5, $6, $7, $8) ON CONFLICT DO NOTHING`,
			o.Item.Kind, o.Item.Code, o.Qty, o.Price, day, o.Slot, now, end); err != nil {
			return err
		}
	}
	return nil
}

// ---------- 讀取 ----------

type wantRow struct {
	models.MarketBuyOrder
	Buyer *string `db:"buyer"`
}

// openWants 開著、還沒到期的收購單（exclude 是自己的農場，0 = 不排除），官方在前、其餘依新到舊。
func openWants(ctx context.Context, t *db.Tx, exclude int64, now time.Time) ([]wantRow, error) {
	return db.QueryStructs[wantRow](ctx, t, `SELECT o.*, f.name AS buyer FROM market_buy_orders o LEFT JOIN farms f ON f.id = o.farm_id
		WHERE o.status = 'open' AND o.expires_at > $1 AND o.qty_left > 0 AND o.farm_id IS DISTINCT FROM $2
		ORDER BY o.official_slot NULLS LAST, o.id DESC`, now, exclude)
}

// wantNameZh 交易紀錄用的名稱：固定用中文。
func (c *marketCatalog) wantNameZh(o *models.MarketBuyOrder) string {
	return c.wantName(context.Background(), o.Kind, o.ItemCode, o.Quality)
}

// wantName 收購單顯示的名稱（指定品質時寫「稀有以上」）。
func (c *marketCatalog) wantName(ctx context.Context, kind, code, quality string) string {
	name, _, ok := c.item(kind, code, "normal", "none")
	if !ok {
		name = code
	}
	if quality != "normal" {
		name += txf(ctx, "（%s以上）", txt(ctx, balance.Qualities[quality]))
	}
	return name
}

// wantViews 收購單的顯示資料；seller 是要交貨的農場（nil = 只看單子，不算能交多少）。
func (s *GameService) wantViews(ctx context.Context, t *db.Tx, seller *models.Farm, rows []wantRow, cat *marketCatalog, now time.Time) ([]MarketWant, error) {
	out := make([]MarketWant, len(rows))
	var codes []string
	for i := range rows {
		r := &rows[i]
		out[i] = MarketWant{ID: r.ID, Official: r.FarmID == nil, Kind: r.Kind, ItemCode: r.ItemCode, Quality: r.Quality,
			Name: cat.wantName(ctx, r.Kind, r.ItemCode, r.Quality), QtyTotal: r.QtyTotal, QtyLeft: r.QtyLeft, UnitPrice: r.UnitPrice,
			ExpiresAt: r.ExpiresAt, settings: cat.settings}
		_, out[i].Ref, _ = cat.item(r.Kind, r.ItemCode, r.Quality, "none")
		if r.Buyer != nil {
			out[i].Buyer = *r.Buyer
		}
		if r.FarmID != nil {
			out[i].farmID = *r.FarmID
		}
		codes = append(codes, r.ItemCode)
	}
	if seller == nil || len(rows) == 0 {
		return out, nil
	}
	cfg := market.Current()
	stacks, err := itemStacks(ctx, t, seller.ID, codes, models.QualityCodes, orderMutations)
	if err != nil {
		return nil, err
	}
	var officials, buyers []int64
	var bought map[itemKey]int
	for i := range out {
		w := &out[i]
		if w.Official {
			w.Share = cfg.OfficialShare(w.QtyTotal)
			officials = append(officials, w.ID)
		}
		if len(stacks[w.ItemCode]) == 0 {
			continue
		}
		if bought == nil {
			if bought, err = boughtRecently(ctx, t, seller.ID, now.Add(-time.Duration(cfg.ResaleHours)*time.Hour)); err != nil {
				return nil, err
			}
		}
		w.stock = deliverable(stacks[w.ItemCode], w.Quality, bought)
		w.Have = stackTotal(w.stock)
		if w.Have > 0 && !w.Official {
			buyers = append(buyers, w.farmID)
		}
	}
	type sum struct {
		ID int64 `db:"id"`
		N  int   `db:"n"`
	}
	read := func(sql string, args ...any) (map[int64]int, error) {
		list, err := db.QueryStructs[sum](ctx, t, sql, args...)
		m := make(map[int64]int, len(list))
		for _, x := range list {
			m[x.ID] = x.N
		}
		return m, err
	}
	var filled, spent, pair map[int64]int
	if len(officials) > 0 {
		if filled, err = read("SELECT order_id AS id, qty AS n FROM market_official_fills WHERE farm_id = $1 AND order_id = ANY($2)",
			seller.ID, officials); err != nil {
			return nil, err
		}
	}
	if len(buyers) > 0 {
		day := marketDayStart(now)
		if spent, err = read(`SELECT buyer_farm_id AS id, sum(total)::bigint AS n FROM market_trades
			WHERE buyer_farm_id = ANY($1) AND created_at >= $2 GROUP BY 1`, buyers, day); err != nil {
			return nil, err
		}
		if pair, err = read(`SELECT CASE WHEN seller_farm_id = $1 THEN buyer_farm_id ELSE seller_farm_id END AS id, sum(total)::bigint AS n
			FROM market_trades WHERE (seller_farm_id = $1 OR buyer_farm_id = $1) AND created_at >= $2 GROUP BY 1`, seller.ID, day); err != nil {
			return nil, err
		}
	}
	for i := range out {
		w := &out[i]
		w.Can = min(w.QtyLeft, w.Have)
		if w.Official {
			w.Delivered = filled[w.ID]
			w.Can = min(w.Can, max(0, w.Share-w.Delivered))
		} else {
			left := min(cfg.BuyerDayCap-spent[w.farmID], cfg.PairDayCap-pair[w.farmID])
			w.Can = min(w.Can, max(0, left)/w.UnitPrice)
		}
	}
	return out, nil
}

// deliverable 可以交給收購單的庫存（quality 以上，品質低的在前），扣掉 24 小時內在市集買到的。
func deliverable(stacks []inventory.Stack, quality string, bought map[itemKey]int) []inventory.Stack {
	least := slices.Index(models.QualityCodes, quality)
	var out []inventory.Stack
	for _, x := range stacks {
		if slices.Index(models.QualityCodes, x.Quality) < least {
			continue
		}
		if x.Quantity -= bought[itemKey{x.ItemCode, x.Quality, x.Mutation}]; x.Quantity > 0 {
			out = append(out, x)
		}
	}
	return out
}

// wantsFor 別人與官方開著的收購單：官方在最前面，再來是現在能交的。
func (s *GameService) wantsFor(ctx context.Context, t *db.Tx, farm *models.Farm, cat *marketCatalog, now time.Time) ([]MarketWant, error) {
	rows, err := openWants(ctx, t, farm.ID, now)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if cat == nil {
		if cat, err = s.marketCatalog(ctx, t, now); err != nil {
			return nil, err
		}
	}
	out, err := s.wantViews(ctx, t, farm, rows, cat, now)
	if err != nil {
		return nil, err
	}
	if marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now) != "" { // 還不能用市集：看得到單子，但不寫「可以交」
		for i := range out {
			out[i].Can = 0
		}
	}
	rank := func(w MarketWant) int {
		switch {
		case w.Official:
			return 0
		case w.Can > 0:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b MarketWant) int { return rank(a) - rank(b) })
	return out, nil
}

// MarketWantsIHave 背包、販售頁的提示：有人在收、自己現在交得出來的（還不能用市集時是空的）。
func (s *GameService) MarketWantsIHave(ctx context.Context, playerID int64) ([]MarketWant, error) {
	if !market.Current().Enabled {
		return nil, nil
	}
	return inTx(ctx, s, func(t *db.Tx) ([]MarketWant, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		now := s.now()
		if marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now) != "" {
			return nil, nil
		}
		all, err := s.wantsFor(ctx, t, farm, nil, now)
		return slices.DeleteFunc(all, func(w MarketWant) bool { return w.Can == 0 }), err
	})
}

// buyOrderCounts 自己開著的收購單張數、收到還沒領取的數量。
func buyOrderCounts(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (open, pending int, err error) {
	err = t.QueryRow(ctx, `SELECT (SELECT count(*)::int FROM market_buy_orders WHERE farm_id = $1 AND status = 'open' AND expires_at > $2),
		(SELECT COALESCE(sum(pending_qty), 0)::int FROM market_trades WHERE buyer_farm_id = $1 AND pending_qty > 0)`, farmID, now).
		Scan(&open, &pending)
	return open, pending, err
}

// MarketWants 收購單頁（官方與所有玩家的，不含自己的）。
func (s *GameService) MarketWants(ctx context.Context, playerID int64) (MarketWantsView, error) {
	return inTx(ctx, s, func(t *db.Tx) (MarketWantsView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return MarketWantsView{}, err
		}
		now := s.now()
		cfg := market.Current()
		v := MarketWantsView{Enabled: cfg.Enabled, Gold: farm.Gold, Slots: cfg.OrderSlots,
			Blocked: marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now)}
		if err := s.ensureOfficialOrders(ctx, t, now); err != nil {
			return v, err
		}
		if v.MineOpen, v.Pending, err = buyOrderCounts(ctx, t, farm.ID, now); err != nil {
			return v, err
		}
		v.Wants, err = s.wantsFor(ctx, t, farm, nil, now)
		return v, err
	})
}

// MyBuyOrders 我的收購單。
func (s *GameService) MyBuyOrders(ctx context.Context, playerID int64) (MyBuyOrdersView, error) {
	return inTx(ctx, s, func(t *db.Tx) (MyBuyOrdersView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return MyBuyOrdersView{}, err
		}
		now := s.now()
		cfg := market.Current()
		v := MyBuyOrdersView{Enabled: cfg.Enabled, Gold: farm.Gold, Slots: cfg.OrderSlots, Hours: cfg.OrderHours,
			Blocked: marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now)}
		rows, err := db.QueryStructs[models.MarketBuyOrder](ctx, t,
			"SELECT * FROM market_buy_orders WHERE farm_id = $1 AND status = 'open' ORDER BY id", farm.ID)
		if err != nil {
			return v, err
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return v, err
		}
		wants := make([]wantRow, len(rows))
		for i, r := range rows {
			wants[i] = wantRow{MarketBuyOrder: r}
			v.Escrow += r.QtyLeft * r.UnitPrice
		}
		if v.Orders, err = s.wantViews(ctx, t, nil, wants, cat, now); err != nil {
			return v, err
		}
		trades, err := pendingTrades(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		for _, x := range trades {
			name, _, _ := cat.item(x.Kind, x.ItemCode, x.Quality, x.Mutation)
			if i := slices.IndexFunc(v.Pending, func(p MarketPending) bool { return p.Name == name }); i >= 0 {
				v.Pending[i].Qty += x.PendingQty
				continue
			}
			v.Pending = append(v.Pending, MarketPending{Name: name, Qty: x.PendingQty})
		}
		return v, nil
	})
}

// pendingTrades 收購單收到、還沒領取的成交紀錄。
func pendingTrades(ctx context.Context, t *db.Tx, farmID int64, forUpdate bool) ([]models.MarketTrade, error) {
	sql := "SELECT * FROM market_trades WHERE buyer_farm_id = $1 AND pending_qty > 0 ORDER BY id"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStructs[models.MarketTrade](ctx, t, sql, farmID)
}

// BuyOrderItems 可以貼收購單的東西（kind：crop／good／material）。還沒發現的雜交作物不列出（配方隱藏）。
func (s *GameService) BuyOrderItems(ctx context.Context, playerID int64, kind string) ([]MarketOrderable, error) {
	return inTx(ctx, s, func(t *db.Tx) ([]MarketOrderable, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		cat, err := s.marketCatalog(ctx, t, s.now())
		if err != nil {
			return nil, err
		}
		var codes []string
		switch kind {
		case models.MarketKindCrop:
			list, err := crops.ListAll(ctx, t, true)
			if err != nil {
				return nil, err
			}
			known, err := knownHybrids(ctx, t, farm.ID)
			if err != nil {
				return nil, err
			}
			for _, c := range list {
				if !seedlab.IsHybrid(c.Code) || known[c.Code] {
					codes = append(codes, c.Code)
				}
			}
		case models.MarketKindGood:
			codes = marketGoodOrder()
		case models.MarketKindMaterial:
			codes = market.MaterialOrder
		default:
			return nil, gameerr.Validationf("這件物品不能貼收購單。")
		}
		cheap, err := s.marketCheapest(ctx, t, farm, codes)
		if err != nil {
			return nil, err
		}
		stacks, err := itemStacks(ctx, t, farm.ID, codes, models.QualityCodes, orderMutations)
		if err != nil {
			return nil, err
		}
		var out []MarketOrderable
		for _, code := range codes {
			name, ref, ok := cat.item(kind, code, "normal", "none")
			if !ok || ref < 1 {
				continue
			}
			x := MarketOrderable{Kind: kind, Code: code, Name: name, HasQuality: wantHasQuality(kind, code),
				Refs: map[string]int{"normal": ref}, Cheapest: cheap[code].Price, Have: stackTotal(stacks[code])}
			if x.HasQuality {
				for _, q := range models.QualityCodes[1:] {
					_, x.Refs[q], _ = cat.item(kind, code, q, "none")
				}
			}
			out = append(out, x)
		}
		return out, nil
	})
}

// wantHasQuality 這種東西的收購單能不能指定最低品質。
func wantHasQuality(kind, code string) bool {
	return kind == models.MarketKindCrop || kind == models.MarketKindGood && GoodHasQuality(code)
}

// ---------- 貼單、取消、領取 ----------

func getBuyOrder(ctx context.Context, t *db.Tx, id int64, forUpdate bool) (*models.MarketBuyOrder, error) {
	sql := "SELECT * FROM market_buy_orders WHERE id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[models.MarketBuyOrder](ctx, t, sql, id)
}

// PostBuyOrder 貼收購單：總價先扣住，取消或到期退回沒收到的部分。
func (s *GameService) PostBuyOrder(ctx context.Context, playerID int64, kind, code, quality string, qty, unitPrice int) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	cfg := market.Current()
	if cfg.OrderSlots == 0 {
		return ActionResult{}, gameerr.Validationf("收購單目前暫停開放。")
	}
	if qty < 1 || qty > market.MaxListQty {
		return ActionResult{}, gameerr.Validationf("數量要在 1–%d 之間。", market.MaxListQty)
	}
	if unitPrice < 1 {
		return ActionResult{}, gameerr.Validationf("單價至少 1 金幣。")
	}
	if !slices.Contains(models.QualityCodes, quality) || quality != "normal" && !wantHasQuality(kind, code) {
		return ActionResult{}, gameerr.Validationf("這件物品不能指定品質。")
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if why := marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		if shop, err := getShop(ctx, t, farm.ID, false); err != nil {
			return ActionResult{}, err
		} else if shop != nil && shop.AdminClosed {
			return ActionResult{}, gameerr.Validationf("你的賣場被管理員關閉了，暫時不能貼收購單。")
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return ActionResult{}, err
		}
		if kind == models.MarketKindSeed || cat.kindOfItem(code) != kind || cat.produce[code].Variant {
			return ActionResult{}, gameerr.Validationf("這件物品不能貼收購單。")
		}
		if seedlab.IsHybrid(code) {
			if known, err := knownHybrids(ctx, t, farm.ID); err != nil {
				return ActionResult{}, err
			} else if !known[code] {
				return ActionResult{}, gameerr.Validationf("這件物品不能貼收購單。")
			}
		}
		_, ref, ok := cat.item(kind, code, quality, "none")
		if !ok || ref < 1 {
			return ActionResult{}, gameerr.Validationf("這件物品不能貼收購單。")
		}
		name := cat.wantName(ctx, kind, code, quality)
		if most := cfg.MaxPrice(ref, false); unitPrice > most {
			return ActionResult{}, gameerr.Validationf("%s的單價最高 %s 金幣（參考價 %s × %d）。", name, numfmt.Comma(most),
				numfmt.Comma(ref), cfg.ItemPriceX)
		}
		if unitPrice > cfg.PairDayCap {
			return ActionResult{}, gameerr.Validationf("單價不能超過同一對玩家每天的成交上限 %s 金幣，不然沒有人能交貨。", numfmt.Comma(cfg.PairDayCap))
		}
		total := unitPrice * qty
		if total > cfg.BuyerDayCap {
			return ActionResult{}, gameerr.Validationf("一張收購單的總價最多 %s 金幣。", numfmt.Comma(cfg.BuyerDayCap))
		}
		open, _, err := buyOrderCounts(ctx, t, farm.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if open >= cfg.OrderSlots {
			return ActionResult{}, gameerr.Validationf("最多同時貼 %d 張收購單，先取消一張。", cfg.OrderSlots)
		}
		if farm.Gold < total {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：總價 %s，目前只有 %s。",
				numfmt.Comma(total), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= total
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := db.Insert(ctx, t, models.TableMarketBuyOrder, db.C("farm_id", farm.ID), db.C("kind", kind), db.C("item_code", code),
			db.C("quality", quality), db.C("qty_total", qty), db.C("qty_left", qty), db.C("unit_price", unitPrice),
			db.C("status", models.BuyOrderOpen), db.C("created_at", now),
			db.C("expires_at", now.Add(time.Duration(cfg.OrderHours)*time.Hour))); err != nil {
			return ActionResult{}, err
		}
		unit := unitPrice
		if err := s.record(ctx, t, farm, rules.EvMarketOrder, truncRunes(fmt.Sprintf("貼收購單：%s ×%d，單價 %s",
			cat.wantNameZh(&models.MarketBuyOrder{Kind: kind, ItemCode: code, Quality: quality}), qty,
			numfmt.Comma(unitPrice)), 200), rec{ItemCode: code, GoldDelta: -total, UnitPrice: &unit}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "📢 收購單貼出去了：收 %s ×%d，每個 %s 金幣。已先扣住 %s 金幣，%d 小時內沒收到的會退回。",
			name, qty, numfmt.Comma(unitPrice), numfmt.Comma(total), cfg.OrderHours), farm.Gold, -total, "", 0), nil
	})
}

// refundBuyOrder 結束收購單並退回還扣住的金幣；farm 與 o 都要已鎖定。
func (s *GameService) refundBuyOrder(ctx context.Context, t *db.Tx, farm *models.Farm, o *models.MarketBuyOrder, status string, now time.Time) (int, error) {
	back := o.QtyLeft * o.UnitPrice
	if _, err := t.Exec(ctx, "UPDATE market_buy_orders SET status = $2, closed_at = $3 WHERE id = $1", o.ID, status, now); err != nil {
		return 0, err
	}
	if back == 0 {
		return 0, nil
	}
	cat, err := s.marketCatalog(ctx, t, now)
	if err != nil {
		return 0, err
	}
	farm.Gold += back
	if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return 0, err
	}
	why := "取消"
	if status == models.BuyOrderExpired {
		why = "到期"
	}
	return back, s.record(ctx, t, farm, rules.EvMarketOrder, truncRunes(fmt.Sprintf("收購單%s：%s 還有 %d 個沒收到，退回金幣", why,
		cat.wantNameZh(o), o.QtyLeft), 200), rec{ItemCode: o.ItemCode, GoldDelta: back})
}

// CancelBuyOrder 取消自己的收購單，退回還扣住的金幣（已經收到的東西照樣可以領取）。
func (s *GameService) CancelBuyOrder(ctx context.Context, playerID, orderID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		o, err := getBuyOrder(ctx, t, orderID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if o == nil || o.FarmID == nil || *o.FarmID != farm.ID || o.Status != models.BuyOrderOpen {
			return ActionResult{}, gameerr.Validationf("這張收購單已經結束了。")
		}
		back, err := s.refundBuyOrder(ctx, t, farm, o, models.BuyOrderCancelled, s.now())
		if err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "➖ 收購單取消了，退回 %s 金幣。", numfmt.Comma(back)), farm.Gold, back, "", 0), nil
	})
}

// CollectBuyOrders 領取收購單收到的東西；倉庫或素材背包放不下的留著，之後再領。
func (s *GameService) CollectBuyOrders(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		list, err := pendingTrades(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if len(list) == 0 {
			return ActionResult{}, gameerr.Validationf("收購單還沒有收到東西。")
		}
		used, err := inventory.TotalQuantity(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		usedBag, err := inventory.MaterialQuantity(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		room := map[bool]int{false: farm.WarehouseCapacity - used,
			true: expansion.MaterialBagCapacity(farm.MaterialBagLevel, exploration.BagCapacity()) - usedBag}
		cat, err := s.marketCatalog(ctx, t, s.now())
		if err != nil {
			return ActionResult{}, err
		}
		var names []string
		got := map[string]int{}
		taken, stuck := 0, 0
		for _, x := range list {
			bag := inventory.IsMaterial(x.ItemCode)
			n := min(x.PendingQty, max(0, room[bag]))
			stuck += x.PendingQty - n
			if n == 0 {
				continue
			}
			room[bag] -= n
			if err := inventory.Add(ctx, t, farm.ID, x.ItemCode, n, x.Quality, x.Mutation); err != nil {
				return ActionResult{}, err
			}
			if _, err := t.Exec(ctx, "UPDATE market_trades SET pending_qty = pending_qty - $2 WHERE id = $1", x.ID, n); err != nil {
				return ActionResult{}, err
			}
			name, _, _ := cat.item(x.Kind, x.ItemCode, x.Quality, x.Mutation)
			if got[name] == 0 {
				names = append(names, name)
			}
			got[name] += n
			taken += n
		}
		if taken == 0 {
			return ActionResult{}, gameerr.New(gameerr.WarehouseFull, "倉庫或素材背包滿了，騰出空間再來領（還有 %d 個）。", stuck)
		}
		parts := make([]string, len(names))
		for i, name := range names {
			parts[i] = fmt.Sprintf("%s ×%d", name, got[name])
		}
		msg := txf(ctx, "📦 領取：%s。", strings.Join(parts, txt(ctx, "、")))
		if stuck > 0 {
			msg += "\n" + txf(ctx, "⚠️ 還有 %d 個放不下，騰出空間再來領。", stuck)
		}
		return result(msg, farm.Gold, 0, "", taken), nil
	})
}

// ---------- 交貨 ----------

// FillBuyOrder 交貨給收購單（不用開店）：先交品質最低的，馬上拿到金幣。
func (s *GameService) FillBuyOrder(ctx context.Context, playerID, orderID int64, qty int) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	if qty < 1 {
		return ActionResult{}, gameerr.Validationf("數量至少 1 個。")
	}
	groupID := s.contextGroupID
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		me, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		peek, err := getBuyOrder(ctx, t, orderID, false)
		if err != nil {
			return ActionResult{}, err
		}
		if peek == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到這張收購單。")
		}
		ids := []int64{me.ID}
		if peek.FarmID != nil {
			if *peek.FarmID == me.ID {
				return ActionResult{}, gameerr.Validationf("不能交貨給自己的收購單。")
			}
			ids = append(ids, *peek.FarmID)
			slices.Sort(ids)
		}
		var seller, buyer *models.Farm // buyer 是 nil 的是官方收購
		for _, id := range ids {
			f, err := farms.GetByID(ctx, t, id, true)
			if err != nil {
				return ActionResult{}, err
			}
			if f == nil {
				return ActionResult{}, gameerr.NotFoundf("找不到這張收購單。")
			}
			if id == me.ID {
				seller = f
			} else {
				buyer = f
			}
		}
		o, err := getBuyOrder(ctx, t, orderID, true)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if o == nil || o.Status != models.BuyOrderOpen || !now.Before(o.ExpiresAt) || o.QtyLeft == 0 {
			return ActionResult{}, gameerr.Validationf("這張收購單已經收滿、取消或到期了。")
		}
		if why := marketBlocked(ctx, "", seller.Level, seller.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		if qty > o.QtyLeft {
			return ActionResult{}, gameerr.Validationf("這張收購單只剩 %d 個。", o.QtyLeft)
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return ActionResult{}, err
		}
		row := wantRow{MarketBuyOrder: *o}
		if buyer != nil {
			row.Buyer = &buyer.Name
		}
		views, err := s.wantViews(ctx, t, seller, []wantRow{row}, cat, now)
		if err != nil {
			return ActionResult{}, err
		}
		w := views[0]
		cfg := market.Current()
		if qty > w.Have {
			return ActionResult{}, gameerr.Validationf("%s可以交的只有 %d 個（%d 小時內在市集買到的不能轉賣）。", w.Name, w.Have, cfg.ResaleHours)
		}
		if qty > w.Can {
			if w.Official {
				return ActionResult{}, gameerr.Validationf("官方收購每人每張最多交 %d 個（你已經交了 %d 個）。", w.Share, w.Delivered)
			}
			return ActionResult{}, gameerr.Validationf("你和 %s 今天最多還能成交 %d 個（每人每天、同一對玩家每天的成交總額有上限）。", buyer.Name, w.Can)
		}
		if err := s.closeBuyOrder(ctx, t, o, qty, now); err != nil {
			return ActionResult{}, err
		}
		if buyer == nil {
			return s.fillOfficial(ctx, t, seller, w, qty)
		}
		// 每一種品質、突變各記一筆成交，買家領取時才知道收到什麼；手續費依總額算，分攤到各筆
		total, fee := 0, 0
		left := qty
		for _, x := range w.stock {
			n := min(x.Quantity, left)
			if n == 0 {
				break
			}
			left -= n
			if removed, err := inventory.Remove(ctx, t, seller.ID, x.ItemCode, n, x.Quality, x.Mutation); err != nil {
				return ActionResult{}, err
			} else if !removed {
				return ActionResult{}, gameerr.Validationf("%s數量不足。", w.Name)
			}
			name, _, _ := cat.item(o.Kind, x.ItemCode, x.Quality, x.Mutation)
			sub := n * o.UnitPrice
			subFee := cfg.TradeFee(total+sub) - fee
			total, fee = total+sub, fee+subFee
			if err := db.Insert(ctx, t, models.TableMarketTrade, db.C("buy_order_id", o.ID), db.C("pending_qty", n),
				db.C("seller_farm_id", seller.ID), db.C("buyer_farm_id", buyer.ID), db.C("group_id", groupID), db.C("kind", o.Kind),
				db.C("item_code", x.ItemCode), db.C("quality", x.Quality), db.C("mutation", x.Mutation),
				db.C("item_name", truncRunes(name, 80)), db.C("qty", n), db.C("unit_price", o.UnitPrice), db.C("total", sub),
				db.C("fee", subFee), db.C("created_at", now)); err != nil {
				return ActionResult{}, err
			}
		}
		net := total - fee
		seller.Gold += net
		if err := s.saveFarm(ctx, t, seller, db.C("gold", seller.Gold)); err != nil {
			return ActionResult{}, err
		}
		unit := o.UnitPrice
		if err := s.record(ctx, t, seller, rules.EvMarketSale, truncRunes(fmt.Sprintf("交貨給 %s 的收購單：%s ×%d，手續費 %s", buyer.Name,
			cat.wantNameZh(o), qty, numfmt.Comma(fee)), 200), rec{ItemCode: o.ItemCode, Quantity: qty, GoldDelta: net, UnitPrice: &unit}); err != nil {
			return ActionResult{}, err
		}
		// 買家的金幣在貼單時已經扣掉，這裡只留紀錄
		if err := s.record(ctx, t, buyer, rules.EvMarketPurchase, truncRunes(fmt.Sprintf("收購單收到 %s 交的 %s ×%d（貼單時已扣款）", seller.Name,
			cat.wantNameZh(o), qty), 200), rec{ItemCode: o.ItemCode, Quantity: qty, UnitPrice: &unit}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "📢 交給 %s：%s ×%d，實拿 %s 金幣。", buyer.Name, w.Name, qty, numfmt.Comma(net)),
			seller.Gold, net, o.ItemCode, qty), nil
	})
}

// closeBuyOrder 收購單收到 qty 個；收滿時結束。
func (s *GameService) closeBuyOrder(ctx context.Context, t *db.Tx, o *models.MarketBuyOrder, qty int, now time.Time) error {
	_, err := t.Exec(ctx, `UPDATE market_buy_orders SET qty_left = qty_left - $2,
		status = CASE WHEN qty_left = $2 THEN 'filled' ELSE status END,
		closed_at = CASE WHEN qty_left = $2 THEN $3 ELSE closed_at END WHERE id = $1`, o.ID, qty, now)
	return err
}

// fillOfficial 交貨給官方收購：依品質付錢、不收手續費，記下每人交了多少。
func (s *GameService) fillOfficial(ctx context.Context, t *db.Tx, seller *models.Farm, w MarketWant, qty int) (ActionResult, error) {
	pay := w.PayFor(qty)
	if _, ok, err := removeStacks(ctx, t, seller.ID, w.stock, qty); err != nil {
		return ActionResult{}, err
	} else if !ok {
		return ActionResult{}, gameerr.Validationf("%s數量不足。", w.Name)
	}
	if _, err := t.Exec(ctx, `INSERT INTO market_official_fills (order_id, farm_id, qty, total) VALUES ($1, $2, $3, $4)
		ON CONFLICT (order_id, farm_id) DO UPDATE SET qty = market_official_fills.qty + EXCLUDED.qty,
			total = market_official_fills.total + EXCLUDED.total`, w.ID, seller.ID, qty, pay); err != nil {
		return ActionResult{}, err
	}
	seller.Gold += pay
	if err := s.saveFarm(ctx, t, seller, db.C("gold", seller.Gold)); err != nil {
		return ActionResult{}, err
	}
	unit := w.UnitPrice
	if err := s.record(ctx, t, seller, rules.EvMarketOfficial, truncRunes(fmt.Sprintf("官方收購：%s ×%d", w.Name, qty), 200),
		rec{ItemCode: w.ItemCode, Quantity: qty, GoldDelta: pay, UnitPrice: &unit}); err != nil {
		return ActionResult{}, err
	}
	return result(txf(ctx, "🏛️ 官方收購：交出 %s ×%d，拿到 %s 金幣。", w.Name, qty, numfmt.Comma(pay)), seller.Gold, pay, w.ItemCode, qty), nil
}

// ---------- 背景結算 ----------

// SettleBuyOrders 到期的收購單退回金幣、官方收購收工，並建立今天的官方收購。回傳結束的張數。
func (s *GameService) SettleBuyOrders(ctx context.Context) (int, error) {
	now := s.now()
	type due struct {
		ID     int64 `db:"id"`
		FarmID int64 `db:"farm_id"`
	}
	list, err := inTx(ctx, s, func(t *db.Tx) ([]due, error) {
		if err := s.ensureOfficialOrders(ctx, t, now); err != nil {
			return nil, err
		}
		if _, err := t.Exec(ctx, `UPDATE market_buy_orders SET status = 'expired', closed_at = $1
			WHERE status = 'open' AND farm_id IS NULL AND expires_at <= $1`, now); err != nil {
			return nil, err
		}
		return db.QueryStructs[due](ctx, t, `SELECT id, farm_id FROM market_buy_orders
			WHERE status = 'open' AND farm_id IS NOT NULL AND expires_at <= $1 ORDER BY id LIMIT 200`, now)
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range list {
		done, err := inTx(ctx, s, func(t *db.Tx) (bool, error) {
			farm, err := farms.GetByID(ctx, t, x.FarmID, true)
			if err != nil || farm == nil {
				return false, err
			}
			o, err := getBuyOrder(ctx, t, x.ID, true)
			if err != nil || o == nil || o.Status != models.BuyOrderOpen { // 剛好被取消或收滿
				return false, err
			}
			_, err = s.refundBuyOrder(ctx, t, farm, o, models.BuyOrderExpired, now)
			return err == nil, err
		})
		if err != nil {
			return n, err
		}
		if done {
			n++
		}
	}
	return n, nil
}

// ---------- 別的頁面用的提示 ----------

// MarketHint 市集正在賣的一種東西：最低單價與那一件剩幾個。
type MarketHint struct{ Price, Qty int }

// marketCheapest 這些東西在市集目前的最低價（不含自己賣的、特殊種子）；市集關閉或自己還不能用時是空的。
func (s *GameService) marketCheapest(ctx context.Context, t *db.Tx, farm *models.Farm, codes []string) (map[string]MarketHint, error) {
	now := s.now()
	if len(codes) == 0 || !market.Current().Enabled || marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now) != "" {
		return nil, nil
	}
	type row struct {
		Code  string `db:"item_code"`
		Price int    `db:"unit_price"`
		Qty   int    `db:"qty_left"`
	}
	rows, err := db.QueryStructs[row](ctx, t, `SELECT DISTINCT ON (l.item_code) l.item_code, l.unit_price, l.qty_left
		FROM market_listings l JOIN market_shops sh ON sh.farm_id = l.farm_id
		WHERE l.status = 'open' AND l.expires_at > $1 AND l.qty_left > 0 AND sh.is_open AND NOT sh.admin_closed
			AND l.kind <> 'seed' AND l.farm_id <> $2 AND l.item_code = ANY($3)
		ORDER BY l.item_code, l.unit_price, l.id`, now, farm.ID, codes)
	if err != nil {
		return nil, err
	}
	out := make(map[string]MarketHint, len(rows))
	for _, r := range rows {
		out[r.Code] = MarketHint{r.Price, r.Qty}
	}
	return out, nil
}
