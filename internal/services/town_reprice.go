package services

// 群組小鎮建造費改價的一次性調整（2026-12-21 使用者要求，Go 版新增）。
//
// 建造費從「群組作物銷售額 S」改成看「成員昨天的平均收入 B」之後，已經捐的錢依新價格重算（使用者決定「蓋好的也按新價算」）：
//   - 蓋好的等級：當初付的（這棟建築所有升級捐款 − 目前的募集進度）和新價格 Lv.1～最高曾到達的等級合計比較；
//     付太少的不補收、不降級，付太多的把差額依每人捐的比例退回（town.Split）。最高曾到達的等級看動態（built／upgrade），
//     停工降級前付的錢不會被當成多付。
//   - 募集中的升級：已捐的進度保留，目標改成新價格（重新鎖定 LockDays 天）；進度已經夠就直接升級，剩下的進度留給下一級。
//
// 退款寫一筆 town_donate（金幣為正；town_donate 不算淨賺金幣）。整個調整是一筆交易，寫 admin_actions（town_reprice），
// 已經執行過就拒絕再執行。由 cmd/farmgm-tool 的 town-reprice 子指令執行（不加 -apply 時只試算、不寫入）。

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"farmgm/internal/db"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/town"
	"farmgm/internal/repositories/farms"
	townrepo "farmgm/internal/repositories/town"
)

// TownRepriceAction admin_actions 的 action（同一個資料庫只執行一次）。
const TownRepriceAction = "town_reprice"

// TownRepriceRow 一棟建築的調整結果。
type TownRepriceRow struct {
	GroupID   int64  `json:"group_id"`
	Code      string `json:"code"`
	BuildBase int    `json:"build_base"` // B
	Level     int    `json:"level"`
	NewLevel  int    `json:"new_level"`
	Peak      int    `json:"peak"`     // 最高曾到達的等級
	Paid      int    `json:"paid"`     // 蓋好的等級當初付的
	NewCost   int    `json:"new_cost"` // 新價格 Lv.1～Peak 合計
	Refund    int    `json:"refund"`
	Progress  int    `json:"progress"` // 調整後的募集進度
	OldTarget int    `json:"old_target"`
	NewTarget int    `json:"new_target"` // 調整後的目標（0 = 沒有鎖定或已是最高等級）
}

// TownRepriceRefund 一座農場拿回的金幣。
type TownRepriceRefund struct {
	FarmID  int64  `json:"farm_id"`
	GroupID int64  `json:"group_id"`
	Code    string `json:"code"`
	Gold    int    `json:"gold"`
}

// TownRepriceReport 調整結果（apply = false 時是試算）。
type TownRepriceReport struct {
	Applied   bool                `json:"applied"`
	Buildings []TownRepriceRow    `json:"buildings"`
	Refunds   []TownRepriceRefund `json:"refunds"`
}

type townDonor struct {
	groupID int64
	code    string
	farmID  int64
	amount  int
}

