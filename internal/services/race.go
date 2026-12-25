package services

// 動物競賽（Go 版新增，2026-12-10，Migration 0055；規則見 game/race，設計見「金幣回收第三波_新玩法四項_流程圖.md」第 2 節）。
//
// 鎖的順序（避免死結）：race_meets → race_heats → farms（依 ID 由小到大）→ farm_racers → race_fund。
//   - 報名：這一期 FOR SHARE → 自己的農場 → 選手。分組時對這一期 FOR UPDATE，報名與分組不會交錯。
//   - 下注：這一組 FOR UPDATE → 自己的農場。同一組的下注排隊進行，下注當下的檢查（保底付得出來）才不會被同時下注繞過。
//   - 結算：這一組 FOR UPDATE → 拿到派彩的農場 → 參賽選手 → 保底基金。
//   - 養選手（訓練、餵食、裝備、改名）：自己的農場 → 選手。
//
// 名次、差距、劇本在公布前不會出現在任何回應裡：面板與網站只讀 race_entries 的 rank（結算時才寫），
// 劇本只有直播迴圈讀（ClaimRaceFrames），而且只播到目前時間的那一回合。

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/gameerr"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/reminder"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/inventory"
)

// raceRand 潛力、訓練增加的能力、距離、分組內的編號（math/rand/v2 的全域亂數，測試可替換）。
// 名次另外用 crypto/rand 產生的種子抽（race_heats.seed）。
var raceRand = rand.Float64

// ---------- 資料列 ----------

type racerRow struct {
	ID          int64          `db:"id"`
	FarmID      *int64         `db:"farm_id"` // nil = NPC 選手（2026-12-25）
	Kind        string         `db:"kind"`
	Name        string         `db:"name"`
	Speed       int            `db:"speed"`
	Stamina     int            `db:"stamina"`
	Burst       int            `db:"burst"`
	PotSpeed    int            `db:"pot_speed"`
	PotStamina  int            `db:"pot_stamina"`
	PotBurst    int            `db:"pot_burst"`
	Condition   int            `db:"condition"`
	ConditionAt time.Time      `db:"condition_at"`
	Style       string         `db:"style"`
	Gear        map[string]int `db:"gear"`
	Races       int            `db:"races"`
	Trophies    map[string]int `db:"trophies"`
	Tickets     int            `db:"tickets"`
	TrainDay    *time.Time     `db:"train_day"`
	TrainCount  int            `db:"train_count"`
	RetiredAt   *time.Time     `db:"retired_at"`
	CreatedAt   time.Time      `db:"created_at"`
	AutoEntries int            `db:"auto_entries"` // 接下來還要自動報名幾期
}

func (r *racerRow) stats() racing.Stats {
	return racing.Stats{Speed: r.Speed, Stamina: r.Stamina, Burst: r.Burst}
}
func (r *racerRow) pot() racing.Stats {
	return racing.Stats{Speed: r.PotSpeed, Stamina: r.PotStamina, Burst: r.PotBurst}
}

// trainedToday 今天（台灣日期）已經付費訓練幾次。
func (r *racerRow) trainedToday(now time.Time) int {
	if r.TrainDay == nil || r.TrainDay.UTC().Format("2006-01-02") != racing.TrainDay(now) { // DATE 讀回是 UTC 00:00
		return 0
	}
	return r.TrainCount
}

type meetRow struct {
	ID             int64     `db:"id"`
	StartsAt       time.Time `db:"starts_at"`
	EndsAt         time.Time `db:"ends_at"`
	EntryCloseAt   time.Time `db:"entry_close_at"`
	BetCloseAt     time.Time `db:"bet_close_at"`
	RaceAt         time.Time `db:"race_at"`
	HeatGapSeconds int       `db:"heat_gap_seconds"`
	TickSeconds    int       `db:"tick_seconds"`
	Status         string    `db:"status"`
	Distance       *string   `db:"distance"`
	Weather        *string   `db:"weather"`
	CreatedAt      time.Time `db:"created_at"`
}

const meetCols = `id, starts_at, ends_at, entry_close_at, bet_close_at, race_at, heat_gap_seconds, tick_seconds, status,
	distance, weather, created_at`

// heatResults 公布後存進 race_heats.results 的派彩摘要。
type heatResults struct {
	Order    []int   `json:"order"` // 名次順序的編號（1 起算）
	Winners  int     `json:"winners"`
	Paid     int64   `json:"paid"`
	Burned   int64   `json:"burned"`
	ToFund   int64   `json:"to_fund"`
	FromFund int64   `json:"from_fund"`
	Total    int64   `json:"total"`
	Prizes   []int64 `json:"prizes,omitempty"` // 第 1～3 名的名次獎金（2026-12-10）
}

func raceLocked(c *racing.Config) error {
	if !c.Enabled {
		return gameerr.Validationf("動物競賽目前暫停中。")
	}
	return nil
}

func raceLevel(c *racing.Config, level int) error {
	if level < c.MinLevel {
		return gameerr.Validationf("農場 Lv.%d 以上才開放動物競賽（目前 Lv.%d）。", c.MinLevel, level)
	}
	return nil
}

