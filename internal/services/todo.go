package services

// 總覽頁待辦區的摘要（Go 版新增，2026-11-18）：菇房、種子實驗室、魚簍的狀態。
// 只讀取、不鎖農場，也不結算自動釣魚機（結算在打開釣魚頁時做），讓總覽頁維持輕量；
// 農田、動物、加工的資料總覽頁本來就有，不在這裡重複查。

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/npcorder"
	"farmgm/internal/game/pond"
	"farmgm/internal/game/questboard"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/game/treasure"
	"farmgm/internal/game/weather"
	fishrepo "farmgm/internal/repositories/fishing"
	labrepo "farmgm/internal/repositories/seedlab"
)

// TodoSummary 各設施的完成狀態；沒有解鎖或沒有建造的設施，對應的欄位維持零值。
type TodoSummary struct {
	CellarUnlocked bool
	CellarReady    int        // 可以採收的菇床
	CellarNextAt   *time.Time // 下一個菇床成熟的時間
	LabBuilt       bool
	LabReady       int // 完成、可以領取的研究
	LabNextAt      *time.Time
	LabFreeSlots   int // 空著的研究槽
	LabSeeds       int // 種子庫的種子（含培育中）與上限；滿了就不能鑑定、育苗，收成也拿不回種子（2026-12-25）
	LabCapacity    int
	BasketCount    int // 魚簍中的魚
	BasketCapacity int
	TripArea       string     // 進行中或待領取的探險區域名稱（沒有探險時為空字串）
	TripReturnAt   *time.Time // 探險隊回來的時間（2026-11-19 待辦區新增）
	TripBack       bool       // 探險隊已經回來、可以領取
	// NPC 訂單與藏寶圖（2026-11-20）：在同一條查詢裡讀 farm_tools 的 settings，不額外查詢
	OrdersOpen       int        // 還沒過期的 NPC 訂單
	OrdersNextExpire *time.Time // 最快過期的訂單
	TreasureDone     bool       // 尋寶隊回來了
	TreasureReturnAt *time.Time // 尋寶隊回來的時間（尋寶中）
	RainbowClaimable bool       // 彩虹日、今天還沒領彩虹碎片
	BoardBuffs       []string   // 所屬群組生效中的委託增益（難度，依 questboard.Tiers 排序）
	// 所屬群組交齊合作訂單得到的增益（難度，依 questboard.Tiers 排序；2026-12-17）。和 BoardBuffs 的同一種疊加（2026-12-25）
	OrderBuffs []string
	// 農業學院與商隊（2026-12-11）：和上面合在同一條查詢
	AcademyReady    bool       // 研究完成、可以領取
	AcademyNextAt   *time.Time // 研究完成的時間（還在進行）
	CaravanReady    int        // 回來、還沒領取的商隊
	CaravanReturnAt *time.Time // 下一支商隊回來的時間
	// 玩家市集（2026-12-18）：和上面合在同一條查詢
	MarketSold    int // 賣場還沒看過的成交筆數
	MarketGoods   int // 收購單收到、還沒領取的數量（2026-12-25）
	MarketPending int // 待取回的格數（到期或下架）
	// 大鍋菜（2026-12-22）：和上面合在同一條查詢
	StewBowl  bool          // 煮好了、自己有一碗還沒盛（今天還沒吃過）
	StewBuff  *stewpot.Dish // 生效中的大鍋菜增益
	StewUntil *time.Time    // 增益結束的時間
	// 組隊出航（2026-12-22）：有還沒看過的結算；現在在不在船上（2026-12-25，沒有隊伍時 nil）與沒上船的說明
	PartyResult bool
	Seat        *PartySeat
	Missed      string
	// 魚塘（2026-11-24）：只在記憶體裡結算（不寫入、不繁殖），農場 Lv.pond.UnlockLevel 以上才查
	PondBuilt     bool
	PondFish      int
	PondFeed      int // 飼料槽裡的飼料
	PondPremiums  int // 可以用極品價賣出的魚
	PondFeedHours int // 飼料還能吃幾小時（沒有魚時為 -1）
}

