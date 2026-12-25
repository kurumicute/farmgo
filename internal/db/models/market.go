package models

// 玩家市集與借花粉（Go 版新增，Migration 0058；Python 版沒有對應的模型）。

import "time"

const (
	TableMarketShop        = "market_shops"
	TableMarketListing     = "market_listings"
	TableMarketListingSeed = "market_listing_seeds"
	TableMarketTrade       = "market_trades"
	TableMarketBuyOrder    = "market_buy_orders"
	TablePollenLoan        = "pollen_loans"
)

// 上架商品的種類（market_listings.kind）。
const (
	MarketKindCrop     = "crop"     // 作物（含品質、突變）
	MarketKindGood     = "good"     // 動物產品、加工品、菇、料理
	MarketKindMaterial = "material" // 山洞素材
	MarketKindSeed     = "seed"     // 特殊種子（雜交與一般）
)

// 上架商品的狀態（market_listings.status）。到期是用 expires_at 判斷，不另外改狀態。
const (
	ListingOpen      = "open"      // 上架中（expires_at 到了就算到期，剩下的放在待取回）
	ListingSold      = "sold"      // 全部賣完
	ListingCancelled = "cancelled" // 賣家下架（剩下的放在待取回）
	ListingReturned  = "returned"  // 剩下的已經取回
)

// MarketShop 賣場：每座農場一間（主鍵 farm_id）。等級 0 是沒有開店的免費小攤位（Migration 0070）。
//
// 約束：ck_market_shops_level_range。
type MarketShop struct {
	FarmID         int64      `db:"farm_id"`
	Title          string     `db:"title"`
	Level          int        `db:"level"`
	IsOpen         bool       `db:"is_open"`
	AdminClosed    bool       `db:"admin_closed"`
	TitleChangedAt *time.Time `db:"title_changed_at"`
	SalesSeenAt    *time.Time `db:"sales_seen_at"` // 賣家上次看賣出紀錄的時間（之後的成交算「有商品賣出」）
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
}

func (MarketShop) TableName() string { return TableMarketShop }

// MarketListing 上架的商品：一格一種商品。種子的 item_code 是作物代碼，種子本身記在 market_listing_seeds。
//
// 約束：ck_market_listings_kind_valid、ck_market_listings_status_valid、ck_market_listings_qty_range、
// ck_market_listings_price_positive。
type MarketListing struct {
	ID        int64      `db:"id"`
	FarmID    int64      `db:"farm_id"`
	Kind      string     `db:"kind"`
	ItemCode  string     `db:"item_code"`
	Quality   string     `db:"quality"`
	Mutation  string     `db:"mutation"`
	QtyTotal  int        `db:"qty_total"`
	QtyLeft   int        `db:"qty_left"`
	UnitPrice int        `db:"unit_price"`
	ListFee   int        `db:"list_fee"`
	Status    string     `db:"status"`
	CreatedAt time.Time  `db:"created_at"`
	ExpiresAt time.Time  `db:"expires_at"`
	ClosedAt  *time.Time `db:"closed_at"`
}

func (MarketListing) TableName() string { return TableMarketListing }

// MarketListingSeed 上架中的特殊種子（主鍵 seed_id：一顆種子同時只能在一格）。
type MarketListingSeed struct {
	SeedID    int64 `db:"seed_id"`
	ListingID int64 `db:"listing_id"`
}

func (MarketListingSeed) TableName() string { return TableMarketListingSeed }

// 收購單的狀態（market_buy_orders.status）。
const (
	BuyOrderOpen      = "open"
	BuyOrderFilled    = "filled"    // 收滿了
	BuyOrderCancelled = "cancelled" // 買家取消（剩下的金幣退回）
	BuyOrderExpired   = "expired"   // 到期（剩下的金幣退回；官方收購是當天結束）
)