func activeRacer(ctx context.Context, t *db.Tx, farmID int64, forUpdate bool) (*racerRow, error) {
	q := "SELECT * FROM farm_racers WHERE farm_id = $1 AND retired_at IS NULL"
	if forUpdate {
		q += " FOR UPDATE"
	}
	return db.QueryStruct[racerRow](ctx, t, q, farmID)
}

func errNoRacer() error {
	return gameerr.Validationf("你還沒有選手，先到競賽場買一隻。")
}

func kindName(ctx context.Context, kind string) string {
	k := racing.Kinds[kind]
	return k.Emoji + " " + txf(ctx, k.Name)
}

func racerLabel(ctx context.Context, r *racerRow) string {
	return racing.Kinds[r.Kind].Emoji + " " + r.Name
}

// ---------- 面板狀態 ----------

// RaceRacer 自己的選手。
type RaceRacer struct {
	ID                int64
	Kind, Name, Style string
	Stats, Pot        racing.Stats
	Condition         int
	Gear              map[string]int
	Races, Tickets    int
	TrainToday        int
	Trophies          [3]int
	NextFee           int // 下一次付費訓練的費用（能力合計 × 今天的次數）
	AutoEntries       int // 接下來還會自動報名幾期（2026-12-25；0 = 沒有開）
}

// RaceLane 一組裡的一隻選手。Rank 只有在這一組公布後才不是 0。
type RaceLane struct {
	Lane          int
	RacerID       int64
	FarmID        int64
	Name, Owner   string
	Kind, Style   string
	WinBP, Top3BP int
	BetTotal      int64
	MaxBet        int64 // 下注期間這隻還能再押多少（保底獎金的上限；不含個人上限）
	Rank          int
	Margin        string
	Prize         int64 // 名次獎金（公布後，前三名）
	Mine          bool
	NPC           bool // NPC 選手（FarmID 是 0）
}

// RaceHeat 一組。
type RaceHeat struct {
	ID                int64
	No                int
	StartAt, RevealAt time.Time
	Pool              int64
	Settled           bool
	Lanes             []RaceLane
	Winners           int
	Paid, Burned      int64
}

// RaceMeet 一期。
type RaceMeet struct {
	ID                 int64
	Status             string
	Times              racing.MeetTimes
	Distance, Weather  string
	Entrants           int
	Heats              []RaceHeat
	MyEntry            bool
	MyFee              int
	MyBetTotal         int64
	MyBets             []RaceBet
	LiveHeat, NextHeat *RaceHeat // 直播中的一組、下一組（只用時間判斷，不讀劇本）
}

// RaceBet 自己的一筆下注。Payout 在這一組公布前是 nil。
type RaceBet struct {
	HeatNo, Lane int
	Name         string
	Amount       int64
	Payout       *int64
	Rank         int
}

// RaceStatus 競賽場。
type RaceStatus struct {
	Enabled           bool
	MinLevel, Level   int
	Gold              int
	Racer             *RaceRacer
	Retired           int // 名人堂（已退休）的隻數
	NextPrice         int
	NextPotentialPlus int
	Meet              *RaceMeet  // 進行中的一期（報名、下注、直播）
	Last              *RaceMeet  // 最近結束的一期（公布的名次）
	NextStart         *time.Time // 沒有進行中的一期時，管理員已經排好的下一期開放報名的時間（2026-12-10）
	Fund              int64
	InviteURL         string
	FeedItems         []RaceFeedItem
}

// RaceFeedItem 背包裡可以餵的作物（一般品質）。
type RaceFeedItem struct {
	Code, Name string
	Qty        int
}

