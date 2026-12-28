package services

// 大鍋菜（Go 版新增，2026-12-22 使用者要求，Migration 0066；規則見 game/stewpot，設計見「大鍋菜_流程圖.md」）。
//
//   - 只算「農場所屬的群組」（farms.home_group_id），換到別的伺服器開面板也是同一鍋。
//   - 會改到鍋子的操作先鎖群組列再鎖農場（lockStewGroup）：同一群組依序處理，不會超過目標、也不會同一天煮好兩鍋。
//     用 FOR NO KEY UPDATE：其他交易寫入有 group_id 外鍵的資料不用等，不會互相卡死。
//   - 第一個放食材的人是掌廚，那時才建立鍋子（沒有空鍋），目標依當時的活躍人數決定。
//   - 食材只會消耗，不發金幣；增益只給自己（farm_effects，effect_code = pot_*），同時只能有一種。

import (
	"context"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/items"
)

type stewPotRow struct {
	ID         int64      `db:"id"`
	GroupID    int64      `db:"group_id"`
	Dish       string     `db:"dish"`
	Chef       *int64     `db:"chef_player_id"`
	Status     string     `db:"status"`
	Players    int        `db:"players"`
	SlotTarget int        `db:"slot_target"`
	Veg        int        `db:"veg"`
	Wild       int        `db:"wild"`
	Staple     int        `db:"staple"`
	Sea        int        `db:"sea"`
	CreatedAt  time.Time  `db:"created_at"`
	DoneAt     *time.Time `db:"done_at"`
}

func (r *stewPotRow) amounts() map[string]int {
	return map[string]int{stewpot.Veg: r.Veg, stewpot.Wild: r.Wild, stewpot.Staple: r.Staple, stewpot.Sea: r.Sea}
}

const stewPotCols = "id, group_id, dish, chef_player_id, status, players, slot_target, veg, wild, staple, sea, created_at, done_at"

type stewContribRow struct {
	Veg     int        `db:"veg"`
	Wild    int        `db:"wild"`
	Staple  int        `db:"staple"`
	Sea     int        `db:"sea"`
	Soup    int        `db:"soup"`
	Bowl    bool       `db:"bowl"`
	EatenAt *time.Time `db:"eaten_at"`
}

func (c stewContribRow) amounts() map[string]int {
	return map[string]int{stewpot.Veg: c.Veg, stewpot.Wild: c.Wild, stewpot.Staple: c.Staple, stewpot.Sea: c.Sea}
}

// put 煮的時候放的份量合計（加湯另外算）。
func (c stewContribRow) put() int { return c.Veg + c.Wild + c.Staple + c.Sea }

func stewContribOf(ctx context.Context, t *db.Tx, potID, playerID int64) (stewContribRow, error) {
	c, err := db.QueryStruct[stewContribRow](ctx, t, `SELECT veg, wild, staple, sea, soup, bowl, eaten_at FROM group_pot_contribs
		WHERE pot_id = $1 AND player_id = $2`, potID, playerID)
	if err != nil || c == nil {
		return stewContribRow{}, err
	}
	return *c, nil
}

// stewPots 這個群組正在煮的鍋、最近一次煮好的鍋（沒有時為 nil）。
func stewPots(ctx context.Context, t *db.Tx, groupID int64) (cooking, done *stewPotRow, err error) {
	if cooking, err = db.QueryStruct[stewPotRow](ctx, t, "SELECT "+stewPotCols+" FROM group_pots WHERE group_id = $1 AND status = 'cooking'", groupID); err != nil {
		return nil, nil, err
	}
	done, err = db.QueryStruct[stewPotRow](ctx, t, "SELECT "+stewPotCols+
		" FROM group_pots WHERE group_id = $1 AND status = 'done' ORDER BY done_at DESC, id DESC LIMIT 1", groupID)
	return cooking, done, err
}

// stewDoneToday 今天（台灣時間）已經煮好一鍋。
func stewDoneToday(done *stewPotRow, now time.Time) bool {
	return done != nil && !done.DoneAt.Before(taipeiDayStart(now))
}

// stewEatUntil 煮好的鍋什麼時候收走。
func stewEatUntil(done *stewPotRow) time.Time {
	return done.DoneAt.Add(time.Duration(stewpot.Current().EatHours) * time.Hour)
}

