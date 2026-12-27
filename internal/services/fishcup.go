package services

// 週末釣魚大賽（Go 版新增，2026-12-04，Migration 0052；規則見 game/fishcup）。
//   - 手動釣到指定魚時，在同一筆交易用一條 INSERT … ON CONFLICT 更新成績表（比原本重才換），順便算出目前名次。
//   - 釣魚中心平常不多查；只有比賽期間多 2 條走索引的查詢（前三名、我的成績與名次）。
//     前三名在記憶體快取 cupTopTTL（同一伺服器很多人打開釣魚中心時共用一次查詢），有人擠進前三名時清掉。
//   - 週一背景結算：每一場一筆交易，先寫入 fishing_cups（唯一鍵擋重複），同一筆交易發獎；一輪最多 MaxGroups 場。
//   - 2027-01-02 那一場起全伺服器一起比（fishcup.Global，Migration 0073）：group_id 是 NULL，每座農場一列成績、在哪裡釣都算；
//     之前的比賽 group_id 是伺服器，各自結算。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/fishcup"
	"farmgm/internal/game/fishing"
	newsrules "farmgm/internal/game/news"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/treasure"
	"farmgm/internal/repositories/farms"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/inventory"
)

// CupFish 指定魚種。
type CupFish struct {
	Code, Name, Emoji, Rarity string
}

// CupRow 排名的一列。
type CupRow struct {
	Rank    int
	FarmID  int64
	Name    string
	WeightG int
	At      time.Time
}

// CupStatus 釣魚中心顯示的大賽狀態。Running = false 時只有 Fish 與 StartsAt（下一場的預告，不查資料庫）。
type CupStatus struct {
	Running      bool
	Fish         CupFish
	StartsAt     time.Time
	EndsAt       time.Time
	Participants int
	Top          []CupRow
	Mine         *CupRow // 這個伺服器還沒釣到指定魚時 nil
	HasGroup     bool    // 看得到成績：全伺服器一起比的場次一律 true；之前的比賽要在伺服器裡開面板
	Global       bool    // 全伺服器一起比（2027-01-02 那一場起）
	Spot         int     // 這一場的釣點（第 9 批輪流換釣點）
	Multiplier   int     // 獎金倍數（小溪 1、海岸 2、外海 4）
}

// CupBoard 完整排名（分頁）。
type CupBoard struct {
	CupStatus
	Page, Pages int
	Rows        []CupRow
}

// cupFish week 這一場的指定魚（魚種目錄有快取，不多查資料庫）；沒有符合的魚時 false。
func cupFish(ctx context.Context, t *db.Tx, week time.Time) (CupFish, bool, error) {
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return CupFish{}, false, err
	}
	var list []fishcup.Fish
	spot := fishcup.WeekSpot(week) // 輪流換釣點（第 9 批）：小溪週 → 海岸週 → 小溪週 → 外海週
	for _, ft := range types {
		if ft.Spot == spot {
			list = append(list, fishcup.Fish{Code: ft.Code, Rarity: ft.Rarity, RequiredBaits: ft.RequiredBaits,
				Seasons: ft.Seasons, HourStart: ft.HourStart, HourEnd: ft.HourEnd})
		}
	}
	code := fishcup.Pick(list, week)
	for _, ft := range types {
		if ft.Code == code {
			return CupFish{ft.Code, ft.Name, ft.Emoji, ft.Rarity}, true, nil
		}
	}
	return CupFish{}, false, nil
}

// cupScope 這一場的成績算在哪個伺服器：nil = 全伺服器一起比；ok = false 表示不在伺服器裡，沒有成績（只有以前的比賽）。
func cupScope(week time.Time, groupID *int64) (scope *int64, ok bool) {
	if fishcup.Global(week) {
		return nil, true
	}
	return groupID, groupID != nil
}

// cupWhere 成績表 alias 限定在 scope 的條件（用得到索引；兩種寫法都剛好用掉第 n 個參數 = scope）。
func cupWhere(alias string, scope *int64, n int) string {
	if scope == nil {
		return fmt.Sprintf("(%s.group_id IS NULL AND $%d::bigint IS NULL)", alias, n)
	}
	return fmt.Sprintf("%s.group_id = $%d::bigint", alias, n)
}

