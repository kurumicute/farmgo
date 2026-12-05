package services

// 參觀農場＋按讚（Go 版新增，2026-12-04，Migration 0052；規則見 game/visit）。
//   - 只能參觀目前群組（伺服器）的成員；被參觀的人可以關閉參觀（farm_popularity.hidden）。
//   - 按讚只鎖自己的農場：重複按讚由唯一鍵 (from_farm_id, like_day, to_farm_id) 擋下，
//     對方的人氣用 farm_popularity 原子性 +1，不鎖對方的農場（熱門農場被很多人按讚也不會搶鎖、不會互鎖）。
//   - 「你不在的時候」摘要順便讀出並歸零還沒看到的讚數（只有離開 ≥ 30 分鐘才多這一條 SQL）。
//   - 每週一頒發上週各伺服器的人氣王名牌，並刪除 visit.KeepDays 天以前的按讚明細。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/visit"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/groups"
	"farmgm/internal/repositories/players"
)

// VisitEntry 參觀清單的一位成員。
type VisitEntry struct {
	FarmID     int64   `db:"farm_id"`
	PlayerID   int64   `db:"player_id"`
	FarmName   string  `db:"farm_name"`
	PlayerName string  `db:"player_name"`
	Level      int     `db:"level"`
	Popularity int     `db:"popularity"`
	Badge      string  `db:"-"`
	BadgeCode  *string `db:"badge"`
}

// VisitList 參觀清單（人氣高的在前；Page 從 1 起算）。
type VisitList struct {
	Entries      []VisitEntry
	Page, Pages  int
	Total        int
	Query        string
	Hidden       bool // 自己是不是關閉了參觀
	MyPopularity int
	LikesLeft    int // 今天還能按幾次讚（沒有達到門檻時 0）
	CanLike      string
}

// VisitView 參觀一座農場。
type VisitView struct {
	Status     FarmStatus // 完整農田圖用（擺設、主題、寵物都有）
	Badge      string     // 名牌 emoji
	Popularity int
	LikedKind  string // 今天已經按過的反應（"" = 還沒按）
	LikesLeft  int
	CanLike    string // 不能按讚的原因（"" = 可以；見 visit.Config.CanLike，另有 "self"）
	LikeGold   int
}

type popRow struct {
	Total  int  `db:"total"`
	Hidden bool `db:"hidden"`
}

func popularity(ctx context.Context, t *db.Tx, farmID int64) (popRow, error) {
	r, err := db.QueryStruct[popRow](ctx, t, "SELECT total, hidden FROM farm_popularity WHERE farm_id = $1", farmID)
	if err != nil || r == nil {
		return popRow{}, err
	}
	return *r, nil
}

func likesToday(ctx context.Context, t *db.Tx, farmID int64, day string) (int, error) {
	n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM farm_likes WHERE from_farm_id = $1 AND like_day = $2::date", farmID, day)
	return n, err
}

// likeState 自己今天還能按幾次與不能按的原因。
func likeState(ctx context.Context, t *db.Tx, cfg *visit.Config, farm *models.Farm, now time.Time) (int, string, error) {
	if why := cfg.CanLike(farm.Level, farm.CreatedAt, now); why != "" {
		return 0, why, nil
	}
	used, err := likesToday(ctx, t, farm.ID, visit.Day(now))
	return max(0, cfg.LikesPerDay-used), "", err
}

// likePattern 搜尋名字用的 ILIKE 樣式（跳脫 % _ \；最多 32 字）。
func likePattern(q string) string {
	q = strings.TrimSpace(truncRunes(q, 32))
	if q == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
}

