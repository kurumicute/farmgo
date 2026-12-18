package services

// 借花粉（Go 版新增，2026-12-18，Migration 0058；設計見「玩家市集_流程圖.md」第 10 節）。
//   - 出借的人在種子庫把種子設成「🌸 開放借花粉」並設定謝禮（0～作物基本售價 × 倍率）；每人最多開放幾顆。
//   - 借的人雜交時，父本可以選「和自己有共同群組」的玩家開放的花粉：付謝禮（給出借的人）＋系統手續費。
//     花粉是借用當下的快照（含突變），出借的種子不會被用掉。
//   - 群組範圍：列出時篩選一次，按下確認時在交易裡再查一次雙方是否還有共同群組。
//   - 雜交成功得到新的作物時，出借的人也拿到一顆一模一樣的種子（種子庫滿了就沒有）；兩顆的培育者是借的人，
//     共同培育者是出借的人，所以兩顆都可以育苗。

import (
	"context"
	"fmt"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/market"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/farms"
	labrepo "farmgm/internal/repositories/seedlab"
)

// PollenOfferView 一份可以借的花粉。
type PollenOfferView struct {
	SeedID       int64
	LenderFarmID int64
	Lender       string // 出借的人的農場名稱
	GroupName    string // 共同群組（優先顯示目前群組）
	Seed         LabSeedView
	Fee          int // 謝禮
	SystemFee    int // 系統手續費
	UsedToday    int // 這顆種子今天被借了幾次
	PerDay       int
}

// Total 借用要付的總額。
func (o PollenOfferView) Total() int { return o.Fee + o.SystemFee }

func pollenLoan(ctx context.Context, t *db.Tx, id int64, forUpdate bool) (*models.PollenLoan, error) {
	sql := "SELECT * FROM pollen_loans WHERE id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[models.PollenLoan](ctx, t, sql, id)
}

// pollenSeed 花粉快照當成父本（ID 為 0，不是種子庫裡的種子）。
func pollenSeed(l *models.PollenLoan) *models.LabSeed {
	return &models.LabSeed{CropCode: l.CropCode, GeneGrowth: l.GeneGrowth, GeneYield: l.GeneYield, GeneQuality: l.GeneQuality,
		GeneMutation: l.GeneMutation, Generation: l.Generation, Mutation: l.Mutation, NoClone: l.NoClone,
		Status: models.LabSeedUsed}
}

// sharedGroup 兩位玩家共同加入的群組（優先 prefer）；沒有共同群組時 ok = false。
func sharedGroup(ctx context.Context, t *db.Tx, a, b int64, prefer *int64) (int64, string, bool, error) {
	type row struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	p := int64(0)
	if prefer != nil {
		p = *prefer
	}
	r, err := db.QueryStruct[row](ctx, t, `SELECT g.id, g.name FROM group_members x JOIN group_members y ON y.group_id = x.group_id
		JOIN groups g ON g.id = x.group_id WHERE x.player_id = $1 AND y.player_id = $2 ORDER BY (g.id = $3) DESC, g.id LIMIT 1`, a, b, p)
	if err != nil || r == nil {
		return 0, "", false, err
	}
	return r.ID, r.Name, true, nil
}

