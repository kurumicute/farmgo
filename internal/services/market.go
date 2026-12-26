package services

// 玩家市集（Go 版新增，2026-12-18，Migration 0058；規則見 game/market，設計見「玩家市集_流程圖.md」）。
//   - 每座農場一間賣場：開店、升級（增加格數）、改標題、營業中／休息中。沒開店的人有免費小攤位（等級 0，2026-12-25）。
//   - 總覽直接列商品：同樣的商品排在一起、便宜的在前（2026-12-25；原本列賣場，要一間一間點進去）。
//   - 收購單與官方收購在 market_orders.go。
//   - 上架：物品先從倉庫、素材背包或種子庫移出，付擺攤費；72 小時到期或下架後剩下的放在「待取回」。
//   - 購買：選數量照標價成交；依 farm_id 由小到大鎖定雙方農場，再鎖定商品。賣家實拿成交金額扣掉手續費。
//   - 市集不分群組；成交紀錄記下買家當時所在的群組。

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/craftprice"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/genetics"
	"farmgm/internal/game/market"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/animals"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
	labrepo "farmgm/internal/repositories/seedlab"

	generepo "farmgm/internal/repositories/genetics"
)

// 市集總覽的篩選。
const (
	MarketFilterAll      = "all"
	MarketFilterGroup    = "group"  // 🏠 只看本群組
	MarketFilterHybrid   = "hybrid" // 雜交種子
	MarketFilterSeed     = "seed"   // 一般特殊種子
	MarketFilterCrop     = "crop"
	MarketFilterGood     = "good"
	MarketFilterMaterial = "material"
)

// MarketFilters 篩選的順序（2026-12-18 使用者要求拿掉「可借花粉」：借花粉只在實驗室的「🌸 借花粉」頁）。
var MarketFilters = []string{MarketFilterAll, MarketFilterGroup, MarketFilterHybrid, MarketFilterSeed, MarketFilterCrop,
	MarketFilterGood, MarketFilterMaterial}

// MarketItemView 賣場上的一件商品。
type MarketItemView struct {
	ListingID int64
	Kind      string
	ItemCode  string
	Quality   string
	Mutation  string
	Name      string // 含品質（作物）或「種子」字樣
	QtyLeft   int
	QtyTotal  int
	UnitPrice int
	ListFee   int
	CreatedAt time.Time
	ExpiresAt time.Time
	Expired   bool         // 到期（剩下的放在待取回）
	Cancelled bool         // 已下架（剩下的放在待取回）
	Seed      *LabSeedView // 特殊種子：剩下的第一顆（含培育者、育苗者）
	Hybrid    bool         // 雜交種子
}

// MarketOffer 市集總覽的一件商品。
type MarketOffer struct {
	MarketItemView
	FarmID    int64
	Title     string // 賣場標題
	Owner     string // 店主的農場名稱
	SameGroup bool   // 店主在目前的群組
	Mine      bool   // 自己賣的
	Again     bool   // 和上一件是同樣的商品（價格一樣或比較貴）
}

// MarketQuery 市集總覽的條件。Codes 有值時只看這些東西（從訂單、實驗室的「去市集買」進來），不看 Filter。
type MarketQuery struct {
	Filter string
	Page   int // 從 0 開始
	Codes  []string
}

// MarketOverview 市集總覽。
type MarketOverview struct {
	Enabled       bool
	Filter        string
	Codes         []string      // 只看這些東西（空的 = 依 Filter）
	Offers        []MarketOffer // 這一頁
	Total         int           // 符合篩選的商品數
	OpenShops     int           // 全部有商品的賣場、攤位
	GroupShops    int           // 其中本群組的
	Page, Pages   int           // 從 0 開始
	HasShop       bool
	UnseenSales   int          // 自己賣場還沒看過的成交筆數
	PendingReturn int          // 自己賣場待取回的格數
	Wants         []MarketWant // 別人與官方開著的收購單（官方在前，再來是現在能交的）
	Received      int          // 自己的收購單收到、還沒領取的數量
}

// MarketShopView 一間賣場（買家看到的）。
type MarketShopView struct {
	FarmID   int64
	Title    string
	Owner    string
	Level    int
	IsOpen   bool
	Items    []MarketItemView
	Mine     bool
	Gold     int    // 看的人的金幣
	Blocked  string // 不能購買的原因（等級、天數；空字串 = 可以）
	BuyToday int    // 自己今天買入總額
	BuyCap   int
	PairLeft int // 今天和這位賣家還能成交多少
}

// MarketTradeView 成交紀錄。
type MarketTradeView struct {
	Buyer     string
	Seller    string
	Name      string
	Qty       int
	UnitPrice int
	Total     int
	Fee       int
	CreatedAt time.Time
}

// MyMarketShopView 我的賣場。
type MyMarketShopView struct {
	Enabled      bool
	Exists       bool // 已經開店（Level ≥ 1）；false 時是免費小攤位，格數可能是 0（管理員關閉小攤位）
	Gold         int
	OpenGold     int
	Title        string
	Level        int
	Slots        int
	IsOpen       bool
	AdminClosed  bool
	Active       []MarketItemView // 上架中（佔格子）
	Pending      []MarketItemView // 待取回（到期、下架、賣完以外剩下的）
	UpgradeCost  int              // 0 = 已經最高級
	NextSlots    int
	TitleGold    int
	TitleToday   bool // 今天已經改過標題
	TodayCount   int
	TodayNet     int
	TodayFee     int
	NewSales     []MarketTradeView // 上次看過之後的成交
	Blocked      string            // 不能上架的原因（等級、天數）
	LevelGateMin int
}

// MarketSellable 可以上架的物品。
type MarketSellable struct {
	Kind        string
	Key         string // 上架時用：kind|代碼|品質|突變，種子是 seed|種子 ID
	Name        string
	Qty         int // 可以上架的數量（扣掉 24 小時內買到的）
	Locked      int // 24 小時內買到、還不能上架的數量
	Ref         int // 參考價
	MaxPrice    int
	SuggestLow  int
	SuggestHigh int
	Seed        *LabSeedView
}

// ---------- 共用 ----------

func marketDayStart(now time.Time) time.Time {
	l := now.In(clock.TaipeiTZ)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
}

// marketBlocked 等級與建立天數門檻（和送禮互助相同的做法）；空字串 = 可以。who 空字串 = 自己，否則是對方的農場名稱。
// 回傳已依玩家語言翻好的句子（2026-12-18）。
func marketBlocked(ctx context.Context, who string, level int, createdAt, now time.Time) string {
	c := market.Current()
	if level < c.MinLevel {
		if who == "" {
			return txf(ctx, "你的農場要 Lv.%d 才能使用玩家市集（目前 Lv.%d）。", c.MinLevel, level)
		}
		return txf(ctx, "%s的農場要 Lv.%d 才能使用玩家市集（目前 Lv.%d）。", who, c.MinLevel, level)
	}
	if need := createdAt.Add(time.Duration(c.MinFarmDays) * 24 * time.Hour); now.Before(need) {
		if who == "" {
			return txf(ctx, "你的農場要建立滿 %d 天才能使用玩家市集。", c.MinFarmDays)
		}
		return txf(ctx, "%s的農場要建立滿 %d 天才能使用玩家市集。", who, c.MinFarmDays)
	}
	return ""
}

func marketEnabled() error {
	if !market.Current().Enabled {
		return gameerr.Validationf("玩家市集目前暫停開放。")
	}
	return nil
}

// marketCatalog 一筆交易中的物品名稱與參考價。
type marketCatalog struct {
	crops    map[string]*models.CropType
	produce  map[string]crops.Produce
	settings balance.GeneticsSettings
	quotes   map[string]craftprice.Quote
	animal   map[string][2]any // 動物產品代碼 → [名稱, 售價]
}