// cupCatch 手動釣到魚時呼叫（呼叫端已鎖定農場）：比賽期間、是指定魚才記成績；回傳結算畫面多的一行（"" = 不算）。
func (f *FishingService) cupCatch(ctx context.Context, t *db.Tx, farm *models.Farm, row *models.FishingSession, fishID int64,
	now time.Time) (string, error) {
	cfg := fishcup.Current()
	week := fishcup.WeekStart(now)
	scope, counts := cupScope(week, row.ContextGroupID)
	if !cfg.Enabled || !counts || !fishcup.Running(now) {
		return "", nil
	}
	// 大漁汛（學院釣魚 Lv.30，2026-12-11）期間拋竿的魚不算成績：指定魚常是稀有魚，機率會變成兩倍多，對其他人不公平
	if tide, err := f.tideCovers(ctx, t, farm, row.StartedAt); err != nil || tide {
		return "", err
	}
	target, ok, err := cupFish(ctx, t, week)
	if err != nil || !ok || target.Code != row.FishCode {
		return "", err
	}
	var best, rank int
	if err := t.QueryRow(ctx, `WITH up AS (
			INSERT INTO fishing_cup_entries (week_start, group_id, farm_id, best_weight_g, best_fish_id, best_at, catches)
			VALUES ($1::date, $2, $3, $4, $5, $6, 1)
			ON CONFLICT (week_start, group_id, farm_id) DO UPDATE SET catches = fishing_cup_entries.catches + 1,
				best_fish_id = CASE WHEN EXCLUDED.best_weight_g > fishing_cup_entries.best_weight_g
					THEN EXCLUDED.best_fish_id ELSE fishing_cup_entries.best_fish_id END,
				best_at = CASE WHEN EXCLUDED.best_weight_g > fishing_cup_entries.best_weight_g
					THEN EXCLUDED.best_at ELSE fishing_cup_entries.best_at END,
				best_weight_g = GREATEST(fishing_cup_entries.best_weight_g, EXCLUDED.best_weight_g)
			RETURNING best_weight_g, best_at)
		SELECT up.best_weight_g, 1 + (SELECT count(*) FROM fishing_cup_entries e
			WHERE e.week_start = $1::date AND `+cupWhere("e", scope, 2)+` AND e.farm_id <> $3 AND (e.best_weight_g > up.best_weight_g
				OR (e.best_weight_g = up.best_weight_g AND (e.best_at, e.farm_id) < (up.best_at, $3::bigint))))::int
		FROM up`, fishcup.WeekKey(week), scope, farm.ID, row.WeightG, fishID, now).Scan(&best, &rank); err != nil {
		return "", err
	}
	if rank <= 3 && best == row.WeightG { // 前三名有變動：下一次重新查
		forgetCupTop(scope, fishcup.WeekKey(week))
	}
	if best > row.WeightG {
		return txf(ctx, "🏆 釣魚大賽：這條沒有超過你的最佳 %s，目前第 %d 名。", fishing.WeightText(best), rank), nil
	}
	return txf(ctx, "🏆 釣魚大賽：新的最佳成績 %s，目前第 %d 名！", fishing.WeightText(best), rank), nil
}

const cupRowCols = `e.farm_id, f.name, e.best_weight_g, e.best_at`

type cupRowDB struct {
	FarmID  int64     `db:"farm_id"`
	Name    string    `db:"name"`
	WeightG int       `db:"best_weight_g"`
	At      time.Time `db:"best_at"`
}

func cupRows(ctx context.Context, t *db.Tx, scope *int64, week string, offset, limit int) ([]CupRow, error) {
	rows, err := db.QueryStructs[cupRowDB](ctx, t, `SELECT `+cupRowCols+` FROM fishing_cup_entries e JOIN farms f ON f.id = e.farm_id
		WHERE e.week_start = $1::date AND `+cupWhere("e", scope, 2)+` ORDER BY e.best_weight_g DESC, e.best_at, e.farm_id OFFSET $3 LIMIT $4`,
		week, scope, offset, limit)
	out := make([]CupRow, len(rows))
	for i, r := range rows {
		out[i] = CupRow{offset + i + 1, r.FarmID, r.Name, r.WeightG, r.At}
	}
	return out, err
}

// ---------- 前三名的記憶體快取 ----------

// cupTopTTL 前三名快取多久；cupTopMax 超過時整個清空（每週每個伺服器一筆）。
const (
	cupTopTTL = 30 * time.Second
	cupTopMax = 4096
)

type cupTopKey struct {
	groupID int64 // 0 = 全伺服器
	week    string
}