// pollenCounts 今天的借用次數：這顆種子被借、借的人借、這一對玩家（雙向）。
func pollenCounts(ctx context.Context, t *db.Tx, seedID, borrower, lender int64, now time.Time) (perSeed, perBorrower, pair int, err error) {
	day := marketDayStart(now)
	err = t.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM pollen_loans WHERE seed_id = $1 AND created_at >= $4),
			(SELECT count(*) FROM pollen_loans WHERE borrower_farm_id = $2 AND created_at >= $4),
			(SELECT count(*) FROM pollen_loans WHERE ((borrower_farm_id = $2 AND lender_farm_id = $3)
				OR (borrower_farm_id = $3 AND lender_farm_id = $2)) AND created_at >= $4)`, seedID, borrower, lender, day).
		Scan(&perSeed, &perBorrower, &pair)
	return
}

// pollenOffers 和 farm 的主人有共同群組的玩家開放的花粉（不含自己；出借的人要有種子實驗室）。
func (s *GameService) pollenOffers(ctx context.Context, t *db.Tx, farm *models.Farm, prefer *int64, _ string, now time.Time) ([]PollenOfferView, error) {
	type row struct {
		models.LabSeed
		Lender   string `db:"lender"`
		Group    string `db:"group_name"`
		Used     int    `db:"used"`
		PlayerID int64  `db:"player_id"`
	}
	p := int64(0)
	if prefer != nil {
		p = *prefer
	}
	rows, err := db.QueryStructs[row](ctx, t, `SELECT s.*, f.name AS lender, f.player_id,
			(SELECT g.name FROM group_members x JOIN group_members y ON y.group_id = x.group_id JOIN groups g ON g.id = x.group_id
				WHERE x.player_id = $1 AND y.player_id = f.player_id ORDER BY (g.id = $2) DESC, g.id LIMIT 1) AS group_name,
			(SELECT count(*)::int FROM pollen_loans l WHERE l.seed_id = s.id AND l.created_at >= $3) AS used
		FROM lab_seeds s JOIN farms f ON f.id = s.farm_id
		WHERE s.pollen_open AND s.status IN ('stored', 'busy') AND f.player_id <> $1
			AND EXISTS (SELECT 1 FROM seed_labs sl WHERE sl.farm_id = f.id)
			AND EXISTS (SELECT 1 FROM group_members x JOIN group_members y ON y.group_id = x.group_id
				WHERE x.player_id = $1 AND y.player_id = f.player_id)
		ORDER BY s.crop_code, s.pollen_fee, s.id`, farm.PlayerID, p, marketDayStart(now))
	if err != nil {
		return nil, err
	}
	cropsByCode, err := s.cropMap(ctx, t)
	if err != nil {
		return nil, err
	}
	cfg := market.Current()
	out := make([]PollenOfferView, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		sv := seedView(&r.LabSeed, cropsByCode)
		out = append(out, PollenOfferView{SeedID: r.ID, LenderFarmID: r.FarmID, Lender: r.Lender, GroupName: r.Group, Seed: sv,
			Fee: r.PollenFee, SystemFee: cfg.PollenSystemCharge(r.PollenFee), UsedToday: r.Used, PerDay: cfg.PollenPerSeedDay})
	}
	views := make([]*LabSeedView, len(out))
	for i := range out {
		views[i] = &out[i].Seed
	}
	return out, s.fillSeedNames(ctx, t, views)
}

// PollenOffers 可以借的花粉（雜交頁的父本選單、市集的「🌸 可借花粉」）。
func (s *GameService) PollenOffers(ctx context.Context, playerID int64) ([]PollenOfferView, error) {
	groupID := s.contextGroupID
	return inTx(ctx, s, func(t *db.Tx) ([]PollenOfferView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		return s.pollenOffers(ctx, t, farm, groupID, "", s.now())
	})
}

// SetPollen 開放或關閉一顆種子借花粉，並設定謝禮。
func (s *GameService) SetPollen(ctx context.Context, playerID, seedID int64, open bool, fee int) (ActionResult, error) {
	if open {
		if err := marketEnabled(); err != nil {
			return ActionResult{}, err
		}
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if _, err := s.lockedLab(ctx, t, farm); err != nil {
			return ActionResult{}, err
		}
		seed, err := labrepo.GetSeed(ctx, t, seedID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if seed == nil || seed.FarmID != farm.ID || (seed.Status != models.LabSeedStored && seed.Status != models.LabSeedBusy) {
			return ActionResult{}, gameerr.NotFoundf("種子庫裡沒有這顆種子。")
		}
		name := s.cropName(ctx, t, seed.CropCode)
		now := s.now()
		if !open {
			if _, err := t.Exec(ctx, "UPDATE lab_seeds SET pollen_open = false, updated_at = $2 WHERE id = $1", seed.ID, now); err != nil {
				return ActionResult{}, err
			}
			return result(txf(ctx, "🌸 %s種子不再開放借花粉（已經借出去的花粉照樣能用）。", name), farm.Gold, 0, "", 0), nil
		}
		if MarketLocked(seed) {
			return ActionResult{}, gameerr.Validationf("%s", MarketLockedReason)
		}
		cfg := market.Current()
		crop, err := crops.ByCode(ctx, t, seed.CropCode, false)
		if err != nil {
			return ActionResult{}, err
		}
		maxFee := 0
		if crop != nil {
			maxFee = cfg.PollenMaxFee(crop.SellPrice)
		}
		if fee < 0 || fee > maxFee {
			return ActionResult{}, gameerr.Validationf("%s的謝禮要在 0–%s 金幣之間（作物基本售價 × %d）。", name, numfmt.Comma(maxFee), cfg.PollenFeeX)
		}
		if !seed.PollenOpen {
			n, _, err := db.QueryValue[int](ctx, t, `SELECT count(*)::int FROM lab_seeds WHERE farm_id = $1 AND pollen_open
				AND status IN ('stored', 'busy')`, farm.ID)
			if err != nil {
				return ActionResult{}, err
			}
			if n >= cfg.PollenOpenMax {
				return ActionResult{}, gameerr.Validationf("最多只能開放 %d 顆種子借花粉，先關掉其他的。", cfg.PollenOpenMax)
			}
		}
		if _, err := t.Exec(ctx, "UPDATE lab_seeds SET pollen_open = true, pollen_fee = $2, updated_at = $3 WHERE id = $1",
			seed.ID, fee, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🌸 %s種子開放借花粉，謝禮 %s 金幣。和你在同一個群組的玩家雜交時可以借用。", name, numfmt.Comma(fee)),
			farm.Gold, 0, "", 0), nil
	})
}

// StartPollenCross 用借來的花粉雜交：母本是自己的種子，父本是 seedID（別人開放的花粉）。
func (s *GameService) StartPollenCross(ctx context.Context, playerID, motherID, seedID int64, resin, herb bool, catalyst string) (ActionResult, error) {
	if err := marketEnabled(); err != nil {
		return ActionResult{}, err
	}
	if catalyst != "" && seedlab.GeneNames[catalyst] == "" {
		return ActionResult{}, gameerr.Validationf("沒有這種基因。")
	}
	prefer := s.contextGroupID
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		me, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		peek, err := labrepo.GetSeed(ctx, t, seedID, false)
		if err != nil {
			return ActionResult{}, err
		}
		if peek == nil || !peek.PollenOpen {
			return ActionResult{}, gameerr.Validationf("這份花粉已經不開放借用了。")
		}
		if peek.FarmID == me.ID {
			return ActionResult{}, gameerr.Validationf("不能借自己的花粉，直接選自己的種子當父本就好。")
		}
		// 依 farm_id 由小到大鎖定雙方農場
		var borrower, lender *models.Farm
		for _, id := range []int64{min(me.ID, peek.FarmID), max(me.ID, peek.FarmID)} {
			f, err := farms.GetByID(ctx, t, id, true)
			if err != nil {
				return ActionResult{}, err
			}
			if id == me.ID {
				borrower = f
			} else {
				lender = f
			}
		}
		if lender == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到出借的玩家。")
		}
		lab, err := s.lockedLab(ctx, t, borrower)
		if err != nil {
			return ActionResult{}, err
		}
		if l, err := labrepo.Get(ctx, t, lender.ID, false); err != nil {
			return ActionResult{}, err
		} else if l == nil {
			return ActionResult{}, gameerr.Validationf("%s還沒有種子實驗室。", lender.Name)
		}
		// 群組範圍：在交易裡再查一次（列出選單之後對方可能退出伺服器）
		groupID, groupName, ok, err := sharedGroup(ctx, t, borrower.PlayerID, lender.PlayerID, prefer)
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.Validationf("你和 %s 已經沒有共同的群組，不能借花粉。", lender.Name)
		}
		pollen, err := labrepo.GetSeed(ctx, t, seedID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if pollen == nil || !pollen.PollenOpen || pollen.FarmID != lender.ID || MarketLocked(pollen) ||
			(pollen.Status != models.LabSeedStored && pollen.Status != models.LabSeedBusy) {
			return ActionResult{}, gameerr.Validationf("這份花粉已經不開放借用了。")
		}
		jobs, err := labrepo.OpenJobs(ctx, t, borrower.ID)
		if err != nil {
			return ActionResult{}, err
		}
		slot := freeSlot(labSlots(borrower, lab), jobs)
		if slot == 0 {
			return ActionResult{}, gameerr.Validationf("研究槽已滿（%d 個），請先領取或等待完成。", labSlots(borrower, lab))
		}
		mother, err := storedSeed(ctx, t, borrower.ID, motherID)
		if err != nil {
			return ActionResult{}, err
		}
		if MarketLocked(mother) {
			return ActionResult{}, gameerr.Validationf("%s", MarketLockedReason)
		}
		now := s.now()
		cfg := market.Current()
		perSeed, perBorrower, pair, err := pollenCounts(ctx, t, pollen.ID, borrower.ID, lender.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		switch {
		case perSeed >= cfg.PollenPerSeedDay:
			return ActionResult{}, gameerr.Validationf("這份花粉今天已經被借 %d 次了（每天最多 %d 次）。", perSeed, cfg.PollenPerSeedDay)
		case perBorrower >= cfg.PollenPerBorrowDay:
			return ActionResult{}, gameerr.Validationf("你今天已經借了 %d 次花粉（每天最多 %d 次）。", perBorrower, cfg.PollenPerBorrowDay)
		case pair >= cfg.PollenPairDay:
			return ActionResult{}, gameerr.Validationf("你和 %s 今天已經借過花粉了（同一對玩家每天最多 %d 次）。", lender.Name, cfg.PollenPairDay)
		}
		fee := pollen.PollenFee
		system := cfg.PollenSystemCharge(fee)
		if borrower.Gold < fee+system {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：謝禮 %s＋手續費 %s，目前只有 %s。",
				numfmt.Comma(fee), numfmt.Comma(system), numfmt.Comma(borrower.Gold))
		}
		plan := seedlab.CrossPlan{Mother: mother.CropCode, Father: pollen.CropCode, Resin: resin, Herb: herb, Catalyst: catalyst}
		code, bp, _ := plan.Result()
		breed := perksOf(borrower).Breed
		bp = breed.Cross(bp)
		duration := breed.Time(plan.Duration())
		known, err := knownHybrids(ctx, t, borrower.ID)
		if err != nil {
			return ActionResult{}, err
		}
		mats := plan.Materials()
		if err := s.removeMaterials(ctx, t, borrower, mats, []string{seedlab.MatResin, seedlab.MatHerb, seedlab.MatCrystal}); err != nil {
			return ActionResult{}, err
		}
		borrower.Gold -= fee + system
		if err := s.saveFarm(ctx, t, borrower, db.C("gold", borrower.Gold)); err != nil {
			return ActionResult{}, err
		}
		if fee > 0 {
			lender.Gold += fee
			if err := s.saveFarm(ctx, t, lender, db.C("gold", lender.Gold)); err != nil {
				return ActionResult{}, err
			}
		}
		loanID, err := db.InsertReturningID(ctx, t, models.TablePollenLoan, db.C("lender_farm_id", lender.ID),
			db.C("borrower_farm_id", borrower.ID), db.C("group_id", groupID), db.C("seed_id", pollen.ID),
			db.C("crop_code", pollen.CropCode), db.C("gene_growth", pollen.GeneGrowth), db.C("gene_yield", pollen.GeneYield),
			db.C("gene_quality", pollen.GeneQuality), db.C("gene_mutation", pollen.GeneMutation), db.C("generation", pollen.Generation),
			db.C("mutation", pollen.Mutation), db.C("no_clone", pollen.NoClone), db.C("fee", fee), db.C("system_fee", system),
			db.C("status", models.PollenOpen), db.C("created_at", now))
		if err != nil {
			return ActionResult{}, err
		}
		if err := labrepo.SetStatus(ctx, t, mother.ID, models.LabSeedBusy, now); err != nil {
			return ActionResult{}, err
		}
		stored := map[string]any{}
		for k, n := range mats {
			stored[k] = n
		}
		if catalyst != "" {
			stored["catalyst"] = catalyst
			delete(stored, seedlab.MatCrystal)
		}
		if _, err := db.InsertReturningID(ctx, t, models.TableLabJob, db.C("farm_id", borrower.ID), db.C("slot", slot),
			db.C("kind", "cross"), db.C("mother_seed_id", mother.ID), db.C("pollen_loan_id", loanID), db.C("materials", stored),
			db.C("started_at", now), db.C("ready_at", now.Add(duration))); err != nil {
			return ActionResult{}, err
		}
		pollenName := s.cropName(ctx, t, pollen.CropCode)
		parents := fmt.Sprintf("%s × %s", s.cropName(ctx, t, mother.CropCode), pollenName)
		desc := txf(ctx, "研究槽 #%d 開始試驗雜交：%s（借用 %s 的花粉）→ ❔ 結果未知", slot, parents, lender.Name)
		if CrossKnown(mother.CropCode, pollen.CropCode, known) {
			desc = txf(ctx, "研究槽 #%d 開始雜交：%s（借用 %s 的花粉）→ %s（成功率 %s%%）", slot, parents, lender.Name,
				s.cropName(ctx, t, code), pctText(bp))
		}
		if err := s.record(ctx, t, borrower, rules.EvPollenFee, truncRunes(fmt.Sprintf("%s，謝禮 %s＋手續費 %s", desc,
			numfmt.Comma(fee), numfmt.Comma(system)), 200), rec{GoldDelta: -(fee + system)}); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, lender, rules.EvPollenReward, truncRunes(fmt.Sprintf("%s（%s）借了你的%s花粉，謝禮 %s",
			borrower.Name, groupName, pollenName, numfmt.Comma(fee)), 200), rec{GoldDelta: fee}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🌸 %s，付了謝禮 %s＋手續費 %s 金幣，%s後完成。", desc, numfmt.Comma(fee), numfmt.Comma(system),
			rules.FormatDuration(int(duration.Seconds()))), borrower.Gold, -(fee + system), "", 0), nil
	})
}

// finishPollen 用借來的花粉雜交完成：記下結果；得到新的作物時出借的人也拿到一顆（種子庫滿了就沒有）。
func (s *GameService) finishPollen(ctx context.Context, t *db.Tx, borrower *models.Farm, loan *models.PollenLoan,
	mother *models.LabSeed, child labrepo.NewSeed, lenderGets bool, now time.Time) (string, error) {
	lender, err := farms.GetByID(ctx, t, loan.LenderFarmID, false)
	if err != nil {
		return "", err
	}
	name := "?"
	if lender != nil {
		name = lender.Name
	}
	note := txf(ctx, "\n🌸 借用 %s 的花粉，共同培育：%s × %s。", name, borrower.Name, name)
	got := false
	if lenderGets && lender != nil {
		capacity, err := s.libraryCap(ctx, t, lender.ID)
		if err != nil {
			return "", err
		}
		n, err := labrepo.CountLibrary(ctx, t, lender.ID)
		if err != nil {
			return "", err
		}
		childName := s.cropName(ctx, t, child.CropCode)
		if lab, err := labrepo.Get(ctx, t, lender.ID, false); err != nil {
			return "", err
		} else if lab != nil && n < capacity {
			copySeed := child
			copySeed.FarmID = lender.ID
			if _, err := labrepo.AddSeed(ctx, t, copySeed, now); err != nil {
				return "", err
			}
			if err := s.registerLabCodex(ctx, t, lender.ID, child.CropCode, now); err != nil {
				return "", err
			}
			got = true
			note += txf(ctx, "%s 也拿到一顆一樣的%s種子。", name, childName)
			if err := s.record(ctx, t, lender, rules.EvSeedLab, truncRunes(fmt.Sprintf("%s 用你的花粉培育出%s，你也拿到一顆", borrower.Name,
				childName), 200), rec{}); err != nil {
				return "", err
			}
		} else {
			note += txf(ctx, "%s 的種子庫滿了，這次沒拿到%s種子。", name, childName)
			if err := s.record(ctx, t, lender, rules.EvSeedLab, truncRunes(fmt.Sprintf("%s 用你的花粉培育出%s，但你的種子庫滿了，這次沒拿到",
				borrower.Name, childName), 200), rec{}); err != nil {
				return "", err
			}
		}
	}
	success := lenderGets
	if _, err := t.Exec(ctx, `UPDATE pollen_loans SET status = 'used', success = $2, lender_got = $3, closed_at = $4 WHERE id = $1`,
		loan.ID, success, got, now); err != nil {
		return "", err
	}
	return note, nil
}

// cancelPollen 取消用借來的花粉的雜交：謝禮與手續費不退。
func cancelPollen(ctx context.Context, t *db.Tx, loanID int64, now time.Time) error {
	_, err := t.Exec(ctx, "UPDATE pollen_loans SET status = 'cancelled', closed_at = $2 WHERE id = $1", loanID, now)
	return err
}

// pollenToday 開放借花粉的種子今天被借了幾次。
func pollenToday(ctx context.Context, t *db.Tx, farmID int64, views []*LabSeedView, now time.Time) error {
	open := false
	for _, v := range views {
		open = open || v.PollenOpen
	}
	if !open {
		return nil
	}
	type row struct {
		SeedID int64 `db:"seed_id"`
		N      int   `db:"n"`
	}
	rows, err := db.QueryStructs[row](ctx, t, `SELECT seed_id, count(*)::int AS n FROM pollen_loans
		WHERE lender_farm_id = $1 AND created_at >= $2 AND seed_id IS NOT NULL GROUP BY seed_id`, farmID, marketDayStart(now))
	if err != nil {
		return err
	}
	for _, r := range rows {
		for _, v := range views {
			if v.ID == r.SeedID {
				v.PollenToday = r.N
			}
		}
	}
	return nil
}

// ---------- 培育者名稱 ----------

// fillSeedNames 填上種子的培育者、育苗者、共同培育者的農場名稱（一次查詢）。
func (s *GameService) fillSeedNames(ctx context.Context, t *db.Tx, views []*LabSeedView) error {
	var ids []int64
	for _, v := range views {
		for _, id := range []int64{v.BreederID, v.ClonerID, v.CoBreederID} {
			if id != 0 {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	type row struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	rows, err := db.QueryStructs[row](ctx, t, "SELECT id, name FROM farms WHERE id = ANY($1)", ids)
	if err != nil {
		return err
	}
	names := make(map[int64]string, len(rows))
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	for _, v := range views {
		v.Breeder, v.Cloner, v.CoBreeder = names[v.BreederID], names[v.ClonerID], names[v.CoBreederID]
	}
	return nil
}