func (s *GameService) marketCatalog(ctx context.Context, t *db.Tx, now time.Time) (*marketCatalog, error) {
	c := &marketCatalog{animal: map[string][2]any{}}
	var err error
	if c.crops, err = s.cropMap(ctx, t); err != nil {
		return nil, err
	}
	if c.produce, err = crops.ProduceMap(ctx, t); err != nil {
		return nil, err
	}
	if _, c.settings, err = generepo.Current(ctx, t); err != nil {
		return nil, err
	}
	if c.quotes, err = craftQuotes(ctx, t, now); err != nil {
		return nil, err
	}
	list, err := animals.ListAll(ctx, t, false)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		c.animal[a.ProductCode] = [2]any{a.ProductName, a.ProductPrice}
	}
	return c, nil
}

// item 物品的名稱與參考價；不能在市集賣的物品 ok = false。
func (c *marketCatalog) item(kind, code, quality, mutation string) (name string, ref int, ok bool) {
	switch kind {
	case models.MarketKindCrop:
		p, found := c.produce[code]
		if !found {
			return "", 0, false
		}
		name = genetics.ProduceName(p.Crop.Name, p.Crop.VariantName, mutation)
		if quality != "" && quality != "normal" {
			name += "（" + balance.Qualities[quality] + "）"
		}
		return name, genetics.UnitPrice(p.Crop.Code, p.Crop.SellPrice, quality, mutation, c.settings), true
	case models.MarketKindGood:
		if g, found := balance.Goods[code]; found {
			price := g.SellPrice
			if q, has := c.quotes[code]; has {
				price = q.Price
			}
			name = g.Name
			if quality != "" && quality != "normal" { // 用作物做的加工品有品質（2026-12-23）
				name += "（" + balance.Qualities[quality] + "）"
			}
			return name, QualityPrice(price, quality, c.settings), true
		}
		if a, found := c.animal[code]; found {
			return a[0].(string), a[1].(int), true
		}
	case models.MarketKindMaterial:
		if ref, found := market.Current().MaterialRefs[code]; found {
			return exploration.Materials[code].Name, ref, true
		}
	case models.MarketKindSeed:
		if cr := c.crops[code]; cr != nil {
			return cr.Name + "種子", cr.SellPrice, true
		}
	}
	return "", 0, false
}

// kindOfItem 庫存物品屬於哪一種上架種類（不能賣的回傳 ""）。
func (c *marketCatalog) kindOfItem(code string) string {
	if _, ok := c.produce[code]; ok {
		return models.MarketKindCrop
	}
	if _, ok := balance.Goods[code]; ok {
		return models.MarketKindGood
	}
	if _, ok := c.animal[code]; ok {
		return models.MarketKindGood
	}
	if _, ok := market.Current().MaterialRefs[code]; ok {
		return models.MarketKindMaterial
	}
	return ""
}

func getShop(ctx context.Context, t *db.Tx, farmID int64, forUpdate bool) (*models.MarketShop, error) {
	sql := "SELECT * FROM market_shops WHERE farm_id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[models.MarketShop](ctx, t, sql, farmID)
}

func getListing(ctx context.Context, t *db.Tx, id int64, forUpdate bool) (*models.MarketListing, error) {
	sql := "SELECT * FROM market_listings WHERE id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[models.MarketListing](ctx, t, sql, id)
}

// listingSeeds 上架中的種子（依 ID）。
func listingSeeds(ctx context.Context, t *db.Tx, listingID int64, forUpdate bool) ([]models.LabSeed, error) {
	sql := `SELECT s.* FROM lab_seeds s JOIN market_listing_seeds m ON m.seed_id = s.id WHERE m.listing_id = $1 ORDER BY s.id`
	if forUpdate {
		sql += " FOR UPDATE OF s"
	}
	return db.QueryStructs[models.LabSeed](ctx, t, sql, listingID)
}

// activeListing 上架中、還沒到期、還有剩的商品。
func activeListing(l *models.MarketListing, now time.Time) bool {
	return l.Status == models.ListingOpen && now.Before(l.ExpiresAt) && l.QtyLeft > 0
}

// pendingListing 待取回：到期或下架，還有剩的。
func pendingListing(l *models.MarketListing, now time.Time) bool {
	return l.QtyLeft > 0 && (l.Status == models.ListingCancelled || (l.Status == models.ListingOpen && !now.Before(l.ExpiresAt)))
}

// itemViews 上架商品的顯示資料；特殊種子與培育者名稱整批讀一次（2026-12-22，原本每件種子商品各查 2 次）。
func (s *GameService) itemViews(ctx context.Context, t *db.Tx, list []models.MarketListing, cat *marketCatalog, now time.Time) ([]MarketItemView, error) {
	var ids []int64
	for i := range list {
		if list[i].Kind == models.MarketKindSeed {
			ids = append(ids, list[i].ID)
		}
	}
	seeds := map[int64]*LabSeedView{} // 商品 → 第一顆種子（同一件商品的作物、基因、突變都一樣）
	if len(ids) > 0 {
		type pair struct {
			Listing int64 `db:"listing_id"`
			Seed    int64 `db:"seed_id"`
			Credits int   `db:"credits"` // 這件商品的種子有幾種培育者／育苗者組合
		}
		pairs, err := db.QueryStructs[pair](ctx, t, `SELECT m.listing_id, min(s.id) AS seed_id,
				count(DISTINCT (s.breeder_farm_id, s.cloner_farm_id, s.co_breeder_farm_id))::int AS credits FROM market_listing_seeds m
			JOIN lab_seeds s ON s.id = m.seed_id WHERE m.listing_id = ANY($1) GROUP BY m.listing_id`, ids)
		if err != nil {
			return nil, err
		}
		seedIDs := make([]int64, len(pairs))
		for i, p := range pairs {
			seedIDs[i] = p.Seed
		}
		rows, err := db.QueryStructs[models.LabSeed](ctx, t, "SELECT * FROM lab_seeds WHERE id = ANY($1)", seedIDs)
		if err != nil {
			return nil, err
		}
		views := make([]*LabSeedView, 0, len(pairs))
		for _, p := range pairs {
			if i := slices.IndexFunc(rows, func(r models.LabSeed) bool { return r.ID == p.Seed }); i >= 0 {
				sv := seedView(&rows[i], cat.crops)
				if p.Credits > 1 {
					clearCredit(&sv)
				}
				seeds[p.Listing] = &sv
				views = append(views, &sv)
			}
		}
		if err := s.fillSeedNames(ctx, t, views); err != nil {
			return nil, err
		}
	}
	out := make([]MarketItemView, len(list))
	for i := range list {
		out[i] = itemView(&list[i], seeds[list[i].ID], cat, now)
	}
	return out, nil
}

func itemView(l *models.MarketListing, seed *LabSeedView, cat *marketCatalog, now time.Time) MarketItemView {
	name, _, _ := cat.item(l.Kind, l.ItemCode, l.Quality, l.Mutation)
	if name == "" {
		name = l.ItemCode
	}
	v := MarketItemView{ListingID: l.ID, Kind: l.Kind, ItemCode: l.ItemCode, Quality: l.Quality, Mutation: l.Mutation,
		Name: name, QtyLeft: l.QtyLeft, QtyTotal: l.QtyTotal, UnitPrice: l.UnitPrice, ListFee: l.ListFee,
		CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt, Expired: l.Status == models.ListingOpen && !now.Before(l.ExpiresAt),
		Cancelled: l.Status == models.ListingCancelled}
	if l.Kind == models.MarketKindSeed {
		v.Hybrid = seedlab.IsHybrid(l.ItemCode)
		if seed != nil {
			v.Seed = seed
			v.Name = marketSeedName(*seed)
		}
	}
	return v
}

