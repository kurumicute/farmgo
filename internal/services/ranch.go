package services

// 動物養殖、建築、食品加工與寵物（對應 Python app/services/ranch_service.py）。
//
// 所有會改變資產的操作都先鎖定農場資料列，並在單一資料庫交易中完成：
// 扣款與動物狀態、原料扣除與訂單建立、成品發放與訂單狀態都一起提交或一起回滾。

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/craftprice"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/genetics"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/upgrades"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/animals"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/pets"
	"farmgm/internal/repositories/ranch"

	petrules "farmgm/internal/game/pets"
)

// RanchService = GameService + 牧場、加工、寵物（Python 的繼承以嵌入表示）。
type RanchService struct {
	*GameService
}

func NewRanchService(d *db.DB, opt Options) *RanchService {
	return &RanchService{NewGameService(d, opt)}
}

// InGroupContext 見 GameService.InGroupContext。
func (r *RanchService) InGroupContext(groupID *int64) *RanchService {
	return &RanchService{r.GameService.InGroupContext(groupID)}
}

// addOrder 建立加工訂單（測試可替換以模擬失敗）。
var addOrder = ranch.AddOrder

// findCode Python _find：代碼（不分大小寫）、名稱或別名。
func findCode(order []string, name func(string) string, aliases func(string) []string, key string) string {
	key = strings.TrimSpace(key)
	lower := strings.ToLower(key)
	for _, code := range order {
		a := aliases(code)
		if lower == code || key == name(code) || slices.Contains(a, key) || slices.Contains(a, lower) {
			return code
		}
	}
	return ""
}

var cropNames = func() map[string]string {
	m := map[string]string{}
	// 沒有資料庫目錄（names 為 nil）時的內建名稱，和 catalog.ListItems 的規則相同（種子＝作物名稱＋「種子」），
	// 才不會顯示成英文代碼（例如幸運香包的原料「wool」）。
	crop := func(code, name, variant, variantName string) {
		m[code], m[rules.SeedItemCode(code)] = name, name+"種子"
		if variant != "" {
			m[variant] = variantName
		}
	}
	for _, c := range balance.InitialCrops {
		crop(c.Code, c.Name, "", "")
	}
	for _, c := range exploration.DefaultRareCrops() {
		crop(c.Code, c.Name, c.VariantCode, c.VariantName)
	}
	for _, c := range seedlab.HybridCrops {
		crop(c.Code, c.Name, c.VariantCode, c.VariantName)
	}
	for _, a := range balance.InitialAnimals {
		m[a.ProductCode] = a.ProductName
	}
	for code, name := range caravan.Baits {
		m[code] = name
	}
	m[caravan.Fragment] = caravan.RewardName(caravan.Fragment)
	return m
}()

// ItemName 物品代碼的顯示名稱；names 為資料庫目錄（catalog.ItemNames），nil 時只用程式內建名稱。
func ItemName(code string, names map[string]string) string {
	if n, ok := names[code]; ok {
		return n
	}
	if g, ok := balance.Goods[code]; ok {
		return g.Name
	}
	if it, ok := balance.Items[code]; ok {
		return it.Name
	}
	if m, ok := exploration.Materials[code]; ok {
		return m.Name
	}
	if n, ok := cropNames[code]; ok {
		return n
	}
	return code
}

// FacilityName 加工設施名稱：建築（磨坊等）；不是建築時以機器名稱代替。
func FacilityName(code string) string {
	if b, ok := balance.Buildings[code]; ok {
		return b.Name
	}
	if m, ok := exploration.Machines[code]; ok {
		return m.Name
	}
	return code
}

func RecipeName(code string) string {
	if r, ok := balance.Recipes[code]; ok {
		return r.Name
	}
	return code
}

// ---------- 回傳資料（Python 以 dict 回傳） ----------

type AnimalView struct {
	AnimalNo         int        `json:"animal_no"`
	Code             string     `json:"code"`
	Name             string     `json:"name"`
	Active           bool       `json:"active"`
	State            string     `json:"state"`
	StateLabel       string     `json:"state_label"`
	FedAt            *time.Time `json:"fed_at"`
	ReadyAt          *time.Time `json:"ready_at"`
	RemainingSeconds int        `json:"remaining_seconds"`
	FeedCost         int        `json:"feed_cost"`
	CycleSeconds     int        `json:"cycle_seconds"`
	ProductCode      string     `json:"product_code"`
	ProductName      string     `json:"product_name"`
	ProductQuantity  int        `json:"product_quantity"`
	CyclesCompleted  int        `json:"cycles_completed"`
}

// NewAnimalView at 為該動物的種類（呼叫端以 animals.ByCode 一次取得）。
func NewAnimalView(a models.FarmAnimal, now time.Time, at models.AnimalType) AnimalView {
	state := rules.AnimalStateAt(a.FedAt, a.ReadyAt, now)
	v := AnimalView{AnimalNo: a.AnimalNo, Code: a.AnimalCode, Name: at.Name, Active: at.Active, State: string(state),
		StateLabel: rules.AnimalStateLabels[state], FedAt: a.FedAt, ReadyAt: a.ReadyAt, FeedCost: at.FeedCost,
		CycleSeconds: at.CycleSeconds, ProductCode: at.ProductCode, ProductName: at.ProductName,
		ProductQuantity: at.ProductQuantity, CyclesCompleted: a.CyclesCompleted}
	if state == rules.AnimalProducing {
		v.RemainingSeconds = rules.RemainingSeconds(a.ReadyAt, now)
	}
	return v
}

type AnimalTypeView struct {
	Code            string `json:"code"`
	Name            string `json:"name"`
	Price           int    `json:"price"`
	FeedCost        int    `json:"feed_cost"`
	CycleSeconds    int    `json:"cycle_seconds"`
	ProductCode     string `json:"product_code"`
	ProductName     string `json:"product_name"`
	ProductQuantity int    `json:"product_quantity"`
	ProductPrice    int    `json:"product_price"`
	Active          bool   `json:"active"`
}

func NewAnimalTypeView(a models.AnimalType) AnimalTypeView {
	return AnimalTypeView{a.Code, a.Name, a.Price, a.FeedCost, a.CycleSeconds, a.ProductCode, a.ProductName,
		a.ProductQuantity, a.ProductPrice, a.Active}
}

// OrderView 加工訂單。Inputs 為「名稱 → 數量」，InputCodes 為「代碼 → 數量」（Go map 沒有順序）。
type OrderView struct {
	OrderID          int64          `json:"order_id"`
	RecipeCode       string         `json:"recipe_code"`
	RecipeName       string         `json:"recipe_name"`
	BuildingCode     string         `json:"building_code"`
	BuildingName     string         `json:"building_name"`
	Quantity         int            `json:"quantity"`
	Inputs           map[string]int `json:"inputs"`
	InputCodes       map[string]int `json:"input_codes"`
	OutputCode       string         `json:"output_code"`
	OutputName       string         `json:"output_name"`
	OutputQuantity   int            `json:"output_quantity"`
	Status           string         `json:"status"`
	State            string         `json:"state"`
	StateLabel       string         `json:"state_label"`
	StartedAt        time.Time      `json:"started_at"`
	ReadyAt          time.Time      `json:"ready_at"`
	CollectedAt      *time.Time     `json:"collected_at"`
	RemainingSeconds int            `json:"remaining_seconds"`
	Quality          string         `json:"quality"` // 成品品質（2026-12-23）
}

func NewOrderView(o models.CraftOrder, now time.Time, names map[string]string) OrderView {
	state := rules.CraftStateAt(o.Status, o.ReadyAt, now)
	inputs, codes := map[string]int{}, map[string]int{}
	for k, v := range o.Inputs {
		inputs[ItemName(k, names)] = v
		codes[k] = v
	}
	v := OrderView{OrderID: o.ID, RecipeCode: o.RecipeCode, RecipeName: RecipeName(o.RecipeCode),
		BuildingCode: o.BuildingCode, BuildingName: FacilityName(o.BuildingCode), Quantity: o.Quantity,
		Inputs: inputs, InputCodes: codes, OutputCode: o.OutputCode, OutputName: ItemName(o.OutputCode, names),
		OutputQuantity: o.OutputQuantity, Status: o.Status, State: string(state), StateLabel: rules.CraftStateLabels[state],
		StartedAt: o.StartedAt, ReadyAt: o.ReadyAt, CollectedAt: o.CollectedAt, Quality: o.Quality}
	if state == rules.CraftInProgress {
		ready := o.ReadyAt
		v.RemainingSeconds = rules.RemainingSeconds(&ready, now)
	}
	return v
}