func (s *GameService) TodoSummary(ctx context.Context, playerID int64) (TodoSummary, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (TodoSummary, error) {
		var v TodoSummary
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return v, err
		}
		if farm.Level >= mushroom.Unlock() {
			tool, err := cellarTool(ctx, t, farm.ID, false)
			if err != nil {
				return v, err
			}
			if tool != nil { // 還沒打開過菇房時沒有資料，不提示
				v.CellarUnlocked = true
				beds, _ := mushroom.ParseBeds(tool.Settings, now)
				for _, b := range beds {
					if b.Ready(now) {
						v.CellarReady++
					} else if at := b.ReadyAt(); v.CellarNextAt == nil || at.Before(*v.CellarNextAt) {
						v.CellarNextAt = &at
					}
				}
			}
		}
		// 實驗室等級、魚簍數量與探險回來時間合成一條查詢（總覽頁每次重繪都會讀，SQL 次數有上限，見 bot/querycount_test.go）
		var labLevel, labExtra, labLibrary *int
		var tripArea *string
		var ordersRaw, treasureRaw map[string]any
		var boardRaw, orderRaw, stewRaw *string
		if err := t.QueryRow(ctx, `SELECT l.level, l.extra_slots, l.library_level,
				(SELECT count(*)::int FROM lab_seeds WHERE farm_id = $1 AND status IN ('stored', 'busy')),
				(SELECT count(*) FROM farm_fish f WHERE f.farm_id = $1 AND `+fishrepo.InBasket("f")+`),
				e.area_code, e.next_available_at,
				(SELECT settings FROM farm_tools WHERE farm_id = $1 AND tool_code = $2 ORDER BY id DESC LIMIT 1),
				(SELECT settings FROM farm_tools WHERE farm_id = $1 AND tool_code = $3 ORDER BY id DESC LIMIT 1),
				(SELECT string_agg(DISTINCT created_by, ',') FROM quests WHERE group_id = $4 AND status = 'completed'
					AND created_by LIKE 'questboard:%' AND completed_at > $5),
				(SELECT ready_at FROM academy_research WHERE farm_id = $1),
				(SELECT count(*)::int FROM farm_caravans WHERE farm_id = $1 AND claimed_at IS NULL AND return_at <= $6),
				(SELECT min(return_at) FROM farm_caravans WHERE farm_id = $1 AND claimed_at IS NULL AND return_at > $6),
				(SELECT string_agg(id::text, ',') FROM group_orders WHERE group_id = $4 AND status = 'done' AND ended_at > $7),
				(SELECT count(*)::int FROM market_trades tr JOIN market_shops sh ON sh.farm_id = tr.seller_farm_id
					WHERE tr.seller_farm_id = $1 AND tr.listing_id IS NOT NULL AND tr.created_at > COALESCE(sh.sales_seen_at, sh.created_at)),
				(SELECT COALESCE(sum(pending_qty), 0)::int FROM market_trades WHERE buyer_farm_id = $1 AND pending_qty > 0),
				(SELECT count(*)::int FROM market_listings WHERE farm_id = $1 AND qty_left > 0
					AND (status = 'cancelled' OR (status = 'open' AND expires_at <= $6))),
				EXISTS (SELECT 1 FROM group_pot_contribs c JOIN group_pots gp ON gp.id = c.pot_id WHERE c.player_id = $8 AND c.bowl
					AND c.eaten_at IS NULL AND gp.group_id = $4 AND gp.done_at > $9)
					AND NOT EXISTS (SELECT 1 FROM group_pot_contribs WHERE player_id = $8 AND eaten_at >= $10),
				st.effect_code, st.expires_at,
				EXISTS (SELECT 1 FROM fishing_party_members pm JOIN fishing_parties fp ON fp.id = pm.party_id
					WHERE pm.farm_id = $1 AND pm.seen_at IS NULL AND pm.ends_at IS NOT NULL AND fp.status = 'settled' AND fp.settled_at > $12)
			FROM (SELECT 1) AS one LEFT JOIN seed_labs l ON l.farm_id = $1
			LEFT JOIN exploration_logs e ON e.farm_id = $1 AND e.claimed_at IS NULL
			LEFT JOIN LATERAL (SELECT effect_code, expires_at FROM farm_effects WHERE farm_id = $1 AND effect_code = ANY($11)
				AND started_at <= $6 AND expires_at > $6 ORDER BY id LIMIT 1) st ON true`, farm.ID, npcorder.ToolCode, treasure.ToolCode,
			farm.HomeGroupID, now.Add(-questboard.BuffHours*time.Hour), now, now.Add(-grouporder.BuffHours*time.Hour), playerID,
			now.Add(-time.Duration(stewpot.Current().EatHours)*time.Hour), taipeiDayStart(now), stewpot.Effects,
			now.AddDate(0, 0, -boat.Current().Party.ResultDays)).Scan(
			&labLevel, &labExtra, &labLibrary, &v.LabSeeds, &v.BasketCount, &tripArea, &v.TripReturnAt, &ordersRaw, &treasureRaw, &boardRaw,
			&v.AcademyNextAt, &v.CaravanReady, &v.CaravanReturnAt, &orderRaw, &v.MarketSold, &v.MarketGoods, &v.MarketPending,
			&v.StewBowl, &stewRaw, &v.StewUntil, &v.PartyResult); err != nil {
			return v, err
		}
		if farm.Level >= boat.CrewFarmLevel(fishing.SpotOffshore) { // 等級不夠不會在船上
			if v.Seat, err = partySeat(ctx, t, farm.ID, now); err != nil {
				return v, err
			}
			v.Missed = missedNote(ctx, v.Seat)
		}
		if stewRaw != nil {
			if d, ok := stewpot.DishByEffect(*stewRaw); ok {
				v.StewBuff = &d
			}
		}
		if v.AcademyNextAt != nil && !now.Before(*v.AcademyNextAt) {
			v.AcademyReady, v.AcademyNextAt = true, nil
		}
		if boardRaw != nil {
			done := strings.Split(*boardRaw, ",")
			for _, tier := range questboard.Tiers {
				if slices.Contains(done, questboard.CreatorPrefix+tier) {
					v.BoardBuffs = append(v.BoardBuffs, tier)
				}
			}
		}
		if orderRaw != nil {
			var got []string
			for _, id := range strings.Split(*orderRaw, ",") {
				if n, err := strconv.ParseInt(id, 10, 64); err == nil {
					got = append(got, grouporder.BuffTiers(n)...)
				}
			}
			for _, tier := range questboard.Tiers {
				if slices.Contains(got, tier) {
					v.OrderBuffs = append(v.OrderBuffs, tier)
				}
			}
		}
		for _, o := range npcorder.Parse(ordersRaw).Orders {
			if now.Before(o.Expires) {
				v.OrdersOpen++
				if exp := o.Expires; v.OrdersNextExpire == nil || exp.Before(*v.OrdersNextExpire) {
					v.OrdersNextExpire = &exp
				}
			}
		}
		tm := treasure.Parse(treasureRaw)
		v.TreasureDone = tm.HuntDone(now)
		if tm.Hunting() && !v.TreasureDone {
			v.TreasureReturnAt = tm.HuntEnd
		}
		v.RainbowClaimable = weather.HasLuck(now, weather.LuckRainbow) && tm.RainbowDay != weather.DayKey(now)
		if tripArea != nil {
			v.TripArea = exploration.AreaOf(*tripArea).Name
			v.TripBack = v.TripReturnAt != nil && !now.Before(*v.TripReturnAt)
		}
		if labLevel != nil {
			v.LabBuilt, v.LabCapacity = true, seedlab.LibraryCap(deref0(labLibrary))
			jobs, err := labrepo.OpenJobs(ctx, t, farm.ID)
			if err != nil {
				return v, err
			}
			for _, j := range jobs {
				if !now.Before(j.ReadyAt) {
					v.LabReady++
				} else if v.LabNextAt == nil || j.ReadyAt.Before(*v.LabNextAt) {
					at := j.ReadyAt
					v.LabNextAt = &at
				}
			}
			v.LabFreeSlots = max(0, seedlab.SlotsFor(*labLevel, deref0(labExtra))+perksOf(farm).Breed.Slots-len(jobs))
		}
		if farm.Level >= pond.UnlockLevel() {
			if err := pondTodo(ctx, t, farm.ID, now, &v); err != nil {
				return v, err
			}
		}
		if v.BasketCount > 0 {
			_, raw, err := fishrepo.CurrentSettings(ctx, t)
			if err != nil {
				return v, err
			}
			settings, err := decodeSettings(raw)
			if err != nil {
				return v, err
			}
			v.BasketCapacity = basketCapacity(farm, settings.BasketCapacity)
		}
		return v, nil
	})
}