// ---------- 賣場 ----------

// OpenMarketShop 開店（付開店費）。
func (s *GameService) OpenMarketShop(ctx context.Context, playerID int64) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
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
		shop, err := getShop(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if shop != nil && shop.Level > 0 {
			return ActionResult{}, gameerr.Validationf("你已經有賣場了。")
		}
		cfg := market.Current()
		if farm.Gold < cfg.OpenGold {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：開店需要 %s，目前只有 %s。",
				numfmt.Comma(cfg.OpenGold), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= cfg.OpenGold
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		title := market.DefaultTitle(farm.Name)
		// 原本有小攤位（等級 0）時升成 Lv.1：上架中的商品、還沒看過的成交都留著
		if _, err := t.Exec(ctx, `INSERT INTO market_shops (farm_id, title, level, is_open, created_at, updated_at)
			VALUES ($1, $2, 1, true, $3, $3)
			ON CONFLICT (farm_id) DO UPDATE SET title = EXCLUDED.title, level = 1, updated_at = EXCLUDED.updated_at`, farm.ID, title, now); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvMarketShop, truncRunes("開店："+title, 200), rec{GoldDelta: -cfg.OpenGold}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🏪 開店了！「%s」可以放 %d 件商品，花費 %s 金幣。", title, cfg.Slots(1), numfmt.Comma(cfg.OpenGold)),
			farm.Gold, -cfg.OpenGold, "", 0), nil
	})
}

// renameShop 農場改名時，賣場標題還是預設的（開店、擺攤時用農場名稱產生的）就跟著換；玩家自己取的標題不動（2026-12-26）。
func (s *GameService) renameShop(ctx context.Context, t *db.Tx, farmID int64, oldName, newName string) error {
	shop, err := getShop(ctx, t, farmID, true)
	if err != nil || shop == nil {
		return err
	}
	var title string
	switch shop.Title {
	case market.DefaultTitle(oldName):
		title = market.DefaultTitle(newName)
	case market.StallTitle(oldName):
		title = market.StallTitle(newName)
	default:
		return nil
	}
	_, err = t.Exec(ctx, "UPDATE market_shops SET title = $2, updated_at = $3 WHERE farm_id = $1", farmID, title, s.now())
	return err
}

// needShop 要開店才能做的事（升級、改標題）：小攤位先開店。
func needShop(shop *models.MarketShop) error {
	if shop.Level < 1 {
		return gameerr.Validationf("這是免費小攤位，先開店才能升級、改標題。")
	}
	return nil
}

// lockedStall 上架用：鎖定農場與賣場；沒開店的人自動擺一個免費小攤位（等級 0）。
func (s *GameService) lockedStall(ctx context.Context, t *db.Tx, playerID int64) (*models.Farm, *models.MarketShop, error) {
	farm, err := s.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, nil, err
	}
	shop, err := getShop(ctx, t, farm.ID, true)
	if err != nil || shop != nil {
		return farm, shop, err
	}
	if market.Current().StallSlots == 0 {
		return nil, nil, gameerr.Validationf("你還沒有賣場，先到「🏪 玩家市集 → 我的賣場」開店。")
	}
	if _, err := t.Exec(ctx, `INSERT INTO market_shops (farm_id, title, level, is_open, created_at, updated_at)
		VALUES ($1, $2, 0, true, $3, $3)`, farm.ID, market.StallTitle(farm.Name), s.now()); err != nil {
		return nil, nil, err
	}
	shop, err = getShop(ctx, t, farm.ID, true)
	return farm, shop, err
}

// lockedShop 鎖定自己的農場與賣場（沒有賣場時回傳錯誤）。
func (s *GameService) lockedShop(ctx context.Context, t *db.Tx, playerID int64) (*models.Farm, *models.MarketShop, error) {
	farm, err := s.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, nil, err
	}
	shop, err := getShop(ctx, t, farm.ID, true)
	if err != nil {
		return nil, nil, err
	}
	if shop == nil {
		return nil, nil, gameerr.Validationf("你還沒有賣場，先到「🏪 玩家市集 → 我的賣場」開店。")
	}
	return farm, shop, nil
}

// UpgradeMarketShop 升級賣場（每級增加格數）。
func (s *GameService) UpgradeMarketShop(ctx context.Context, playerID int64) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, shop, err := s.lockedShop(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := needShop(shop); err != nil {
			return ActionResult{}, err
		}
		cfg := market.Current()
		cost, ok := cfg.UpgradeCost(shop.Level)
		if !ok {
			return ActionResult{}, gameerr.Validationf("賣場已經是最高等級了。")
		}
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：升級需要 %s，目前只有 %s。",
				numfmt.Comma(cost), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= cost
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		level := shop.Level + 1
		if _, err := t.Exec(ctx, "UPDATE market_shops SET level = $2, updated_at = $3 WHERE farm_id = $1", farm.ID, level, s.now()); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvMarketShop, fmt.Sprintf("賣場升級到 Lv.%d（%d 格）", level, cfg.Slots(level)),
			rec{GoldDelta: -cost}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "⬆️ 賣場升級到 Lv.%d，可以放 %d 件商品，花費 %s 金幣。", level, cfg.Slots(level), numfmt.Comma(cost)),
			farm.Gold, -cost, "", 0), nil
	})
}

// SetMarketTitle 改賣場標題（付費，每天最多 1 次）。
func (s *GameService) SetMarketTitle(ctx context.Context, playerID int64, raw string) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	title, err := market.CleanTitle(raw)
	if err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, shop, err := s.lockedShop(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := needShop(shop); err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if shop.TitleChangedAt != nil && !shop.TitleChangedAt.Before(marketDayStart(now)) {
			return ActionResult{}, gameerr.Validationf("今天已經改過標題了，明天再來。")
		}
		if title == shop.Title {
			return ActionResult{}, gameerr.Validationf("標題沒有改變。")
		}
		cost := market.Current().TitleGold
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：改標題需要 %s，目前只有 %s。",
				numfmt.Comma(cost), numfmt.Comma(farm.Gold))
		}
		if cost > 0 {
			farm.Gold -= cost
			if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return ActionResult{}, err
			}
		}
		if _, err := t.Exec(ctx, "UPDATE market_shops SET title = $2, title_changed_at = $3, updated_at = $3 WHERE farm_id = $1",
			farm.ID, title, now); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvMarketShop, truncRunes("賣場改標題："+title, 200), rec{GoldDelta: -cost}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "✏️ 賣場標題改成「%s」，花費 %s 金幣。", title, numfmt.Comma(cost)), farm.Gold, -cost, "", 0), nil
	})
}