type WorkshopStatus struct {
	Counts   map[string]int        // 建築代碼 → 座數
	Levels   map[string]int        // 建築代碼 → 升級等級（加工設施，2026-11-17）
	Busy     map[string]*OrderView // 建築代碼 → 加工中的訂單（閒置為 nil）
	Queued   map[string]int        // 建築代碼 → 排在加工中訂單之後的張數
	Capacity int
	Animals  int
	Gold     int
	// 農業學院（2026-12-11）：第二條生產線加工中的訂單、每座畜舍幾隻、排隊上限
	Second    map[string]*OrderView
	BarnSlots int
	QueueMax  int
}

type AnimalStatus struct {
	Capacity    int
	Used        int
	Counts      map[string]int // hungry／producing／ready → 數量
	FeedCostAll int
	NextReadyAt *time.Time
	Gold        int
}

type RecipeView struct {
	Code           string
	Name           string
	BuildingCode   string
	BuildingName   string
	Built          bool
	Inputs         map[string]int // 名稱 → 數量
	InputOrder     []string       // Inputs 的顯示順序（名稱）
	OutputName     string
	OutputQuantity int
	Seconds        int  // 每份的加工秒數（已依設施等級縮短）
	SellPrice      *int // 這一期的售價（加工品每 3 天抽一次，2026-11-19）
	// PriceLow／PriceHigh 浮動售價的範圍（總成本 -50%～+100%）；不浮動時兩者相同
	PriceLow, PriceHigh int
	PriceUntil          time.Time // 這一期售價的有效期限（下次換價時間）
	CanMake             *int      // 現有原料最多能做幾份（單張訂單上限內）；沒有指定玩家時為 nil
	// InputValue 每份原料直接賣掉的價值（普通品質、目前季節的單價；2026-11-18 確認畫面顯示損益）
	InputValue int
	// Qualities 現在可以做的品質（2026-12-23）；沒有指定玩家或原料不足時為空
	Qualities []RecipeQuality
	// QualityValue 有品質的原料占 InputValue 多少（算各品質的賺賠用，見 ForQuality）
	QualityValue int
}

// ForQuality 換成某個品質的售價、浮動範圍與原料價值（算賺賠、顯示用）。
func (v RecipeView) ForQuality(q RecipeQuality) RecipeView {
	n := q.CanMake
	v.CanMake = &n
	if q.Pct == 100 {
		return v
	}
	v.InputValue += v.QualityValue * (q.Pct - 100) / 100
	if v.SellPrice != nil {
		price := *v.SellPrice * q.Pct / 100
		v.SellPrice = &price
	}
	v.PriceLow, v.PriceHigh = v.PriceLow*q.Pct/100, v.PriceHigh*q.Pct/100
	return v
}

type PetCropOdds struct {
	Code     string
	Name     string
	Quantity int
	Text     string
}

type PetOdds struct {
	Pct     int
	Current bool
	Crops   []PetCropOdds
}

type PetView struct {
	Code      string
	Name      string
	Emoji     string
	Role      string
	Owned     bool
	Level     *int
	MaxLevel  int
	Pct       int
	Effect    string
	NextPrice *int // 已滿級時 nil
	NextPct   int
	Odds      *PetOdds // 只有貓
}

// ---------- 查詢名稱 ----------

func FindBuilding(key string) string {
	return findCode(balance.BuildingOrder, func(c string) string { return balance.BuildingOf(c).Name },
		func(c string) []string { return balance.BuildingOf(c).Aliases }, key)
}

func FindRecipe(key string) string {
	return findCode(balance.RecipeOrder, func(c string) string { return balance.Recipes[c].Name },
		func(c string) []string { return balance.Recipes[c].Aliases }, key)
}

type goodsInfo struct {
	code, name string
	price      int
}

// goods 可販售商品：加工品（程式內建）或動物產品（資料庫）；不是商品時回傳 nil。
func (r *RanchService) goods(ctx context.Context, t *db.Tx, key string) (*goodsInfo, error) {
	code := findCode(balance.GoodOrder, func(c string) string { return balance.Goods[c].Name },
		func(c string) []string { return balance.Goods[c].Aliases }, key)
	if code != "" {
		prices, err := goodPrices(ctx, t, r.now()) // 加工品是這一期的浮動售價
		if err != nil {
			return nil, err
		}
		return &goodsInfo{code, balance.Goods[code].Name, prices[code]}, nil
	}
	a, err := animals.FindProduct(ctx, t, key)
	if err != nil || a == nil {
		return nil, err
	}
	return &goodsInfo{a.ProductCode, a.ProductName, a.ProductPrice}, nil
}

// AnimalTypes activeOnly 預設 true。
func (r *RanchService) AnimalTypes(ctx context.Context, activeOnly bool) ([]AnimalTypeView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) ([]AnimalTypeView, error) {
		list, err := animals.ListAll(ctx, t, activeOnly)
		if err != nil {
			return nil, err
		}
		out := make([]AnimalTypeView, len(list))
		for i, a := range list {
			out[i] = NewAnimalTypeView(a)
		}
		return out, nil
	})
}

// ---------- 建築 ----------

func (r *RanchService) Build(ctx context.Context, playerID int64, key string) (ActionResult, error) {
	code := FindBuilding(key)
	if code == "" {
		names := make([]string, len(balance.BuildingOrder))
		for i, c := range balance.BuildingOrder {
			names[i] = balance.BuildingOf(c).Name
		}
		return ActionResult{}, gameerr.NotFoundf("沒有「%s」這種設施。可建造：%s", key, strings.Join(names, "、"))
	}
	b := balance.BuildingOf(code)
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		list, err := ranch.ListBuildings(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		owned := map[int]bool{}
		for _, x := range list {
			if x.BuildingCode == code {
				owned[x.Slot] = true
			}
		}
		if len(owned) >= b.MaxPerFarm {
			return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "%s每座農場最多 %d 座，你已經有 %d 座。", b.Name, b.MaxPerFarm, len(owned))
		}
		if farm.Gold < b.Price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：%s需要 %d，目前只有 %d。", b.Name, b.Price, farm.Gold)
		}
		slot := 1
		for owned[slot] {
			slot++
		}
		if _, err := ranch.AddBuilding(ctx, t, farm.ID, code, slot, r.now()); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= b.Price
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvBuild, fmt.Sprintf("建造%s（第 %d 座），金幣 -%d", b.Name, slot, b.Price),
			rec{ItemCode: code, Quantity: 1, GoldDelta: -b.Price}); err != nil {
			return ActionResult{}, err
		}
		extra := ""
		if code == "barn" {
			extra = txf(ctx, "，養殖容量 +%d", perksOf(farm).BarnSlots)
		}
		return result(txf(ctx, "已建造%s（第 %d 座），花費 %d 金幣%s。", b.Name, slot, b.Price, extra), farm.Gold, -b.Price, code, 1), nil
	})
}

// UpgradeBuilding 加工設施升級（2026-11-17，Go 版新增）：每級縮短加工時間，最多 upgrades.BuildingMaxLevel() 級。
// 已經在排隊的訂單完成時間不變，升級後新開的訂單才縮短。
func (r *RanchService) UpgradeBuilding(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	if !balance.Upgradable(code) {
		return ActionResult{}, gameerr.Validationf("只有磨坊、烘焙坊、果醬工坊可以升級。")
	}
	b := balance.BuildingOf(code)
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		list, err := ranch.ListBuildings(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		i := slices.IndexFunc(list, func(x models.FarmBuilding) bool { return x.BuildingCode == code })
		if i < 0 {
			return ActionResult{}, gameerr.Validationf("還沒有%s，請先建造。", b.Name)
		}
		cur := list[i]
		if cur.Level >= upgrades.BuildingMaxLevel() {
			return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "%s已經升到最高等級 Lv.%d。", b.Name, cur.Level)
		}
		price, next := upgrades.BuildingUpgradePrice(cur.Level), cur.Level+1
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：%s升到 Lv.%d 需要 %d，目前只有 %d。", b.Name, next, price, farm.Gold)
		}
		if _, err := db.UpdateByID(ctx, t, "farm_buildings", cur.ID, db.C("level", next)); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= price
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		pct := upgrades.BuildingCutPct(next)
		if err := r.record(ctx, t, farm, rules.EvBuild, fmt.Sprintf("升級%s到 Lv.%d（加工時間 -%d%%），金幣 -%d", b.Name, next, pct, price),
			rec{ItemCode: code, Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "%s升到 Lv.%d，之後新開的加工訂單時間 -%d%%，花費 %d 金幣。", b.Name, next, pct, price), farm.Gold, -price, code, 1), nil
	})
}