// stewActive 群組近 ActiveDays 天的活躍農場數。
func stewActive(ctx context.Context, t *db.Tx, groupID int64, now time.Time) (int, error) {
	n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM farms WHERE home_group_id = $1 AND updated_at >= $2",
		groupID, now.AddDate(0, 0, -stewpot.ActiveDays))
	return n, err
}

// StewFood 玩家身上可以放進某一格的一種食材。
type StewFood struct {
	Code, Name, Emoji string
	Have              int
	Pct               int   // 份量倍率（今日特選時大於 100）
	Prices            []int // 依放入順序的單價（魚從最便宜的、其他從品質最低的開始放）
}

// Value 放 q 個算多少份量。
func (f StewFood) Value(q int) int {
	sum := 0
	for _, p := range f.Prices[:min(max(0, q), len(f.Prices))] {
		sum += p
	}
	return stewpot.Value(sum, f.Pct)
}

// Need 要放幾個才會達到 want 份量（不夠時是全部）。
func (f StewFood) Need(want int) int { return stewpot.Need(f.Prices, f.Pct, want) }

// StewSlotView 一格食材。
type StewSlotView struct {
	stewpot.Slot
	Amount       int
	Target       int
	Mine         int
	SpecialName  string // 今日特選（沒有時為空字串）
	SpecialEmoji string
	Foods        []StewFood
	Room         int    // 自己現在最多還能放多少份量（0 = 不能放，原因在 Why）
	Why          string // 不能放的原因
}

// StewCook 出力的人。
type StewCook struct {
	Name  string `db:"name"`
	Value int    `db:"value"`
}

// StewDone 煮好、還沒收走的鍋。
type StewDone struct {
	ID        int64
	Dish      stewpot.Dish
	Chef      string
	Until     time.Time // 收走的時間
	Cooks     []StewCook
	Mine      int  // 自己放的份量（含加湯）
	Bowl      bool // 有一碗可以盛
	EatenAt   *time.Time
	SoupNeed  int  // 還要加多少湯才能盛一碗（0 = 不用）
	EatenDay  bool // 今天已經吃過一碗（別鍋的），明天才能再吃
	BiteCap   int  // 海鮮鍋：現在的上鉤等待已經到這個上限（%），吃了不會更快；0 = 還沒到（2026-12-28）
	SoupFoods []StewFood
}

// StewView 大鍋菜頁。
type StewView struct {
	Now       time.Time
	Enabled   bool
	HasGroup  bool
	GroupName string
	Level     int
	MinLevel  int
	Locked    bool // 農場等級不夠
	// 正在煮的鍋；PotID = 0 是還沒有人放食材（第一個放的人是掌廚、選菜色）
	Cooking    bool // 今天還可以放食材
	PotID      int64
	Dish       stewpot.Dish
	Chef       string
	Slots      []StewSlotView
	SlotLimit  int
	Relaxed    bool
	Mine       int
	BowlNeed   int
	CookCount  int
	NextPotAt  time.Time // 今天已經煮好時，下一鍋可以開始放的時間
	Done       *StewDone
	Buff       *stewpot.Dish // 目前生效中的大鍋菜增益
	BuffUntil  time.Time
	PlayerName string
}