// RaceStatus 競賽場的狀態（只讀，不鎖）。
func (s *GameService) RaceStatus(ctx context.Context, playerID int64) (*RaceStatus, error) {
	c := racing.Current()
	return inTx(ctx, s, func(t *db.Tx) (*RaceStatus, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		now := s.now()
		st := &RaceStatus{Enabled: c.Enabled, MinLevel: c.MinLevel, Level: farm.Level, Gold: farm.Gold,
			NextPrice: c.RacerPrice, InviteURL: c.OfficialInviteURL}
		r, err := activeRacer(ctx, t, farm.ID, false)
		if err != nil {
			return nil, err
		}
		if r != nil {
			cnt := r.trainedToday(now)
			st.Racer = &RaceRacer{ID: r.ID, Kind: r.Kind, Name: r.Name, Style: r.Style, Stats: r.stats(), Pot: r.pot(),
				Condition: c.ConditionNow(r.Condition, r.ConditionAt, now), Gear: r.Gear, Races: r.Races, Tickets: r.Tickets,
				TrainToday: cnt, NextFee: c.TrainFee(r.stats().Total(), cnt+1), AutoEntries: r.AutoEntries}
			for i := range 3 {
				st.Racer.Trophies[i] = r.Trophies[fmt.Sprint(i+1)]
			}
		}
		if st.Retired, _, err = db.QueryValue[int](ctx, t,
			"SELECT count(*)::int FROM farm_racers WHERE farm_id = $1 AND retired_at IS NOT NULL", farm.ID); err != nil {
			return nil, err
		}
		st.NextPotentialPlus = c.LegacyBonus(st.Retired)
		if st.Fund, _, err = db.QueryValue[int64](ctx, t, "SELECT balance FROM race_fund WHERE id = 1"); err != nil {
			return nil, err
		}
		cur, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+
			" FROM race_meets WHERE status IN ('entry', 'betting', 'racing') AND starts_at <= $1 ORDER BY starts_at DESC LIMIT 1", now)
		if err != nil {
			return nil, err
		}
		if cur != nil {
			if st.Meet, err = s.loadRaceMeet(ctx, t, c, cur, farm.ID, now); err != nil {
				return nil, err
			}
		} else if next, ok, err := db.QueryValue[time.Time](ctx, t, `SELECT starts_at FROM race_meets
			WHERE status = 'entry' AND starts_at > $1 ORDER BY starts_at LIMIT 1`, now); err != nil {
			return nil, err
		} else if ok {
			st.NextStart = &next
		}
		last, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+
			" FROM race_meets WHERE status IN ('finished', 'canceled') ORDER BY starts_at DESC LIMIT 1")
		if err != nil {
			return nil, err
		}
		if last != nil && now.Sub(last.EndsAt) < 7*24*time.Hour {
			if st.Last, err = s.loadRaceMeet(ctx, t, c, last, farm.ID, now); err != nil {
				return nil, err
			}
		}
		if st.Racer != nil {
			if st.FeedItems, err = db.QueryStructs[RaceFeedItem](ctx, t, `SELECT i.item_code AS code, ct.name, i.quantity AS qty
				FROM inventory_items i JOIN crop_types ct ON ct.code = i.item_code
				WHERE i.farm_id = $1 AND i.quality = 'normal' AND i.mutation = 'none' AND i.quantity > 0
				ORDER BY i.quantity DESC, i.item_code LIMIT 25`, farm.ID); err != nil {
				return nil, err
			}
		}
		return st, nil
	})
}

type laneRow struct {
	HeatID   *int64  `db:"heat_id"`
	Lane     *int    `db:"lane"`
	RacerID  int64   `db:"racer_id"`
	FarmID   int64   `db:"farm_id"`
	Fee      int     `db:"fee"`
	Name     string  `db:"name"`
	Owner    string  `db:"owner"`
	Kind     string  `db:"kind"`
	Style    string  `db:"style"`
	WinBP    *int    `db:"win_bp"`
	Top3BP   *int    `db:"top3_bp"`
	BetTotal int64   `db:"bet_total"`
	Rank     *int    `db:"rank"`
	Margin   *string `db:"margin"`
}

type heatBrief struct {
	ID        int64        `db:"id"`
	HeatNo    int          `db:"heat_no"`
	StartAt   time.Time    `db:"start_at"`
	RevealAt  time.Time    `db:"reveal_at"`
	FundQuota int64        `db:"fund_quota"`
	PoolTotal int64        `db:"pool_total"`
	Results   *heatResults `db:"results"`
	SettledAt *time.Time   `db:"settled_at"`
}

