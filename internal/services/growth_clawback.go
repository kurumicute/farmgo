package services

// 生長加速出錯的回收（2026-12-23 使用者決定的方案，Go 版新增）：12/23 00:00 起溫室、生長基因、活動類加速相加到 100%，
// 48 小時的作物 1 分鐘就成熟，3 座農場大量收成。由 cmd/farmgm-tool 的 growth-clawback 子指令執行（不加 -apply 時只試算、不寫入）。
//
// 每座農場：
//   - 當天擴建的土地、當天開始的學院研究全部退回（金幣與素材還給玩家）；收回的土地上的作物退還種子。
//     擴建一格土地農場等級就 +1，所以等級也跟著降，不然重買土地會讓等級虛高。
//   - 超額販售 X = 出錯期間的販售 − 前 7 天最好的一天，用負的 sell 記錄，排行榜與群組小鎮（看每日統計）一起修正。
//   - 多賺 = X − 出錯期間的育苗費與沙漏費；其中 GrantPct% 留給玩家（admin_adjust，不算經營所得）。
//   - 當天買的其他東西都留著：用正的 buy_item 抵銷，讓金幣剛好回到「當天開始時的金幣 + 最好一天的販售 + 補貼」。
//   - 有給通知時間時，上面的金幣以通知當下為準：通知之後的收入照算，通知之後的花費玩家自己負擔。
//
// 全部農場在同一筆交易，寫 admin_actions，已經執行過就拒絕再執行。每日統計記在執行當天，所以過了那一天不能執行。

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
)

// GrowthClawbackAction admin_actions 的 action（同一個資料庫只執行一次）。
const GrowthClawbackAction = "growth_clawback_20261223"

// GrowthClawbackParams 回收的範圍。
type GrowthClawbackParams struct {
	FarmIDs     []int64
	DayStart    time.Time // 當天開始（台灣時間 00:00）
	ExcessUntil time.Time // 出錯期間的販售與成本算到什麼時候
	GrantPct    int       // 多賺的部分留給玩家的 %
	NoticeAt    time.Time // 通知玩家的時間（零值 = 執行當下）
}

// GrowthClawbackDefaults 2026-12-23 使用者同意的範圍。
func GrowthClawbackDefaults() GrowthClawbackParams {
	day := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
	return GrowthClawbackParams{FarmIDs: []int64{112, 116, 117}, DayStart: day, ExcessUntil: day.Add(8*time.Hour + 20*time.Minute), GrantPct: 10}
}

// GrowthClawbackRow 一座農場的變動。
type GrowthClawbackRow struct {
	FarmID       int64             `json:"farm_id"`
	Name         string            `json:"name"`
	Opening      int               `json:"opening_gold"`    // 當天開始時的金幣
	BestDay      int               `json:"best_day_sales"`  // 前 7 天最好的一天
	Excess       int               `json:"excess_sales"`    // 超額販售 X
	Costs        int               `json:"costs"`           // 育苗、沙漏
	Grant        int               `json:"grant"`           // 補貼
	LandRefund   int               `json:"land_refund"`     // 退回的土地費
	StudyRefund  int               `json:"academy_refund"`  // 退回的研究費
	Kept         int               `json:"kept_purchases"`  // 留著的購買（抵銷）
	GoldBefore   int               `json:"gold_before"`     // 現在的金幣
	GoldAfter    int               `json:"gold_after"`      // 執行後的金幣
	LevelBefore  int               `json:"level_before"`    // 農場等級
	LevelAfter   int               `json:"level_after"`     //
	PlotsBefore  int               `json:"plots_before"`    // 土地
	PlotsAfter   int               `json:"plots_after"`     //
	Academy      map[string]string `json:"academy"`         // 路線 → 「25 → 15」
	CancelledJob string            `json:"cancelled_study"` // 取消的研究
	Materials    map[string]int    `json:"materials_back"`  // 退還的研究素材
	Seeds        map[string]int    `json:"seeds_back"`      // 退還的一般種子
	LabSeeds     int               `json:"lab_seeds_back"`  // 放回種子庫的特殊種子
}