// capacity 養殖容量：畜舍座數 × 每座隻數（學院「黃金畜舍」會增加）。
func (s *GameService) capacity(ctx context.Context, t *db.Tx, farm *models.Farm) (int, error) {
	n, err := ranch.CountBuildings(ctx, t, farm.ID, "barn")
	return n * perksOf(farm).BarnSlots, err
}

func (r *RanchService) WorkshopStatus(ctx context.Context, playerID int64) (WorkshopStatus, error) {
	now := r.now()
	return inTx(ctx, r.GameService, func(t *db.Tx) (WorkshopStatus, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return WorkshopStatus{}, err
		}
		list, err := ranch.ListBuildings(ctx, t, farm.ID)
		if err != nil {
			return WorkshopStatus{}, err
		}
		st := WorkshopStatus{Counts: map[string]int{}, Levels: map[string]int{}, Busy: map[string]*OrderView{}, Queued: map[string]int{}, Gold: farm.Gold,
			BarnSlots: perksOf(farm).BarnSlots, QueueMax: perksOf(farm).QueueMax, Second: map[string]*OrderView{}}
		for _, code := range balance.BuildingOrder {
			st.Counts[code] = 0
		}
		for _, b := range list {
			if _, ok := balance.Buildings[b.BuildingCode]; ok {
				st.Counts[b.BuildingCode]++
				st.Levels[b.BuildingCode] = max(st.Levels[b.BuildingCode], b.Level)
			}
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return WorkshopStatus{}, err
		}
		for _, code := range balance.BuildingOrder {
			orders, err := ranch.ActiveOrders(ctx, t, farm.ID, code, now)
			if err != nil {
				return WorkshopStatus{}, err
			}
			st.Busy[code] = nil
			if len(orders) > 0 {
				v := NewOrderView(orders[0], now, names)
				st.Busy[code] = &v
			}
			running := min(1, len(orders))
			for i := 1; i < len(orders); i++ {
				if !orders[i].StartedAt.After(now) && st.Second[code] == nil { // 雙生產線：第二條線正在加工的訂單
					v := NewOrderView(orders[i], now, names)
					st.Second[code] = &v
					running++
				}
			}
			st.Queued[code] = len(orders) - running
		}
		if st.Capacity, err = r.capacity(ctx, t, farm); err != nil {
			return WorkshopStatus{}, err
		}
		st.Animals, err = ranch.CountAnimals(ctx, t, farm.ID)
		return st, err
	})
}

// ---------- 動物 ----------

func (r *RanchService) BuyAnimals(ctx context.Context, playerID int64, key string, quantity int) (ActionResult, error) {
	quantity, err := rules.ValidateQuantity(quantity)
	if err != nil {
		return ActionResult{}, err
	}
	if quantity > balance.AnimalMaxBuy {
		return ActionResult{}, gameerr.Validationf("一次最多購買 %d 隻。", balance.AnimalMaxBuy)
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		at, err := animals.Find(ctx, t, key)
		if err != nil {
			return ActionResult{}, err
		}
		if at == nil || !at.Active {
			list, err := animals.ListAll(ctx, t, true)
			if err != nil {
				return ActionResult{}, err
			}
			names := make([]string, len(list))
			for i, a := range list {
				names[i] = a.Name
			}
			joined := strings.Join(names, "、")
			if joined == "" {
				joined = "（目前沒有）"
			}
			reason := "這種動物不存在"
			if at != nil {
				reason = "已停用，不能購買"
			}
			return ActionResult{}, gameerr.NotFoundf("「%s」%s。可購買：%s", key, reason, joined)
		}
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := r.ashore(ctx, t, farm.ID); err != nil { // 出航中不能在岸上買東西（sea.go）
			return ActionResult{}, err
		}
		capacity, err := r.capacity(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		if capacity == 0 {
			return ActionResult{}, gameerr.Validationf("動物必須安置在畜舍中，請先建造畜舍（workshop build 畜舍）。")
		}
		used, err := ranch.CountAnimals(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		// 先檢查容量與金幣，兩者都通過才扣款
		if used+quantity > capacity {
			return ActionResult{}, gameerr.Validationf("養殖容量不足：目前 %d/%d，無法再安置 %d 隻。", used, capacity, quantity)
		}
		cost := at.Price * quantity
		if farm.Gold < cost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %d，目前只有 %d。", cost, farm.Gold)
		}
		numbers, err := ranch.AddAnimals(ctx, t, farm.ID, at.Code, quantity, r.now())
		if err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= cost
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		first, last := numbers[0], numbers[len(numbers)-1]
		if err := r.record(ctx, t, farm, rules.EvBuyAnimal,
			fmt.Sprintf("購買 %d 隻%s（編號 %d–%d），金幣 -%d", quantity, at.Name, first, last, cost),
			rec{ItemCode: at.Code, Quantity: quantity, GoldDelta: -cost}); err != nil {
			return ActionResult{}, err
		}
		ids := fmt.Sprintf("%d", first)
		if last != first {
			ids = fmt.Sprintf("%d–%d", first, last)
		}
		return result(txf(ctx, "已購買 %d 隻%s（編號 %s），花費 %d 金幣。記得餵食才會開始生產。",
			quantity, txt(ctx, at.Name), ids, cost), farm.Gold, -cost, at.Code, quantity), nil
	})
}

func (r *RanchService) ListAnimals(ctx context.Context, playerID int64) ([]AnimalView, error) {
	now := r.now()
	return inTx(ctx, r.GameService, func(t *db.Tx) ([]AnimalView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		types, err := animals.ByCode(ctx, t)
		if err != nil {
			return nil, err
		}
		types = academyAnimals(farm, types)
		list, err := ranch.ListAnimals(ctx, t, farm.ID, false)
		if err != nil {
			return nil, err
		}
		out := make([]AnimalView, len(list))
		for i, a := range list {
			out[i] = NewAnimalView(a, now, types[a.AnimalCode])
		}
		return out, nil
	})
}

func (r *RanchService) AnimalStatus(ctx context.Context, playerID int64) (AnimalStatus, error) {
	list, err := r.ListAnimals(ctx, playerID)
	if err != nil {
		return AnimalStatus{}, err
	}
	var gold, capacity int
	if err := r.transaction(ctx, func(t *db.Tx) error {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return err
		}
		gold = farm.Gold
		capacity, err = r.capacity(ctx, t, farm)
		return err
	}); err != nil {
		return AnimalStatus{}, err
	}
	st := AnimalStatus{Capacity: capacity, Used: len(list), Gold: gold, Counts: map[string]int{
		string(rules.AnimalHungry): 0, string(rules.AnimalProducing): 0, string(rules.AnimalReady): 0}}
	for _, a := range list {
		st.Counts[a.State]++
		switch a.State {
		case string(rules.AnimalHungry):
			st.FeedCostAll += a.FeedCost
		case string(rules.AnimalProducing):
			if st.NextReadyAt == nil || a.ReadyAt.Before(*st.NextReadyAt) {
				st.NextReadyAt = a.ReadyAt
			}
		}
	}
	return st, nil
}

func (r *RanchService) feed(ctx context.Context, t *db.Tx, farm *models.Farm, a *models.FarmAnimal, now time.Time,
	at models.AnimalType) (int, error) {
	farm.Gold -= at.FeedCost
	if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return 0, err
	}
	ready := now.Add(time.Duration(at.CycleSeconds) * time.Second)
	a.FedAt, a.ReadyAt = &now, &ready
	if _, err := db.UpdateByID(ctx, t, models.TableFarmAnimal, a.ID, db.C("fed_at", now), db.C("ready_at", ready)); err != nil {
		return 0, err
	}
	if err := r.record(ctx, t, farm, rules.EvFeedAnimal, fmt.Sprintf("餵食 %s#%d，金幣 -%d", at.Name, a.AnimalNo, at.FeedCost),
		rec{ItemCode: a.AnimalCode, Quantity: 1, GoldDelta: -at.FeedCost}); err != nil {
		return 0, err
	}
	return at.FeedCost, nil
}

// lockedAnimal 已鎖定農場中的一隻動物與其種類。
func (r *RanchService) lockedAnimal(ctx context.Context, t *db.Tx, farm *models.Farm, animalNo int) (*models.FarmAnimal, *models.AnimalType, error) {
	a, err := ranch.GetAnimal(ctx, t, farm.ID, animalNo, true)
	if err != nil {
		return nil, nil, err
	}
	if a == nil {
		return nil, nil, gameerr.NotFoundf("沒有編號 %d 的動物。", animalNo)
	}
	at, err := animals.Get(ctx, t, a.AnimalCode, false)
	if err != nil || at == nil {
		return a, at, err
	}
	v := academyAnimal(farm, *at) // 學院：省飼料、健康牧群（2026-12-11）
	return a, &v, nil
}

