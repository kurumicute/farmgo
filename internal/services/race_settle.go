package services

// 動物競賽的背景工作（RunBackgroundSettlement 每輪呼叫一次 SettleRaces）：
//  1. 沒有進行中的一期時，建立下一期（race_meets.starts_at 唯一，重複執行不會多建）。
//  2. 報名期間：開了自動報名的選手自動報名（2026-12-25）。報名截止：沒有人報名 → 取消；人數不夠 → 用 NPC 選手補滿
//     （npc_fill = 0 時不補，不足 HeatMin 隻就取消、全額退報名費）。接著鎖定能力（snapshot）、抽距離、依實力分組、算勝率，
//     報名費依比例放進保底基金（其餘銷毀），並把保底基金平均撥給各組當作額度（fund_quota）。
//  3. 下注截止後：每組用 crypto/rand 產生種子、照勝率抽名次、產生直播劇本（只有直播迴圈讀）。
//  4. 公布時間到：派彩、發參賽獎勵、寫入名次；全部組別公布後，這一期結束。
// 每個步驟都在自己的交易裡先鎖住那一列再檢查狀態，新舊程序同時執行也只會做一次。

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/news"
	racing "farmgm/internal/game/race"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/weather"
	"farmgm/internal/repositories/farms"
)

// RaceTick 一輪背景工作做了什麼（記錄檔用）。
type RaceTick struct {
	Created, Entered, Grouped, Canceled, Scripted, Settled, Finished int
}

// Any 這一輪有沒有做任何事。
func (r RaceTick) Any() bool {
	return r.Created+r.Entered+r.Grouped+r.Canceled+r.Scripted+r.Settled+r.Finished > 0
}

// SettleRaces 推進動物競賽的賽程。
func (s *GameService) SettleRaces(ctx context.Context) (RaceTick, error) {
	var out RaceTick
	c := racing.Current()
	now := s.now()
	if c.Enabled && c.AutoSchedule {
		created, err := inTx(ctx, s, func(t *db.Tx) (bool, error) { return s.ensureRaceMeet(ctx, t, c, now) })
		if err != nil {
			return out, err
		}
		if created {
			out.Created++
		}
	}
	if c.Enabled {
		n, err := s.autoEnterRaces(ctx, c, now)
		if err != nil {
			return out, err
		}
		out.Entered = n
	}
	// 報名截止
	due, err := inTx(ctx, s, func(t *db.Tx) ([]int64, error) {
		return db.QueryValues[int64](ctx, t, "SELECT id FROM race_meets WHERE status = 'entry' AND entry_close_at <= $1 ORDER BY id", now)
	})
	if err != nil {
		return out, err
	}
	for _, id := range due {
		res, err := inTx(ctx, s, func(t *db.Tx) (string, error) { return s.closeRaceEntries(ctx, t, c, id, now) })
		if err != nil {
			return out, err
		}
		switch res {
		case "grouped":
			out.Grouped++
		case "canceled":
			out.Canceled++
		}
	}
	// 下注截止後產生劇本
	heats, err := inTx(ctx, s, func(t *db.Tx) ([]int64, error) {
		return db.QueryValues[int64](ctx, t, `SELECT h.id FROM race_heats h JOIN race_meets m ON m.id = h.meet_id
			WHERE h.script IS NULL AND m.status IN ('betting', 'racing') AND m.bet_close_at <= $1 ORDER BY h.id`, now)
	})
	if err != nil {
		return out, err
	}
	for _, id := range heats {
		ok, err := inTx(ctx, s, func(t *db.Tx) (bool, error) { return s.scriptRaceHeat(ctx, t, id, now) })
		if err != nil {
			return out, err
		}
		if ok {
			out.Scripted++
		}
	}
	// 公布
	heats, err = inTx(ctx, s, func(t *db.Tx) ([]int64, error) {
		return db.QueryValues[int64](ctx, t, `SELECT id FROM race_heats WHERE settled_at IS NULL AND script IS NOT NULL
			AND reveal_at <= $1 ORDER BY reveal_at, id`, now)
	})
	if err != nil {
		return out, err
	}
	for _, id := range heats {
		done, err := inTx(ctx, s, func(t *db.Tx) (int, error) { return s.settleRaceHeat(ctx, t, c, id, now) })
		if err != nil {
			return out, err
		}
		if done > 0 {
			out.Settled++
		}
		if done > 1 {
			out.Finished++
		}
	}
	return out, nil
}