// stewFoods 玩家身上可以放進每一格的食材；特選依群組與日期。
func (r *RanchService) stewFoods(ctx context.Context, t *db.Tx, farm *models.Farm, groupID int64, now time.Time) (
	foods map[string][]StewFood, special map[string][2]string, err error) {
	prices, err := r.unitSellPrices(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	names, err := catalog.ItemNames(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	cropList, err := crops.ListAll(ctx, t, true)
	if err != nil {
		return nil, nil, err
	}
	fishTypes, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return nil, nil, err
	}
	codes := map[string][]string{stewpot.Wild: stewpot.WildItems, stewpot.Staple: stewpot.StapleItems()}
	picks := map[string][]string{stewpot.Wild: stewpot.WildItems, stewpot.Staple: stewpot.StapleItems()} // 特選的候選
	for _, c := range cropList {
		codes[stewpot.Veg] = append(codes[stewpot.Veg], c.Code)
		// 特選只挑這一季整天都種得出來的作物（限定時段的作物，種得到的時間太短）
		if c.ShopBuyable && c.HourStart == nil && seasons.Available(c.Seasons, nil, nil, now) {
			picks[stewpot.Veg] = append(picks[stewpot.Veg], c.Code)
		}
	}
	fishByCode := map[string]models.FishType{}
	for _, ft := range fishTypes {
		if !stewpot.FishRarityOK(ft.Rarity) {
			continue
		}
		fishByCode[ft.Code] = ft
		// 特選只挑小溪、不用特定魚餌、這一季整天都有的魚：新手也釣得到
		if ft.Spot == 0 && len(ft.RequiredBaits) == 0 && ft.HourStart == nil && seasons.Available(ft.Seasons, nil, nil, now) {
			picks[stewpot.Sea] = append(picks[stewpot.Sea], ft.Code)
		}
	}
	today := map[string]string{}
	special = map[string][2]string{}
	for _, s := range stewpot.Slots {
		code := stewpot.Special(groupID, now, s.Code, picks[s.Code])
		today[s.Code] = code
		if ft, ok := fishByCode[code]; ok && s.Code == stewpot.Sea {
			special[s.Code] = [2]string{ft.Name, ft.Emoji}
		} else if code != "" {
			special[s.Code] = [2]string{ItemName(code, names), code} // 作物、加工品的 emoji 由畫面依代碼決定
		}
	}
	pct := func(slot, code string) int {
		if today[slot] == code {
			return stewpot.Current().SpecialPct
		}
		return 100
	}
	// 份量看價值（2026-12-25 使用者要求和訂單一樣）：品質越好每個算越多，先放品質低的
	piles, err := r.orderPiles(ctx, t, farm.ID, slices.Concat(codes[stewpot.Veg], codes[stewpot.Wild], codes[stewpot.Staple]))
	if err != nil {
		return nil, nil, err
	}
	foods = map[string][]StewFood{}
	for _, slot := range []string{stewpot.Veg, stewpot.Wild, stewpot.Staple} {
		for _, code := range codes[slot] {
			if n := piles[code].count(); n > 0 && prices[code] > 0 {
				foods[slot] = append(foods[slot], StewFood{Code: code, Name: ItemName(code, names), Have: n, Pct: pct(slot, code),
					Prices: piles[code].prices(prices[code])})
			}
		}
	}
	basket, err := db.QueryStructs[models.FarmFish](ctx, t, "SELECT * FROM farm_fish WHERE farm_id = $1 AND "+fishrepo.InBasket("")+
		" ORDER BY price, weight_g, id", farm.ID)
	if err != nil {
		return nil, nil, err
	}
	at := map[string]int{}
	for _, f := range basket {
		ft, ok := fishByCode[f.FishCode]
		if !ok || !stewpot.FishRarityOK(f.Rarity) {
			continue
		}
		i, seen := at[f.FishCode]
		if !seen {
			i = len(foods[stewpot.Sea])
			at[f.FishCode] = i
			foods[stewpot.Sea] = append(foods[stewpot.Sea], StewFood{Code: ft.Code, Name: ft.Name, Emoji: ft.Emoji, Pct: pct(stewpot.Sea, ft.Code)})
		}
		x := &foods[stewpot.Sea][i]
		x.Have++
		x.Prices = append(x.Prices, f.Price)
	}
	for _, list := range foods { // 特選排最前面，其他依持有的總份量：選單最多 25 項
		slices.SortStableFunc(list, func(a, b StewFood) int {
			if (a.Pct > 100) != (b.Pct > 100) {
				return b.Pct - a.Pct
			}
			return b.Value(b.Have) - a.Value(a.Have)
		})
	}
	return foods, special, nil
}

// stewRoom 這位玩家在這一格最多還能放多少份量；不能放時回傳原因。
func stewRoom(ctx context.Context, pot *stewPotRow, mine stewContribRow, slot stewpot.Slot, now time.Time) (int, string) {
	c := stewpot.Current()
	left := pot.SlotTarget - pot.amounts()[slot.Code]
	if left <= 0 {
		return 0, txt(ctx, "這一格已經滿了。")
	}
	if c.Relaxed(pot.CreatedAt, now) {
		return left, ""
	}
	used, put := 0, mine.amounts()
	for _, s := range stewpot.Slots {
		if s.Code != slot.Code && put[s.Code] > 0 {
			used++
		}
	}
	if limit := stewpot.SlotLimit(pot.Players); used >= limit {
		return 0, txf(ctx, "這一鍋每人最多放 %d 種格子，其他格留給別人吧。", limit)
	}
	if mine.put() >= c.PlayerCap {
		return 0, txf(ctx, "你已經放滿 %d 金的份量了，剩下的留給別人吧。", c.PlayerCap)
	}
	return min(left, c.PlayerCap-mine.put()), ""
}

// playerNames 玩家 → 農場名稱（沒有農場時用玩家名稱）。
func playerNames(ctx context.Context, t *db.Tx, ids ...int64) (map[int64]string, error) {
	type row struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	rows, err := db.QueryStructs[row](ctx, t, `SELECT p.id, coalesce(f.name, p.display_name) AS name FROM players p
		LEFT JOIN farms f ON f.player_id = p.id WHERE p.id = ANY($1)`, ids)
	out := make(map[int64]string, len(rows))
	for _, x := range rows {
		out[x.ID] = x.Name
	}
	return out, err
}

func stewChef(ctx context.Context, t *db.Tx, pot *stewPotRow) (string, error) {
	if pot.Chef == nil {
		return "—", nil
	}
	names, err := playerNames(ctx, t, *pot.Chef)
	return names[*pot.Chef], err
}

// stewCooks 出力的人（依份量排序；含加湯的不算）。
func stewCooks(ctx context.Context, t *db.Tx, potID int64) ([]StewCook, error) {
	return db.QueryStructs[StewCook](ctx, t, `SELECT coalesce(f.name, p.display_name) AS name, c.veg + c.wild + c.staple + c.sea AS value
		FROM group_pot_contribs c JOIN players p ON p.id = c.player_id LEFT JOIN farms f ON f.player_id = c.player_id
		WHERE c.pot_id = $1 AND c.veg + c.wild + c.staple + c.sea > 0 ORDER BY value DESC, c.updated_at, c.player_id`, potID)
}

// stewBuff 目前生效中的大鍋菜增益。
func stewBuff(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (*stewpot.Dish, time.Time, error) {
	effects, err := items.ListEffects(ctx, t, farmID)
	if err != nil {
		return nil, time.Time{}, err
	}
	for _, e := range effects {
		if d, ok := stewpot.DishByEffect(e.EffectCode); ok && !now.Before(e.StartedAt) && now.Before(e.ExpiresAt) {
			return &d, e.ExpiresAt, nil
		}
	}
	return nil, time.Time{}, nil
}

// stewAteToday 今天（台灣時間）已經吃過一碗（任何群組的鍋）。
func stewAteToday(ctx context.Context, t *db.Tx, playerID int64, now time.Time) (bool, error) {
	v, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM group_pot_contribs WHERE player_id = $1 AND eaten_at >= $2)",
		playerID, taipeiDayStart(now))
	return v, err
}