func (s *GameService) loadRaceMeet(ctx context.Context, t *db.Tx, c *racing.Config, m *meetRow, farmID int64,
	now time.Time) (*RaceMeet, error) {
	out := &RaceMeet{ID: m.ID, Status: m.Status, Times: racing.MeetTimes{Start: m.StartsAt, EntryClose: m.EntryCloseAt,
		BetClose: m.BetCloseAt, RaceAt: m.RaceAt, End: m.EndsAt, HeatGap: time.Duration(m.HeatGapSeconds) * time.Second,
		Tick: time.Duration(m.TickSeconds) * time.Second}}
	if m.Distance != nil {
		out.Distance = *m.Distance
	}
	if m.Weather != nil {
		out.Weather = *m.Weather
	}
	heats, err := db.QueryStructs[heatBrief](ctx, t, `SELECT id, heat_no, start_at, reveal_at, fund_quota, pool_total,
		CASE WHEN settled_at IS NOT NULL THEN results END AS results, settled_at
		FROM race_heats WHERE meet_id = $1 ORDER BY heat_no`, m.ID)
	if err != nil {
		return nil, err
	}
	// 名次只在這一組結算後才讀出來（結算前 rank 也還沒寫入，這裡再擋一次）
	lanes, err := db.QueryStructs[laneRow](ctx, t, `SELECT e.heat_id, e.lane, e.racer_id, COALESCE(e.farm_id, 0) AS farm_id, e.fee,
		r.name, COALESCE(f.name, 'NPC') AS owner, r.kind, COALESCE(e.snapshot->>'style', r.style) AS style, e.win_bp, e.top3_bp, e.bet_total,
		CASE WHEN h.settled_at IS NOT NULL THEN e.rank END AS rank, CASE WHEN h.settled_at IS NOT NULL THEN e.margin END AS margin
		FROM race_entries e JOIN farm_racers r ON r.id = e.racer_id LEFT JOIN farms f ON f.id = e.farm_id
		LEFT JOIN race_heats h ON h.id = e.heat_id
		WHERE e.meet_id = $1 ORDER BY e.heat_id NULLS LAST, e.lane, e.racer_id`, m.ID)
	if err != nil {
		return nil, err
	}
	out.Entrants = len(lanes)
	byHeat := map[int64]int{}
	for _, h := range heats {
		rh := RaceHeat{ID: h.ID, No: h.HeatNo, StartAt: h.StartAt, RevealAt: h.RevealAt, Pool: h.PoolTotal, Settled: h.SettledAt != nil}
		if h.Results != nil {
			rh.Winners, rh.Paid, rh.Burned = h.Results.Winners, h.Results.Paid, h.Results.Burned
		}
		byHeat[h.ID] = len(out.Heats)
		out.Heats = append(out.Heats, rh)
	}
	for _, l := range lanes {
		if l.FarmID == farmID {
			out.MyEntry, out.MyFee = true, l.Fee
		}
		if l.HeatID == nil {
			continue
		}
		i, ok := byHeat[*l.HeatID]
		if !ok {
			continue
		}
		rl := RaceLane{RacerID: l.RacerID, FarmID: l.FarmID, Name: l.Name, Owner: l.Owner, Kind: l.Kind, Style: l.Style,
			BetTotal: l.BetTotal, Mine: l.FarmID == farmID, NPC: l.FarmID == 0}
		if l.Lane != nil {
			rl.Lane = *l.Lane
		}
		if l.WinBP != nil {
			rl.WinBP = *l.WinBP
		}
		if l.Top3BP != nil {
			rl.Top3BP = *l.Top3BP
		}
		if l.Rank != nil {
			rl.Rank = *l.Rank
		}
		if l.Margin != nil {
			rl.Margin = *l.Margin
		}
		if r := heats[i].Results; r != nil && rl.Rank >= 1 && rl.Rank <= len(r.Prizes) {
			rl.Prize = r.Prizes[rl.Rank-1]
		}
		out.Heats[i].Lanes = append(out.Heats[i].Lanes, rl)
	}
	if m.Status == "betting" && now.Before(m.BetCloseAt) {
		for hi := range out.Heats {
			h := &out.Heats[hi]
			totals := make([]int64, len(h.Lanes))
			for j, l := range h.Lanes {
				totals[j] = l.BetTotal
			}
			for j := range h.Lanes {
				h.Lanes[j].MaxBet = c.MaxBet(totals, j, heats[hi].FundQuota, int64(c.BetMaxPerMet))
			}
		}
	}
	for i := range out.Heats {
		h := &out.Heats[i]
		switch {
		case out.LiveHeat == nil && !now.Before(h.StartAt.Add(-racing.IntroSeconds*time.Second)) && (!h.Settled || now.Before(h.RevealAt)):
			out.LiveHeat = h
		case out.NextHeat == nil && now.Before(h.StartAt.Add(-racing.IntroSeconds*time.Second)):
			out.NextHeat = h
		}
	}
	bets, err := db.QueryStructs[betView](ctx, t, `SELECT h.heat_no, e.lane, r.name, b.amount,
		CASE WHEN h.settled_at IS NOT NULL THEN b.payout END AS payout, CASE WHEN h.settled_at IS NOT NULL THEN e.rank END AS rank
		FROM race_bets b JOIN race_heats h ON h.id = b.heat_id JOIN farm_racers r ON r.id = b.racer_id
		JOIN race_entries e ON e.meet_id = b.meet_id AND e.racer_id = b.racer_id
		WHERE b.meet_id = $1 AND b.farm_id = $2 ORDER BY b.id`, m.ID, farmID)
	if err != nil {
		return nil, err
	}
	for _, b := range bets {
		rb := RaceBet{HeatNo: b.HeatNo, Name: b.Name, Amount: b.Amount, Payout: b.Payout}
		if b.Lane != nil {
			rb.Lane = *b.Lane
		}
		if b.Rank != nil {
			rb.Rank = *b.Rank
		}
		out.MyBets = append(out.MyBets, rb)
		out.MyBetTotal += b.Amount
	}
	return out, nil
}

type betView struct {
	HeatNo int    `db:"heat_no"`
	Lane   *int   `db:"lane"`
	Name   string `db:"name"`
	Amount int64  `db:"amount"`
	Payout *int64 `db:"payout"`
	Rank   *int   `db:"rank"`
}

// ---------- 養選手 ----------

