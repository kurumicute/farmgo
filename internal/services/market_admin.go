package services

// 玩家市集的管理網站（Go 版新增，2026-12-18）：賣場一覽、最近的成交紀錄、成交特別多的玩家組合（讓管理員人工檢查小號），
// 管理員關閉／重新開放賣場、把標題重設成預設值（寫入管理操作紀錄）。

import (
	"context"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/market"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/farms"
)

// MarketShopJSON 管理網站的一間賣場。
type MarketShopJSON struct {
	FarmID      int64     `json:"farm_id" db:"farm_id"`
	FarmName    string    `json:"farm_name" db:"farm_name"`
	Title       string    `json:"title" db:"title"`
	Level       int       `json:"level" db:"level"`
	IsOpen      bool      `json:"is_open" db:"is_open"`
	AdminClosed bool      `json:"admin_closed" db:"admin_closed"`
	Active      int       `json:"active" db:"active"`         // 上架中的格數
	Sales7d     int       `json:"sales_7d" db:"sales_7d"`     // 7 天內賣出筆數
	Revenue7d   int       `json:"revenue_7d" db:"revenue_7d"` // 7 天內成交金額
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
}

// MarketTradeJSON 管理網站的一筆成交。
type MarketTradeJSON struct {
	ID        int64     `json:"id" db:"id"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	Seller    string    `json:"seller" db:"seller"`
	SellerID  int64     `json:"seller_farm_id" db:"seller_farm_id"`
	Buyer     string    `json:"buyer" db:"buyer"`
	BuyerID   int64     `json:"buyer_farm_id" db:"buyer_farm_id"`
	GroupName *string   `json:"group_name" db:"group_name"`
	ItemName  string    `json:"item_name" db:"item_name"`
	Qty       int       `json:"qty" db:"qty"`
	UnitPrice int       `json:"unit_price" db:"unit_price"`
	Total     int       `json:"total" db:"total"`
	Fee       int       `json:"fee" db:"fee"`
}

// MarketPairJSON 7 天內成交特別多的玩家組合（雙向合計）。
type MarketPairJSON struct {
	A      string `json:"a" db:"a"`
	AID    int64  `json:"a_farm_id" db:"a_id"`
	B      string `json:"b" db:"b"`
	BID    int64  `json:"b_farm_id" db:"b_id"`
	Trades int    `json:"trades" db:"trades"`
	Total  int    `json:"total" db:"total"`
}

// MarketOrderJSON 管理網站的一張收購單（開著的玩家收購單、今天的官方收購；2026-12-25）。
type MarketOrderJSON struct {
	ID        int64     `json:"id" db:"id"`
	FarmID    *int64    `json:"farm_id" db:"farm_id"` // null = 官方收購
	FarmName  *string   `json:"farm_name" db:"farm_name"`
	ItemCode  string    `json:"-" db:"item_code"`
	ItemName  string    `json:"item_name" db:"item_name"`
	Quality   string    `json:"quality" db:"quality"`
	QtyTotal  int       `json:"qty_total" db:"qty_total"`
	QtyLeft   int       `json:"qty_left" db:"qty_left"`
	UnitPrice int       `json:"unit_price" db:"unit_price"`
	Paid      int       `json:"paid" db:"paid"` // 已經付出去的金幣
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	ExpiresAt time.Time `json:"expires_at" db:"expires_at"`
}

// MarketAdminJSON 管理網站的玩家市集頁。
type MarketAdminJSON struct {
	Orders  []MarketOrderJSON `json:"orders"`
	Shops   []MarketShopJSON  `json:"shops"`
	Trades  []MarketTradeJSON `json:"trades"`
	Pairs   []MarketPairJSON  `json:"pairs"`
	PairCap int               `json:"pair_cap"`
}

// Market 管理網站的玩家市集頁（賣場、最近 200 筆成交、7 天內成交最多的 20 對玩家）。
func (m *MonitorService) Market(ctx context.Context) (MarketAdminJSON, error) {
	out := MarketAdminJSON{Orders: []MarketOrderJSON{}, Shops: []MarketShopJSON{}, Trades: []MarketTradeJSON{}, Pairs: []MarketPairJSON{},
		PairCap: market.Current().PairDayCap}
	now := m.clock.Now()
	week := now.Add(-7 * 24 * time.Hour)
	err := m.db.InTx(ctx, db.TxOptions{ReadOnly: true}, func(t *db.Tx) error {
		var err error
		if out.Shops, err = db.QueryStructs[MarketShopJSON](ctx, t, `SELECT sh.farm_id, f.name AS farm_name, sh.title, sh.level,
				sh.is_open, sh.admin_closed, sh.created_at,
				(SELECT count(*)::int FROM market_listings l WHERE l.farm_id = sh.farm_id AND l.status = 'open'
					AND l.expires_at > $1 AND l.qty_left > 0) AS active,
				(SELECT count(*)::int FROM market_trades tr WHERE tr.seller_farm_id = sh.farm_id AND tr.created_at > $2) AS sales_7d,
				(SELECT COALESCE(sum(total), 0)::bigint FROM market_trades tr WHERE tr.seller_farm_id = sh.farm_id
					AND tr.created_at > $2) AS revenue_7d
			FROM market_shops sh JOIN farms f ON f.id = sh.farm_id ORDER BY revenue_7d DESC, sh.farm_id`, now, week); err != nil {
			return err
		}
		if out.Trades, err = db.QueryStructs[MarketTradeJSON](ctx, t, `SELECT tr.id, tr.created_at, s.name AS seller,
				tr.seller_farm_id, b.name AS buyer, tr.buyer_farm_id, g.name AS group_name, tr.item_name, tr.qty, tr.unit_price,
				tr.total, tr.fee
			FROM market_trades tr JOIN farms s ON s.id = tr.seller_farm_id JOIN farms b ON b.id = tr.buyer_farm_id
			LEFT JOIN groups g ON g.id = tr.group_id ORDER BY tr.id DESC LIMIT 200`); err != nil {
			return err
		}
		if out.Orders, err = db.QueryStructs[MarketOrderJSON](ctx, t, `SELECT o.id, o.farm_id, f.name AS farm_name, o.item_code,
				'' AS item_name, o.quality, o.qty_total, o.qty_left, o.unit_price, o.created_at, o.expires_at,
				CASE WHEN o.farm_id IS NULL THEN (SELECT COALESCE(sum(total), 0)::bigint FROM market_official_fills x WHERE x.order_id = o.id)
					ELSE (SELECT COALESCE(sum(total), 0)::bigint FROM market_trades x WHERE x.buy_order_id = o.id) END AS paid
			FROM market_buy_orders o LEFT JOIN farms f ON f.id = o.farm_id
			WHERE o.expires_at > $1 AND (o.status = 'open' OR o.farm_id IS NULL)
			ORDER BY o.official_slot NULLS LAST, o.id DESC`, now); err != nil {
			return err
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return err
		}
		for i := range out.Orders {
			out.Orders[i].ItemName = ItemName(out.Orders[i].ItemCode, names)
		}
		out.Pairs, err = db.QueryStructs[MarketPairJSON](ctx, t, `SELECT fa.name AS a, x.a_id, fb.name AS b, x.b_id, x.trades, x.total
			FROM (SELECT LEAST(seller_farm_id, buyer_farm_id) AS a_id, GREATEST(seller_farm_id, buyer_farm_id) AS b_id,
					count(*)::int AS trades, sum(total)::bigint AS total
				FROM market_trades WHERE created_at > $1 GROUP BY 1, 2) x
			JOIN farms fa ON fa.id = x.a_id JOIN farms fb ON fb.id = x.b_id
			ORDER BY x.total DESC, x.trades DESC LIMIT 20`, week)
		return err
	})
	return out, err
}

// 管理員對賣場的操作。
const (
	MarketAdminClose      = "close"       // 關閉（違規）：別人看不到、買不到，店主不能改成營業中
	MarketAdminReopen     = "reopen"      // 重新開放
	MarketAdminResetTitle = "reset_title" // 標題重設成「〇〇的賣場」
)

// AdminMarketShop 管理員關閉、重新開放賣場或重設標題（寫入管理操作紀錄）。
func (a *AdminService) AdminMarketShop(ctx context.Context, actor string, farmID int64, action, reasonIn string) (MarketShopJSON, error) {
	reason, err := adminReason(reasonIn)
	if err != nil {
		return MarketShopJSON{}, err
	}
	if action != MarketAdminClose && action != MarketAdminReopen && action != MarketAdminResetTitle {
		return MarketShopJSON{}, gameerr.Validationf("不支援的操作：%s。", action)
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (MarketShopJSON, error) {
		shop, err := getShop(ctx, t, farmID, true)
		if err != nil {
			return MarketShopJSON{}, err
		}
		farm, err := farms.GetByID(ctx, t, farmID, false)
		if err != nil {
			return MarketShopJSON{}, err
		}
		if shop == nil || farm == nil {
			return MarketShopJSON{}, gameerr.NotFoundf("農場 #%d 沒有賣場。", farmID)
		}
		now := a.now()
		before := map[string]any{"title": shop.Title, "admin_closed": shop.AdminClosed, "is_open": shop.IsOpen}
		switch action {
		case MarketAdminClose:
			shop.AdminClosed, shop.IsOpen = true, false
		case MarketAdminReopen:
			shop.AdminClosed = false
		case MarketAdminResetTitle:
			shop.Title = market.DefaultTitle(farm.Name)
			if shop.Level < 1 { // 免費小攤位
				shop.Title = market.StallTitle(farm.Name)
			}
		}
		if _, err := t.Exec(ctx, `UPDATE market_shops SET title = $2, admin_closed = $3, is_open = $4, updated_at = $5
			WHERE farm_id = $1`, farmID, shop.Title, shop.AdminClosed, shop.IsOpen, now); err != nil {
			return MarketShopJSON{}, err
		}
		after := map[string]any{"title": shop.Title, "admin_closed": shop.AdminClosed, "is_open": shop.IsOpen}
		if err := a.audit(ctx, t, actor, "market_shop_"+action, "farm", &farmID,
			map[string]any{"before": before, "after": after, "reason": reason}); err != nil {
			return MarketShopJSON{}, err
		}
		return MarketShopJSON{FarmID: farmID, FarmName: farm.Name, Title: shop.Title, Level: shop.Level, IsOpen: shop.IsOpen,
			AdminClosed: shop.AdminClosed, CreatedAt: shop.CreatedAt}, nil
	})
}