// StewPot 大鍋菜頁（只讀取）。
func (r *RanchService) StewPot(ctx context.Context, playerID int64) (StewView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (StewView, error) {
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return StewView{}, err
		}
		c, now := stewpot.Current(), r.now()
		v := StewView{Now: now, Enabled: c.Enabled == 1, HasGroup: farm.HomeGroupID != nil, Level: farm.Level, MinLevel: c.MinLevel,
			Locked: farm.Level < c.MinLevel, BowlNeed: c.BowlNeed(farm.Level), PlayerName: farm.Name}
		if !v.Enabled || !v.HasGroup {
			return v, nil
		}
		gid := *farm.HomeGroupID
		if v.GroupName, err = townGroupName(ctx, t, gid); err != nil {
			return v, err
		}
		if v.Buff, v.BuffUntil, err = stewBuff(ctx, t, farm.ID, now); err != nil {
			return v, err
		}
		cooking, done, err := stewPots(ctx, t, gid)
		if err != nil {
			return v, err
		}
		foods, special, err := r.stewFoods(ctx, t, farm, gid, now)
		if err != nil {
			return v, err
		}
		if done != nil && now.Before(stewEatUntil(done)) {
			mine, err := stewContribOf(ctx, t, done.ID, playerID)
			if err != nil {
				return v, err
			}
			d, _ := stewpot.DishOf(done.Dish)
			x := StewDone{ID: done.ID, Dish: d, Until: stewEatUntil(done), Mine: mine.put() + mine.Soup, Bowl: mine.Bowl, EatenAt: mine.EatenAt}
			if x.Chef, err = stewChef(ctx, t, done); err != nil {
				return v, err
			}
			if x.Cooks, err = stewCooks(ctx, t, done.ID); err != nil {
				return v, err
			}
			if !mine.Bowl {
				x.SoupNeed = max(1, v.BowlNeed-x.Mine)
				for _, s := range stewpot.Slots {
					x.SoupFoods = append(x.SoupFoods, foods[s.Code]...)
				}
			}
			if x.EatenDay, err = stewAteToday(ctx, t, playerID, now); err != nil {
				return v, err
			}
			if d.Code == stewpot.Seafood && x.Bowl && x.EatenAt == nil && !x.EatenDay {
				if capped, err := biteCapped(ctx, t, farm, now); err != nil {
					return v, err
				} else if capped {
					x.BiteCap = maxBiteSpeedPct
				}
			}
			v.Done = &x
		}
		if stewDoneToday(done, now) && cooking == nil {
			v.NextPotAt = taipeiDayStart(now).AddDate(0, 0, 1)
			return v, nil
		}
		v.Cooking = true
		pot := cooking
		if pot == nil { // 還沒有人放：顯示現在開鍋會是多少
			players, err := stewActive(ctx, t, gid, now)
			if err != nil {
				return v, err
			}
			pot = &stewPotRow{Players: players, SlotTarget: c.SlotTarget(players), CreatedAt: now}
		} else {
			v.PotID = pot.ID
			v.Dish, _ = stewpot.DishOf(pot.Dish)
			if v.Chef, err = stewChef(ctx, t, pot); err != nil {
				return v, err
			}
		}
		mine, err := stewContribOf(ctx, t, pot.ID, playerID)
		if err != nil {
			return v, err
		}
		if pot.ID != 0 {
			if v.CookCount, _, err = db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM group_pot_contribs WHERE pot_id = $1", pot.ID); err != nil {
				return v, err
			}
		}
		v.Mine, v.SlotLimit, v.Relaxed = mine.put(), stewpot.SlotLimit(pot.Players), c.Relaxed(pot.CreatedAt, now)
		amounts, put := pot.amounts(), mine.amounts()
		for _, s := range stewpot.Slots {
			x := StewSlotView{Slot: s, Amount: amounts[s.Code], Target: pot.SlotTarget, Mine: put[s.Code], Foods: foods[s.Code],
				SpecialName: special[s.Code][0], SpecialEmoji: special[s.Code][1]}
			x.Room, x.Why = stewRoom(ctx, pot, mine, s, now)
			v.Slots = append(v.Slots, x)
		}
		return v, nil
	})
}