// RaceBuyRacer 買一隻選手並取名字。
func (s *GameService) RaceBuyRacer(ctx context.Context, playerID int64, kind, name string) (ActionResult, error) {
	c := racing.Current()
	if err := raceLocked(c); err != nil {
		return ActionResult{}, err
	}
	if _, ok := racing.Kinds[kind]; !ok {
		return ActionResult{}, gameerr.Validationf("沒有這種選手（%s）。", kind)
	}
	name, err := racing.ValidName(name)
	if err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := raceLevel(c, farm.Level); err != nil {
			return ActionResult{}, err
		}
		if r, err := activeRacer(ctx, t, farm.ID, true); err != nil || r != nil {
			if err == nil {
				err = gameerr.Validationf("每座農場同時只能養 1 隻現役選手（%s 跑滿 %d 場會退休）。", r.Name, c.RetireRaces)
			}
			return ActionResult{}, err
		}
		if farm.Gold < c.RacerPrice {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：選手要 %d，目前只有 %d。", c.RacerPrice, farm.Gold)
		}
		retired, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM farm_racers WHERE farm_id = $1 AND retired_at IS NOT NULL", farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		bonus := c.LegacyBonus(retired)
		pot := c.RollPotential(raceRand, bonus)
		now := s.now()
		if _, err := t.Exec(ctx, `INSERT INTO farm_racers (farm_id, kind, name, pot_speed, pot_stamina, pot_burst, condition, condition_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $8, $7, $7)`, farm.ID, kind, name, pot.Speed, pot.Stamina, pot.Burst, now, c.NewCondition); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= c.RacerPrice
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvRaceBuy, truncRunes(fmt.Sprintf("買競賽選手 %s %s，金幣 -%d",
			racing.Kinds[kind].Name, name, c.RacerPrice), 200), rec{GoldDelta: -c.RacerPrice}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🏇 歡迎新選手 %s「%s」！", kindName(ctx, kind), name) +
			txf(ctx, "\n潛力：速度 %d／耐力 %d／爆發 %d", pot.Speed, pot.Stamina, pot.Burst)
		if bonus > 0 {
			msg += txf(ctx, "（名人堂傳承 +%d）", bonus)
		}
		msg += txf(ctx, "\n能力從 0 開始，到「訓練」慢慢練上去。") + GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -c.RacerPrice)
		return result(msg, farm.Gold, -c.RacerPrice, "", 0), nil
	})
}

// RaceRename 幫選手改名。
func (s *GameService) RaceRename(ctx context.Context, playerID int64, name string) (ActionResult, error) {
	c := racing.Current()
	name, err := racing.ValidName(name)
	if err != nil {
		return ActionResult{}, err
	}
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		if name == r.Name {
			return ActionResult{}, gameerr.Validationf("名字沒有改變。")
		}
		if farm.Gold < c.RenamePrice {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：改名要 %d，目前只有 %d。", c.RenamePrice, farm.Gold)
		}
		if _, err := t.Exec(ctx, "UPDATE farm_racers SET name = $2 WHERE id = $1", r.ID, name); err != nil {
			return ActionResult{}, err
		}
		if err := farm.pay(ctx, t, c.RenamePrice, rules.EvRaceBuy, fmt.Sprintf("選手改名 %s → %s，金幣 -%d", r.Name, name, c.RenamePrice)); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "✏️ 選手改名為「%s」。", name) + GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -c.RenamePrice)
		return result(msg, farm.Gold, -c.RenamePrice, "", 0), nil
	})
}

// raceShortText 報名人數不夠時會怎樣。
func raceShortText(ctx context.Context, c *racing.Config) string {
	if c.NPCFill > 0 {
		return txt(ctx, "\n人數不夠時由 NPC 選手補滿，一定會開賽。")
	}
	return txf(ctx, "\n報名不足 %d 隻時這一期取消，報名費全額退回。", c.HeatMin)
}

// RaceSetAuto 開關自動報名（2026-12-25）：開啟後接下來 AutoEntryRounds 期開放報名時自動報名、扣報名費；金幣不夠的那一期跳過。
func (s *GameService) RaceSetAuto(ctx context.Context, playerID int64, on bool) (ActionResult, error) {
	c := racing.Current()
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		n := 0
		if on {
			n = racing.AutoEntryRounds
		}
		if _, err := t.Exec(ctx, "UPDATE farm_racers SET auto_entries = $2 WHERE id = $1", r.ID, n); err != nil {
			return ActionResult{}, err
		}
		if !on {
			return result(txf(ctx, "🔁 %s 不再自動報名。", r.Name), farm.Gold, 0, "", 0), nil
		}
		return result(txf(ctx, "🔁 %s 接下來 %d 期會自動報名，每期報名費 %s 金；金幣不夠的那一期會跳過。",
			r.Name, n, numfmt.Comma(c.EntryFee)), farm.Gold, 0, "", 0), nil
	})
}

// RaceSetStyle 換跑法（免費；報名截止時鎖定）。
func (s *GameService) RaceSetStyle(ctx context.Context, playerID int64, style string) (ActionResult, error) {
	st, ok := racing.Styles[style]
	if !ok {
		return ActionResult{}, gameerr.Validationf("沒有這種跑法（%s）。", style)
	}
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		if _, err := t.Exec(ctx, "UPDATE farm_racers SET style = $2 WHERE id = $1", r.ID, style); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "%s 的跑法改成 %s %s。", r.Name, st.Emoji, txf(ctx, st.Name)), farm.Gold, 0, "", 0), nil
	})
}