// VisitList 目前群組中開放參觀的其他成員（分頁、可以搜尋農場名稱或玩家名稱）。
func (s *GameService) VisitList(ctx context.Context, groupID, playerID int64, page int, query string) (VisitList, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (VisitList, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return VisitList{}, err
		}
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return VisitList{}, err
		}
		cfg := visit.Current()
		v := VisitList{Query: strings.TrimSpace(truncRunes(query, 32)), Page: 1, Pages: 1}
		mine, err := popularity(ctx, t, farm.ID)
		if err != nil {
			return VisitList{}, err
		}
		v.Hidden, v.MyPopularity = mine.Hidden, mine.Total
		if v.LikesLeft, v.CanLike, err = likeState(ctx, t, cfg, farm, now); err != nil {
			return VisitList{}, err
		}
		pattern := likePattern(query)
		const from = ` FROM group_members gm JOIN farms f ON f.player_id = gm.player_id JOIN players p ON p.id = f.player_id
			LEFT JOIN farm_popularity pop ON pop.farm_id = f.id
			WHERE gm.group_id = $1 AND f.player_id <> $2 AND NOT COALESCE(pop.hidden, false)
				AND ($3 = '' OR f.name ILIKE $3 OR p.display_name ILIKE $3)`
		if v.Total, _, err = db.QueryValue[int](ctx, t, "SELECT count(*)::int"+from, groupID, playerID, pattern); err != nil {
			return VisitList{}, err
		}
		v.Pages = max(1, (v.Total+visit.PageSize-1)/visit.PageSize)
		v.Page = min(max(page, 1), v.Pages)
		v.Entries, err = db.QueryStructs[VisitEntry](ctx, t, `SELECT f.id AS farm_id, f.player_id, f.name AS farm_name,
			p.display_name AS player_name, f.level, COALESCE(pop.total, 0) AS popularity, f.badge`+from+`
			ORDER BY popularity DESC, f.level DESC, f.id OFFSET $4 LIMIT $5`,
			groupID, playerID, pattern, (v.Page-1)*visit.PageSize, visit.PageSize)
		for i := range v.Entries {
			if b := v.Entries[i].BadgeCode; b != nil {
				v.Entries[i].Badge = cosmetics.BadgeEmoji(*b)
			}
		}
		return v, err
	})
}

// VisitRandom 從最近 visit.ActiveDays 天有打開面板、開放參觀的其他成員裡隨機挑一座農場；沒有人時回傳錯誤。
func (s *GameService) VisitRandom(ctx context.Context, groupID, playerID int64) (int64, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (int64, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return 0, err
		}
		id, ok, err := db.QueryValue[int64](ctx, t, `SELECT f.id FROM group_members gm JOIN farms f ON f.player_id = gm.player_id
			JOIN farm_feedback fb ON fb.farm_id = f.id LEFT JOIN farm_popularity pop ON pop.farm_id = f.id
			WHERE gm.group_id = $1 AND f.player_id <> $2 AND fb.last_seen_at >= $3 AND NOT COALESCE(pop.hidden, false)
			ORDER BY random() LIMIT 1`, groupID, playerID, now.AddDate(0, 0, -visit.ActiveDays))
		if err == nil && !ok {
			return 0, gameerr.NotFoundf("這個伺服器最近沒有其他人可以參觀。")
		}
		return id, err
	})
}

// VisitFarmOf 從偷菜頁、送禮互助頁直接參觀某位玩家：回傳他的農場 ID（同伺服器、開放參觀等檢查在 VisitFarm）。
func (s *GameService) VisitFarmOf(ctx context.Context, groupID, playerID, targetPlayerID int64) (int64, error) {
	return inTx(ctx, s, func(t *db.Tx) (int64, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return 0, err
		}
		farm, err := s.farmOf(ctx, t, targetPlayerID)
		if err != nil {
			return 0, err
		}
		return farm.ID, nil
	})
}

// visitTarget 檢查目標農場：同群組成員、不是自己、開放參觀。
func visitTarget(ctx context.Context, t *db.Tx, groupID, playerID, farmID int64) (*models.Farm, popRow, error) {
	if err := requireMember(ctx, t, groupID, playerID); err != nil {
		return nil, popRow{}, err
	}
	target, err := farms.GetByID(ctx, t, farmID, false)
	if err != nil {
		return nil, popRow{}, err
	}
	if target == nil {
		return nil, popRow{}, gameerr.NotFoundf("找不到這座農場。")
	}
	member, err := groups.IsMember(ctx, t, groupID, target.PlayerID)
	if err != nil {
		return nil, popRow{}, err
	}
	if !member { // 不透露其他伺服器的任何資訊
		return nil, popRow{}, gameerr.NotFoundf("找不到這座農場。")
	}
	pop, err := popularity(ctx, t, target.ID)
	if err != nil {
		return nil, popRow{}, err
	}
	if pop.Hidden && target.PlayerID != playerID {
		return nil, popRow{}, gameerr.Validationf("這座農場目前不開放參觀。")
	}
	return target, pop, nil
}

// VisitFarm 參觀同群組成員的農場（完整農田圖、名牌、稱號、人氣）。
func (s *GameService) VisitFarm(ctx context.Context, groupID, playerID, farmID int64) (VisitView, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (VisitView, error) {
		target, pop, err := visitTarget(ctx, t, groupID, playerID, farmID)
		if err != nil {
			return VisitView{}, err
		}
		owner, err := players.Get(ctx, t, target.PlayerID, false)
		if err != nil {
			return VisitView{}, err
		}
		v := VisitView{Popularity: pop.Total, LikeGold: visit.Current().LikeGold}
		if v.Status, err = s.status(ctx, t, target, owner.DisplayName); err != nil {
			return VisitView{}, err
		}
		if target.Badge != nil {
			v.Badge = cosmetics.BadgeEmoji(*target.Badge)
		}
		me, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return VisitView{}, err
		}
		if me.ID == target.ID {
			v.CanLike = "self"
			return v, nil
		}
		if v.LikedKind, _, err = db.QueryValue[string](ctx, t, `SELECT kind FROM farm_likes
			WHERE from_farm_id = $1 AND like_day = $2::date AND to_farm_id = $3`, me.ID, visit.Day(now), target.ID); err != nil {
			return VisitView{}, err
		}
		v.LikesLeft, v.CanLike, err = likeState(ctx, t, visit.Current(), me, now)
		return v, err
	})
}