// lockStewGroup 鎖定群組與農場（順序固定），並檢查是否開放、有所屬群組、等級夠。
func (r *RanchService) lockStewGroup(ctx context.Context, t *db.Tx, playerID int64) (*models.Farm, int64, error) {
	c := stewpot.Current()
	if c.Enabled != 1 {
		return nil, 0, gameerr.Validationf("大鍋菜目前沒有開放。")
	}
	before, err := r.farmOf(ctx, t, playerID)
	if err != nil {
		return nil, 0, err
	}
	if before.HomeGroupID == nil {
		return nil, 0, gameerr.Validationf("你的農場沒有主群組，不能參加大鍋菜。到 Discord 伺服器中開啟面板就會設定。")
	}
	gid := *before.HomeGroupID
	if _, found, err := db.QueryValue[int64](ctx, t, "SELECT id FROM groups WHERE id = $1 FOR NO KEY UPDATE", gid); err != nil || !found {
		if err == nil {
			err = gameerr.NotFoundf("找不到群組 #%d。", gid)
		}
		return nil, 0, err
	}
	farm, err := r.lockedFarm(ctx, t, playerID)
	if err != nil {
		return nil, 0, err
	}
	if farm.HomeGroupID == nil || *farm.HomeGroupID != gid {
		return nil, 0, gameerr.Validationf("你的農場剛剛換了群組，重新整理再試一次。")
	}
	if farm.Level < c.MinLevel {
		return nil, 0, gameerr.Validationf("農場 Lv.%d 以上才能參加大鍋菜（目前 Lv.%d）。", c.MinLevel, farm.Level)
	}
	return farm, gid, nil
}