// pondTodo 魚塘的待辦：一條查詢讀出設定與魚塘裡的魚，在記憶體裡結算到現在（不寫回，下次打開魚塘頁才真的結算）。
func pondTodo(ctx context.Context, t *db.Tx, farmID int64, now time.Time, v *TodoSummary) error {
	var settings map[string]any
	var raw []byte
	if err := t.QueryRow(ctx, `SELECT (SELECT settings FROM farm_tools WHERE farm_id = $1 AND tool_code = $2 ORDER BY id DESC LIMIT 1),
		(SELECT coalesce(json_agg(json_build_object('id', f.id, 'code', f.fish_code, 'rarity', f.rarity, 'w', f.pond_weight_g,
			'min_g', ft.min_weight_g, 'max_g', ft.max_weight_g, 'min_p', ft.min_price, 'max_p', ft.max_price)), '[]'::json)
			FROM farm_fish f JOIN fish_types ft ON ft.code = f.fish_code WHERE f.farm_id = $1 AND `+fishrepo.InPond("f")+`)`,
		farmID, pond.ToolCode).Scan(&settings, &raw); err != nil {
		return err
	}
	st := pond.Parse(settings)
	if !st.Built() {
		return nil
	}
	var rows []struct {
		ID     int64  `json:"id"`
		Code   string `json:"code"`
		Rarity string `json:"rarity"`
		W      int    `json:"w"`
		MinG   int    `json:"min_g"`
		MaxG   int    `json:"max_g"`
		MinP   int    `json:"min_p"`
		MaxP   int    `json:"max_p"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	list := make([]pond.Fish, len(rows))
	for i, r := range rows {
		list[i] = pond.Fish{ID: r.ID, Code: r.Code, Rarity: r.Rarity, WeightG: r.W, MinG: r.MinG, MaxG: r.MaxG, MinPrice: r.MinP, MaxPrice: r.MaxP}
	}
	st.Attach(list)
	pond.Settle(&st, &list, now, func() float64 { return 1 }) // 不擲繁殖
	v.PondBuilt, v.PondFish, v.PondFeed, v.PondFeedHours = true, len(list), st.Feed, pond.FeedHours(st.Feed, len(list))
	for _, x := range list {
		if x.Premium(now) {
			v.PondPremiums++
		}
	}
	return nil
}

func deref0(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