// LikeNotAllowed 不能按讚的原因說明。
func LikeNotAllowed(ctx context.Context, why string) string {
	cfg := visit.Current()
	switch why {
	case "disabled":
		return txt(ctx, "按讚功能目前關閉中。")
	case "level":
		return txf(ctx, "農場 Lv.%d 以上才能按讚。", cfg.MinLevel)
	case "days":
		return txf(ctx, "農場建立滿 %d 天才能按讚。", cfg.MinDays)
	case "self":
		return txt(ctx, "不能幫自己按讚。")
	}
	return ""
}

// popColumn 反應對應的「還沒看到」欄位（欄位名稱只來自這個表，不來自玩家輸入）。
var popColumn = map[string]string{"like": "unseen_like", "pretty": "unseen_pretty", "strong": "unseen_strong"}

// LikeFarm 對同群組成員的農場按讚（kind：like／pretty／strong）。
func (s *GameService) LikeFarm(ctx context.Context, groupID, playerID, farmID int64, kind string) (ActionResult, error) {
	if !visit.ValidKind(kind) {
		return ActionResult{}, gameerr.Validationf("不支援的反應。")
	}
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID) // 只鎖自己的農場：同一位玩家的按讚依序執行，每日上限不會被並行請求突破
		if err != nil {
			return ActionResult{}, err
		}
		cfg := visit.Current()
		if why := cfg.CanLike(farm.Level, farm.CreatedAt, now); why != "" {
			return ActionResult{}, gameerr.Validationf("%s", LikeNotAllowed(ctx, why))
		}
		target, _, err := visitTarget(ctx, t, groupID, playerID, farmID)
		if err != nil {
			return ActionResult{}, err
		}
		if target.ID == farm.ID {
			return ActionResult{}, gameerr.Validationf("%s", LikeNotAllowed(ctx, "self"))
		}
		day := visit.Day(now)
		used, err := likesToday(ctx, t, farm.ID, day)
		if err != nil {
			return ActionResult{}, err
		}
		if used >= cfg.LikesPerDay {
			return ActionResult{}, gameerr.Validationf("今天的 %d 次按讚已經用完了，明天再來。", cfg.LikesPerDay)
		}
		tag, err := t.Exec(ctx, `INSERT INTO farm_likes (from_farm_id, to_farm_id, group_id, kind, like_day, created_at)
			VALUES ($1, $2, $3, $4, $5::date, $6) ON CONFLICT ON CONSTRAINT uq_farm_likes_from_day_to DO NOTHING`,
			farm.ID, target.ID, groupID, kind, day, now)
		if err != nil {
			return ActionResult{}, err
		}
		if tag.RowsAffected() == 0 {
			return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "今天已經幫這座農場按過讚了。")
		}
		col := popColumn[kind]
		if _, err := t.Exec(ctx, `INSERT INTO farm_popularity (farm_id, total, `+col+`, updated_at) VALUES ($1, 1, 1, $2)
			ON CONFLICT (farm_id) DO UPDATE SET total = farm_popularity.total + 1, `+col+` = farm_popularity.`+col+` + 1,
				updated_at = EXCLUDED.updated_at`, target.ID, now); err != nil {
			return ActionResult{}, err
		}
		name := visit.KindEmoji[kind] + " " + txt(ctx, visit.KindNames[kind])
		msg := txf(ctx, "%s 送給「%s」！今天還能按 %d 次。", name, target.Name, cfg.LikesPerDay-used-1)
		if cfg.LikeGold > 0 {
			farm.Gold += cfg.LikeGold
			if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return ActionResult{}, err
			}
			r := ctxGroup(groupID)
			r.GoldDelta = cfg.LikeGold
			if err := s.record(ctx, t, farm, rules.EvVisitLike,
				truncRunes(fmt.Sprintf("參觀「%s」按%s：金幣 +%d", target.Name, visit.KindNames[kind], cfg.LikeGold), 200), r); err != nil {
				return ActionResult{}, err
			}
			msg += txf(ctx, "（金幣 +%d）", cfg.LikeGold)
		}
		return result(msg, farm.Gold, cfg.LikeGold, "", 0), nil
	})
}