// ensureRaceMeet 自動排程：讓還沒結束的期別（含排好、還沒開放報名的）保持 PlanAhead 期，回傳是否新增了期別。
// 新的一期接在最晚結束的那一期之後（取消的期別也算，所以取消預先排好的一期等於跳過那個時段）。
func (s *GameService) ensureRaceMeet(ctx context.Context, t *db.Tx, c *racing.Config, now time.Time) (bool, error) {
	pending, _, err := db.QueryValue[int](ctx, t,
		"SELECT count(*)::int FROM race_meets WHERE status IN ('entry', 'betting', 'racing')")
	if err != nil {
		return false, err
	}
	created := false
	for ; pending < c.PlanAhead; pending++ {
		prevEnd, _, err := db.QueryValue[time.Time](ctx, t, "SELECT COALESCE(max(ends_at), 'epoch') FROM race_meets")
		if err != nil {
			return created, err
		}
		if prevEnd.Unix() <= 0 {
			prevEnd = time.Time{}
		}
		m := c.NextAuto(prevEnd, now)
		if m.Start.Sub(now) > racing.ManualMaxAhead { // 不排太遠（一期 7 天 × 10 期也在 60 天內）
			break
		}
		tag, err := t.Exec(ctx, `INSERT INTO race_meets (starts_at, ends_at, entry_close_at, bet_close_at, race_at, heat_gap_seconds, tick_seconds, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT ON CONSTRAINT uq_race_meets_starts_at DO NOTHING`,
			m.Start, m.End, m.EntryClose, m.BetClose, m.RaceAt, int(m.HeatGap/time.Second), int(m.Tick/time.Second), now)
		if err != nil || tag.RowsAffected() != 1 {
			return created, err
		}
		created = true
	}
	return created, nil
}

// autoEnterRaces 幫開了自動報名的選手報名目前開放的一期，回傳報名了幾隻。金幣不夠的先跳過，截止前有錢了會再報名。
func (s *GameService) autoEnterRaces(ctx context.Context, c *racing.Config, now time.Time) (int, error) {
	players, err := inTx(ctx, s, func(t *db.Tx) ([]int64, error) {
		return db.QueryValues[int64](ctx, t, `SELECT f.player_id FROM race_meets m, farm_racers r JOIN farms f ON f.id = r.farm_id
			WHERE m.status = 'entry' AND m.starts_at <= $1 AND m.entry_close_at > $1 AND r.auto_entries > 0 AND r.retired_at IS NULL
			AND f.level >= $2 AND f.gold >= $3
			AND NOT EXISTS (SELECT 1 FROM race_entries e WHERE e.meet_id = m.id AND e.racer_id = r.id) ORDER BY f.id`, now, c.MinLevel, c.EntryFee)
	})
	if err != nil {
		return 0, err
	}
	done := 0
	for _, pid := range players {
		if _, err := s.raceRegister(ctx, pid, true); err == nil {
			done++
		} else if _, ok := gameerr.As(err); !ok { // 遊戲規則擋下的（剛好花掉金幣、自己報名了）跳過
			return done, err
		}
	}
	return done, nil
}

// raceNPCs 挑 n 隻 NPC 選手報名這一期（不付報名費），回傳它們這一場的能力。
func (s *GameService) raceNPCs(ctx context.Context, t *db.Tx, meetID int64, n int, now time.Time) ([]racing.Entrant, error) {
	if n <= 0 {
		return nil, nil
	}
	avg := [3]float64{}
	if err := t.QueryRow(ctx, `SELECT COALESCE(avg(speed), 10)::float8, COALESCE(avg(stamina), 10)::float8, COALESCE(avg(burst), 10)::float8
		FROM farm_racers WHERE farm_id IS NOT NULL AND retired_at IS NULL AND speed + stamina + burst > 0`).Scan(&avg[0], &avg[1], &avg[2]); err != nil {
		return nil, err
	}
	list := slices.Clone(racing.NPCs)
	rand.Shuffle(len(list), func(a, b int) { list[a], list[b] = list[b], list[a] })
	var out []racing.Entrant
	for _, x := range list[:n] {
		id, ok, err := db.QueryValue[int64](ctx, t, "SELECT id FROM farm_racers WHERE farm_id IS NULL AND name = $1 ORDER BY id LIMIT 1", x.Name)
		if err == nil && !ok {
			id, _, err = db.QueryValue[int64](ctx, t, `INSERT INTO farm_racers (farm_id, kind, name, style, pot_speed, pot_stamina, pot_burst, condition_at, created_at)
				VALUES (NULL, $1, $2, $3, 100, 100, 100, $4, $4) RETURNING id`, x.Kind, x.Name, x.Style, now)
		}
		if err != nil {
			return nil, err
		}
		if _, err := t.Exec(ctx, "INSERT INTO race_entries (meet_id, racer_id, farm_id, fee, created_at) VALUES ($1, $2, NULL, 0, $3)", meetID, id, now); err != nil {
			return nil, err
		}
		out = append(out, racing.Entrant{RacerID: id, Name: x.Name, Owner: racing.NPCOwner, Kind: x.Kind, Style: x.Style,
			Stats: racing.NPCStats(avg, raceRand), Condition: 60 + int(raceRand()*31)}) // 狀態 60～90
	}
	return out, nil
}