func cupKey(scope *int64, week string) cupTopKey {
	if scope == nil {
		return cupTopKey{0, week}
	}
	return cupTopKey{*scope, week}
}

type cupTopHit struct {
	rows []CupRow
	at   time.Time
}

var (
	cupTopMu    sync.Mutex
	cupTopCache = map[cupTopKey]cupTopHit{}
)

// cupTop 這一場的前三名（快取 cupTopTTL；時鐘往回走時重查）。回傳副本，呼叫端可以修改。
func cupTop(ctx context.Context, t *db.Tx, scope *int64, week string, now time.Time) ([]CupRow, error) {
	k := cupKey(scope, week)
	cupTopMu.Lock()
	hit, ok := cupTopCache[k]
	cupTopMu.Unlock()
	if age := now.Sub(hit.at); ok && age >= 0 && age < cupTopTTL {
		return slices.Clone(hit.rows), nil
	}
	rows, err := cupRows(ctx, t, scope, week, 0, 3)
	if err != nil {
		return nil, err
	}
	cupTopMu.Lock()
	if len(cupTopCache) >= cupTopMax {
		clear(cupTopCache)
	}
	cupTopCache[k] = cupTopHit{slices.Clone(rows), now}
	cupTopMu.Unlock()
	return rows, nil
}

func forgetCupTop(scope *int64, week string) {
	cupTopMu.Lock()
	delete(cupTopCache, cupKey(scope, week))
	cupTopMu.Unlock()
}

func clearCupTop() {
	cupTopMu.Lock()
	clear(cupTopCache)
	cupTopMu.Unlock()
}

// cupStatus 釣魚中心的大賽狀態；關閉或沒有指定魚時 nil。比賽期間才查成績（2 條查詢）。
func (f *FishingService) cupStatus(ctx context.Context, t *db.Tx, farm *models.Farm, now time.Time) (*CupStatus, error) {
	cfg := fishcup.Current()
	if !cfg.Enabled {
		return nil, nil
	}
	start := fishcup.NextStart(now)
	fish, ok, err := cupFish(ctx, t, start)
	if err != nil || !ok {
		return nil, err
	}
	st := &CupStatus{Running: fishcup.Running(now), Fish: fish, StartsAt: start, EndsAt: start.Add(fishcup.Duration),
		Spot: fishcup.WeekSpot(start), Multiplier: fishcup.SpotMultiplier(fishcup.WeekSpot(start)), Global: fishcup.Global(start)}
	if !st.Running {
		return st, nil
	}
	scope, ok, err := f.cupContext(ctx, t, farm, start)
	if err != nil || !ok {
		return st, err
	}
	st.HasGroup = true
	week := fishcup.WeekKey(start)
	if st.Top, err = cupTop(ctx, t, scope, week, now); err != nil {
		return nil, err
	}
	var rank, total int
	var weight *int
	var at *time.Time
	if err := t.QueryRow(ctx, `SELECT count(*)::int, max(m.best_weight_g), max(m.best_at), 1 + count(*) FILTER (WHERE m.best_weight_g IS NOT NULL
			AND e.farm_id <> $3 AND (e.best_weight_g > m.best_weight_g OR (e.best_weight_g = m.best_weight_g AND (e.best_at, e.farm_id) < (m.best_at, $3::bigint))))::int
		FROM fishing_cup_entries e
		LEFT JOIN fishing_cup_entries m ON m.week_start = e.week_start AND `+cupWhere("m", scope, 2)+` AND m.farm_id = $3
		WHERE e.week_start = $1::date AND `+cupWhere("e", scope, 2), week, scope, farm.ID).Scan(&total, &weight, &at, &rank); err != nil {
		return nil, err
	}
	st.Participants = total
	if at != nil && weight != nil {
		st.Mine = &CupRow{Rank: rank, FarmID: farm.ID, Name: farm.Name, WeightG: *weight, At: *at}
	}
	return st, nil
}

// cupContext 這座農場看 week 這一場時的成績範圍（見 cupScope）；全伺服器一起比時不用查農場在哪個伺服器。
func (f *FishingService) cupContext(ctx context.Context, t *db.Tx, farm *models.Farm, week time.Time) (*int64, bool, error) {
	if fishcup.Global(week) {
		return nil, true, nil
	}
	groupID, err := f.contextGroup(ctx, t, farm)
	if err != nil {
		return nil, false, err
	}
	scope, ok := cupScope(week, groupID)
	return scope, ok, nil
}