func (r *RanchService) FeedAnimal(ctx context.Context, playerID int64, animalNo int) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		a, at, err := r.lockedAnimal(ctx, t, farm, animalNo)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		switch rules.AnimalStateAt(a.FedAt, a.ReadyAt, now) {
		case rules.AnimalProducing:
			left := rules.FormatDuration(rules.RemainingSeconds(a.ReadyAt, now))
			return ActionResult{}, gameerr.Validationf("%s#%d 已經餵過，正在生產中（還需要 %s）。", at.Name, animalNo, left)
		case rules.AnimalReady:
			return ActionResult{}, gameerr.Validationf("%s#%d 的產品還沒收集，請先收集（animal collect %d）。", at.Name, animalNo, animalNo)
		}
		if farm.Gold < at.FeedCost {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：餵食%s需要 %d，目前只有 %d。", at.Name, at.FeedCost, farm.Gold)
		}
		if _, err := r.feed(ctx, t, farm, a, now, *at); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已餵食 %s#%d，花費 %d 金幣，%s後可收集。", txt(ctx, at.Name), animalNo, at.FeedCost,
			rules.FormatDuration(at.CycleSeconds)), farm.Gold, -at.FeedCost, "", 0), nil
	})
}

// FeedAll 依編號順序餵食所有待餵食的動物，餵到金幣不足為止；只對實際餵到的動物扣款。
func (r *RanchService) FeedAll(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		list, err := ranch.ListAnimals(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		var hungry []*models.FarmAnimal
		for i := range list {
			if rules.AnimalStateAt(list[i].FedAt, list[i].ReadyAt, now) == rules.AnimalHungry {
				hungry = append(hungry, &list[i])
			}
		}
		if len(hungry) == 0 {
			return result(txt(ctx, "目前沒有需要餵食的動物。"), farm.Gold, 0, "", 0), nil
		}
		types, err := animals.ByCode(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		types = academyAnimals(farm, types)
		var fed, skipped []*models.FarmAnimal
		spent := 0
		for _, a := range hungry {
			if len(skipped) > 0 || farm.Gold < types[a.AnimalCode].FeedCost {
				skipped = append(skipped, a)
				continue
			}
			n, err := r.feed(ctx, t, farm, a, now, types[a.AnimalCode])
			if err != nil {
				return ActionResult{}, err
			}
			spent += n
			fed = append(fed, a)
		}
		label := func(a *models.FarmAnimal) string {
			return fmt.Sprintf("%s#%d", txt(ctx, types[a.AnimalCode].Name), a.AnimalNo)
		}
		labels := func(list []*models.FarmAnimal) string {
			parts := make([]string, len(list))
			for i, a := range list {
				parts[i] = label(a)
			}
			return strings.Join(parts, "、")
		}
		if len(fed) == 0 {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足，沒有餵食任何動物（下一隻%s需要 %d，目前只有 %d）。",
				label(skipped[0]), types[skipped[0].AnimalCode].FeedCost, farm.Gold)
		}
		msg := txf(ctx, "已餵食 %d 隻（%s），花費 %d 金幣。", len(fed), labels(fed), spent)
		if len(skipped) > 0 {
			msg += txf(ctx, " 金幣不足，未餵食：%s。", labels(skipped))
		}
		return result(msg, farm.Gold, -spent, "", len(fed)), nil
	})
}

func (r *RanchService) CollectAnimal(ctx context.Context, playerID int64, animalNo int) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		a, at, err := r.lockedAnimal(ctx, t, farm, animalNo)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		switch rules.AnimalStateAt(a.FedAt, a.ReadyAt, now) {
		case rules.AnimalHungry:
			return ActionResult{}, gameerr.Validationf("%s#%d 尚未餵食，沒有產品可收集（animal feed %d）。", at.Name, animalNo, animalNo)
		case rules.AnimalProducing:
			left := rules.FormatDuration(rules.RemainingSeconds(a.ReadyAt, now))
			return ActionResult{}, gameerr.Validationf("%s#%d 還在生產中，還需要 %s。", at.Name, animalNo, left)
		}
		qty, extra, err := r.collect(ctx, t, farm, a, *at, false)
		if err != nil {
			return ActionResult{}, err
		}
		res := result(txf(ctx, "從%s#%d 收集了 %d 個%s。記得再次餵食以開始下一個週期。", txt(ctx, at.Name), animalNo, qty, txt(ctx, at.ProductName))+extraNote(ctx, extra),
			farm.Gold, 0, at.ProductCode, qty)
		res.Extra = extra
		return res, nil
	})
}

// collect 收集一隻已鎖定、產物已經好了的動物（呼叫端已確認狀態）；背包放不下時回傳 WarehouseFull，產品留在動物身上。
// auto：自動牧場機收集（學院 Lv.10「機器適用」才有學院加成）；回傳收到的數量與觸發的學院特效（2026-12-11）。
func (r *RanchService) collect(ctx context.Context, t *db.Tx, farm *models.Farm, a *models.FarmAnimal, at models.AnimalType, auto bool) (int, []string, error) {
	qty := at.ProductQuantity
	used, err := inventory.TotalQuantity(ctx, t, farm.ID)
	if err != nil {
		return 0, nil, err
	}
	if used+qty > farm.WarehouseCapacity {
		// 產品保留在動物身上，不會遺失
		return 0, nil, gameerr.New(gameerr.WarehouseFull,
			"背包空間不足：目前 %d/%d，需要 %d 格才能收集%s。請先販售或使用物品清出空間，產品會保留到你領取為止。",
			used, farm.WarehouseCapacity, qty, at.ProductName)
	}
	if err := inventory.Add(ctx, t, farm.ID, at.ProductCode, qty, "normal", "none"); err != nil {
		return 0, nil, err
	}
	var extra []string
	if p := perksOf(farm); !auto || p.RanchMachine {
		if r.academyHit(p.RanchPct) {
			ok, err := r.giveExtra(ctx, t, farm, at.ProductCode, at.ProductQuantity)
			if err != nil {
				return 0, nil, err
			}
			if ok {
				qty += at.ProductQuantity
				extra = append(extra, txt(ctx, "多得 1 份"))
			}
		}
		for _, x := range []struct {
			pct  int
			code string
		}{{p.ManurePct, balance.ItemFertilizer}, {p.TreatPct, balance.ItemPetTreat}} {
			if !r.academyHit(x.pct) {
				continue
			}
			ok, err := r.giveExtra(ctx, t, farm, x.code, 1)
			if err != nil {
				return 0, nil, err
			}
			if ok {
				extra = append(extra, txf(ctx, "%s +1", txt(ctx, ItemName(x.code, nil))))
			}
		}
	}
	a.FedAt, a.ReadyAt = nil, nil
	a.CyclesCompleted++
	if _, err := db.UpdateByID(ctx, t, models.TableFarmAnimal, a.ID, db.C("fed_at", nil), db.C("ready_at", nil),
		db.C("cycles_completed", a.CyclesCompleted)); err != nil {
		return 0, nil, err
	}
	if err := r.record(ctx, t, farm, rules.EvCollectAnimal,
		truncRunes(fmt.Sprintf("從%s#%d 收集 %d 個%s", at.Name, a.AnimalNo, qty, at.ProductName)+extraNote(ctx, extra), 200),
		rec{ItemCode: at.ProductCode, Quantity: qty}); err != nil {
		return 0, nil, err
	}
	return qty, extra, nil
}

// ReleaseAnimal 放生自己的一隻動物，空出畜舍欄位；不退款。產品還沒收集時不能放生（避免產品遺失）。
func (r *RanchService) ReleaseAnimal(ctx context.Context, playerID int64, animalNo int) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		a, at, err := r.lockedAnimal(ctx, t, farm, animalNo)
		if err != nil {
			return ActionResult{}, err
		}
		state := rules.AnimalStateAt(a.FedAt, a.ReadyAt, r.now())
		if state == rules.AnimalReady {
			return ActionResult{}, gameerr.Validationf("%s#%d 還有%s沒收集，請先收集（animal collect %d）再放生。",
				at.Name, animalNo, at.ProductName, animalNo)
		}
		if _, err := t.Exec(ctx, "DELETE FROM farm_animals WHERE id = $1", a.ID); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvReleaseAnimal, fmt.Sprintf("放生 %s#%d", at.Name, animalNo),
			rec{ItemCode: a.AnimalCode, Quantity: 1}); err != nil {
			return ActionResult{}, err
		}
		note := ""
		if state == rules.AnimalProducing {
			note = txt(ctx, "（正在生產中，這次的餵食不會退還）")
		}
		capacity, err := r.capacity(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		used, err := ranch.CountAnimals(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已放生 %s#%d%s，畜舍欄位 %d/%d，可以再買其他動物了。", txt(ctx, at.Name), animalNo, note, used, capacity),
			farm.Gold, 0, a.AnimalCode, 1), nil
	})
}