// takeStewFood 從倉庫或魚簍拿走 q 個食材（farm 必須已鎖定）。
func (r *RanchService) takeStewFood(ctx context.Context, t *db.Tx, farm *models.Farm, slot string, food StewFood, q int, now time.Time) error {
	short := gameerr.New(gameerr.InsufficientItems, "物品不足：%s。", food.Name)
	if slot != stewpot.Sea {
		ok, err := removeOrderStock(ctx, t, farm.ID, food.Code, q)
		if err == nil && !ok {
			err = short
		}
		return err
	}
	ids, err := db.QueryValues[int64](ctx, t, "SELECT id FROM farm_fish WHERE farm_id = $1 AND fish_code = $2 AND rarity IN ('common', 'rare') AND "+
		fishrepo.InBasket("")+" ORDER BY price, weight_g, id LIMIT $3 FOR UPDATE", farm.ID, food.Code, q)
	if err != nil {
		return err
	}
	if len(ids) != q {
		return short
	}
	_, err = t.Exec(ctx, "UPDATE farm_fish SET donated_at = $2 WHERE id = ANY($1)", ids, now)
	return err
}

func findStewFood(foods map[string][]StewFood, slot, code string) (StewFood, bool) {
	i := slices.IndexFunc(foods[slot], func(f StewFood) bool { return f.Code == code })
	if i < 0 {
		return StewFood{}, false
	}
	return foods[slot][i], true
}