// GrowthClawbackReport 結果（apply = false 時是試算）。
type GrowthClawbackReport struct {
	Applied bool                `json:"applied"`
	Rows    []GrowthClawbackRow `json:"rows"`
}

// ClawbackGrowthExcess 執行回收（見檔案開頭）。apply = false 時只試算（交易最後回滾）。
func (a *AdminService) ClawbackGrowthExcess(ctx context.Context, actor string, p GrowthClawbackParams, apply bool) (GrowthClawbackReport, error) {
	errDryRun := fmt.Errorf("試算完成")
	var report GrowthClawbackReport
	_, err := inTx(ctx, a.GameService, func(t *db.Tx) (struct{}, error) {
		report = GrowthClawbackReport{Applied: apply, Rows: []GrowthClawbackRow{}}
		now := a.now()
		if now.Before(p.DayStart) || !now.Before(p.DayStart.Add(24*time.Hour)) {
			return struct{}{}, gameerr.Validationf("只能在出錯的當天執行：每日統計會記到別天。")
		}
		done, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM admin_actions WHERE action = $1)", GrowthClawbackAction)
		if err != nil {
			return struct{}{}, err
		}
		if done {
			return struct{}{}, gameerr.Validationf("生長加速的回收已經執行過了。")
		}
		ids := slices.Clone(p.FarmIDs)
		slices.Sort(ids) // 依 farm_id 由小到大鎖定
		for _, id := range ids {
			row, err := a.clawbackFarm(ctx, t, id, p, now)
			if err != nil {
				return struct{}{}, fmt.Errorf("農場 %d：%w", id, err)
			}
			report.Rows = append(report.Rows, row)
		}
		if err := a.audit(ctx, t, actor, GrowthClawbackAction, "farm", nil, map[string]any{"rows": report.Rows}); err != nil {
			return struct{}{}, err
		}
		if !apply {
			return struct{}{}, errDryRun
		}
		return struct{}{}, nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return report, err
}

func (a *AdminService) clawbackFarm(ctx context.Context, t *db.Tx, farmID int64, p GrowthClawbackParams, now time.Time) (GrowthClawbackRow, error) {
	r := GrowthClawbackRow{FarmID: farmID, Academy: map[string]string{}, Materials: map[string]int{}, Seeds: map[string]int{}}
	farm, err := farms.GetByID(ctx, t, farmID, true)
	if err != nil {
		return r, err
	}
	if farm == nil {
		return r, gameerr.Validationf("找不到農場。")
	}
	r.Name, r.GoldBefore, r.LevelBefore = farm.Name, farm.Gold, farm.Level
	notice := p.NoticeAt
	if notice.IsZero() {
		notice = now.Add(time.Second)
	}
	const land = "event_type = 'upgrade' AND description LIKE '擴建土地 %'"
	s, err := db.QueryStruct[struct {
		Today      int `db:"today"`
		Later      int `db:"later"`
		Sales      int `db:"sales"`
		Costs      int `db:"costs"`
		Plots      int `db:"plots"`
		Land       int `db:"land"`
		LandLater  int `db:"land_later"`
		Study      int `db:"study"`
		StudyLater int `db:"study_later"`
	}](ctx, t, `SELECT coalesce(sum(gold_delta), 0)::bigint AS today,
			coalesce(sum(gold_delta) FILTER (WHERE created_at >= $3), 0)::bigint AS later,
			coalesce(sum(gold_delta) FILTER (WHERE event_type = 'sell' AND created_at < $4), 0)::bigint AS sales,
			coalesce(-sum(gold_delta) FILTER (WHERE created_at < $4 AND gold_delta < 0
				AND (event_type = 'seed_lab' OR (event_type = 'buy_item' AND item_code = $5))), 0)::bigint AS costs,
			coalesce(sum(quantity) FILTER (WHERE `+land+`), 0)::bigint AS plots,
			coalesce(-sum(gold_delta) FILTER (WHERE `+land+`), 0)::bigint AS land,
			coalesce(-sum(gold_delta) FILTER (WHERE `+land+` AND created_at >= $3), 0)::bigint AS land_later,
			coalesce(-sum(gold_delta) FILTER (WHERE event_type = 'academy_research'), 0)::bigint AS study,
			coalesce(-sum(gold_delta) FILTER (WHERE event_type = 'academy_research' AND created_at >= $3), 0)::bigint AS study_later
		FROM game_transactions WHERE farm_id = $1 AND created_at >= $2`, farmID, p.DayStart, notice, p.ExcessUntil, balance.ItemHourglass)
	if err != nil {
		return r, err
	}
	day := taipeiDay(p.DayStart)
	if r.BestDay, _, err = db.QueryValue[int](ctx, t, `SELECT coalesce(max(goods_sales_income), 0)::bigint FROM farm_daily_stats
		WHERE farm_id = $1 AND day >= $2 AND day < $3`, farmID, db.DateParam(day.AddDate(0, 0, -7)), db.DateParam(day)); err != nil {
		return r, err
	}
	r.Opening, r.Costs = farm.Gold-s.Today, s.Costs
	r.Excess = max(0, s.Sales-r.BestDay)
	r.Grant = max(0, r.Excess-r.Costs) * p.GrantPct / 100
	r.LandRefund, r.StudyRefund = s.Land, s.Study
	atNotice := farm.Gold - s.Later
	r.Kept = r.Opening + r.BestDay - atNotice - (s.Land - s.LandLater) - (s.Study - s.StudyLater) + r.Excess
	r.GoldAfter = farm.Gold + r.LandRefund + r.StudyRefund - r.Excess + r.Kept + r.Grant
	if r.Excess == 0 || r.Kept < 0 || r.GoldAfter < 0 {
		return r, gameerr.Validationf("金額不合理，請先檢查：%+v", r)
	}

	if err := a.clawbackPlots(ctx, t, farmID, s.Plots, &r); err != nil {
		return r, err
	}
	farm.Level -= s.Plots
	r.LevelAfter = farm.Level
	if farm.Level < 1 {
		return r, gameerr.Validationf("農場等級不合理：%d", farm.Level)
	}
	cols, err := a.clawbackAcademy(ctx, t, farmID, academyLevels(farm), p, &r)
	if err != nil {
		return r, err
	}
	farm.Gold = r.GoldAfter
	if err := a.saveFarm(ctx, t, farm, append(cols, db.C("gold", farm.Gold), db.C("level", farm.Level))...); err != nil {
		return r, err
	}

	const why = "12/23 生長加速出錯的調整："
	for _, x := range []struct {
		ev   rules.EventType
		desc string
		rec  rec
	}{
		{rules.EvUpgrade, fmt.Sprintf("%s收回當天擴建的 %d 格土地，退回金幣 +%d", why, s.Plots, r.LandRefund), rec{GoldDelta: r.LandRefund}},
		{rules.EvAcademyResearch, fmt.Sprintf("%s收回當天的學院研究，退回金幣 +%d", why, r.StudyRefund), rec{GoldDelta: r.StudyRefund}},
		{rules.EvSell, fmt.Sprintf("%s收回多賣的作物收入，金幣 -%d", why, r.Excess), rec{ItemCode: "slumber_melon", GoldDelta: -r.Excess}},
		{rules.EvBuyItem, fmt.Sprintf("%s當天買的其他東西都保留，抵銷金幣 +%d", why, r.Kept), rec{GoldDelta: r.Kept}},
		{rules.EvAdminAdjust, fmt.Sprintf("%s補貼（多賺部分的 %d%%），金幣 +%d", why, p.GrantPct, r.Grant), rec{GoldDelta: r.Grant}},
	} {
		if x.rec.GoldDelta == 0 {
			continue
		}
		if err := a.record(ctx, t, farm, x.ev, x.desc, x.rec); err != nil {
			return r, err
		}
	}
	for _, items := range []map[string]int{r.Materials, r.Seeds} { // 退還素材與種子
		codes := make([]string, 0, len(items))
		for code := range items {
			codes = append(codes, code)
		}
		slices.Sort(codes)
		for _, code := range codes {
			if err := inventory.Add(ctx, t, farmID, code, items[code], "normal", "none"); err != nil {
				return r, err
			}
			if err := a.record(ctx, t, farm, rules.EvAdminAdjust, fmt.Sprintf("%s退還 %s ×%d", why, ItemName(code, nil), items[code]),
				rec{ItemCode: code, Quantity: items[code]}); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

// clawbackPlots 收回編號最大的 n 格土地；上面的作物退還種子（特殊種子放回種子庫）。
func (a *AdminService) clawbackPlots(ctx context.Context, t *db.Tx, farmID int64, n int, r *GrowthClawbackRow) error {
	plots, err := farms.ListPlots(ctx, t, farmID, true)
	if err != nil {
		return err
	}
	r.PlotsBefore, r.PlotsAfter = len(plots), len(plots)-n
	if r.PlotsAfter < 1 {
		return gameerr.Validationf("土地格數不合理：%d − %d", len(plots), n)
	}
	for i := r.PlotsAfter; i < len(plots); i++ {
		plot := plots[i].FarmPlot
		if plot.LabSeedID != nil {
			tag, err := t.Exec(ctx, "UPDATE lab_seeds SET status = 'stored', updated_at = $2 WHERE id = $1 AND status = 'planted'", *plot.LabSeedID, a.now())
			if err != nil {
				return err
			}
			r.LabSeeds += int(tag.RowsAffected())
		} else if plot.CropTypeID != nil {
			crop, err := crops.Get(ctx, t, *plot.CropTypeID)
			if err != nil {
				return err
			}
			r.Seeds[rules.SeedItemCode(crop.Code)]++
		}
		if _, err := t.Exec(ctx, "DELETE FROM farm_plots WHERE id = $1", plot.ID); err != nil {
			return err
		}
	}
	return nil
}

// clawbackAcademy 當天開始的研究全部退回：等級回到開始研究之前，還在研究的取消，素材退還。回傳要更新的農場欄位。
func (a *AdminService) clawbackAcademy(ctx context.Context, t *db.Tx, farmID int64, levels academy.Levels, p GrowthClawbackParams, r *GrowthClawbackRow) ([]db.Col, error) {
	job, err := academyResearch(ctx, t, farmID, true)
	if err != nil {
		return nil, err
	}
	var cols []db.Col
	c := academy.Current()
	for branch, column := range academyColumns {
		// 名稱後面接空格與 Lv.，「種植」不會比對到「植物育種家」
		started, err := db.QueryStructs[struct {
			Level int `db:"level"`
		}](ctx, t, `SELECT DISTINCT substring(description from ' Lv\.([0-9]+)')::int AS level FROM game_transactions
			WHERE farm_id = $1 AND created_at >= $2 AND event_type = 'academy_research' AND gold_delta < 0
			  AND description LIKE $3 ORDER BY 1`, farmID, p.DayStart, "學院研究："+academy.Branches[branch].Name+" Lv.%")
		if err != nil {
			return nil, err
		}
		if len(started) == 0 {
			continue
		}
		for _, x := range started {
			for _, m := range c.Needs(branch, x.Level) {
				r.Materials[m.Code] += m.Qty
			}
		}
		cur, back := levels.Of(branch), started[0].Level-1
		if job != nil && job.Branch == branch && job.TargetLevel >= started[0].Level {
			r.CancelledJob = fmt.Sprintf("%s Lv.%d", academy.Branches[branch].Name, job.TargetLevel)
			if _, err := t.Exec(ctx, "DELETE FROM academy_research WHERE farm_id = $1", farmID); err != nil {
				return nil, err
			}
		}
		if cur != back {
			r.Academy[academy.Branches[branch].Name] = fmt.Sprintf("%d → %d", cur, back)
			cols = append(cols, db.C(column, back))
		}
	}
	return cols, nil
}