// ---------- 加工 ----------

// Recipes playerID 為 nil 時不標示是否已建造設施。
func (r *RanchService) Recipes(ctx context.Context, playerID *int64) ([]RecipeView, error) {
	counts, have, levels := map[string]int{}, map[string]int{}, map[string]int{}
	var stocks map[string][]inventory.Stack
	var settings balance.GeneticsSettings
	var prices map[string]int
	stewCut, eventCut := 0, 0
	var quotes map[string]craftprice.Quote
	names, err := inTx(ctx, r.GameService, func(t *db.Tx) (map[string]string, error) {
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return nil, err
		}
		if prices, err = r.unitSellPrices(ctx, t); err != nil {
			return nil, err
		}
		if quotes, err = craftQuotes(ctx, t, r.now()); err != nil || playerID == nil {
			return names, err
		}
		farm, err := r.farmOf(ctx, t, *playerID)
		if err != nil {
			return nil, err
		}
		list, err := ranch.ListBuildings(ctx, t, farm.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range list {
			counts[b.BuildingCode]++
			levels[b.BuildingCode] = max(levels[b.BuildingCode], b.Level)
		}
		var inputs []string
		for _, code := range balance.RecipeOrder {
			inputs = append(inputs, balance.Recipes[code].InputOrder...)
		}
		stacks, err := craftStacksAll(ctx, t, farm.ID, inputs)
		if err != nil {
			return nil, err
		}
		for item, list := range stacks {
			have[item] = stackTotal(list)
		}
		stocks = stacks
		if settings, err = r.geneticsSettings(ctx, t); err != nil {
			return nil, err
		}
		stewCut, err = r.stewActiveBuff(ctx, t, farm.ID, stewpot.EffectStew, r.now()) // 大鍋菜・奶油燉菜：顯示縮短後的時間
		if err != nil {
			return nil, err
		}
		cut, err := r.eventEffect(ctx, t, "craft_cut_pct", r.now()) // 限時活動（2026-12-25）
		if err != nil {
			return nil, err
		}
		eventCut = cut.Value
		return names, nil
	})
	if err != nil {
		return nil, err
	}
	until := craftprice.PeriodEnd(r.now())
	rows := make([]RecipeView, 0, len(balance.RecipeOrder))
	for _, code := range balance.RecipeOrder {
		rc := balance.Recipes[code]
		v := RecipeView{Code: code, Name: rc.Name, BuildingCode: rc.Building, BuildingName: balance.BuildingOf(rc.Building).Name,
			Built: counts[rc.Building] > 0, Inputs: map[string]int{}, OutputName: ItemName(rc.Output, names),
			OutputQuantity: rc.OutputQty, Seconds: craftCut(upgrades.CraftSeconds(rc.Seconds, levels[rc.Building]), stewCut, eventCut)}
		for _, item := range rc.InputOrder {
			n := ItemName(item, names)
			v.Inputs[n] = rc.Inputs[item]
			v.InputOrder = append(v.InputOrder, n)
			v.InputValue += prices[item] * rc.Inputs[item]
			if inputHasQuality(item) {
				v.QualityValue += prices[item] * rc.Inputs[item]
			}
		}
		if _, ok := balance.Goods[rc.Output]; ok {
			price := prices[rc.Output] // 這一期的浮動售價
			v.SellPrice = &price
			if q, ok := quotes[rc.Output]; ok {
				v.PriceLow, v.PriceHigh, v.PriceUntil = q.Low, q.High, until
			}
		}
		if playerID != nil {
			can := balance.CraftMaxQuantity
			for _, item := range rc.InputOrder {
				can = min(can, have[item]/rc.Inputs[item])
			}
			v.CanMake = &can
			v.Qualities = recipeQualities(rc, stocks, settings)
		}
		rows = append(rows, v)
	}
	return rows, nil
}

// StartCraft 做普通品質（普通品質的原料不夠時用更好的補）。
func (r *RanchService) StartCraft(ctx context.Context, playerID int64, key string, quantity int) (ActionResult, error) {
	return r.StartCraftQuality(ctx, playerID, key, quantity, "normal")
}

// StartCraftQuality 做指定的品質（2026-12-23）：有品質的原料用這個品質以上的，成品就是這個品質。
func (r *RanchService) StartCraftQuality(ctx context.Context, playerID int64, key string, quantity int, quality string) (ActionResult, error) {
	code := FindRecipe(key)
	if code == "" {
		names := make([]string, len(balance.RecipeOrder))
		for i, c := range balance.RecipeOrder {
			names[i] = balance.Recipes[c].Name
		}
		return ActionResult{}, gameerr.NotFoundf("沒有「%s」這個配方。可用配方：%s", key, strings.Join(names, "、"))
	}
	if quantity <= 0 {
		return ActionResult{}, gameerr.Validationf("份數必須是正整數。")
	}
	if quantity > balance.CraftMaxQuantity {
		return ActionResult{}, gameerr.Validationf("單張訂單最多 %d 份。", balance.CraftMaxQuantity)
	}
	rc := balance.Recipes[code]
	if !slices.Contains(models.QualityCodes, quality) {
		return ActionResult{}, gameerr.Validationf("品質或突變不正確。")
	}
	if quality != "normal" && !GoodHasQuality(rc.Output) {
		return ActionResult{}, gameerr.Validationf("%s的原料沒有品質之分，只能做普通品質。", rc.Name)
	}
	buildingName := balance.BuildingOf(rc.Building).Name
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		n, err := ranch.CountBuildings(ctx, t, farm.ID, rc.Building)
		if err != nil {
			return ActionResult{}, err
		}
		if n == 0 {
			return ActionResult{}, gameerr.Validationf("需要先建造%s才能加工%s（workshop build %s）。", buildingName, rc.Name, buildingName)
		}
		return r.startOrder(ctx, t, farm, craftSpec{code, rc.Name, rc.Building, rc.Inputs, rc.InputOrder, rc.Output,
			rc.OutputQty, rc.Seconds}, quantity, quality, "")
	})
}

// unitSellPrices 加工原料的單價（2026-11-18）：作物（普通品質、目前季節）、動物產品、加工品與菇類；山洞素材等不能賣的東西沒有價格。
func (r *RanchService) unitSellPrices(ctx context.Context, t *db.Tx) (map[string]int, error) {
	now := r.now()
	out := map[string]int{}
	cropList, err := crops.ListAll(ctx, t, false)
	if err != nil {
		return nil, err
	}
	for _, c := range cropList {
		out[c.Code] = seasons.SellPrice(c.SellPrice, c.Seasons, now)
	}
	animalList, err := animals.ListAll(ctx, t, false)
	if err != nil {
		return nil, err
	}
	for _, a := range animalList {
		out[a.ProductCode] = a.ProductPrice
	}
	goods, err := goodPrices(ctx, t, now)
	if err != nil {
		return nil, err
	}
	for code, p := range goods {
		out[code] = p
	}
	return out, nil
}

// craftSpec 一張加工訂單的配方（加工配方或培育器配方）。
type craftSpec struct {
	Code, Name, Building string
	Inputs               map[string]int
	InputOrder           []string
	Output               string
	OutputQty, Seconds   int
}