// RaceTrain 訓練一項能力（useTicket = 用訓練券，不花金幣、不算今天的次數）。
func (s *GameService) RaceTrain(ctx context.Context, playerID int64, stat string, useTicket bool) (ActionResult, error) {
	c := racing.Current()
	if _, ok := racing.StatNames[stat]; !ok {
		return ActionResult{}, gameerr.Validationf("沒有這項能力（%s）。", stat)
	}
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		cur, pot := r.stats().Get(stat), r.pot().Get(stat)
		statName := txf(ctx, racing.StatNames[stat])
		if cur >= pot {
			return ActionResult{}, gameerr.Validationf("%s的%s已經練到潛力上限 %d。", r.Name, statName, pot)
		}
		now := s.now()
		count, fee := r.trainedToday(now), 0
		if useTicket {
			if r.Tickets <= 0 {
				return ActionResult{}, gameerr.Validationf("沒有訓練券（比賽跑進前三名可以得到）。")
			}
			r.Tickets--
		} else {
			fee = c.TrainFee(r.stats().Total(), count+1)
			if farm.Gold < fee {
				return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：這次訓練要 %d，目前只有 %d。", fee, farm.Gold)
			}
			count++
		}
		gain := min(c.TrainGain(raceRand), pot-cur)
		next := r.stats().With(stat, cur+gain)
		if _, err := t.Exec(ctx, `UPDATE farm_racers SET speed = $2, stamina = $3, burst = $4, tickets = $5,
			train_day = $6::date, train_count = $7 WHERE id = $1`, r.ID, next.Speed, next.Stamina, next.Burst, r.Tickets,
			racing.TrainDay(now), count); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("訓練 %s 的%s +%d（%d → %d）", r.Name, racing.StatNames[stat], gain, cur, cur+gain)
		if useTicket {
			desc += "，用訓練券"
		} else {
			desc += fmt.Sprintf("，金幣 -%d", fee)
		}
		if err := farm.pay(ctx, t, fee, rules.EvRaceTrain, desc); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🏋️ %s 的%s +%d（%d → %d／潛力 %d）", r.Name, statName, gain, cur, cur+gain, pot)
		if useTicket {
			msg += txf(ctx, "\n🎟️ 用了 1 張訓練券（剩 %d 張）", r.Tickets)
		} else {
			msg += txf(ctx, "\n下一次訓練：%s 金（今天第 %d 次）", numfmt.Comma(c.TrainFee(next.Total(), count+1)), count+1) +
				GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -fee)
		}
		return result(msg, farm.Gold, -fee, "", 0), nil
	})
}

// RaceFeed 用作物（一般品質）餵選手，提高狀態。
func (s *GameService) RaceFeed(ctx context.Context, playerID int64, itemCode string, qty int) (ActionResult, error) {
	c := racing.Current()
	if qty < 1 || qty > c.FeedMax {
		return ActionResult{}, gameerr.Validationf("一次可以餵 1～%d 個。", c.FeedMax)
	}
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		crop, err := s.crop(ctx, t, itemCode, false)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		cond := c.ConditionNow(r.Condition, r.ConditionAt, now)
		if cond >= 100 {
			return ActionResult{}, gameerr.Validationf("%s 已經吃飽了（狀態 100）。", r.Name)
		}
		use := min(qty, (100-cond+c.FeedGain-1)/c.FeedGain)
		ok, err := inventory.Remove(ctx, t, farm.ID, crop.Code, use, "normal", "none")
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.Validationf("背包裡一般品質的%s不到 %d 個。", txf(ctx, crop.Name), use)
		}
		after := min(100, cond+use*c.FeedGain)
		if _, err := t.Exec(ctx, "UPDATE farm_racers SET condition = $2, condition_at = $3 WHERE id = $1", r.ID, after, now); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm.Farm, rules.EvRaceFeed, truncRunes(fmt.Sprintf("餵選手 %s %s ×%d，狀態 %d → %d",
			r.Name, crop.Name, use, cond, after), 200), rec{ItemCode: crop.Code, Quantity: use}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🥕 餵 %s 吃了 %s ×%d，狀態 %d → %d。", r.Name, txf(ctx, crop.Name), use, cond, after)
		if use < qty {
			msg += txf(ctx, "\n已經吃飽了，剩下的 %d 個沒有用掉。", qty-use)
		}
		return result(msg, farm.Gold, 0, crop.Code, -use), nil
	})
}

// RaceBuyGear 買裝備（還有剩餘場數時不能重買）。
func (s *GameService) RaceBuyGear(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	c := racing.Current()
	g, ok := racing.Gears[code]
	if !ok {
		return ActionResult{}, gameerr.Validationf("沒有這種裝備（%s）。", code)
	}
	return s.withRacer(ctx, playerID, func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error) {
		if left := r.Gear[code]; left > 0 {
			return ActionResult{}, gameerr.Validationf("%s還可以用 %d 場，用完再買。", txf(ctx, g.Name), left)
		}
		if farm.Gold < c.GearPrice {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：裝備要 %d，目前只有 %d。", c.GearPrice, farm.Gold)
		}
		if _, err := t.Exec(ctx, `UPDATE farm_racers SET gear = (COALESCE(gear::jsonb, '{}'::jsonb) || jsonb_build_object($2::text, $3::int))::json
			WHERE id = $1`, r.ID, code, c.GearUses); err != nil {
			return ActionResult{}, err
		}
		if err := farm.pay(ctx, t, c.GearPrice, rules.EvRaceGear, fmt.Sprintf("買競賽裝備 %s（%d 場），金幣 -%d", g.Name, c.GearUses, c.GearPrice)); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "%s %s 裝上了！%s +%d%%，可以用 %d 場。", g.Emoji, txf(ctx, g.Name), txf(ctx, racing.StatNames[g.Stat]), c.GearPct, c.GearUses) +
			GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -c.GearPrice)
		return result(msg, farm.Gold, -c.GearPrice, "", 0), nil
	})
}