type entryLock struct {
	RacerID int64  `db:"racer_id"`
	FarmID  int64  `db:"farm_id"`
	Fee     int    `db:"fee"`
	Owner   string `db:"owner"`
}

type farmFlags struct {
	ID        int64 `db:"id"`
	Beehive   bool  `db:"beehive"`
	Cellar    bool  `db:"cellar"`
	Pet       bool  `db:"pet"`
	Scarecrow bool  `db:"scarecrow"`
}

// closeRaceEntries 報名截止：取消或分組。回傳 "canceled"、"grouped" 或 ""（別的程序已經處理）。
func (s *GameService) closeRaceEntries(ctx context.Context, t *db.Tx, c *racing.Config, meetID int64, now time.Time) (string, error) {
	m, err := db.QueryStruct[meetRow](ctx, t, "SELECT "+meetCols+" FROM race_meets WHERE id = $1 FOR UPDATE", meetID)
	if err != nil || m == nil || m.Status != "entry" || now.Before(m.EntryCloseAt) {
		return "", err
	}
	entries, err := db.QueryStructs[entryLock](ctx, t, `SELECT e.racer_id, e.farm_id, e.fee, f.name AS owner
		FROM race_entries e JOIN farms f ON f.id = e.farm_id WHERE e.meet_id = $1 ORDER BY e.racer_id`, meetID)
	if err != nil {
		return "", err
	}
	if len(entries)+c.NPCNeed(len(entries)) < c.HeatMin {
		ids := make([]int64, 0, len(entries))
		fee := map[int64]int{}
		for _, e := range entries {
			ids = append(ids, e.FarmID)
			fee[e.FarmID] += e.Fee
		}
		slices.Sort(ids)
		for _, id := range ids {
			f, err := farms.GetByID(ctx, t, id, true)
			if err != nil {
				return "", err
			}
			if f == nil || fee[id] <= 0 {
				continue
			}
			f.Gold += fee[id]
			if err := s.saveFarm(ctx, t, f, db.C("gold", f.Gold)); err != nil {
				return "", err
			}
			if err := s.record(ctx, t, f, rules.EvRaceEntryRefund, fmt.Sprintf("第 %d 期動物競賽報名不足 %d 隻取消，退回報名費 +%d",
				meetID, c.HeatMin, fee[id]), rec{GoldDelta: fee[id], SetContext: true}); err != nil {
				return "", err
			}
		}
		_, err := t.Exec(ctx, "UPDATE race_meets SET status = 'canceled' WHERE id = $1", meetID)
		return "canceled", err
	}

	// 鎖定選手（依 ID 排序）並記下這一場的數值
	racerIDs := make([]int64, len(entries))
	farmIDs := make([]int64, len(entries))
	for i, e := range entries {
		racerIDs[i], farmIDs[i] = e.RacerID, e.FarmID
	}
	racers, err := db.QueryStructs[racerRow](ctx, t, "SELECT * FROM farm_racers WHERE id = ANY($1) ORDER BY id FOR UPDATE", racerIDs)
	if err != nil {
		return "", err
	}
	byID := map[int64]*racerRow{}
	for i := range racers {
		byID[racers[i].ID] = &racers[i]
	}
	flags, err := db.QueryStructs[farmFlags](ctx, t, `SELECT f.id,
		EXISTS (SELECT 1 FROM farm_tools x WHERE x.farm_id = f.id AND x.tool_code = 'beehive') AS beehive,
		EXISTS (SELECT 1 FROM farm_tools x WHERE x.farm_id = f.id AND x.tool_code = 'mushroom_cellar') AS cellar,
		EXISTS (SELECT 1 FROM farm_pets x WHERE x.farm_id = f.id) AS pet,
		EXISTS (SELECT 1 FROM farm_defenses x WHERE x.farm_id = f.id AND x.device_code = 'scarecrow') AS scarecrow
		FROM farms f WHERE f.id = ANY($1)`, farmIDs)
	if err != nil {
		return "", err
	}
	flagOf := map[int64]farmFlags{}
	for _, f := range flags {
		flagOf[f.ID] = f
	}
	distance := racing.PickDistance(raceRand)
	if m.Distance != nil && *m.Distance != "" { // 管理員排期時指定的距離（2026-12-10）
		distance = *m.Distance
	}
	wx := weather.Today(m.RaceAt).Code
	var list []racing.Entrant
	var strengths []float64
	fees := 0
	for _, e := range entries {
		r := byID[e.RacerID]
		fees += e.Fee
		if r == nil || r.RetiredAt != nil { // 不會發生（現役選手才能報名、退休只在結算時），保險起見跳過
			continue
		}
		gear := map[string]int{}
		for code, left := range r.Gear {
			if left > 0 {
				gear[code] = left
			}
		}
		fl := flagOf[e.FarmID]
		en := racing.Entrant{RacerID: r.ID, FarmID: e.FarmID, Name: r.Name, Owner: e.Owner, Kind: r.Kind, Style: r.Style,
			Stats: r.stats(), Condition: c.ConditionNow(r.Condition, r.ConditionAt, now), Gear: gear,
			Beehive: fl.Beehive, Pet: fl.Pet, Cellar: fl.Cellar, Scarecrow: fl.Scarecrow}
		list = append(list, en)
		strengths = append(strengths, c.Strength(en, distance, wx))
		// 這一場用掉一次裝備
		next := map[string]int{}
		for code, left := range gear {
			if left > 1 {
				next[code] = left - 1
			}
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return "", err
		}
		if _, err := t.Exec(ctx, "UPDATE farm_racers SET gear = $2::json WHERE id = $1", r.ID, string(raw)); err != nil {
			return "", err
		}
	}
	npcs, err := s.raceNPCs(ctx, t, meetID, c.NPCNeed(len(list)), now)
	if err != nil {
		return "", err
	}
	for _, en := range npcs {
		list, strengths = append(list, en), append(strengths, c.Strength(en, distance, wx))
	}
	sizes := c.HeatSizes(len(list))
	if sizes == nil { // 有選手在報名後消失（例如農場被刪除）而不足門檻：保留報名費，下一輪會走取消
		return "", nil
	}

	// 保底基金：報名費依比例放進基金（超過上限的銷毀），再平均撥給各組當額度
	share := int64(fees) * int64(c.EntryFundPct) / 100
	fund, err := lockRaceFund(ctx, t)
	if err != nil {
		return "", err
	}
	if err := addRaceFund(ctx, t, c, fund, share, int64(fees)-share); err != nil {
		return "", err
	}
	quota := (fund.Balance + share) / int64(len(sizes))
	if bal := fund.Balance + share; bal > int64(c.FundCap) {
		quota = int64(c.FundCap) / int64(len(sizes))
	}

	order := racing.SortByStrength(strengths)
	tick := time.Duration(m.TickSeconds) * time.Second
	gap := time.Duration(m.HeatGapSeconds) * time.Second
	pos := 0
	for hi, size := range sizes {
		members := slices.Clone(order[pos : pos+size])
		pos += size
		rand.Shuffle(len(members), func(a, b int) { members[a], members[b] = members[b], members[a] })
		start := racing.HeatStart(m.RaceAt, hi+1, gap)
		heatID, _, err := db.QueryValue[int64](ctx, t, `INSERT INTO race_heats (meet_id, heat_no, start_at, reveal_at, fund_quota)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, meetID, hi+1, start, racing.RevealAt(start, tick), quota)
		if err != nil {
			return "", err
		}
		ss := make([]float64, size)
		for j, idx := range members {
			ss[j] = strengths[idx]
		}
		p := c.WinProbs(ss)
		top3 := racing.Top3Probs(p)
		for j, idx := range members {
			raw, err := json.Marshal(list[idx])
			if err != nil {
				return "", err
			}
			if _, err := t.Exec(ctx, `UPDATE race_entries SET heat_id = $3, lane = $4, snapshot = $5::json, win_bp = $6, top3_bp = $7
				WHERE meet_id = $1 AND racer_id = $2`, meetID, list[idx].RacerID, heatID, j+1, string(raw),
				racing.ToBP(p[j]), racing.ToBP(top3[j])); err != nil {
				return "", err
			}
		}
	}
	_, err = t.Exec(ctx, "UPDATE race_meets SET status = 'betting', distance = $2, weather = $3 WHERE id = $1", meetID, distance, wx)
	return "grouped", err
}

type raceFund struct {
	Balance int64 `db:"balance"`
	Burned  int64 `db:"burned_total"`
}

func lockRaceFund(ctx context.Context, t *db.Tx) (*raceFund, error) {
	f, err := db.QueryStruct[raceFund](ctx, t, "SELECT balance, burned_total FROM race_fund WHERE id = 1 FOR UPDATE")
	if err == nil && f == nil {
		err = fmt.Errorf("race_fund 沒有資料（Migration 0055 會建立）")
	}
	return f, err
}

// addRaceFund 基金 +in（超過上限的部分銷毀）、銷毀 burn。
func addRaceFund(ctx context.Context, t *db.Tx, c *racing.Config, f *raceFund, in, burn int64) error {
	bal := f.Balance + in
	if bal > int64(c.FundCap) {
		burn += bal - int64(c.FundCap)
		bal = int64(c.FundCap)
	}
	bal = max(bal, 0)
	_, err := t.Exec(ctx, "UPDATE race_fund SET balance = $1, burned_total = burned_total + $2 WHERE id = 1", bal, max(burn, 0))
	return err
}

type heatEntry struct {
	Lane     int             `db:"lane"`
	RacerID  int64           `db:"racer_id"`
	FarmID   int64           `db:"farm_id"`
	Snapshot *racing.Entrant `db:"snapshot"`
	WinBP    int             `db:"win_bp"`
	Top3BP   int             `db:"top3_bp"`
	BetTotal int64           `db:"bet_total"`
}

func heatEntries(ctx context.Context, t *db.Tx, heatID int64) ([]heatEntry, error) {
	return db.QueryStructs[heatEntry](ctx, t, `SELECT lane, racer_id, COALESCE(farm_id, 0) AS farm_id, snapshot, COALESCE(win_bp, 0) AS win_bp,
		COALESCE(top3_bp, 0) AS top3_bp, bet_total FROM race_entries WHERE heat_id = $1 ORDER BY lane`, heatID)
}

// scriptRaceHeat 抽名次、產生劇本（種子用 crypto/rand，存進資料庫可以事後查核）。
func (s *GameService) scriptRaceHeat(ctx context.Context, t *db.Tx, heatID int64, now time.Time) (bool, error) {
	type heatMeet struct {
		StartAt   time.Time `db:"start_at"`
		HasScript bool      `db:"has_script"`
		Distance  *string   `db:"distance"`
		Weather   *string   `db:"weather"`
		MeetID    int64     `db:"meet_id"`
	}
	h, err := db.QueryStruct[heatMeet](ctx, t, `SELECT h.start_at, h.script IS NOT NULL AS has_script, m.distance, m.weather, h.meet_id
		FROM race_heats h JOIN race_meets m ON m.id = h.meet_id WHERE h.id = $1 FOR UPDATE OF h`, heatID)
	if err != nil || h == nil || h.HasScript {
		return false, err
	}
	entries, err := heatEntries(ctx, t, heatID)
	if err != nil || len(entries) == 0 {
		return false, err
	}
	var seed [32]byte
	if _, err := crand.Read(seed[:]); err != nil {
		return false, err
	}
	rng := rand.New(rand.NewChaCha8(seed))
	in := &racing.ScriptInput{Distance: racing.DistMid, Weather: "cloudy", Season: seasons.SeasonOf(h.StartAt),
		Rainbow: weather.HasLuck(h.StartAt, weather.LuckRainbow)}
	if h.Distance != nil {
		in.Distance = *h.Distance
	}
	if h.Weather != nil {
		in.Weather = *h.Weather
	}
	if hr := h.StartAt.In(clock.TaipeiTZ).Hour(); hr >= 18 || hr < 6 {
		in.Night = true
	}
	// 世界 Boss 期間（2026-12-10）：開跑時有全服的世界 Boss 正在進行，才可能出現「遠方傳來世界 Boss 的怒吼」
	if in.BossActive, _, err = db.QueryValue[bool](ctx, t, `SELECT EXISTS (SELECT 1 FROM world_boss_events
		WHERE status = 'active' AND defeated_at IS NULL AND group_id IS NULL AND starts_at <= $1 AND ends_at > $1)`, h.StartAt); err != nil {
		return false, err
	}
	p := make([]float64, len(entries))
	for i, e := range entries {
		en := racing.Entrant{Name: "?", Kind: racing.KindPony, Style: racing.StyleStalker}
		if e.Snapshot != nil {
			en = *e.Snapshot
		}
		in.Entrants = append(in.Entrants, en)
		in.WinBP = append(in.WinBP, e.WinBP)
		in.Top3BP = append(in.Top3BP, e.Top3BP)
		in.BetTotals = append(in.BetTotals, e.BetTotal)
		p[i] = float64(max(e.WinBP, 1))
	}
	order := racing.DrawOrder(p, rng.Float64)
	script := racing.GenerateScript(in, order, binary.LittleEndian.Uint64(seed[:8]), rng.Float64)
	raw, err := json.Marshal(script)
	if err != nil {
		return false, err
	}
	if _, err := t.Exec(ctx, "UPDATE race_heats SET seed = $2, script = $3::json WHERE id = $1", heatID, seed[:], string(raw)); err != nil {
		return false, err
	}
	_, err = t.Exec(ctx, "UPDATE race_meets SET status = 'racing' WHERE id = $1 AND status = 'betting'", h.MeetID)
	return err == nil, err
}

type betRow struct {
	ID      int64 `db:"id"`
	FarmID  int64 `db:"farm_id"`
	RacerID int64 `db:"racer_id"`
	Amount  int64 `db:"amount"`
}

// settleRaceHeat 公布：派彩、參賽獎勵、名次。回傳 0 = 沒做事、1 = 結算了這一組、2 = 結算後這一期也結束了。
func (s *GameService) settleRaceHeat(ctx context.Context, t *db.Tx, c *racing.Config, heatID int64, now time.Time) (int, error) {
	type heatLock struct {
		MeetID    int64          `db:"meet_id"`
		HeatNo    int            `db:"heat_no"`
		RevealAt  time.Time      `db:"reveal_at"`
		Script    *racing.Script `db:"script"`
		SettledAt *time.Time     `db:"settled_at"`
	}
	h, err := db.QueryStruct[heatLock](ctx, t, "SELECT meet_id, heat_no, reveal_at, script, settled_at FROM race_heats WHERE id = $1 FOR UPDATE", heatID)
	if err != nil || h == nil || h.SettledAt != nil || h.Script == nil || now.Before(h.RevealAt) {
		return 0, err
	}
	entries, err := heatEntries(ctx, t, heatID)
	if err != nil {
		return 0, err
	}
	sc := h.Script
	if len(sc.Order) != len(entries) {
		return 0, fmt.Errorf("race heat %d：劇本的隻數 %d 與報名 %d 不同", heatID, len(sc.Order), len(entries))
	}
	rankOfLane := map[int]int{}
	laneOfRacer := map[int64]int{}
	res := heatResults{}
	for r, idx := range sc.Order {
		lane := entries[idx].Lane
		rankOfLane[lane] = r + 1
		res.Order = append(res.Order, lane)
	}
	for _, e := range entries {
		laneOfRacer[e.RacerID] = e.Lane
	}
	bets, err := db.QueryStructs[betRow](ctx, t, "SELECT id, farm_id, racer_id, amount FROM race_bets WHERE heat_id = $1 ORDER BY id", heatID)
	if err != nil {
		return 0, err
	}
	in := make([]racing.Bet, len(bets))
	for i, b := range bets {
		in[i] = racing.Bet{Lane: laneOfRacer[b.RacerID], Amount: b.Amount}
	}
	st := c.Settle(in, rankOfLane)
	res.Total, res.Burned, res.ToFund, res.FromFund = st.Total, st.Burned, st.ToFund, st.FromFund

	// 拿到派彩的農場（依 ID 排序鎖定）
	paid := map[int64]int64{}
	stake := map[int64]int64{}
	for i, b := range bets {
		if st.Payouts[i] > 0 {
			paid[b.FarmID] += st.Payouts[i]
			stake[b.FarmID] += b.Amount
		}
		if _, err := t.Exec(ctx, "UPDATE race_bets SET payout = $2 WHERE id = $1", b.ID, st.Payouts[i]); err != nil {
			return 0, err
		}
	}
	// 名次獎金（2026-12-10）：依同組隻數，記成「競賽獎勵」（不算淨賺金幣）
	type prizeOf struct{ rank, gold int }
	prizes := map[int64]prizeOf{}
	res.Prizes = make([]int64, 0, 3)
	for r, idx := range sc.Order {
		if r >= 3 {
			break
		}
		g := c.Prize(r+1, len(entries))
		if entries[idx].FarmID == 0 { // NPC 選手不拿獎金
			g = 0
		}
		res.Prizes = append(res.Prizes, int64(g))
		if g > 0 {
			prizes[entries[idx].FarmID] = prizeOf{r + 1, g}
		}
	}
	ids := make([]int64, 0, len(paid)+len(prizes))
	for id := range paid {
		ids = append(ids, id)
		res.Paid += paid[id]
	}
	res.Winners = len(ids)
	for id := range prizes {
		if _, ok := paid[id]; !ok {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		f, err := farms.GetByID(ctx, t, id, true)
		if err != nil {
			return 0, err
		}
		if f == nil { // 農場已刪除：這份派彩銷毀（名次獎金不發）
			res.Burned += paid[id]
			continue
		}
		pz := prizes[id]
		f.Gold += int(paid[id]) + pz.gold
		if err := s.saveFarm(ctx, t, f, db.C("gold", f.Gold)); err != nil {
			return 0, err
		}
		if paid[id] > 0 {
			if err := s.record(ctx, t, f, rules.EvRacePayout, fmt.Sprintf("第 %d 期 %s 組押中前三名：派彩 +%d（本金 %d）",
				h.MeetID, racing.HeatLetter(h.HeatNo), paid[id], stake[id]), rec{GoldDelta: int(paid[id]), SetContext: true}); err != nil {
				return 0, err
			}
		}
		if pz.gold > 0 {
			if err := s.record(ctx, t, f, rules.EvCompetitionReward, fmt.Sprintf("動物競賽第 %d 期 %s 組第 %d 名獎金 +%d（%d 隻參賽）",
				h.MeetID, racing.HeatLetter(h.HeatNo), pz.rank, pz.gold, len(entries)), rec{GoldDelta: pz.gold, SetContext: true}); err != nil {
				return 0, err
			}
		}
	}

	// 名次、差距、參賽獎勵（依選手 ID 排序鎖定）
	racerIDs := make([]int64, len(entries))
	for i, e := range entries {
		racerIDs[i] = e.RacerID
	}
	slices.Sort(racerIDs)
	if _, err := t.Exec(ctx, "SELECT id FROM farm_racers WHERE id = ANY($1) ORDER BY id FOR UPDATE", racerIDs); err != nil {
		return 0, err
	}
	tickets := c.Tickets
	for r, idx := range sc.Order {
		e := entries[idx]
		rank := r + 1
		margin := ""
		switch {
		case r == 0 && len(sc.Margins) > 0:
			margin = sc.Margins[0]
		case r > 0:
			margin = sc.Margins[r-1]
		}
		if _, err := t.Exec(ctx, "UPDATE race_entries SET rank = $3, margin = NULLIF($4, '') WHERE meet_id = $1 AND racer_id = $2",
			h.MeetID, e.RacerID, rank, margin); err != nil {
			return 0, err
		}
		if e.FarmID == 0 { // NPC 選手：只記名次
			continue
		}
		q := `UPDATE farm_racers SET races = races + 1,
			retired_at = CASE WHEN races + 1 >= $2 THEN $3::timestamptz ELSE retired_at END`
		args := []any{e.RacerID, c.RetireRaces, now}
		if rank <= 3 {
			q += `, tickets = tickets + $4,
				trophies = (COALESCE(trophies::jsonb, '{}'::jsonb) || jsonb_build_object($5::text, COALESCE((trophies::jsonb->>$5::text)::int, 0) + 1))::json`
			args = append(args, tickets[rank-1], fmt.Sprint(rank))
		}
		if _, err := t.Exec(ctx, q+" WHERE id = $1", args...); err != nil {
			return 0, err
		}
		if rank == 1 {
			if _, err := grantCosmetic(ctx, t, e.FarmID, cosmetics.KindBadge, racing.BadgeCode, "race", now); err != nil {
				return 0, err
			}
		}
	}

	fund, err := lockRaceFund(ctx, t)
	if err != nil {
		return 0, err
	}
	fund.Balance = max(0, fund.Balance-st.FromFund)
	if err := addRaceFund(ctx, t, c, fund, st.ToFund, res.Burned); err != nil {
		return 0, err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, "UPDATE race_heats SET settled_at = $2, results = $3::json WHERE id = $1", heatID, now, string(raw)); err != nil {
		return 0, err
	}
	tag, err := t.Exec(ctx, `UPDATE race_meets SET status = 'finished' WHERE id = $1 AND status IN ('betting', 'racing')
		AND NOT EXISTS (SELECT 1 FROM race_heats WHERE meet_id = $1 AND settled_at IS NULL)`, h.MeetID)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		return 2, nil
	}
	return 1, nil
}

// raceNews 日報（2026-12-10）：面板顯示的是「昨天」的日報，day 是日報的日期、玩家在隔天看到，所以「今天」指 day 的隔天。
//   - 隔天報名截止：提醒報名。
//   - 隔天是比賽日：預告開跑與下注截止時間。
//   - 當天比完：公布各組冠軍；當天報名不足取消：說明已退費。
//
// 全服共用（賽跑不分伺服器），一律用中文產生（英文介面由逐詞補翻譯處理）。
func raceNews(ctx context.Context, t *db.Tx, day time.Time) ([]string, error) {
	c := racing.Current()
	d0 := day.In(clock.TaipeiTZ)
	d0 = time.Date(d0.Year(), d0.Month(), d0.Day(), 0, 0, 0, 0, clock.TaipeiTZ)
	d1, d2 := d0.AddDate(0, 0, 1), d0.AddDate(0, 0, 2)
	meets, err := db.QueryStructs[meetRow](ctx, t, "SELECT "+meetCols+` FROM race_meets
		WHERE (entry_close_at >= $1 AND entry_close_at < $2) OR (race_at >= $1 AND race_at < $2) ORDER BY starts_at`, d0, d2)
	if err != nil {
		return nil, err
	}
	hm := func(x time.Time) string { return x.In(clock.TaipeiTZ).Format("15:04") }
	var out []string
	for _, m := range meets {
		active := m.Status == "entry" || m.Status == "betting" || m.Status == "racing"
		switch {
		case active && !m.EntryCloseAt.Before(d1) && m.EntryCloseAt.Before(d2):
			n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM race_entries WHERE meet_id = $1", m.ID)
			if err != nil {
				return nil, err
			}
			short := fmt.Sprintf("至少 %d 隻才開賽", c.HeatMin)
			if c.NPCFill > 0 {
				short = "不夠時由 NPC 選手補滿"
			}
			out = append(out, fmt.Sprintf("🏇 第 %d 期動物競賽報名到今天 %s 截止（目前 %d 隻，%s），在「🏇 動物競賽」報名。",
				m.ID, hm(m.EntryCloseAt), n, short))
		case active && !m.RaceAt.Before(d1) && m.RaceAt.Before(d2):
			line := fmt.Sprintf("🏇 今天 %s 起是第 %d 期動物競賽比賽日！下注到 %s 截止", hm(m.RaceAt), m.ID, hm(m.BetCloseAt))
			if c.BroadcastChannelID != "" {
				line += "，比賽在官方群組的頻道直播。"
			} else {
				line += "，比完後在「🏇 動物競賽」公布名次。"
			}
			out = append(out, line)
		case m.Status == "canceled" && !m.EntryCloseAt.Before(d0) && m.EntryCloseAt.Before(d1):
			byAdmin, _, err := db.QueryValue[bool](ctx, t, `SELECT EXISTS (SELECT 1 FROM admin_actions
				WHERE action = 'cancel_race_meet' AND target_type = 'race_meet' AND target_id = $1)`, m.ID)
			if err != nil {
				return nil, err
			}
			if !byAdmin && c.NPCFill > 0 {
				out = append(out, fmt.Sprintf("🏇 第 %d 期動物競賽沒有人報名，這一期取消。", m.ID))
			} else if !byAdmin {
				out = append(out, fmt.Sprintf("🏇 第 %d 期動物競賽報名不足 %d 隻，這一期取消，報名費已全額退回。", m.ID, c.HeatMin))
			} else { // 管理員取消（2026-12-10）
				out = append(out, fmt.Sprintf("🏇 第 %d 期動物競賽取消，報名費與下注已全額退回。", m.ID))
			}
		case m.Status == "finished" && !m.RaceAt.Before(d0) && m.RaceAt.Before(d1):
			type champ struct {
				HeatNo int    `db:"heat_no"`
				Kind   string `db:"kind"`
				Name   string `db:"name"`
				Owner  string `db:"owner"`
			}
			rows, err := db.QueryStructs[champ](ctx, t, `SELECT h.heat_no, r.kind, r.name, COALESCE(f.name, 'NPC') AS owner
				FROM race_entries e JOIN race_heats h ON h.id = e.heat_id JOIN farm_racers r ON r.id = e.racer_id
				LEFT JOIN farms f ON f.id = e.farm_id
				WHERE e.meet_id = $1 AND e.rank = 1 AND h.settled_at IS NOT NULL ORDER BY h.heat_no`, m.ID)
			if err != nil || len(rows) == 0 {
				if err != nil {
					return nil, err
				}
				continue
			}
			parts := make([]string, 0, len(rows))
			for _, r := range rows {
				parts = append(parts, fmt.Sprintf("%s 組 %s **%s**（%s）", racing.HeatLetter(r.HeatNo), racing.Kinds[r.Kind].Emoji,
					news.SafeName(r.Name), news.SafeName(r.Owner)))
			}
			out = append(out, fmt.Sprintf("🏆 第 %d 期動物競賽冠軍：%s", m.ID, strings.Join(parts, "、")))
		}
	}
	return out, nil
}