// startOrder 在已鎖定的農場開一張加工訂單（設施檢查由呼叫端負責）；原料扣除與訂單建立在同一筆交易中。
func (r *RanchService) startOrder(ctx context.Context, t *db.Tx, farm *models.Farm, sp craftSpec, quantity int, quality, source string) (ActionResult, error) {
	buildingName := FacilityName(sp.Building)
	now := r.now()
	// 設施忙碌時新訂單排在最後一張之後（開始時間 = 前一張的完成時間），最多 CraftQueueMax 張未完成的訂單。
	// 農業學院・加工（2026-12-11）：排隊上限增加、雙生產線（培育器不算加工設施，維持原樣）
	queueMax, lines := balance.CraftQueueMax, 1
	if _, ok := balance.Recipes[sp.Code]; ok {
		p := perksOf(farm)
		queueMax, lines = p.QueueMax, p.Lines
	}
	active, err := ranch.ActiveOrders(ctx, t, farm.ID, sp.Building, now)
	if err != nil {
		return ActionResult{}, err
	}
	if len(active) >= queueMax {
		ready := active[0].ReadyAt
		left := rules.FormatDuration(rules.RemainingSeconds(&ready, now))
		return ActionResult{}, gameerr.Validationf("%s的排隊訂單已滿（%d 張），訂單 #%d 還需要 %s完成，之後才能再開單。",
			buildingName, queueMax, active[0].ID, left)
	}
	line, start, after := pickLine(active, lines, now)
	levels, err := ranch.BuildingLevels(ctx, t, farm.ID) // 加工設施升級縮短加工時間（2026-11-17）；機器不在建築表，等級 0
	if err != nil {
		return ActionResult{}, err
	}
	names, err := catalog.ItemNames(ctx, t)
	if err != nil {
		return ActionResult{}, err
	}
	needed := map[string]int{}
	var lacking []string
	stacks, err := craftStacksAll(ctx, t, farm.ID, sp.InputOrder) // 所有品質（無突變＋巨型、快速生長、水晶作物；2026-12-19 起含有品質的）
	if err != nil {
		return ActionResult{}, err
	}
	stacks = stacksFrom(stacks, quality) // 2026-12-23：做優良以上時，作物只用這個品質以上的
	for _, item := range sp.InputOrder {
		amount := sp.Inputs[item] * quantity
		needed[item] = amount
		if have := stackTotal(stacks[item]); have < amount {
			lacking = append(lacking, txf(ctx, "%s 需要 %d、只有 %d", ItemName(item, names)+GeneticsLabel(inputQuality(item, quality), ""), amount, have))
		}
	}
	if len(lacking) > 0 {
		return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "原料不足：%s。", strings.Join(lacking, "；"))
	}
	// 扣除原料與建立訂單在同一筆交易中完成
	qualityUsed := 0
	for _, item := range sp.InputOrder {
		qualityUsed += usedAbove(stacks[item], needed[item], quality)
		_, ok, err := removeStacks(ctx, t, farm.ID, stacks[item], needed[item])
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "原料不足：%s。", ItemName(item, names))
		}
	}
	label := GeneticsLabel(quality, "")
	out := sp.OutputQty * quantity
	seconds := upgrades.CraftSeconds(sp.Seconds*quantity, levels[sp.Building])
	// 大鍋菜・奶油燉菜（2026-12-22）：開始的加工時間 -X%（培育器不是加工設施，不算）
	stewCut := 0
	var eventCut eventrules.Bonus // 限時活動的加工時間（2026-12-25）
	if _, ok := balance.Recipes[sp.Code]; ok {
		if stewCut, err = r.stewActiveBuff(ctx, t, farm.ID, stewpot.EffectStew, now); err != nil {
			return ActionResult{}, err
		}
		if eventCut, err = r.eventEffect(ctx, t, "craft_cut_pct", now); err != nil {
			return ActionResult{}, err
		}
		seconds = craftCut(seconds, stewCut, eventCut.Value)
	}
	order, err := addOrder(ctx, t, ranch.NewOrder{FarmID: farm.ID, RecipeCode: sp.Code, BuildingCode: sp.Building,
		Quantity: quantity, Inputs: needed, OutputCode: sp.Output, OutputQuantity: out, Status: "in_progress", Line: line, Quality: quality,
		StartedAt: start, ReadyAt: start.Add(time.Duration(seconds) * time.Second)})
	if err != nil {
		return ActionResult{}, err
	}
	parts := make([]string, len(sp.InputOrder))
	for i, item := range sp.InputOrder {
		parts[i] = fmt.Sprintf("%s x%d", ItemName(item, names), needed[item])
	}
	used := strings.Join(parts, "、")
	if err := r.record(ctx, t, farm, rules.EvCraftStart,
		fmt.Sprintf("%s訂單 #%d：以 %s 開始加工 %d 份%s", source, order.ID, used, out, sp.Name+label),
		rec{ItemCode: sp.Output, Quantity: out, Quality: recQuality(quality), Applied: eventrules.MergeApplied(eventCut)}); err != nil {
		return ActionResult{}, err
	}
	wait := ""
	if after != nil {
		wait = txf(ctx, "排在訂單 #%d 之後，", after.ID)
	}
	msg := txf(ctx, "已建立加工訂單 #%d：%s加工 %d 份%s，扣除原料 %s，%s%s後完成。", order.ID, buildingName, out, sp.Name+label,
		used, wait, rules.FormatDuration(rules.RemainingSeconds(&order.ReadyAt, now)))
	if stewCut > 0 {
		msg += txf(ctx, "（🍛 奶油燉菜：加工時間 -%d%%）", stewCut)
	}
	if eventCut.Value > 0 {
		msg += txf(ctx, "（🔥 限時活動：加工時間 -%d%%）", eventCut.Value)
	}
	if qualityUsed > 0 {
		msg += txf(ctx, "\n（%s品質的原料不夠，用了 %d 個更好的；成品和取消時退回的原料都算%s品質）", txt(ctx, balance.Qualities[quality]), qualityUsed, txt(ctx, balance.Qualities[quality]))
	}
	return result(msg, farm.Gold, 0, sp.Output, out), nil
}

// craftCut 加工時間依序套用大鍋菜、限時活動的縮短（%，相乘）。
func craftCut(seconds, stewPct, eventPct int) int {
	return seconds * (100 - stewPct) / 100 * (100 - eventPct) / 100
}

// CraftOrders includeCollected 預設 false，limit 預設 20。
func (r *RanchService) CraftOrders(ctx context.Context, playerID int64, includeCollected bool, limit int) ([]OrderView, error) {
	now := r.now()
	return inTx(ctx, r.GameService, func(t *db.Tx) ([]OrderView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		rows, err := ranch.ListOrders(ctx, t, &farm.ID, includeCollected, limit)
		if err != nil {
			return nil, err
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return nil, err
		}
		out := make([]OrderView, len(rows))
		for i, o := range rows {
			out[i] = NewOrderView(o.CraftOrder, now, names)
		}
		return out, nil
	})
}

func (r *RanchService) CollectCraft(ctx context.Context, playerID, orderID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		order, err := ranch.GetOrder(ctx, t, farm.ID, orderID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if order == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到你的加工訂單 #%d。", orderID)
		}
		return r.collectOrder(ctx, t, farm, order, "")
	})
}