// farmRef 鎖定的農場與扣款的小工具。
type farmRef struct {
	*models.Farm
	s *GameService
}

func (f *farmRef) pay(ctx context.Context, t *db.Tx, gold int, ev rules.EventType, desc string) error {
	if gold > 0 {
		f.Gold -= gold
		if err := f.s.saveFarm(ctx, t, f.Farm, db.C("gold", f.Gold)); err != nil {
			return err
		}
	}
	return f.s.record(ctx, t, f.Farm, ev, truncRunes(desc, 200), rec{GoldDelta: -gold})
}

// withRacer 鎖定自己的農場與現役選手後執行 fn。
func (s *GameService) withRacer(ctx context.Context, playerID int64, fn func(t *db.Tx, farm *farmRef, r *racerRow) (ActionResult, error)) (ActionResult, error) {
	c := racing.Current()
	if err := raceLocked(c); err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := raceLevel(c, farm.Level); err != nil {
			return ActionResult{}, err
		}
		r, err := activeRacer(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if r == nil {
			return ActionResult{}, errNoRacer()
		}
		return fn(t, &farmRef{Farm: farm, s: s}, r)
	})
}

// ---------- 報名與下注 ----------

// RaceRegister 用現役選手報名這一期。
func (s *GameService) RaceRegister(ctx context.Context, playerID int64) (ActionResult, error) {
	return s.raceRegister(ctx, playerID, false)
}

// raceRegister 報名這一期。auto = 背景工作的自動報名：選手要還有自動報名的期數，成功後扣 1 期。
func (s *GameService) raceRegister(ctx context.Context, playerID int64, auto bool) (ActionResult, error) {
	c := racing.Current()
	if err := raceLocked(c); err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		now := s.now()
		m, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+
			" FROM race_meets WHERE status = 'entry' AND starts_at <= $1 ORDER BY starts_at DESC LIMIT 1 FOR SHARE", now)
		if err != nil {
			return ActionResult{}, err
		}
		if m == nil || !now.Before(m.EntryCloseAt) || now.Before(m.StartsAt) {
			return ActionResult{}, gameerr.Validationf("現在不是報名期間。")
		}
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := raceLevel(c, farm.Level); err != nil {
			return ActionResult{}, err
		}
		r, err := activeRacer(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if r == nil {
			return ActionResult{}, errNoRacer()
		}
		if auto && r.AutoEntries <= 0 {
			return ActionResult{}, gameerr.Validationf("已經關閉自動報名。")
		}
		if farm.Gold < c.EntryFee {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：報名費 %d，目前只有 %d。", c.EntryFee, farm.Gold)
		}
		tag, err := t.Exec(ctx, `INSERT INTO race_entries (meet_id, racer_id, farm_id, fee, created_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT DO NOTHING`, m.ID, r.ID, farm.ID, c.EntryFee, now)
		if err != nil {
			return ActionResult{}, err
		}
		if tag.RowsAffected() == 0 {
			return ActionResult{}, gameerr.Validationf("這一期已經報名了。")
		}
		how := "報名"
		if auto {
			how = "自動報名"
			if _, err := t.Exec(ctx, "UPDATE farm_racers SET auto_entries = auto_entries - 1 WHERE id = $1", r.ID); err != nil {
				return ActionResult{}, err
			}
		}
		ref := &farmRef{Farm: farm, s: s}
		if err := ref.pay(ctx, t, c.EntryFee, rules.EvRaceEntry, fmt.Sprintf("第 %d 期動物競賽%s（%s），金幣 -%d", m.ID, how, r.Name, c.EntryFee)); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "📝 %s 報名第 %d 期動物競賽！", racerLabel(ctx, r), m.ID) +
			txf(ctx, "\n%s 報名截止、分組，之後開放下注；能力、狀態、裝備、跑法會在截止時鎖定。", tsText(m.EntryCloseAt)) +
			raceShortText(ctx, c) + GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -c.EntryFee)
		return result(msg, farm.Gold, -c.EntryFee, "", 0), nil
	})
}