// ToggleMarketShop 切換營業中／休息中（休息中別人看不到、買不到，上架期限照樣計時）。
func (s *GameService) ToggleMarketShop(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, shop, err := s.lockedShop(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if shop.AdminClosed {
			return ActionResult{}, gameerr.Validationf("你的賣場被管理員關閉了，暫時不能營業。")
		}
		open := !shop.IsOpen
		if _, err := t.Exec(ctx, "UPDATE market_shops SET is_open = $2, updated_at = $3 WHERE farm_id = $1", farm.ID, open, s.now()); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🔔 賣場營業中，別人可以在市集看到你的商品。")
		if !open {
			msg = txt(ctx, "💤 賣場休息中：市集不會列出，別人也買不到；上架期限照樣計時。")
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// ---------- 上架 ----------

// seedSig 同款種子：作物、4 個基因、突變都相同。世代與培育者不影響種出來的結果，不分開
// （2026-12-24 使用者要求：原本連世代、培育者也要一樣，同樣的種子被拆成很多種）。
func seedSig(x *models.LabSeed) string {
	return fmt.Sprintf("%s|%d|%d|%d|%d|%s", x.CropCode, x.GeneGrowth, x.GeneYield, x.GeneQuality, x.GeneMutation, x.Mutation)
}

// sameCredit 兩顆種子的培育者、育苗者、共同培育者都相同。
func sameCredit(a, b *models.LabSeed) bool {
	same := func(x, y *int64) bool { return x == y || x != nil && y != nil && *x == *y }
	return same(a.BreederFarmID, b.BreederFarmID) && same(a.ClonerFarmID, b.ClonerFarmID) && same(a.CoBreederFarmID, b.CoBreederFarmID)
}

// clearCredit 同一格裡混了不同人培育的種子：不顯示培育者（只寫其中一位會誤導）。
func clearCredit(v *LabSeedView) { v.BreederID, v.ClonerID, v.CoBreederID = 0, 0, 0 }

// marketSeedName 市集顯示的種子名稱：同款不分世代，所以不寫第幾代。
func marketSeedName(v LabSeedView) string {
	if v.MutationName != "" {
		return v.CropName + " ✨" + v.MutationName
	}
	return v.CropName
}

// MarketSellables 可以上架的物品（kind：crop／good／material／seed）。
func (s *GameService) MarketSellables(ctx context.Context, playerID int64, kind string) ([]MarketSellable, error) {
	return inTx(ctx, s, func(t *db.Tx) ([]MarketSellable, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		now := s.now()
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return nil, err
		}
		cfg := market.Current()
		since := now.Add(-time.Duration(cfg.ResaleHours) * time.Hour)
		var out []MarketSellable
		add := func(kind, key, name string, qty, locked, ref int, sv *LabSeedView) {
			lo, hi := cfg.Suggest(ref)
			out = append(out, MarketSellable{Kind: kind, Key: key, Name: name, Qty: qty, Locked: locked, Ref: ref,
				MaxPrice: cfg.MaxPrice(ref, kind == models.MarketKindSeed), SuggestLow: lo, SuggestHigh: hi, Seed: sv})
		}
		if kind == models.MarketKindSeed {
			seeds, err := labrepo.ListSeeds(ctx, t, farm.ID)
			if err != nil {
				return nil, err
			}
			groups := map[string][]*models.LabSeed{}
			var order []string
			for i := range seeds {
				x := &seeds[i]
				if x.Status != models.LabSeedStored || GiftLocked(x) { // 別人送的雜交種子不能上架（2026-12-18）
					continue
				}
				sig := seedSig(x)
				if _, ok := groups[sig]; !ok {
					order = append(order, sig)
				}
				groups[sig] = append(groups[sig], x)
			}
			var views []*LabSeedView
			for _, sig := range order {
				g := groups[sig]
				ok, locked := 0, 0
				var first *models.LabSeed
				for _, x := range g {
					if x.MarketBoughtAt != nil && x.MarketBoughtAt.After(since) {
						locked++
						continue
					}
					if first == nil {
						first = x
					}
					ok++
				}
				if first == nil {
					first = g[0]
				}
				_, ref, _ := cat.item(kind, first.CropCode, "", "")
				sv := seedView(first, cat.crops)
				if slices.ContainsFunc(g, func(x *models.LabSeed) bool { return !sameCredit(x, first) }) {
					clearCredit(&sv)
				}
				views = append(views, &sv)
				add(kind, "seed|"+strconv.FormatInt(first.ID, 10), marketSeedName(sv), ok, locked, ref, &sv)
			}
			return out, s.fillSeedNames(ctx, t, views) // 一次查完所有種子的培育者
		}
		stacks, err := inventory.ListItems(ctx, t, farm.ID)
		if err != nil {
			return nil, err
		}
		bought, err := boughtRecently(ctx, t, farm.ID, since)
		if err != nil {
			return nil, err
		}
		for _, it := range stacks {
			if it.Quantity <= 0 || cat.kindOfItem(it.ItemCode) != kind {
				continue
			}
			name, ref, ok := cat.item(kind, it.ItemCode, it.Quality, it.Mutation)
			if !ok {
				continue
			}
			locked := min(it.Quantity, bought[itemKey{it.ItemCode, it.Quality, it.Mutation}])
			add(kind, strings.Join([]string{kind, it.ItemCode, it.Quality, it.Mutation}, "|"), name, it.Quantity-locked, locked, ref, nil)
		}
		if kind == models.MarketKindMaterial {
			slices.SortStableFunc(out, func(a, b MarketSellable) int {
				return slices.Index(market.MaterialOrder, strings.Split(a.Key, "|")[1]) -
					slices.Index(market.MaterialOrder, strings.Split(b.Key, "|")[1])
			})
		}
		return out, nil
	})
}

// ListOnMarket 上架：key 是 MarketSellable.Key；付擺攤費，物品移到賣場。
func (s *GameService) ListOnMarket(ctx context.Context, playerID int64, key string, qty, unitPrice int) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	if qty < 1 || qty > market.MaxListQty {
		return ActionResult{}, gameerr.Validationf("數量要在 1–%d 之間。", market.MaxListQty)
	}
	if unitPrice < 1 {
		return ActionResult{}, gameerr.Validationf("單價至少 1 金幣。")
	}
	parts := strings.Split(key, "|")
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, shop, err := s.lockedStall(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if why := marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		cfg := market.Current()
		used, _, err := db.QueryValue[int](ctx, t, `SELECT count(*)::int FROM market_listings
			WHERE farm_id = $1 AND status = 'open' AND expires_at > $2 AND qty_left > 0`, farm.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if used >= cfg.Slots(shop.Level) && shop.Level < 1 {
			return ActionResult{}, gameerr.Validationf("免費小攤位只能放 %d 件，開店可以放 %d 件。", cfg.Slots(0), cfg.Slots(1))
		}
		if used >= cfg.Slots(shop.Level) {
			return ActionResult{}, gameerr.Validationf("賣場已滿（%d 格），升級賣場或先下架。", cfg.Slots(shop.Level))
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return ActionResult{}, err
		}
		since := now.Add(-time.Duration(cfg.ResaleHours) * time.Hour)
		var kind, code, quality, mutation string
		var seeds []models.LabSeed
		switch {
		case len(parts) == 2 && parts[0] == models.MarketKindSeed:
			id, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return ActionResult{}, gameerr.NotFoundf("找不到這顆種子。")
			}
			if _, err := s.lockedLab(ctx, t, farm); err != nil {
				return ActionResult{}, err
			}
			first, err := storedSeed(ctx, t, farm.ID, id)
			if err != nil {
				return ActionResult{}, err
			}
			all, err := db.QueryStructs[models.LabSeed](ctx, t, `SELECT * FROM lab_seeds WHERE farm_id = $1 AND status = 'stored'
				AND crop_code = $2 ORDER BY (id = $3) DESC, id FOR UPDATE`, farm.ID, first.CropCode, first.ID)
			if err != nil {
				return ActionResult{}, err
			}
			if GiftLocked(first) {
				return ActionResult{}, gameerr.Validationf("%s", NoCloneReason)
			}
			sig := seedSig(first)
			for _, x := range all {
				if seedSig(&x) == sig && !GiftLocked(&x) && (x.MarketBoughtAt == nil || !x.MarketBoughtAt.After(since)) && len(seeds) < qty {
					seeds = append(seeds, x)
				}
			}
			if len(seeds) < qty {
				return ActionResult{}, gameerr.Validationf("同款的種子只有 %d 顆可以上架（24 小時內在市集買到的不能再上架）。", len(seeds))
			}
			kind, code, quality, mutation = models.MarketKindSeed, first.CropCode, "normal", first.Mutation
		case len(parts) == 4:
			kind, code, quality, mutation = parts[0], parts[1], parts[2], parts[3]
			if kind == models.MarketKindSeed || cat.kindOfItem(code) != kind {
				return ActionResult{}, gameerr.Validationf("這件物品不能在市集賣。")
			}
		default:
			return ActionResult{}, gameerr.Validationf("這件物品不能在市集賣。")
		}
		name, ref, ok := cat.item(kind, code, quality, mutation)
		if !ok {
			return ActionResult{}, gameerr.Validationf("這件物品不能在市集賣。")
		}
		if kind == models.MarketKindSeed && len(seeds) > 0 {
			sv := seedView(&seeds[0], cat.crops)
			name = marketSeedName(sv)
		}
		maxPrice := cfg.MaxPrice(ref, kind == models.MarketKindSeed)
		if unitPrice > maxPrice {
			return ActionResult{}, gameerr.Validationf("%s的單價最高 %s 金幣（參考價 %s × %d）。", name, numfmt.Comma(maxPrice),
				numfmt.Comma(ref), maxPrice/max(1, ref))
		}
		total := unitPrice * qty
		fee := cfg.ListFee(total)
		if farm.Gold < fee {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：擺攤費 %s，目前只有 %s。",
				numfmt.Comma(fee), numfmt.Comma(farm.Gold))
		}
		if kind != models.MarketKindSeed {
			have, err := inventory.GetQuantity(ctx, t, farm.ID, code, quality, mutation)
			if err != nil {
				return ActionResult{}, err
			}
			bought, err := boughtRecently(ctx, t, farm.ID, since)
			if err != nil {
				return ActionResult{}, err
			}
			if free := have - min(have, bought[itemKey{code, quality, mutation}]); free < qty {
				return ActionResult{}, gameerr.Validationf("%s只有 %d 個可以上架（24 小時內在市集買到的不能再上架）。", name, free)
			}
			removed, err := inventory.Remove(ctx, t, farm.ID, code, qty, quality, mutation)
			if err != nil {
				return ActionResult{}, err
			}
			if !removed {
				return ActionResult{}, gameerr.Validationf("%s數量不足。", name)
			}
		}
		if fee > 0 {
			farm.Gold -= fee
			if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return ActionResult{}, err
			}
		}
		expires := now.Add(time.Duration(cfg.ListHours) * time.Hour)
		id, err := db.InsertReturningID(ctx, t, models.TableMarketListing, db.C("farm_id", farm.ID), db.C("kind", kind),
			db.C("item_code", code), db.C("quality", quality), db.C("mutation", mutation), db.C("qty_total", qty),
			db.C("qty_left", qty), db.C("unit_price", unitPrice), db.C("list_fee", fee), db.C("status", models.ListingOpen),
			db.C("created_at", now), db.C("expires_at", expires))
		if err != nil {
			return ActionResult{}, err
		}
		for _, x := range seeds {
			if _, err := t.Exec(ctx, `UPDATE lab_seeds SET status = 'listed', pollen_open = false, updated_at = $2 WHERE id = $1`,
				x.ID, now); err != nil {
				return ActionResult{}, err
			}
			if err := db.Insert(ctx, t, models.TableMarketListingSeed, db.C("seed_id", x.ID), db.C("listing_id", id)); err != nil {
				return ActionResult{}, err
			}
		}
		net := total - cfg.TradeFee(total)
		if fee == 0 { // 沒有擺攤費（2026-12-18 起預設）：不寫交易紀錄
			return result(txf(ctx, "🏷️ 已上架 %s ×%d，單價 %s 金幣。全部賣掉實拿 %s 金幣，%d 小時後到期。",
				name, qty, numfmt.Comma(unitPrice), numfmt.Comma(net), cfg.ListHours), farm.Gold, 0, "", qty), nil
		}
		desc := fmt.Sprintf("上架 %s ×%d，單價 %s，擺攤費 %s", name, qty, numfmt.Comma(unitPrice), numfmt.Comma(fee))
		if err := s.record(ctx, t, farm, rules.EvMarketListFee, truncRunes(desc, 200), rec{GoldDelta: -fee}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🏷️ 已上架 %s ×%d，單價 %s 金幣（擺攤費 %s）。全部賣掉實拿 %s 金幣，%d 小時後到期。",
			name, qty, numfmt.Comma(unitPrice), numfmt.Comma(fee), numfmt.Comma(net), cfg.ListHours), farm.Gold, -fee, "", qty), nil
	})
}