// CancelCraft 取消一張還沒完成的加工訂單（加工中或排隊中；Go 版新增，Python 沒有）：退回全部原料、刪除訂單，
// 同一座設施、同一條生產線排在它後面的訂單依序往前遞補（開始與完成時間提早被取消訂單剩下的時間）。已完成待領取的訂單不能取消。
// 資料表的狀態只有 in_progress／collected，所以取消是刪除訂單，另寫一筆交易紀錄（種類沿用 craft_start，說明為取消）。
func (r *RanchService) CancelCraft(ctx context.Context, playerID, orderID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		order, err := ranch.GetOrder(ctx, t, farm.ID, orderID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if order == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到你的加工訂單 #%d。", orderID)
		}
		now := r.now()
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		outName := ItemName(order.OutputCode, names) + GeneticsLabel(order.Quality, "")
		switch rules.CraftStateAt(order.Status, order.ReadyAt, now) {
		case rules.CraftCollected:
			return ActionResult{}, gameerr.Validationf("訂單 #%d 的%s已經領取過了，不能取消。", order.ID, outName)
		case rules.CraftReady:
			return ActionResult{}, gameerr.Validationf("訂單 #%d 的%s已經完成，請直接領取。", order.ID, outName)
		}
		// 原料放回倉庫（素材放回素材背包）；放不下時不取消
		codes := make([]string, 0, len(order.Inputs))
		for code := range order.Inputs {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		warehouse, material := 0, 0
		for _, code := range codes {
			if inventory.IsMaterial(code) {
				material += order.Inputs[code]
			} else {
				warehouse += order.Inputs[code]
			}
		}
		if warehouse > 0 {
			if err := r.ensureSpace(ctx, t, farm, warehouse); err != nil {
				return ActionResult{}, err
			}
		}
		if material > 0 {
			if err := r.ensureMaterialSpace(ctx, t, farm, material); err != nil {
				return ActionResult{}, err
			}
		}
		parts := make([]string, len(codes))
		for i, code := range codes {
			q := inputQuality(code, order.Quality)
			if err := inventory.Add(ctx, t, farm.ID, code, order.Inputs[code], q, "none"); err != nil {
				return ActionResult{}, err
			}
			parts[i] = fmt.Sprintf("%s x%d", ItemName(code, names)+GeneticsLabel(q, ""), order.Inputs[code])
		}
		// 後面的訂單往前遞補：提早的時間 = 這張訂單還沒用掉的加工時間
		shift := order.ReadyAt.Sub(maxTime(order.StartedAt, now))
		if _, err := t.Exec(ctx, `UPDATE craft_orders SET started_at = started_at - $1::interval, ready_at = ready_at - $1::interval
			WHERE farm_id = $2 AND building_code = $3 AND status = 'in_progress' AND started_at >= $4 AND id <> $5 AND line = $6`,
			fmt.Sprintf("%d microseconds", shift.Microseconds()), farm.ID, order.BuildingCode, order.ReadyAt, order.ID, order.Line); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, "DELETE FROM craft_orders WHERE id = $1", order.ID); err != nil {
			return ActionResult{}, err
		}
		returned := strings.Join(parts, "、")
		if err := r.record(ctx, t, farm, rules.EvCraftStart,
			fmt.Sprintf("取消加工訂單 #%d（%d 份%s），退回原料 %s", order.ID, order.OutputQuantity, outName, returned),
			rec{ItemCode: order.OutputCode}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已取消加工訂單（%d 份%s），退回原料 %s。", order.OutputQuantity, outName, returned),
			farm.Gold, 0, order.OutputCode, 0), nil
	})
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// collectOrder 領取已鎖定農場的一張訂單；倉庫不足時在修改任何資料前回傳 WarehouseFull 錯誤。
func (r *RanchService) collectOrder(ctx context.Context, t *db.Tx, farm *models.Farm, order *models.CraftOrder, source string) (ActionResult, error) {
	now := r.now()
	state := rules.CraftStateAt(order.Status, order.ReadyAt, now)
	names, err := catalog.ItemNames(ctx, t)
	if err != nil {
		return ActionResult{}, err
	}
	outName := ItemName(order.OutputCode, names) + GeneticsLabel(order.Quality, "")
	switch state {
	case rules.CraftCollected:
		return ActionResult{}, gameerr.Validationf("訂單 #%d 的%s已經領取過了。", order.ID, outName)
	case rules.CraftInProgress:
		ready := order.ReadyAt
		return ActionResult{}, gameerr.Validationf("訂單 #%d 還在加工中，還需要 %s。", order.ID,
			rules.FormatDuration(rules.RemainingSeconds(&ready, now)))
	}
	// 培育器的稀有種子放素材背包，其餘成品放倉庫
	if err := r.ensureItemSpace(ctx, t, farm, order.OutputCode, order.OutputQuantity); err != nil {
		if gameerr.Is(err, gameerr.WarehouseFull) {
			return ActionResult{}, gameerr.New(gameerr.WarehouseFull, "%s成品會保留在訂單 #%d（待領取），清出空間後再領取。", err.Error(), order.ID)
		}
		return ActionResult{}, err
	}
	if err := inventory.Add(ctx, t, farm.ID, order.OutputCode, order.OutputQuantity, order.Quality, "none"); err != nil {
		return ActionResult{}, err
	}
	bonus, extra, err := r.craftExtras(ctx, t, farm, order, names, source != "", now) // 農業學院・加工（2026-12-11）；source 有值 = 自動加工機
	if err != nil {
		return ActionResult{}, err
	}
	got := order.OutputQuantity + bonus
	order.Status, order.CollectedAt = "collected", &now
	if _, err := db.UpdateByID(ctx, t, models.TableCraftOrder, order.ID, db.C("status", order.Status),
		db.C("collected_at", now)); err != nil {
		return ActionResult{}, err
	}
	if err := r.record(ctx, t, farm, rules.EvCraftCollect,
		truncRunes(fmt.Sprintf("%s領取訂單 #%d：%d 份%s", source, order.ID, got, outName)+extraNote(ctx, extra), 200),
		rec{ItemCode: order.OutputCode, Quantity: got, Quality: recQuality(order.Quality)}); err != nil {
		return ActionResult{}, err
	}
	res := result(txf(ctx, "已領取訂單 #%d：%d 份%s。", order.ID, got, outName)+extraNote(ctx, extra),
		farm.Gold, 0, order.OutputCode, got)
	res.Extra = extra
	return res, nil
}

// ---------- 商品販售 ----------

// recQuality 交易紀錄的品質：普通品質不寫（和以前的加工紀錄相同）。
func recQuality(quality string) string {
	if quality == "normal" {
		return ""
	}
	return quality
}

// SellGoods 賣動物產品或加工品（普通品質）。
func (r *RanchService) SellGoods(ctx context.Context, playerID int64, key string, quantity int) (ActionResult, error) {
	return r.SellGoodsQuality(ctx, playerID, key, quantity, "normal")
}

// SellGoodsQuality 賣指定品質的加工品（2026-12-23）；動物產品、菇類只有普通品質。
func (r *RanchService) SellGoodsQuality(ctx context.Context, playerID int64, key string, quantity int, quality string) (ActionResult, error) {
	quantity, err := rules.ValidateQuantity(quantity)
	if err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		g, err := r.goods(ctx, t, key)
		if err != nil {
			return ActionResult{}, err
		}
		if g == nil {
			return ActionResult{}, gameerr.NotFoundf("沒有「%s」這種商品。", key)
		}
		if quality != "normal" {
			settings, err := r.geneticsSettings(ctx, t)
			if err != nil {
				return ActionResult{}, err
			}
			g.price = QualityPrice(g.price, quality, settings)
			g.name += GeneticsLabel(quality, "")
		}
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		ok, err := inventory.Remove(ctx, t, farm.ID, g.code, quantity, quality, "none")
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			have, err := inventory.GetQuantity(ctx, t, farm.ID, g.code, quality, "none")
			if err != nil {
				return ActionResult{}, err
			}
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s數量不足：想賣 %d 個，背包只有 %d 個。", g.name, quantity, have)
		}
		income := g.price * quantity
		farm.Gold += income
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		price := g.price
		if err := r.record(ctx, t, farm, rules.EvSell, fmt.Sprintf("出售 %d 個%s（單價 %d），金幣 +%d", quantity, g.name, price, income),
			rec{ItemCode: g.code, Quantity: quantity, GoldDelta: income, UnitPrice: &price, Quality: recQuality(quality)}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已出售 %d 個%s，獲得 %d 金幣。%s", quantity, g.name, income, GoldChange(farm.Gold, income)),
			farm.Gold, income, g.code, quantity), nil
	})
}

// Sell 販售入口：作物（可指定品質與突變）或動物產品／加工品（用作物做的加工品可指定品質，2026-12-23）。quality 預設 "normal"，mutation 預設 "none"。
func (r *RanchService) Sell(ctx context.Context, playerID int64, key string, quantity int, quality, mutation string) (ActionResult, error) {
	var hasQuality bool
	isGoods, err := inTx(ctx, r.GameService, func(t *db.Tx) (bool, error) {
		g, err := r.goods(ctx, t, key)
		hasQuality = g != nil && GoodHasQuality(g.code)
		return g != nil, err
	})
	if err != nil {
		return ActionResult{}, err
	}
	if isGoods {
		q := genetics.ParseQuality(quality)
		if genetics.ParseMutation(mutation) != "none" || q == "" || (q != "normal" && !hasQuality) {
			return ActionResult{}, gameerr.Validationf("動物產品與加工品沒有品質或突變，不需要指定。")
		}
		return r.SellGoodsQuality(ctx, playerID, key, quantity, q)
	}
	return r.SellCrop(ctx, playerID, key, quantity, quality, mutation)
}

// ---------- 寵物（貓、狗） ----------

func intPtr(n int) *int { return &n }