// RaceBet 押第 heatID 組第 lane 號選手跑進前三名。
func (s *GameService) RaceBet(ctx context.Context, playerID, heatID int64, lane int, amount int64) (ActionResult, error) {
	c := racing.Current()
	if err := raceLocked(c); err != nil {
		return ActionResult{}, err
	}
	if amount < int64(c.BetMin) {
		return ActionResult{}, gameerr.Validationf("最少要押 %s 金。", numfmt.Comma(c.BetMin))
	}
	if amount > int64(c.BetMaxPerMet) {
		return ActionResult{}, gameerr.Validationf("每人每期最多押 %s 金。", numfmt.Comma(c.BetMaxPerMet))
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		now := s.now()
		type heatLock struct {
			MeetID     int64     `db:"meet_id"`
			HeatNo     int       `db:"heat_no"`
			FundQuota  int64     `db:"fund_quota"`
			Status     string    `db:"status"`
			BetCloseAt time.Time `db:"bet_close_at"`
		}
		h, err := db.QueryStruct[heatLock](ctx, t, `SELECT h.meet_id, h.heat_no, h.fund_quota, m.status, m.bet_close_at
			FROM race_heats h JOIN race_meets m ON m.id = h.meet_id WHERE h.id = $1 FOR UPDATE OF h`, heatID)
		if err != nil {
			return ActionResult{}, err
		}
		if h == nil || h.Status != "betting" || !now.Before(h.BetCloseAt) {
			return ActionResult{}, gameerr.Validationf("這一組現在不能下注（下注在開跑前 %d 分鐘截止）。", c.BetCloseMinutes)
		}
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := raceLevel(c, farm.Level); err != nil {
			return ActionResult{}, err
		}
		mine, _, err := db.QueryValue[int64](ctx, t, "SELECT COALESCE(SUM(amount), 0)::bigint FROM race_bets WHERE meet_id = $1 AND farm_id = $2",
			h.MeetID, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if room := int64(c.BetMaxPerMet) - mine; amount > room {
			return ActionResult{}, gameerr.Validationf("每人每期最多押 %s 金，這一期已經押了 %s，還可以押 %s。",
				numfmt.Comma(c.BetMaxPerMet), numfmt.Comma(int(mine)), numfmt.Comma(int(max(0, room))))
		}
		type laneTotal struct {
			Lane     int    `db:"lane"`
			RacerID  int64  `db:"racer_id"`
			Name     string `db:"name"`
			Kind     string `db:"kind"`
			BetTotal int64  `db:"bet_total"`
		}
		lanes, err := db.QueryStructs[laneTotal](ctx, t, `SELECT e.lane, e.racer_id, r.name, r.kind, e.bet_total
			FROM race_entries e JOIN farm_racers r ON r.id = e.racer_id WHERE e.heat_id = $1 ORDER BY e.lane`, heatID)
		if err != nil {
			return ActionResult{}, err
		}
		idx := -1
		totals := make([]int64, len(lanes))
		for i, l := range lanes {
			totals[i] = l.BetTotal
			if l.Lane == lane {
				idx = i
			}
		}
		if idx < 0 {
			return ActionResult{}, gameerr.Validationf("這一組沒有 %d 號選手。", lane)
		}
		if most := c.MaxBet(totals, idx, h.FundQuota, amount); most < amount {
			if most < int64(c.BetMin) {
				return ActionResult{}, gameerr.Validationf("%s 被押的金額已經到上限（要保證押中的人一定拿到比本金多），請改押其他選手。", lanes[idx].Name)
			}
			return ActionResult{}, gameerr.Validationf("%s 目前最多還能押 %s 金（要保證押中的人一定拿到比本金多）。",
				lanes[idx].Name, numfmt.Comma(int(most)))
		}
		if int64(farm.Gold) < amount {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：要押 %d，目前只有 %d。", amount, farm.Gold)
		}
		l := lanes[idx]
		if _, err := t.Exec(ctx, `INSERT INTO race_bets (meet_id, heat_id, farm_id, racer_id, amount, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, h.MeetID, heatID, farm.ID, l.RacerID, amount, now); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, "UPDATE race_entries SET bet_total = bet_total + $3 WHERE meet_id = $1 AND racer_id = $2",
			h.MeetID, l.RacerID, amount); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, "UPDATE race_heats SET pool_total = pool_total + $2 WHERE id = $1", heatID, amount); err != nil {
			return ActionResult{}, err
		}
		// 提醒私訊最久 30 分鐘才檢查一次：下注後把這座農場的下一次檢查提前到開跑前 5 分鐘，才不會晚送（2026-12-10）
		if _, err := t.Exec(ctx, `UPDATE farm_reminders r SET next_check_at = LEAST(r.next_check_at,
				GREATEST(h.start_at - make_interval(secs => $3), $4::timestamptz))
			FROM race_heats h WHERE h.id = $2 AND r.farm_id = $1 AND r.enabled`, farm.ID, heatID, reminder.RaceNotice.Seconds(), now); err != nil {
			return ActionResult{}, err
		}
		ref := &farmRef{Farm: farm, s: s}
		if err := ref.pay(ctx, t, int(amount), rules.EvRaceBet, fmt.Sprintf("第 %d 期 %s 組押 %s %s 進前三，金幣 -%d",
			h.MeetID, racing.HeatLetter(h.HeatNo), racing.LaneMark(lane), l.Name, amount)); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🎫 押 %s 組 %s %s 跑進前三名：%s 金。", racing.HeatLetter(h.HeatNo), racing.LaneMark(lane),
			racing.Kinds[l.Kind].Emoji+" "+l.Name, numfmt.Comma(int(amount))) +
			txf(ctx, "\n押中第 1／2／3 名至少拿回 %d%%／%d%%／%d%%，另外分其他人押錯的錢。", c.MinMult[0], c.MinMult[1], c.MinMult[2]) +
			GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -int(amount))
		return result(msg, farm.Gold, -int(amount), "", 0), nil
	})
}

// tsText Discord 的時間標記（每個人看到自己的時區）。
func tsText(t time.Time) string { return fmt.Sprintf("<t:%d:f>", t.Unix()) }