// FishingCupBoard 完整排名（分頁，每頁 fishcup.PageSize 人）。比賽期間看這一場，平常看最近結束的一場。
func (f *FishingService) FishingCupBoard(ctx context.Context, playerID int64, page int) (CupBoard, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (CupBoard, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return CupBoard{}, err
		}
		start := fishcup.LastFinished(now)
		if fishcup.Running(now) {
			start = fishcup.WeekStart(now)
		}
		fish, _, err := cupFish(ctx, t, start)
		if err != nil {
			return CupBoard{}, err
		}
		b := CupBoard{CupStatus: CupStatus{Running: fishcup.Running(now), Fish: fish, StartsAt: start, EndsAt: start.Add(fishcup.Duration),
			Spot: fishcup.WeekSpot(start), Multiplier: fishcup.SpotMultiplier(fishcup.WeekSpot(start)), Global: fishcup.Global(start)}, Page: 1, Pages: 1}
		scope, ok, err := f.cupContext(ctx, t, farm, start)
		if err != nil || !ok {
			return b, err
		}
		b.HasGroup = true
		week := fishcup.WeekKey(start)
		if b.Participants, _, err = db.QueryValue[int](ctx, t, `SELECT count(*)::int FROM fishing_cup_entries e
			WHERE e.week_start = $1::date AND `+cupWhere("e", scope, 2), week, scope); err != nil {
			return CupBoard{}, err
		}
		b.Pages = max(1, (b.Participants+fishcup.PageSize-1)/fishcup.PageSize)
		b.Page = min(max(page, 1), b.Pages)
		b.Rows, err = cupRows(ctx, t, scope, week, (b.Page-1)*fishcup.PageSize, fishcup.PageSize)
		for _, r := range b.Rows {
			if r.FarmID == farm.ID {
				b.Mine = &r
			}
		}
		if err != nil || b.Mine != nil || b.Pages == 1 {
			return b, err
		}
		// 自己不在這一頁：另外查名次，每一頁都看得到自己的成績
		mine := CupRow{FarmID: farm.ID, Name: farm.Name}
		err = t.QueryRow(ctx, `SELECT x.place, x.best_weight_g, x.best_at FROM (SELECT farm_id, best_weight_g, best_at,
				row_number() OVER (ORDER BY best_weight_g DESC, best_at, farm_id)::int AS place
			FROM fishing_cup_entries e WHERE e.week_start = $1::date AND `+cupWhere("e", scope, 2)+`) x WHERE x.farm_id = $3`,
			week, scope, farm.ID).Scan(&mine.Rank, &mine.WeightG, &mine.At)
		if errors.Is(err, pgx.ErrNoRows) { // 沒有參加
			return b, nil
		}
		b.Mine = &mine
		return b, err
	})
}

// ---------- 週一背景結算 ----------

type cupDue struct {
	GroupID   *int64    `db:"group_id"` // nil = 全伺服器
	WeekStart time.Time `db:"week_start"`
}

// CupResult fishing_cups.results 的一列。
type CupResult struct {
	Rank    int            `json:"rank"`
	FarmID  int64          `json:"farm_id"`
	Name    string         `json:"name"`
	WeightG int            `json:"weight_g"`
	Prize   int            `json:"prize"`
	Tickets map[string]int `json:"tickets,omitempty"` // 🎫 出航券：代碼 → 張數（2026-12-27）
}

// SettleFishingCups 結算已經結束、還沒結算的釣魚大賽，並刪除 KeepWeeks 週以前的成績；回傳結算的場數。
func (s *GameService) SettleFishingCups(ctx context.Context) (int, error) {
	now := s.now()
	cfg := fishcup.Current()
	last := fishcup.WeekKey(fishcup.LastFinished(now))
	due, err := inTx(ctx, s, func(t *db.Tx) ([]cupDue, error) {
		return db.QueryStructs[cupDue](ctx, t, `SELECT DISTINCT e.group_id, e.week_start FROM fishing_cup_entries e
			WHERE e.week_start <= $1::date AND NOT EXISTS (SELECT 1 FROM fishing_cups c WHERE c.group_id IS NOT DISTINCT FROM e.group_id AND c.week_start = e.week_start)
			ORDER BY e.week_start, e.group_id LIMIT $2`, last, cfg.MaxGroups)
	})
	if err != nil {
		return 0, err
	}
	settled := 0
	for _, d := range due {
		week := d.WeekStart.UTC().Format("2006-01-02") // DATE 讀回是 UTC 00:00
		done, err := inTx(ctx, s, func(t *db.Tx) (bool, error) { return s.settleCup(ctx, t, cfg, d.GroupID, week, now) })
		if err != nil {
			return settled, err
		}
		if done {
			settled++
		}
	}
	cutoff := fishcup.WeekStart(now).AddDate(0, 0, -7*fishcup.KeepWeeks)
	_, err = inTx(ctx, s, func(t *db.Tx) (bool, error) {
		_, err := t.Exec(ctx, "DELETE FROM fishing_cup_entries WHERE week_start < $1::date", fishcup.WeekKey(cutoff))
		return true, err
	})
	return settled, err
}