// PetStatus 貓與狗的狀態：是否擁有、等級、目前效果與下一步（購買／升級）的價格。只讀取不鎖。
func (r *RanchService) PetStatus(ctx context.Context, playerID int64) ([]PetView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) ([]PetView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		owned, err := pets.Levels(ctx, t, farm.ID)
		if err != nil {
			return nil, err
		}
		var out []PetView
		for _, code := range petrules.PetOrder {
			pet := petrules.Pets[code]
			var level *int
			if lv, ok := owned[code]; ok {
				level = intPtr(lv)
			}
			v := PetView{Code: code, Name: pet.Name, Emoji: pet.Emoji, Role: pet.Role, Owned: level != nil, Level: level,
				MaxLevel: petrules.MaxLevel(code), Pct: petrules.BonusPct(code, level), Effect: petrules.EffectText(code, level)}
			if level == nil {
				v.NextPrice = intPtr(petrules.BuyPrice(code))
				v.NextPct = petrules.BonusPct(code, intPtr(0))
			} else {
				if p, ok := petrules.UpgradePrice(code, *level); ok {
					v.NextPrice = intPtr(p)
				}
				v.NextPct = petrules.BonusPct(code, intPtr(*level+1))
			}
			if code == petrules.Cat {
				// 每種作物每格實際多收幾個：已領養看目前等級，還沒領養看領養後的 Lv0
				shown := v.Pct
				if shown == 0 {
					shown = petrules.BonusPct(code, intPtr(0))
				}
				list, err := crops.ListAll(ctx, t, true)
				if err != nil {
					return nil, err
				}
				odds := &PetOdds{Pct: shown, Current: v.Pct > 0}
				for _, c := range list {
					odds.Crops = append(odds.Crops, PetCropOdds{c.Code, c.Name, c.HarvestQuantity,
						petrules.OddsText(c.HarvestQuantity, shown)})
				}
				v.Odds = odds
			}
			out = append(out, v)
		}
		return out, nil
	})
}

// BuyPet 購買寵物（Lv0）；已經有了就要改用升級。
func (r *RanchService) BuyPet(ctx context.Context, playerID int64, petCode string) (ActionResult, error) {
	pet, ok := petrules.Pets[petCode]
	if !ok {
		return ActionResult{}, gameerr.NotFoundf("沒有「%s」這種寵物。", petCode)
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := r.ashore(ctx, t, farm.ID); err != nil { // 出航中不能在岸上買東西（sea.go）
			return ActionResult{}, err
		}
		row, err := pets.Get(ctx, t, farm.ID, petCode)
		if err != nil {
			return ActionResult{}, err
		}
		if row != nil {
			return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "你已經有%s了，可以幫牠升級。", pet.Name)
		}
		price := petrules.BuyPrice(petCode)
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：%s需要 %s，目前只有 %s。", pet.Name,
				numfmt.Comma(price), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= price
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		// 主鍵 (farm_id, pet_code)：同時購買兩次在這裡失敗並整筆回滾
		if err := db.Insert(ctx, t, "farm_pets", db.C("farm_id", farm.ID), db.C("pet_code", petCode), db.C("level", 0),
			db.C("bought_at", r.now())); err != nil {
			return ActionResult{}, err
		}
		item := petrules.ItemCode(petCode)
		if err := r.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("領養寵物%s，金幣 -%d", pet.Name, price),
			rec{ItemCode: item, Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		nxt, _ := petrules.UpgradePrice(petCode, 0)
		return result(txf(ctx, "%s 領養了%s！牠會出現在農場上。現在是 Lv0：%s；升到 Lv1 需要 %s 金幣：%s。%s",
			pet.Emoji, pet.Name, petrules.EffectText(petCode, intPtr(0)), numfmt.Comma(nxt), petrules.EffectText(petCode, intPtr(1)),
			GoldChange(farm.Gold, -price)), farm.Gold, -price, item, 1), nil
	})
}

func (r *RanchService) UpgradePet(ctx context.Context, playerID int64, petCode string) (ActionResult, error) {
	pet, ok := petrules.Pets[petCode]
	if !ok {
		return ActionResult{}, gameerr.NotFoundf("沒有「%s」這種寵物。", petCode)
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		row, err := pets.Get(ctx, t, farm.ID, petCode)
		if err != nil {
			return ActionResult{}, err
		}
		if row == nil {
			return ActionResult{}, gameerr.NotFoundf("你還沒有%s，先領養（%s 金幣）。", pet.Name, numfmt.Comma(petrules.BuyPrice(petCode)))
		}
		price, ok := petrules.UpgradePrice(petCode, row.Level)
		if !ok {
			return ActionResult{}, gameerr.Validationf("%s已經是最高等級 Lv%d。", pet.Name, petrules.MaxLevel(petCode))
		}
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：升級需要 %s，目前只有 %s。",
				numfmt.Comma(price), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= price
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		row.Level++
		if _, err := t.Exec(ctx, "UPDATE farm_pets SET level = $3 WHERE farm_id = $1 AND pet_code = $2",
			farm.ID, petCode, row.Level); err != nil {
			return ActionResult{}, err
		}
		lv := row.Level
		effect := petrules.EffectText(petCode, &lv)
		item := petrules.ItemCode(petCode)
		if err := r.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("%s升到 Lv%d（%s），金幣 -%d", pet.Name, lv, effect, price),
			rec{ItemCode: item, Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		tail := txt(ctx, "已達最高等級。")
		if nxt, ok := petrules.UpgradePrice(petCode, lv); ok {
			tail = txf(ctx, "下一級需要 %s 金幣。", numfmt.Comma(nxt))
		}
		return result(txf(ctx, "%s %s升到 Lv%d：%s。\n📈 Lv%d → Lv%d：%d%% → %d%%%s\n%s", pet.Emoji, pet.Name, lv, effect,
			lv-1, lv, petrules.BonusPct(petCode, intPtr(lv-1)), petrules.BonusPct(petCode, &lv), GoldChange(farm.Gold, -price), tail),
			farm.Gold, -price, item, 1), nil
	})
}

// CraftMutations 可以當加工原料的突變（依扣除順序）：巨型作物只是收成數量 ×2、快速生長只縮短生長時間、
// 水晶作物只在收成時多給水晶，售價都和普通的一樣，所以也能拿來加工
// （巨型 2026-11-12、快速生長 2026-11-14、水晶 2026-11-21 使用者要求）。退回原料時退成普通、無突變。
// 手動加工從 2026-12-19 起也收有品質的原料（craftStacksAll：先扣普通品質，不夠才依優良 → 稀有 → 傳說補）；
// 2026-12-23 起成品的品質和原料相同（craftquality.go）。
// 商隊、自動販售機「保留可加工的」仍只算普通品質（craftStacks）；自動加工機預設也是，玩家可以改成各品質都做。
var CraftMutations = []string{"none", "giant", "fast", "crystal"}

// itemStacks 一次讀出多種物品的庫存（只含 qualities、mutations 列出的），依扣除順序排好：先依品質、同品質再依突變。
func itemStacks(ctx context.Context, t *db.Tx, farmID int64, items, qualities, mutations []string) (map[string][]inventory.Stack, error) {
	list, err := inventory.Stacks(ctx, t, farmID, items)
	if err != nil {
		return nil, err
	}
	rank := func(s inventory.Stack) int {
		q, m := slices.Index(qualities, s.Quality), slices.Index(mutations, s.Mutation)
		if q < 0 || m < 0 {
			return -1
		}
		return q*len(mutations) + m
	}
	out := map[string][]inventory.Stack{}
	for _, s := range list {
		if rank(s) >= 0 {
			out[s.ItemCode] = append(out[s.ItemCode], s)
		}
	}
	for _, stacks := range out {
		slices.SortFunc(stacks, func(a, b inventory.Stack) int { return rank(a) - rank(b) })
	}
	return out, nil
}

// stackTotal 各疊庫存的總數。
func stackTotal(stacks []inventory.Stack) int {
	total := 0
	for _, s := range stacks {
		total += s.Quantity
	}
	return total
}

// removeStacks 依 itemStacks 排好的順序扣除 quantity 個。回傳用掉幾個有品質（優良以上）的；
// 不夠時 ok = false（呼叫端應回滾）。農場必須已鎖定。
func removeStacks(ctx context.Context, t *db.Tx, farmID int64, stacks []inventory.Stack, quantity int) (quality int, ok bool, err error) {
	left := quantity
	for _, s := range stacks {
		if left == 0 {
			break
		}
		take := min(s.Quantity, left)
		removed, err := inventory.Remove(ctx, t, farmID, s.ItemCode, take, s.Quality, s.Mutation)
		if err != nil || !removed {
			return 0, false, err
		}
		left -= take
		if s.Quality != "normal" {
			quality += take
		}
	}
	return quality, left == 0, nil
}

// craftStacksAll 手動加工可以用的原料：所有品質、CraftMutations（2026-12-19；先扣普通品質，不夠時依品質由低到高補）。
func craftStacksAll(ctx context.Context, t *db.Tx, farmID int64, items []string) (map[string][]inventory.Stack, error) {
	return itemStacks(ctx, t, farmID, items, models.QualityCodes, CraftMutations)
}

// craftStacks 自動加工機與商隊可以用的原料：只算普通品質、CraftMutations。
func craftStacks(ctx context.Context, t *db.Tx, farmID int64, items []string) (map[string][]inventory.Stack, error) {
	return itemStacks(ctx, t, farmID, items, []string{"normal"}, CraftMutations)
}