// RepriceTownBuilds 依新的建造費重算已經捐的錢（見檔案開頭）。apply = false 時只試算（交易最後回滾）。
func (a *AdminService) RepriceTownBuilds(ctx context.Context, actor string, apply bool) (TownRepriceReport, error) {
	errDryRun := fmt.Errorf("試算完成")
	var report TownRepriceReport
	_, err := inTx(ctx, a.GameService, func(t *db.Tx) (struct{}, error) {
		report = TownRepriceReport{Applied: apply, Buildings: []TownRepriceRow{}, Refunds: []TownRepriceRefund{}}
		done, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM admin_actions WHERE action = $1)", TownRepriceAction)
		if err != nil {
			return struct{}{}, err
		}
		if done {
			return struct{}{}, gameerr.Validationf("群組小鎮建造費改價已經調整過了。")
		}
		now := a.now()
		donors, err := db.QueryStructs[struct {
			GroupID int64  `db:"group_id"`
			Code    string `db:"code"`
			FarmID  int64  `db:"farm_id"`
			Amount  int    `db:"amount"`
		}](ctx, t, `SELECT d.group_id, d.code, d.farm_id, sum(d.amount)::bigint AS amount FROM town_donations d
			JOIN farms f ON f.id = d.farm_id WHERE d.kind = 'upgrade' GROUP BY d.group_id, d.code, d.farm_id
			ORDER BY d.group_id, d.code, d.farm_id`)
		if err != nil {
			return struct{}{}, err
		}
		var list []townDonor
		for _, d := range donors {
			list = append(list, townDonor{d.GroupID, d.Code, d.FarmID, d.Amount})
		}
		peaks, err := db.QueryStructs[struct {
			GroupID int64  `db:"group_id"`
			Code    string `db:"code"`
			Level   int    `db:"level"`
		}](ctx, t, `SELECT group_id, code, max(level)::int AS level FROM town_logs WHERE kind IN ('built', 'upgrade')
			GROUP BY group_id, code`)
		if err != nil {
			return struct{}{}, err
		}
		peak := map[[2]any]int{}
		for _, p := range peaks {
			peak[[2]any{p.GroupID, p.Code}] = p.Level
		}
		// 先鎖定所有捐款人的農場（依 farm_id 由小到大；和捐款一樣是農場 → 建築的順序）
		farmIDs := []int64{}
		for _, d := range list {
			if !slices.Contains(farmIDs, d.farmID) {
				farmIDs = append(farmIDs, d.farmID)
			}
		}
		slices.Sort(farmIDs)
		for _, id := range farmIDs {
			if _, err := farms.GetByID(ctx, t, id, true); err != nil {
				return struct{}{}, err
			}
		}
		all, _, err := townrepo.AllBuildings(ctx, t)
		if err != nil {
			return struct{}{}, err
		}
		var groupIDs []int64
		for _, b := range all {
			if !slices.Contains(groupIDs, b.GroupID) {
				groupIDs = append(groupIDs, b.GroupID)
			}
		}
		refunds := map[int64]int{}
		for _, gid := range groupIDs {
			base := newTownBase(gid, now)
			buildBase, err := base.buildBase(ctx, t)
			if err != nil {
				return struct{}{}, err
			}
			blist, err := townrepo.List(ctx, t, gid, true)
			if err != nil {
				return struct{}{}, err
			}
			var logs []town.Log
			for _, b := range town.Ordered(blist) {
				b.BuildBase = buildBase
				row := TownRepriceRow{GroupID: gid, Code: b.Code, BuildBase: buildBase, Level: b.Level, OldTarget: b.Target}
				row.Peak = max(b.Level, peak[[2]any{gid, b.Code}])
				var mine []townDonor
				paidAll := 0
				for _, d := range list {
					if d.groupID == gid && d.code == b.Code {
						mine = append(mine, d)
						paidAll += d.amount
					}
				}
				row.Paid = max(0, paidAll-b.Progress)
				row.NewCost = town.BuildCostUpTo(b.Code, row.Peak, buildBase)
				if row.Refund = max(0, row.Paid-row.NewCost); row.Refund > 0 {
					caps := make([]int, len(mine))
					for i, d := range mine {
						caps[i] = d.amount
					}
					for i, g := range town.Split(row.Refund, caps) {
						if g > 0 {
							refunds[mine[i].farmID] += g
							report.Refunds = append(report.Refunds, TownRepriceRefund{mine[i].farmID, gid, b.Code, g})
						}
					}
				}
				// 募集中：目標改成新價格；進度夠就升級（剩下的進度留給下一級）
				locked := b.Target > 0
				if locked || b.Progress > 0 {
					b.Target, b.TargetUntil = 0, nil
					for b.Level < town.MaxLevel {
						b.LockTarget(now) // 新價格的目標（complete 從進度扣掉目標）
						if b.Progress < b.Target {
							break
						}
						logs = append(logs, b.Complete(now))
					}
					if b.Level >= town.MaxLevel {
						b.Target, b.TargetUntil = 0, nil
					}
				}
				row.NewLevel, row.Progress, row.NewTarget = b.Level, b.Progress, b.Target
				report.Buildings = append(report.Buildings, row)
				if err := townrepo.Save(ctx, t, b, now); err != nil {
					return struct{}{}, err
				}
			}
			if err := townrepo.AddLogs(ctx, t, gid, logs); err != nil {
				return struct{}{}, err
			}
		}
		for _, id := range farmIDs {
			g := refunds[id]
			if g <= 0 {
				continue
			}
			farm, err := farms.GetByID(ctx, t, id, true)
			if err != nil {
				return struct{}{}, err
			}
			farm.Gold += g
			if err := a.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return struct{}{}, err
			}
			if err := a.record(ctx, t, farm, rules.EvTownDonate,
				fmt.Sprintf("群組小鎮建造費改成看成員收入：已蓋好的建築依新價格重算，退回多付的 %d 金幣", g),
				rec{GoldDelta: g}); err != nil {
				return struct{}{}, err
			}
		}
		if err := a.audit(ctx, t, actor, TownRepriceAction, "town", nil, map[string]any{
			"buildings": report.Buildings, "refunds": report.Refunds}); err != nil {
			return struct{}{}, err
		}
		if !apply {
			return struct{}{}, errDryRun // 回滾
		}
		return struct{}{}, nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return report, err
}