func (s *GameService) settleCup(ctx context.Context, t *db.Tx, cfg *fishcup.Config, groupID *int64, week string, now time.Time) (bool, error) {
	start, err := time.ParseInLocation("2006-01-02", week, clock.TaipeiTZ)
	if err != nil {
		return false, err
	}
	fish, _, err := cupFish(ctx, t, start)
	if err != nil {
		return false, err
	}
	cupID, inserted, err := db.QueryValue[int64](ctx, t, `INSERT INTO fishing_cups (group_id, week_start, fish_code, participants, results, settled_at)
		VALUES ($1, $2::date, $3, 0, '[]', $4) ON CONFLICT ON CONSTRAINT uq_fishing_cups_group_week DO NOTHING RETURNING id`,
		groupID, week, fish.Code, now)
	if err != nil || !inserted { // 沒有寫入 = 已經結算過（另一個程序或上一輪）
		return false, err
	}
	rows, err := cupRows(ctx, t, groupID, week, 0, 100_000)
	if err != nil {
		return false, err
	}
	// 依農場 ID 順序鎖定所有參加者（和其他操作一樣先鎖農場，避免死結）
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.FarmID
	}
	slices.Sort(ids)
	locked := map[int64]*models.Farm{}
	for _, id := range ids {
		f, err := farms.GetByID(ctx, t, id, true)
		if err != nil {
			return false, err
		}
		if f != nil {
			locked[id] = f
		}
	}
	results := make([]CupResult, 0, len(rows))
	mult := fishcup.SpotMultiplier(fishcup.WeekSpot(start)) // 海岸週 2 倍、外海週 4 倍
	for _, r := range rows {
		f := locked[r.FarmID]
		group := groupID // 交易紀錄算在哪個伺服器：全伺服器一起比時算在自己的主群組
		if group == nil && f != nil {
			group = f.HomeGroupID
		}
		prize := cfg.Prize(r.Rank, len(rows)) * mult
		join := cfg.ParticipationGold * mult
		tickets := cfg.Tickets(r.Rank, len(rows)) // 🎫 出航券（2026-12-27 使用者要求）：不乘釣點倍數
		res := CupResult{Rank: r.Rank, FarmID: r.FarmID, Name: r.Name, WeightG: r.WeightG, Prize: prize}
		for _, x := range tickets {
			if res.Tickets == nil {
				res.Tickets = map[string]int{}
			}
			res.Tickets[x.Code] = x.Qty
		}
		results = append(results, res)
		if f == nil {
			continue
		}
		gold := prize + join
		if gold > 0 {
			f.Gold += gold
			if err := s.saveFarm(ctx, t, f, db.C("gold", f.Gold)); err != nil {
				return false, err
			}
			desc := fmt.Sprintf("週末釣魚大賽參加獎：金幣 +%d", join)
			if prize > 0 {
				desc = fmt.Sprintf("週末釣魚大賽第 %d 名（%s %s）：金幣 +%d（含參加獎 %d）", r.Rank, fish.Name,
					fishing.WeightText(r.WeightG), gold, join)
			}
			rc := rec{SetContext: true, ContextGroupID: group, GoldDelta: gold}
			if err := s.record(ctx, t, f, rules.EvCompetitionReward, truncRunes(desc, 200), rc); err != nil {
				return false, err
			}
		}
		for _, x := range tickets { // 直接放進素材背包（不檢查空間，和拍賣的道具包相同）
			if err := inventory.Add(ctx, t, f.ID, x.Code, x.Qty, "normal", "none"); err != nil {
				return false, err
			}
			rc := rec{SetContext: true, ContextGroupID: group, ItemCode: x.Code, Quantity: x.Qty}
			if err := s.record(ctx, t, f, rules.EvCompetitionReward,
				fmt.Sprintf("週末釣魚大賽第 %d 名：%s ×%d", r.Rank, boat.ItemLabel(x.Code), x.Qty), rc); err != nil {
				return false, err
			}
		}
		for range cfg.Fragments {
			if _, err := s.addPiece(ctx, t, f, treasure.RandomPiece(s.TreasureRng()), now); err != nil {
				return false, err
			}
		}
		if r.Rank == 1 && len(rows) >= cfg.MinParticipants {
			if _, err := grantCosmetic(ctx, t, f.ID, cosmetics.KindBadge, fishcup.BadgeCode, "fishcup", now); err != nil {
				return false, err
			}
		}
	}
	raw, err := json.Marshal(results)
	if err != nil {
		return false, err
	}
	_, err = t.Exec(ctx, "UPDATE fishing_cups SET participants = $2, results = $3::json WHERE id = $1", cupID, len(rows), string(raw))
	return true, err
}