// PutStew 放食材：把 qty 個 code 放進 slot 這一格（最多放到滿、或自己的上限；超過的不會拿走）。
// 還沒有人放食材時由這個人當掌廚，用 dish 開一鍋；已經有鍋時忽略 dish。
func (r *RanchService) PutStew(ctx context.Context, playerID int64, dish, slot, code string, qty int) (ActionResult, error) {
	s, ok := stewpot.SlotOf(slot)
	if !ok {
		return ActionResult{}, gameerr.NotFoundf("沒有這一格食材。")
	}
	if qty <= 0 {
		return ActionResult{}, gameerr.Validationf("數量必須大於 0。")
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, gid, err := r.lockStewGroup(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		c, now := stewpot.Current(), r.now()
		pot, done, err := stewPots(ctx, t, gid)
		if err != nil {
			return ActionResult{}, err
		}
		opened := false
		if pot == nil {
			if stewDoneToday(done, now) {
				return ActionResult{}, gameerr.Validationf("今天的大鍋菜已經煮好了，明天再開下一鍋吧！")
			}
			if _, ok := stewpot.DishOf(dish); !ok {
				return ActionResult{}, gameerr.Validationf("你是今天的掌廚，先選要煮什麼菜。")
			}
			players, err := stewActive(ctx, t, gid, now)
			if err != nil {
				return ActionResult{}, err
			}
			pot, err = db.QueryStruct[stewPotRow](ctx, t, `INSERT INTO group_pots (group_id, dish, chef_player_id, status, players, slot_target, created_at)
				VALUES ($1, $2, $3, 'cooking', $4, $5, $6) RETURNING `+stewPotCols, gid, dish, playerID, players, c.SlotTarget(players), now)
			if err != nil {
				return ActionResult{}, err
			}
			opened = true
		}
		mine, err := stewContribOf(ctx, t, pot.ID, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		room, why := stewRoom(ctx, pot, mine, s, now)
		if room <= 0 {
			return ActionResult{}, gameerr.Validationf("%s", why)
		}
		foods, _, err := r.stewFoods(ctx, t, farm, gid, now)
		if err != nil {
			return ActionResult{}, err
		}
		food, ok := findStewFood(foods, slot, code)
		if !ok {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "你沒有可以放進「%s」的這種食材。", s.Name)
		}
		take := min(qty, food.Need(room))
		if err := r.takeStewFood(ctx, t, farm, slot, food, take, now); err != nil {
			return ActionResult{}, err
		}
		credit := min(room, food.Value(take))
		bowl := mine.Bowl || mine.put()+credit >= c.BowlNeed(farm.Level)
		if _, err := t.Exec(ctx, `INSERT INTO group_pot_contribs (pot_id, player_id, `+s.Code+`, bowl, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (pot_id, player_id) DO UPDATE SET `+s.Code+` = group_pot_contribs.`+s.Code+` + EXCLUDED.`+s.Code+`,
			bowl = EXCLUDED.bowl, updated_at = EXCLUDED.updated_at`, pot.ID, playerID, credit, bowl, now); err != nil { // s.Code 是程式裡的固定欄位名稱
			return ActionResult{}, err
		}
		amounts := pot.amounts()
		amounts[slot] += credit
		full := !slices.ContainsFunc(stewpot.Slots, func(x stewpot.Slot) bool { return amounts[x.Code] < pot.SlotTarget })
		status, doneAt := "cooking", (*time.Time)(nil)
		if full {
			status, doneAt = "done", &now
		}
		if _, err := t.Exec(ctx, "UPDATE group_pots SET "+s.Code+" = $2, status = $3, done_at = $4 WHERE id = $1",
			pot.ID, amounts[slot], status, doneAt); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvUseItem, truncRunes(fmt.Sprintf("大鍋菜 #%d：放進 %s ×%d", pot.ID, food.Name, take), 200),
			rec{ItemCode: food.Code, Quantity: take}); err != nil {
			return ActionResult{}, err
		}
		d, _ := stewpot.DishOf(pot.Dish)
		msg := ""
		if opened {
			msg = txf(ctx, "👨‍🍳 你是這一鍋的掌廚，煮的是 %s %s！", d.Emoji, txt(ctx, d.Name)) + "\n"
		}
		msg += txf(ctx, "%s 放進 %s ×%d，算 %d 金的份量。", s.Emoji, txt(ctx, food.Name), take, credit)
		if food.Pct > 100 {
			msg += txt(ctx, "（🌟 今日特選加成）")
		}
		if take < qty {
			msg += txt(ctx, "（放到滿就好，剩下的留在你身上）")
		}
		if bowl && !mine.Bowl {
			msg += "\n" + txt(ctx, "🥣 你放的已經夠盛一碗了，煮好後記得來吃！")
		}
		if full {
			cooks, err := stewCooks(ctx, t, pot.ID)
			if err != nil {
				return ActionResult{}, err
			}
			msg += "\n" + txf(ctx, "🎉 %s %s煮好了！%d 人一起完成，%d 小時內來盛一碗。", d.Emoji, txt(ctx, d.Name), len(cooks), c.EatHours)
		}
		return result(msg, farm.Gold, 0, food.Code, take), nil
	})
}

// SoupStew 加湯：煮好的鍋補放食材，補到可以盛一碗（自動算要幾個；不夠時先全部放，之後再補）。
func (r *RanchService) SoupStew(ctx context.Context, playerID, potID int64, code string) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, gid, err := r.lockStewGroup(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		_, done, err := stewPots(ctx, t, gid)
		if err != nil {
			return ActionResult{}, err
		}
		if done == nil || done.ID != potID || !now.Before(stewEatUntil(done)) {
			return ActionResult{}, gameerr.Validationf("這鍋已經收走了。")
		}
		mine, err := stewContribOf(ctx, t, done.ID, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if mine.Bowl {
			return ActionResult{}, gameerr.Validationf("你已經有一碗了，不用再加湯。")
		}
		foods, _, err := r.stewFoods(ctx, t, farm, gid, now)
		if err != nil {
			return ActionResult{}, err
		}
		slot, food := "", StewFood{}
		for _, s := range stewpot.Slots {
			if f, ok := findStewFood(foods, s.Code, code); ok {
				slot, food = s.Code, f
				break
			}
		}
		if slot == "" {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "你沒有可以加湯的這種食材。")
		}
		need := max(1, stewpot.Current().BowlNeed(farm.Level)-mine.put()-mine.Soup)
		take := food.Need(need)
		if err := r.takeStewFood(ctx, t, farm, slot, food, take, now); err != nil {
			return ActionResult{}, err
		}
		credit := min(need, food.Value(take))
		if _, err := t.Exec(ctx, `INSERT INTO group_pot_contribs (pot_id, player_id, soup, bowl, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (pot_id, player_id) DO UPDATE SET soup = group_pot_contribs.soup + EXCLUDED.soup, bowl = EXCLUDED.bowl,
			updated_at = EXCLUDED.updated_at`, done.ID, playerID, credit, credit >= need, now); err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvUseItem, truncRunes(fmt.Sprintf("大鍋菜 #%d：加湯 %s ×%d", done.ID, food.Name, take), 200),
			rec{ItemCode: food.Code, Quantity: take}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🥄 加湯：%s ×%d，算 %d 金的份量。", txt(ctx, food.Name), take, credit)
		if credit >= need {
			msg += "\n" + txt(ctx, "🥣 現在可以盛一碗了！")
		} else {
			msg += "\n" + txf(ctx, "還差 %d 金的份量才能盛一碗。", need-credit)
		}
		return result(msg, farm.Gold, 0, food.Code, take), nil
	})
}