// MarketBuyOrder 收購單（Migration 0070）：貼單時先扣住 qty_left × unit_price 的金幣。FarmID 是 nil 的是每日官方收購。
//
// 約束：ck_market_buy_orders_kind_valid、_quality_valid、_status_valid、_qty_range、_price_positive、_official。
type MarketBuyOrder struct {
	ID           int64      `db:"id"`
	FarmID       *int64     `db:"farm_id"`
	Kind         string     `db:"kind"`
	ItemCode     string     `db:"item_code"`
	Quality      string     `db:"quality"` // 最低品質（這個品質以上都收）
	QtyTotal     int        `db:"qty_total"`
	QtyLeft      int        `db:"qty_left"`
	UnitPrice    int        `db:"unit_price"`
	Status       string     `db:"status"`
	OfficialDay  *time.Time `db:"official_day"`
	OfficialSlot *int       `db:"official_slot"`
	CreatedAt    time.Time  `db:"created_at"`
	ExpiresAt    time.Time  `db:"expires_at"`
	ClosedAt     *time.Time `db:"closed_at"`
}

func (MarketBuyOrder) TableName() string { return TableMarketBuyOrder }

// MarketTrade 成交紀錄。group_id 是買家購買時所在的群組（收購單是交貨的人；只做紀錄，市集不分群組）。
// 來源是賣場商品（listing_id）或收購單（buy_order_id），剛好一個；pending_qty 是收購單收到、買家還沒領取的數量。
//
// 約束：ck_market_trades_amount_positive、ck_market_trades_source、ck_market_trades_pending_range。
type MarketTrade struct {
	ID           int64     `db:"id"`
	ListingID    *int64    `db:"listing_id"`
	BuyOrderID   *int64    `db:"buy_order_id"`
	PendingQty   int       `db:"pending_qty"`
	SellerFarmID int64     `db:"seller_farm_id"`
	BuyerFarmID  int64     `db:"buyer_farm_id"`
	GroupID      *int64    `db:"group_id"`
	Kind         string    `db:"kind"`
	ItemCode     string    `db:"item_code"`
	Quality      string    `db:"quality"`
	Mutation     string    `db:"mutation"`
	ItemName     string    `db:"item_name"`
	Qty          int       `db:"qty"`
	UnitPrice    int       `db:"unit_price"`
	Total        int       `db:"total"`
	Fee          int       `db:"fee"`
	CreatedAt    time.Time `db:"created_at"`
}

func (MarketTrade) TableName() string { return TableMarketTrade }

// 借花粉的狀態（pollen_loans.status）。
const (
	PollenOpen      = "open"      // 雜交進行中
	PollenUsed      = "used"      // 已領取結果
	PollenCancelled = "cancelled" // 借的人取消雜交（謝禮與手續費不退）
)

// PollenLoan 借花粉：借用當下的花粉快照（出借的種子之後怎麼處理都不影響這次雜交）。
//
// 約束：ck_pollen_loans_status_valid、ck_pollen_loans_fee_positive、ck_pollen_loans_not_self。
type PollenLoan struct {
	ID             int64      `db:"id"`
	LenderFarmID   int64      `db:"lender_farm_id"`
	BorrowerFarmID int64      `db:"borrower_farm_id"`
	GroupID        *int64     `db:"group_id"`
	SeedID         *int64     `db:"seed_id"`
	CropCode       string     `db:"crop_code"`
	GeneGrowth     int        `db:"gene_growth"`
	GeneYield      int        `db:"gene_yield"`
	GeneQuality    int        `db:"gene_quality"`
	GeneMutation   int        `db:"gene_mutation"`
	Generation     int        `db:"generation"`
	Mutation       string     `db:"mutation"`
	NoClone        bool       `db:"no_clone"`
	Fee            int        `db:"fee"`
	SystemFee      int        `db:"system_fee"`
	Status         string     `db:"status"`
	Success        *bool      `db:"success"`
	LenderGot      *bool      `db:"lender_got"` // 成功時出借的人有沒有拿到那一顆（種子庫滿了就沒有）
	CreatedAt      time.Time  `db:"created_at"`
	ClosedAt       *time.Time `db:"closed_at"`
}

func (PollenLoan) TableName() string { return TablePollenLoan }
