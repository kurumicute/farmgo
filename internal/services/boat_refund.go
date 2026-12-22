package services

// 漁船 Lv.1 降價退差額（2026-12-22 使用者要求，Go 版新增）：漁船 Lv.1 從 150,000 降到 50,000，
// 已經買過的玩家依當初實際付的金額（交易紀錄「漁船升到 Lv.1 …」）退回比現在的價格多付的部分。
// 退款沿用 buy_item、金幣為正（抵銷當初的購買，不算經營所得）。整個調整一筆交易，寫 admin_actions（boat_lv1_refund），
// 已經執行過就拒絕再執行。由 cmd/farmgm-tool 的 boat-refund 子指令執行（不加 -apply 時只試算、不寫入）。

import (
	"context"
	"errors"
	"fmt"

	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
)

// BoatRefundAction admin_actions 的 action（同一個資料庫只執行一次）。
const BoatRefundAction = "boat_lv1_refund"

// BoatRefundRow 一座農場的退款。
type BoatRefundRow struct {
	FarmID int64  `json:"farm_id"`
	Name   string `json:"name"`
	Paid   int    `json:"paid"`
	Refund int    `json:"refund"`
}

// BoatRefundReport 退款結果（apply = false 時是試算）。
type BoatRefundReport struct {
	Applied bool            `json:"applied"`
	Price   int             `json:"price"` // 現在的 Lv.1 價格
	Rows    []BoatRefundRow `json:"rows"`
}

// RefundBoatPriceCut 退回漁船 Lv.1 多付的差額（見檔案開頭）。apply = false 時只試算（交易最後回滾）。
func (a *AdminService) RefundBoatPriceCut(ctx context.Context, actor string, apply bool) (BoatRefundReport, error) {
	errDryRun := fmt.Errorf("試算完成")
	var report BoatRefundReport
	_, err := inTx(ctx, a.GameService, func(t *db.Tx) (struct{}, error) {
		price := boat.Price(1)
		report = BoatRefundReport{Applied: apply, Price: price, Rows: []BoatRefundRow{}}
		done, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM admin_actions WHERE action = $1)", BoatRefundAction)
		if err != nil {
			return struct{}{}, err
		}
		if done {
			return struct{}{}, gameerr.Validationf("漁船 Lv.1 的差額已經退過了。")
		}
		rows, err := db.QueryStructs[struct {
			FarmID int64  `db:"farm_id"`
			Name   string `db:"name"`
			Paid   int    `db:"paid"`
		}](ctx, t, `SELECT t.farm_id, f.name, (-sum(t.gold_delta))::bigint AS paid FROM game_transactions t
			JOIN farms f ON f.id = t.farm_id
			WHERE t.event_type = $1 AND t.item_code = $2 AND t.description LIKE '漁船升到 Lv.1 %' AND t.gold_delta < 0
			GROUP BY t.farm_id, f.name ORDER BY t.farm_id`, string(rules.EvBuyItem), boat.ToolCode)
		if err != nil {
			return struct{}{}, err
		}
		for _, r := range rows { // 依 farm_id 由小到大鎖定
			refund := r.Paid - price
			if refund <= 0 {
				continue
			}
			farm, err := farms.GetByID(ctx, t, r.FarmID, true)
			if err != nil {
				return struct{}{}, err
			}
			farm.Gold += refund
			if err := a.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return struct{}{}, err
			}
			if err := a.record(ctx, t, farm, rules.EvBuyItem,
				fmt.Sprintf("漁船 Lv.1 降價到 %d 金幣：退回當初多付的 %d 金幣", price, refund),
				rec{ItemCode: boat.ToolCode, GoldDelta: refund}); err != nil {
				return struct{}{}, err
			}
			report.Rows = append(report.Rows, BoatRefundRow{r.FarmID, r.Name, r.Paid, refund})
		}
		if err := a.audit(ctx, t, actor, BoatRefundAction, "farm", nil, map[string]any{"price": price, "rows": report.Rows}); err != nil {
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