// EatStew 盛一碗：得到這道菜的增益（取代身上其他的大鍋菜增益，畫面會先提醒）。
func (r *RanchService) EatStew(ctx context.Context, playerID, potID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, gid, err := r.lockStewGroup(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		c, now := stewpot.Current(), r.now()
		_, done, err := stewPots(ctx, t, gid)
		if err != nil {
			return ActionResult{}, err
		}
		if done == nil || done.ID != potID || !now.Before(stewEatUntil(done)) {
			return ActionResult{}, gameerr.Validationf("這鍋已經收走了。")
		}
		mine, err := stewContribOf(ctx, t, done.ID, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if mine.EatenAt != nil {
			return ActionResult{}, gameerr.Validationf("這一鍋你已經吃過了，每人只有 1 碗。")
		}
		if !mine.Bowl {
			return ActionResult{}, gameerr.Validationf("放滿 %d 金的食材才能盛一碗，可以先「加湯」。", c.BowlNeed(farm.Level))
		}
		ate, err := stewAteToday(ctx, t, playerID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if ate {
			return ActionResult{}, gameerr.Validationf("今天已經吃過一碗大鍋菜了，明天再來吃。")
		}
		if _, err := t.Exec(ctx, "UPDATE group_pot_contribs SET eaten_at = $3, updated_at = $3 WHERE pot_id = $1 AND player_id = $2",
			done.ID, playerID, now); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, "DELETE FROM farm_effects WHERE farm_id = $1 AND effect_code = ANY($2)", farm.ID, stewpot.Effects); err != nil {
			return ActionResult{}, err
		}
		d, _ := stewpot.DishOf(done.Dish)
		e, _, err := extendEffect(ctx, t, farm.ID, d.Effect, time.Duration(c.BuffHours)*time.Hour, now)
		if err != nil {
			return ActionResult{}, err
		}
		if err := r.record(ctx, t, farm, rules.EvUseItem, fmt.Sprintf("大鍋菜 #%d：吃了一碗%s，效果到 %s", done.ID, d.Name,
			taipeiFmt(e.ExpiresAt, "01-02 15:04")), rec{ItemCode: d.Effect, Quantity: 1}); err != nil {
			return ActionResult{}, err
		}
		format, n := d.EffectFormat()
		return result(txf(ctx, "😋 吃了一碗%s %s！%d 小時內%s。", d.Emoji, txt(ctx, d.Name), c.BuffHours, txf(ctx, format, n)),
			farm.Gold, 0, d.Effect, 1), nil
	})
}

// stewActiveBuff 這種大鍋菜增益是否生效中：生效時回傳設定的數值，否則 0。
func (s *GameService) stewActiveBuff(ctx context.Context, t *db.Tx, farmID int64, effect string, now time.Time) (int, error) {
	on, err := s.boostActive(ctx, t, farmID, effect, now)
	if err != nil || !on {
		return 0, err
	}
	d, _ := stewpot.DishByEffect(effect)
	_, n := d.EffectFormat()
	return n, nil
}