// SetVisitHidden 開放或關閉別人參觀自己的農場。
func (s *GameService) SetVisitHidden(ctx context.Context, playerID int64, hidden bool) (ActionResult, error) {
	now := s.now()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, `INSERT INTO farm_popularity (farm_id, hidden, updated_at) VALUES ($1, $2, $3)
			ON CONFLICT (farm_id) DO UPDATE SET hidden = EXCLUDED.hidden, updated_at = EXCLUDED.updated_at`, farm.ID, hidden, now); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🏡 已開放參觀：同一個伺服器的玩家可以看你的農場、幫你按讚。")
		if hidden {
			msg = txt(ctx, "🔒 已關閉參觀：別人看不到你的農場，也不會出現在參觀清單。")
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// visitAwayLine 「你不在的時候」：讀出並歸零還沒看到的讚數（"" = 沒有新的讚）。
func visitAwayLine(ctx context.Context, t *db.Tx, farmID int64) (string, error) {
	var like, pretty, strong int
	err := t.QueryRow(ctx, `WITH old AS (SELECT farm_id, unseen_like, unseen_pretty, unseen_strong FROM farm_popularity
			WHERE farm_id = $1 AND unseen_like + unseen_pretty + unseen_strong > 0 FOR UPDATE)
		UPDATE farm_popularity p SET unseen_like = 0, unseen_pretty = 0, unseen_strong = 0 FROM old WHERE p.farm_id = old.farm_id
		RETURNING old.unseen_like, old.unseen_pretty, old.unseen_strong`, farmID).Scan(&like, &pretty, &strong)
	if errors.Is(err, pgx.ErrNoRows) { // 沒有新的讚
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var parts []string
	for _, x := range []struct {
		kind string
		n    int
	}{{"like", like}, {"pretty", pretty}, {"strong", strong}} {
		if x.n > 0 {
			parts = append(parts, fmt.Sprintf("%s×%d", visit.KindEmoji[x.kind], x.n))
		}
	}
	return txf(ctx, "🏡 有人來參觀你的農場：%s", strings.Join(parts, " ")), nil
}

// ---------- 每週人氣王與明細清除 ----------

var (
	popularMu   sync.Mutex
	popularDone string // 這個程序已經處理過的週（週一日期）；重複處理也不會重複發名牌
)

// SettlePopularity 每週一頒發上週各伺服器的人氣王名牌、刪除舊的按讚明細（每個程序每週做一次）；回傳得到名牌的人數。
func (s *GameService) SettlePopularity(ctx context.Context) (int, error) {
	week := visit.WeekStart(s.now())
	key := week.Format("2006-01-02")
	popularMu.Lock()
	defer popularMu.Unlock()
	if popularDone == key {
		return 0, nil
	}
	n, err := s.settlePopularityWeek(ctx, week.AddDate(0, 0, -7))
	if err == nil {
		popularDone = key
	}
	return n, err
}

type popularWinner struct {
	GroupID int64 `db:"group_id"`
	FarmID  int64 `db:"to_farm_id"`
	Likers  int   `db:"likers"`
}

// settlePopularityWeek 頒發 week（週一）那一週的人氣王並清除舊明細。
func (s *GameService) settlePopularityWeek(ctx context.Context, week time.Time) (int, error) {
	now := s.now()
	cfg := visit.Current()
	return inTx(ctx, s, func(t *db.Tx) (int, error) {
		winners, err := db.QueryStructs[popularWinner](ctx, t, `SELECT DISTINCT ON (group_id) group_id, to_farm_id, likers FROM (
				SELECT group_id, to_farm_id, count(DISTINCT from_farm_id)::int AS likers, count(*) AS likes
				FROM farm_likes WHERE like_day >= $1::date AND like_day < $2::date GROUP BY group_id, to_farm_id) x
			WHERE likers >= $3 ORDER BY group_id, likers DESC, likes DESC, to_farm_id`,
			visit.Day(week), visit.Day(week.AddDate(0, 0, 7)), cfg.KingMinLikers)
		if err != nil {
			return 0, err
		}
		granted := 0
		for _, w := range winners {
			added, err := grantCosmetic(ctx, t, w.FarmID, cosmetics.KindBadge, visit.BadgeCode, "visit", now)
			if err != nil {
				return 0, err
			}
			if added {
				granted++
			}
		}
		_, err = t.Exec(ctx, "DELETE FROM farm_likes WHERE like_day < $1::date", visit.Day(now.AddDate(0, 0, -visit.KeepDays)))
		return granted, err
	})
}