// CancelListing 下架：剩下的放在待取回（擺攤費不退）。
func (s *GameService) CancelListing(ctx context.Context, playerID, listingID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, _, err := s.lockedShop(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		l, err := getListing(ctx, t, listingID, true)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if l == nil || l.FarmID != farm.ID || !activeListing(l, now) {
			return ActionResult{}, gameerr.Validationf("這件商品已經不在架上了。")
		}
		if _, err := t.Exec(ctx, "UPDATE market_listings SET status = 'cancelled', closed_at = $2 WHERE id = $1", l.ID, now); err != nil {
			return ActionResult{}, err
		}
		got, n, err := s.collectListings(ctx, t, farm, now)
		if err != nil {
			return ActionResult{}, err
		}
		msg, done := txf(ctx, "➖ 已下架，剩下 %d 個放在待取回。", l.QtyLeft), txt(ctx, "➖ 已下架。")
		if l.ListFee > 0 { // 上架時付過擺攤費才提
			msg, done = txf(ctx, "➖ 已下架，剩下 %d 個放在待取回（擺攤費不退）。", l.QtyLeft), txt(ctx, "➖ 已下架（擺攤費不退）。")
		}
		if n > 0 {
			msg = done + got
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// CollectListings 取回待取回的物品（空間不夠的留在待取回）。
func (s *GameService) CollectListings(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, _, err := s.lockedShop(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		got, n, err := s.collectListings(ctx, t, farm, s.now())
		if err != nil {
			return ActionResult{}, err
		}
		if got == "" {
			return ActionResult{}, gameerr.Validationf("沒有可以取回的物品。")
		}
		if n == 0 {
			return ActionResult{}, gameerr.Validationf("%s", strings.TrimSpace(got))
		}
		return result(strings.TrimSpace(got), farm.Gold, 0, "", 0), nil
	})
}

// collectListings 把待取回的物品放回倉庫、素材背包或種子庫；放不下的留著。回傳說明（沒有東西時為 ""）與取回的格數。
func (s *GameService) collectListings(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (string, int, error) {
	list, err := db.QueryStructs[models.MarketListing](ctx, t, `SELECT * FROM market_listings WHERE farm_id = $1 AND qty_left > 0
		AND (status = 'cancelled' OR (status = 'open' AND expires_at <= $2)) ORDER BY id FOR UPDATE`, farm.ID, now)
	if err != nil || len(list) == 0 {
		return "", 0, err
	}
	cat, err := s.marketCatalog(ctx, t, now)
	if err != nil {
		return "", 0, err
	}
	var back, stuck []string
	for _, l := range list {
		name, _, _ := cat.item(l.Kind, l.ItemCode, l.Quality, l.Mutation)
		if l.Kind == models.MarketKindSeed {
			seeds, err := listingSeeds(ctx, t, l.ID, true)
			if err != nil {
				return "", 0, err
			}
			capacity, err := s.libraryCap(ctx, t, farm.ID)
			if err != nil {
				return "", 0, err
			}
			n, err := labrepo.CountLibrary(ctx, t, farm.ID)
			if err != nil {
				return "", 0, err
			}
			if n+len(seeds) > capacity {
				stuck = append(stuck, txf(ctx, "%s ×%d（種子庫放不下）", name, len(seeds)))
				continue
			}
			for _, x := range seeds {
				if err := labrepo.SetStatus(ctx, t, x.ID, models.LabSeedStored, now); err != nil {
					return "", 0, err
				}
			}
			if _, err := t.Exec(ctx, "DELETE FROM market_listing_seeds WHERE listing_id = $1", l.ID); err != nil {
				return "", 0, err
			}
		} else {
			if err := s.ensureItemSpaceFresh(ctx, t, farm, l.ItemCode, l.QtyLeft); err != nil {
				stuck = append(stuck, txf(ctx, "%s ×%d（空間不夠）", name, l.QtyLeft))
				continue
			}
			if err := inventory.Add(ctx, t, farm.ID, l.ItemCode, l.QtyLeft, l.Quality, l.Mutation); err != nil {
				return "", 0, err
			}
		}
		if _, err := t.Exec(ctx, "UPDATE market_listings SET status = 'returned', closed_at = COALESCE(closed_at, $2) WHERE id = $1",
			l.ID, now); err != nil {
			return "", 0, err
		}
		back = append(back, fmt.Sprintf("%s ×%d", name, l.QtyLeft))
	}
	msg := ""
	if len(back) > 0 {
		msg += txf(ctx, "\n📦 取回：%s。", strings.Join(back, txt(ctx, "、")))
	}
	if len(stuck) > 0 {
		msg += txf(ctx, "\n⚠️ 還放在待取回：%s。", strings.Join(stuck, txt(ctx, "、")))
	}
	return msg, len(back), nil
}

// ensureItemSpaceFresh 和 ensureItemSpace 相同，但每次重新查詢倉庫用量（同一筆交易放進好幾種物品時用）。
func (s *GameService) ensureItemSpaceFresh(ctx context.Context, t *db.Tx, farm *models.Farm, itemCode string, incoming int) error {
	if inventory.IsMaterial(itemCode) {
		return s.ensureMaterialSpace(ctx, t, farm, incoming)
	}
	used, err := inventory.TotalQuantity(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	if used+incoming > farm.WarehouseCapacity {
		return gameerr.New(gameerr.WarehouseFull, "倉庫空間不足：目前 %d/%d，需要再放入 %d 個。", used, farm.WarehouseCapacity, incoming)
	}
	return nil
}

// ---------- 購買 ----------

// marketSpent 今天買入總額、今天和對方成交總額（雙向合計）。
func marketSpent(ctx context.Context, t *db.Tx, buyer, seller int64, now time.Time) (int, int, error) {
	day := marketDayStart(now)
	mine, _, err := db.QueryValue[int](ctx, t,
		"SELECT COALESCE(sum(total), 0)::bigint FROM market_trades WHERE buyer_farm_id = $1 AND created_at >= $2", buyer, day)
	if err != nil {
		return 0, 0, err
	}
	pair, _, err := db.QueryValue[int](ctx, t, `SELECT COALESCE(sum(total), 0)::bigint FROM market_trades
		WHERE ((buyer_farm_id = $1 AND seller_farm_id = $2) OR (buyer_farm_id = $2 AND seller_farm_id = $1)) AND created_at >= $3`,
		buyer, seller, day)
	return mine, pair, err
}

// BuyFromMarket 照標價購買 qty 個。
func (s *GameService) BuyFromMarket(ctx context.Context, playerID, listingID int64, qty int) (ActionResult, error) {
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
		peek, err := getListing(ctx, t, listingID, false)
		if err != nil {
			return ActionResult{}, err
		}
		if peek == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到這件商品。")
		}
		if peek.FarmID == me.ID {
			return ActionResult{}, gameerr.Validationf("不能買自己賣場的商品。")
		}
		// 依 farm_id 由小到大鎖定雙方農場，再鎖定商品（和下架、上架的順序相同，避免死結）
		var buyer, seller *models.Farm
		for _, id := range []int64{min(me.ID, peek.FarmID), max(me.ID, peek.FarmID)} {
			f, err := farms.GetByID(ctx, t, id, true)
			if err != nil {
				return ActionResult{}, err
			}
			if id == me.ID {
				buyer = f
			} else {
				seller = f
			}
		}
		if seller == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到這間賣場。")
		}
		if err := s.ashore(ctx, t, me.ID); err != nil { // 出航中不能在岸上買東西（sea.go）
			return ActionResult{}, err
		}
		l, err := getListing(ctx, t, listingID, true)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		shop, err := getShop(ctx, t, seller.ID, false)
		if err != nil {
			return ActionResult{}, err
		}
		if l == nil || !activeListing(l, now) || shop == nil || !shop.IsOpen || shop.AdminClosed {
			return ActionResult{}, gameerr.Validationf("這件商品已經賣完、下架或賣場休息中。")
		}
		if l.QtyLeft < qty {
			return ActionResult{}, gameerr.Validationf("數量不夠：只剩 %d 個。", l.QtyLeft)
		}
		if why := marketBlocked(ctx, "", buyer.Level, buyer.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		if why := marketBlocked(ctx, seller.Name, seller.Level, seller.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		cfg := market.Current()
		total := l.UnitPrice * qty
		mine, pair, err := marketSpent(ctx, t, buyer.ID, seller.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if mine+total > cfg.BuyerDayCap {
			return ActionResult{}, gameerr.Validationf("今天在市集買入的總額最多 %s 金幣（已經買了 %s）。",
				numfmt.Comma(cfg.BuyerDayCap), numfmt.Comma(mine))
		}
		if pair+total > cfg.PairDayCap {
			return ActionResult{}, gameerr.Validationf("你和 %s 今天的成交總額最多 %s 金幣（已經成交 %s）。", seller.Name,
				numfmt.Comma(cfg.PairDayCap), numfmt.Comma(pair))
		}
		if buyer.Gold < total {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：總價 %s，目前只有 %s。",
				numfmt.Comma(total), numfmt.Comma(buyer.Gold))
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return ActionResult{}, err
		}
		name, _, _ := cat.item(l.Kind, l.ItemCode, l.Quality, l.Mutation)
		if l.Kind == models.MarketKindSeed {
			if lab, err := labrepo.Get(ctx, t, buyer.ID, false); err != nil {
				return ActionResult{}, err
			} else if lab == nil {
				return ActionResult{}, gameerr.Validationf("要先建造種子實驗室，才能買特殊種子。")
			}
			seeds, err := listingSeeds(ctx, t, l.ID, true)
			if err != nil {
				return ActionResult{}, err
			}
			if len(seeds) < qty {
				return ActionResult{}, fmt.Errorf("market listing %d has %d seeds, qty_left %d", l.ID, len(seeds), l.QtyLeft)
			}
			if err := s.checkLibrary(ctx, t, buyer.ID, qty, ""); err != nil {
				return ActionResult{}, err
			}
			sv := seedView(&seeds[0], cat.crops)
			name = marketSeedName(sv)
			hybrid := seedlab.IsHybrid(l.ItemCode)
			for _, x := range seeds[:qty] {
				noClone := labrepo.ReceivedNoClone(&x, buyer.ID, hybrid)
				if err := labrepo.Transfer(ctx, t, x.ID, buyer.ID, noClone, &now, now); err != nil {
					return ActionResult{}, err
				}
				if err := labrepo.SetStatus(ctx, t, x.ID, models.LabSeedStored, now); err != nil {
					return ActionResult{}, err
				}
				if _, err := t.Exec(ctx, "DELETE FROM market_listing_seeds WHERE seed_id = $1", x.ID); err != nil {
					return ActionResult{}, err
				}
			}
			if err := s.registerLabCodex(ctx, t, buyer.ID, l.ItemCode, now); err != nil {
				return ActionResult{}, err
			}
		} else {
			if err := s.ensureItemSpace(ctx, t, buyer, l.ItemCode, qty); err != nil {
				return ActionResult{}, err
			}
			if err := inventory.Add(ctx, t, buyer.ID, l.ItemCode, qty, l.Quality, l.Mutation); err != nil {
				return ActionResult{}, err
			}
		}
		fee := cfg.TradeFee(total)
		net := total - fee
		buyer.Gold -= total
		seller.Gold += net
		if err := s.saveFarm(ctx, t, buyer, db.C("gold", buyer.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := s.saveFarm(ctx, t, seller, db.C("gold", seller.Gold)); err != nil {
			return ActionResult{}, err
		}
		left := l.QtyLeft - qty
		status := l.Status
		if left == 0 {
			status = models.ListingSold
		}
		if _, err := t.Exec(ctx, `UPDATE market_listings SET qty_left = $2, status = $3,
			closed_at = CASE WHEN $2 = 0 THEN $4 ELSE closed_at END WHERE id = $1`, l.ID, left, status, now); err != nil {
			return ActionResult{}, err
		}
		if err := db.Insert(ctx, t, models.TableMarketTrade, db.C("listing_id", l.ID), db.C("seller_farm_id", seller.ID),
			db.C("buyer_farm_id", buyer.ID), db.C("group_id", groupID), db.C("kind", l.Kind), db.C("item_code", l.ItemCode),
			db.C("quality", l.Quality), db.C("mutation", l.Mutation), db.C("item_name", truncRunes(name, 80)),
			db.C("qty", qty), db.C("unit_price", l.UnitPrice), db.C("total", total), db.C("fee", fee), db.C("created_at", now)); err != nil {
			return ActionResult{}, err
		}
		unit := l.UnitPrice
		if err := s.record(ctx, t, buyer, rules.EvMarketPurchase, truncRunes(fmt.Sprintf("在 %s 的賣場買了 %s ×%d", seller.Name, name, qty), 200),
			rec{ItemCode: l.ItemCode, Quantity: qty, GoldDelta: -total, UnitPrice: &unit}); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, seller, rules.EvMarketSale, truncRunes(fmt.Sprintf("%s 買了 %s ×%d，手續費 %s", buyer.Name, name, qty,
			numfmt.Comma(fee)), 200), rec{ItemCode: l.ItemCode, Quantity: qty, GoldDelta: net, UnitPrice: &unit}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🛒 在 %s 的賣場買了 %s ×%d，花費 %s 金幣。", seller.Name, name, qty, numfmt.Comma(total))
		if l.Kind == models.MarketKindSeed && seedlab.IsHybrid(l.ItemCode) {
			msg += "\n" + txt(ctx, "🎁 市集買到的雜交種子只能種下或再上架，不能育苗、雜交、突變研究、分享或開放借花粉。")
		}
		return result(msg, buyer.Gold, -total, l.ItemCode, qty), nil
	})
}

// ---------- 畫面 ----------

type marketRow struct {
	models.MarketListing
	Title    string `db:"title"`
	FarmName string `db:"farm_name"`
}

// offerKey 同樣的商品：特殊種子看作物、4 個基因、突變（和 seedSig 相同），其他看代碼、品質、突變。
func offerKey(x *MarketItemView) string {
	if x.Seed != nil {
		return fmt.Sprintf("seed|%s|%v|%s", x.ItemCode, x.Seed.Genes, x.Mutation)
	}
	return strings.Join([]string{x.Kind, x.ItemCode, x.Quality, x.Mutation}, "|")
}

// sortOffers 同樣的商品排在一起、便宜的在前（同價先上架的在前）；各種商品依最近上架的排。rows 要由新到舊。
func sortOffers(list []MarketOffer) {
	newest := map[string]int{} // 商品種類 → 最近上架的一件在原本清單的位置
	for i := range list {
		if _, ok := newest[offerKey(&list[i].MarketItemView)]; !ok {
			newest[offerKey(&list[i].MarketItemView)] = i
		}
	}
	slices.SortStableFunc(list, func(a, b MarketOffer) int {
		return cmp.Or(cmp.Compare(newest[offerKey(&a.MarketItemView)], newest[offerKey(&b.MarketItemView)]),
			cmp.Compare(a.UnitPrice, b.UnitPrice), cmp.Compare(a.ListingID, b.ListingID))
	})
	for i := 1; i < len(list); i++ {
		list[i].Again = offerKey(&list[i].MarketItemView) == offerKey(&list[i-1].MarketItemView)
	}
}

// MarketOverview 市集總覽：直接列出所有賣場的商品（超過最後一頁時退到最後一頁）。
func (s *GameService) MarketOverview(ctx context.Context, playerID int64, q MarketQuery) (MarketOverview, error) {
	if !slices.Contains(MarketFilters, q.Filter) {
		q.Filter = MarketFilterAll
	}
	groupID := s.contextGroupID
	return inTx(ctx, s, func(t *db.Tx) (MarketOverview, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return MarketOverview{}, err
		}
		now := s.now()
		v := MarketOverview{Enabled: market.Current().Enabled, Filter: q.Filter, Codes: q.Codes}
		shop, err := getShop(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		if shop != nil {
			v.HasShop = shop.Level > 0
			if v.UnseenSales, v.PendingReturn, err = marketNotices(ctx, t, farm.ID, shop, now); err != nil {
				return v, err
			}
		}
		if _, v.Received, err = buyOrderCounts(ctx, t, farm.ID, now); err != nil {
			return v, err
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return v, err
		}
		if err := s.ensureOfficialOrders(ctx, t, now); err != nil {
			return v, err
		}
		if v.Wants, err = s.wantsFor(ctx, t, farm, cat, now); err != nil {
			return v, err
		}
		rows, err := db.QueryStructs[marketRow](ctx, t, `SELECT l.*, sh.title, f.name AS farm_name
			FROM market_listings l JOIN market_shops sh ON sh.farm_id = l.farm_id JOIN farms f ON f.id = l.farm_id
			WHERE l.status = 'open' AND l.expires_at > $1 AND l.qty_left > 0 AND sh.is_open AND NOT sh.admin_closed
			ORDER BY l.created_at DESC, l.id DESC`, now)
		if err != nil {
			return v, err
		}
		same := map[int64]bool{}
		if groupID != nil {
			ids, err := db.QueryValues[int64](ctx, t, `SELECT f.id FROM farms f JOIN group_members m ON m.player_id = f.player_id
				WHERE m.group_id = $1`, *groupID)
			if err != nil {
				return v, err
			}
			for _, id := range ids {
				same[id] = true
			}
		}
		match := func(l *marketRow) bool {
			if len(q.Codes) > 0 {
				return l.Kind != models.MarketKindSeed && slices.Contains(q.Codes, l.ItemCode)
			}
			switch q.Filter {
			case MarketFilterGroup:
				return same[l.FarmID]
			case MarketFilterHybrid:
				return l.Kind == models.MarketKindSeed && seedlab.IsHybrid(l.ItemCode)
			case MarketFilterSeed:
				return l.Kind == models.MarketKindSeed && !seedlab.IsHybrid(l.ItemCode)
			case MarketFilterCrop, MarketFilterGood, MarketFilterMaterial:
				return l.Kind == q.Filter
			}
			return true
		}
		shops := map[int64]bool{}
		var picked []models.MarketListing
		var offers []MarketOffer
		for i := range rows {
			r := &rows[i]
			if !shops[r.FarmID] {
				shops[r.FarmID] = true
				v.OpenShops++
				if same[r.FarmID] {
					v.GroupShops++
				}
			}
			if match(r) {
				picked = append(picked, r.MarketListing)
				offers = append(offers, MarketOffer{FarmID: r.FarmID, Title: r.Title, Owner: r.FarmName, SameGroup: same[r.FarmID],
					Mine: r.FarmID == farm.ID})
			}
		}
		views, err := s.itemViews(ctx, t, picked, cat, now)
		if err != nil {
			return v, err
		}
		for i := range offers {
			offers[i].MarketItemView = views[i]
		}
		sortOffers(offers)
		v.Total = len(offers)
		v.Pages = max(1, (len(offers)+market.PageSize-1)/market.PageSize)
		v.Page = min(max(0, q.Page), v.Pages-1)
		v.Offers = offers[min(len(offers), v.Page*market.PageSize):min(len(offers), (v.Page+1)*market.PageSize)]
		if len(v.Offers) > 0 {
			v.Offers[0].Again = false // 每一頁的第一件都寫完整的名稱
		}
		return v, nil
	})
}

// marketNotices 還沒看過的成交筆數、待取回的格數。
func marketNotices(ctx context.Context, t *db.Tx, farmID int64, shop *models.MarketShop, now time.Time) (int, int, error) {
	seen := shop.CreatedAt
	if shop.SalesSeenAt != nil {
		seen = *shop.SalesSeenAt
	}
	sold, _, err := db.QueryValue[int](ctx, t,
		"SELECT count(*)::int FROM market_trades WHERE seller_farm_id = $1 AND created_at > $2 AND listing_id IS NOT NULL", farmID, seen)
	if err != nil {
		return 0, 0, err
	}
	pending, _, err := db.QueryValue[int](ctx, t, `SELECT count(*)::int FROM market_listings WHERE farm_id = $1 AND qty_left > 0
		AND (status = 'cancelled' OR (status = 'open' AND expires_at <= $2))`, farmID, now)
	return sold, pending, err
}

// MarketShopDetail 一間賣場的商品（買家看到的）。
func (s *GameService) MarketShopDetail(ctx context.Context, playerID, shopFarmID int64) (MarketShopView, error) {
	return inTx(ctx, s, func(t *db.Tx) (MarketShopView, error) {
		me, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return MarketShopView{}, err
		}
		shop, err := getShop(ctx, t, shopFarmID, false)
		if err != nil {
			return MarketShopView{}, err
		}
		owner, err := farms.GetByID(ctx, t, shopFarmID, false)
		if err != nil {
			return MarketShopView{}, err
		}
		if shop == nil || owner == nil || shop.AdminClosed {
			return MarketShopView{}, gameerr.NotFoundf("找不到這間賣場。")
		}
		now := s.now()
		cfg := market.Current()
		v := MarketShopView{FarmID: shop.FarmID, Title: shop.Title, Owner: owner.Name, Level: shop.Level, IsOpen: shop.IsOpen,
			Mine: me.ID == shop.FarmID, Gold: me.Gold, BuyCap: cfg.BuyerDayCap}
		v.Blocked = marketBlocked(ctx, "", me.Level, me.CreatedAt, now)
		if v.Blocked == "" {
			v.Blocked = marketBlocked(ctx, owner.Name, owner.Level, owner.CreatedAt, now)
		}
		mine, pair, err := marketSpent(ctx, t, me.ID, owner.ID, now)
		if err != nil {
			return v, err
		}
		v.BuyToday, v.PairLeft = mine, max(0, cfg.PairDayCap-pair)
		if !shop.IsOpen && !v.Mine {
			return v, nil
		}
		list, err := db.QueryStructs[models.MarketListing](ctx, t, `SELECT * FROM market_listings WHERE farm_id = $1
			AND status = 'open' AND expires_at > $2 AND qty_left > 0 ORDER BY id`, shop.FarmID, now)
		if err != nil {
			return v, err
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return v, err
		}
		if len(list) > 0 {
			v.Items, err = s.itemViews(ctx, t, list, cat, now)
		}
		return v, err
	})
}

// MyMarketShop 我的賣場；打開時把成交紀錄標成已看過。
func (s *GameService) MyMarketShop(ctx context.Context, playerID int64) (MyMarketShopView, error) {
	return inTx(ctx, s, func(t *db.Tx) (MyMarketShopView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return MyMarketShopView{}, err
		}
		cfg := market.Current()
		now := s.now()
		v := MyMarketShopView{Enabled: cfg.Enabled, Gold: farm.Gold, OpenGold: cfg.OpenGold, TitleGold: cfg.TitleGold,
			LevelGateMin: cfg.MinLevel}
		v.Blocked = marketBlocked(ctx, "", farm.Level, farm.CreatedAt, now)
		shop, err := getShop(ctx, t, farm.ID, false)
		if err != nil || shop == nil {
			v.Slots, v.IsOpen, v.Title = cfg.Slots(0), true, market.StallTitle(farm.Name)
			return v, err
		}
		v.Exists, v.Title, v.Level, v.Slots, v.IsOpen, v.AdminClosed = shop.Level > 0, shop.Title, shop.Level, cfg.Slots(shop.Level),
			shop.IsOpen, shop.AdminClosed
		if cost, ok := cfg.UpgradeCost(shop.Level); ok {
			v.UpgradeCost, v.NextSlots = cost, cfg.Slots(shop.Level+1)
		}
		v.TitleToday = shop.TitleChangedAt != nil && !shop.TitleChangedAt.Before(marketDayStart(now))
		list, err := db.QueryStructs[models.MarketListing](ctx, t, `SELECT * FROM market_listings WHERE farm_id = $1
			AND (status = 'open' OR (status = 'cancelled' AND qty_left > 0)) ORDER BY id`, farm.ID)
		if err != nil {
			return v, err
		}
		cat, err := s.marketCatalog(ctx, t, now)
		if err != nil {
			return v, err
		}
		views, err := s.itemViews(ctx, t, list, cat, now)
		if err != nil {
			return v, err
		}
		for i := range list {
			switch l := &list[i]; {
			case activeListing(l, now):
				v.Active = append(v.Active, views[i])
			case pendingListing(l, now):
				v.Pending = append(v.Pending, views[i])
			}
		}
		type sum struct {
			N   int `db:"n"`
			Net int `db:"net"`
			Fee int `db:"fee"`
		}
		today, err := db.QueryStruct[sum](ctx, t, `SELECT count(*)::int AS n, COALESCE(sum(total - fee), 0)::bigint AS net,
			COALESCE(sum(fee), 0)::bigint AS fee FROM market_trades WHERE seller_farm_id = $1 AND created_at >= $2`,
			farm.ID, marketDayStart(now))
		if err != nil {
			return v, err
		}
		v.TodayCount, v.TodayNet, v.TodayFee = today.N, today.Net, today.Fee
		seen := shop.CreatedAt
		if shop.SalesSeenAt != nil {
			seen = *shop.SalesSeenAt
		}
		type tradeRow struct {
			Buyer   string    `db:"buyer"`
			Name    string    `db:"item_name"`
			Qty     int       `db:"qty"`
			Unit    int       `db:"unit_price"`
			Total   int       `db:"total"`
			Fee     int       `db:"fee"`
			Created time.Time `db:"created_at"`
		}
		rows, err := db.QueryStructs[tradeRow](ctx, t, `SELECT f.name AS buyer, tr.item_name, tr.qty, tr.unit_price, tr.total, tr.fee,
			tr.created_at FROM market_trades tr JOIN farms f ON f.id = tr.buyer_farm_id
			WHERE tr.seller_farm_id = $1 AND tr.created_at > $2 AND tr.listing_id IS NOT NULL ORDER BY tr.id DESC LIMIT 10`, farm.ID, seen)
		if err != nil {
			return v, err
		}
		for _, r := range rows {
			v.NewSales = append(v.NewSales, MarketTradeView{Buyer: r.Buyer, Name: r.Name, Qty: r.Qty, UnitPrice: r.Unit,
				Total: r.Total, Fee: r.Fee, CreatedAt: r.Created})
		}
		if len(rows) > 0 {
			if _, err := t.Exec(ctx, "UPDATE market_shops SET sales_seen_at = $2 WHERE farm_id = $1", farm.ID, now); err != nil {
				return v, err
			}
		}
		return v, nil
	})
}