// cupNews 日報：面板顯示的是「昨天」的日報，所以 day 是週四時預告（週五看到）；day 是週日時公布這週的前三名
// （週一看到，比賽在週一 00:00 結束，成績已經不會再變）。
// 日報依群組與日期快取，一律用中文產生（英文介面由逐詞補翻譯處理）。
func cupNews(ctx context.Context, t *db.Tx, groupID int64, day time.Time) ([]string, error) {
	cfg := fishcup.Current()
	if !cfg.Enabled {
		return nil, nil
	}
	switch day.In(clock.TaipeiTZ).Weekday() {
	case time.Thursday:
		fish, ok, err := cupFish(ctx, t, fishcup.NextStart(day))
		if err != nil || !ok {
			return nil, err
		}
		week := fishcup.NextStart(day)
		spot, global := fishcup.WeekSpot(week), fishcup.Global(week)
		line := fmt.Sprintf("🎣 明天起（週六、週日）是釣魚大賽！指定魚種：%s %s，手動釣到最重的一條就是冠軍。", fish.Emoji, fish.Name)
		switch {
		case global && spot != fishing.SpotCreek:
			line = fmt.Sprintf("🎣 明天起（週六、週日）是全伺服器%s週釣魚大賽，獎金 %d 倍！指定魚種：%s %s，手動釣到最重的一條就是冠軍。",
				fishing.SpotLabel(spot), fishcup.SpotMultiplier(spot), fish.Emoji, fish.Name)
		case global:
			line = fmt.Sprintf("🎣 明天起（週六、週日）是全伺服器釣魚大賽！指定魚種：%s %s，手動釣到最重的一條就是冠軍。", fish.Emoji, fish.Name)
		case spot != fishing.SpotCreek:
			line = fmt.Sprintf("🎣 明天起（週六、週日）是%s週釣魚大賽，獎金 %d 倍！指定魚種：%s %s，手動釣到最重的一條就是冠軍。",
				fishing.SpotLabel(spot), fishcup.SpotMultiplier(spot), fish.Emoji, fish.Name)
		}
		return []string{line}, nil
	case time.Sunday:
		week := fishcup.WeekStart(day)
		scope, _ := cupScope(week, &groupID)
		top, err := cupRows(ctx, t, scope, fishcup.WeekKey(week), 0, 3)
		if err != nil || len(top) == 0 {
			return nil, err
		}
		fish, _, err := cupFish(ctx, t, week)
		if err != nil {
			return nil, err
		}
		title := "週末釣魚大賽"
		if scope == nil {
			title = "全伺服器釣魚大賽"
		}
		line := fmt.Sprintf("🏆 %s（%s）冠軍：**%s**，%s！", title, fish.Name, newsrules.SafeName(top[0].Name), fishing.WeightText(top[0].WeightG))
		if len(top) > 1 {
			line += fmt.Sprintf(" 亞軍 %s（%s）", newsrules.SafeName(top[1].Name), fishing.WeightText(top[1].WeightG))
		}
		if len(top) > 2 {
			line += fmt.Sprintf("、季軍 %s（%s）", newsrules.SafeName(top[2].Name), fishing.WeightText(top[2].WeightG))
		}
		return []string{line}, nil
	}
	return nil, nil
}
