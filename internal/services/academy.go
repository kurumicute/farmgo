package services

// 農業學院（Go 版新增，2026-12-11，Migration 0056；規則與數值在 game/academy）。
//
// 等級在 farms 的四個欄位，研究位是 academy_research（每座農場最多 1 列），大師技能的冷卻存在 farm_tools 的 settings。
// 其他服務（收成、動物、加工、釣魚）用 perksOf(farm) 取得目前生效的效果，擲骰一律用 s.academyHit。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/inventory"
	labrepo "farmgm/internal/repositories/seedlab"
	"farmgm/internal/repositories/titles"
)

// academyEventID 學院・種植（品質、突變、售價提升）的虛擬活動 ID（負數；天氣 -1、委託板 -2～-4、合作訂單 -5～-7、小鎮 -10～-13）。
const academyEventID int64 = -20

// academyTitleSource 農學博士稱號的來源。
const academyTitleSource = "academy"

// academyColumns 路線 → farms 的欄位（固定清單，不接受外部輸入當欄位名稱）。
var academyColumns = map[string]string{academy.Plant: "academy_plant", academy.Ranch: "academy_ranch",
	academy.Craft: "academy_craft", academy.Fish: "academy_fish", academy.Breed: "academy_breed"}

func academyLevels(f *models.Farm) academy.Levels {
	return academy.Levels{Plant: f.AcademyPlant, Ranch: f.AcademyRanch, Craft: f.AcademyCraft, Fish: f.AcademyFish, Breed: f.AcademyBreed}
}

// perksOf 這座農場目前生效的學院效果。
func perksOf(f *models.Farm) academy.Perks { return academy.Current().Perks(academyLevels(f)) }

// academyHit 機率 pct% 有沒有中；pct 是 0 時不擲骰（沒有學院的農場不消耗亂數）。
func (s *GameService) academyHit(pct int) bool { return pct > 0 && academy.Hit(pct, s.AcademyRng()) }

// academyEvent 種植 Lv.10、20、25 的品質、突變與售價提升：做成虛擬活動，和活動、天氣、小鎮共用上限；沒有時 nil。
func academyEvent(farm *models.Farm) *eventrules.Event {
	p := perksOf(farm)
	if p.QualityBP == 0 && p.MutationBP == 0 && p.SellPct == 0 {
		return nil
	}
	return &eventrules.Event{ID: academyEventID, Name: "農業學院・種植", Description: "種下的作物品質與突變機率、作物售價提高", SellPricePct: 100 + p.SellPct,
		QualityBonusBP: p.QualityBP, MutationBonusBP: p.MutationBP, ScheduleType: "once", Enabled: true, CreatedBy: "academy"}
}

// academyHarvestPct 學院・種植的收成加成 %：和活動的收成加成（eventPct）合計不超過上限。
func academyHarvestPct(p academy.Perks, eventPct int) int {
	return max(0, min(p.HarvestPct, balance.EventMaxHarvestBonusPct-eventPct))
}

// basketCapacity 這座農場的魚簍容量（升級等級、釣魚設定的基本容量、學院「大魚簍」）。
func basketCapacity(farm *models.Farm, base int) int {
	return autofish.BasketCapacity(farm.FishBasketLevel, base) + perksOf(farm).BasketPlus
}

// academyAnimal 健康牧群、省飼料後的動物種類（回傳副本；沒有效果時原樣）。
func academyAnimal(farm *models.Farm, at models.AnimalType) models.AnimalType {
	p := perksOf(farm)
	at.FeedCost, at.CycleSeconds = p.FeedCost(at.FeedCost), p.CycleSeconds(at.CycleSeconds)
	return at
}

// academyAnimals 同 academyAnimal，整張表（目錄快取是共用的，不能直接改）。
func academyAnimals(farm *models.Farm, types map[string]models.AnimalType) map[string]models.AnimalType {
	if p := perksOf(farm); p.FeedPct == 0 && p.CyclePct == 0 {
		return types
	}
	out := make(map[string]models.AnimalType, len(types))
	for code, at := range types {
		out[code] = academyAnimal(farm, at)
	}
	return out
}

// giveExtra 特效送的 1 個物品：放不下時不給（回傳 false），不影響原本的操作。
func (s *GameService) giveExtra(ctx context.Context, t *db.Tx, farm *models.Farm, code string, qty int) (bool, error) {
	return s.giveExtraQ(ctx, t, farm, code, qty, "normal")
}

// giveExtraQ 同 giveExtra，指定品質（加工品與退回的原料，2026-12-23）。
func (s *GameService) giveExtraQ(ctx context.Context, t *db.Tx, farm *models.Farm, code string, qty int, quality string) (bool, error) {
	if err := s.ensureItemSpace(ctx, t, farm, code, qty); err != nil {
		if gameerr.Is(err, gameerr.WarehouseFull) {
			return false, nil
		}
		return false, err
	}
	if err := inventory.Add(ctx, t, farm.ID, code, qty, quality, "none"); err != nil {
		return false, err
	}
	if !inventory.IsMaterial(code) {
		t.Adjust(warehouseUsedKey{farm.ID}, qty)
	}
	return true, nil
}

// extraNote 附加在訊息後面的學院特效，例如「（🎓 多 1 份、化肥 +1）」。
func extraNote(ctx context.Context, extra []string) string {
	if len(extra) == 0 {
		return ""
	}
	return txf(ctx, "（🎓 %s）", strings.Join(extra, txt(ctx, "、")))
}

func lockedAcademy(ctx context.Context, t *db.Tx, farmID int64, lock bool) (*models.FarmTool, academy.State, error) {
	tool, err := settingsTool(ctx, t, farmID, academy.ToolCode, lock)
	if err != nil {
		return nil, academy.State{}, err
	}
	return tool, academy.Parse(toolSettings(tool)), nil
}

// ---------- 研究 ----------

// academyJob 研究位（academy_research 的一列）。
type academyJob struct {
	FarmID      int64     `db:"farm_id"`
	Branch      string    `db:"branch"`
	TargetLevel int       `db:"target_level"`
	Price       int64     `db:"price"`
	StartedAt   time.Time `db:"started_at"`
	ReadyAt     time.Time `db:"ready_at"`
}

func academyResearch(ctx context.Context, t *db.Tx, farmID int64, lock bool) (*academyJob, error) {
	sql := "SELECT farm_id, branch, target_level::int AS target_level, price, started_at, ready_at FROM academy_research WHERE farm_id = $1"
	if lock {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[academyJob](ctx, t, sql, farmID)
}

// AcademyJobView 進行中的研究。
type AcademyJobView struct {
	Branch    string
	Target    int
	StartedAt time.Time
	ReadyAt   time.Time
	Ready     bool
}

// AcademyView 學院頁。
type AcademyView struct {
	Now      time.Time
	Enabled  bool
	Level    int
	MinLevel int
	Gold     int
	Levels   academy.Levels
	Job      *AcademyJobView
	Have     map[string]int // 素材代碼 → 持有數量
	Glasses  int            // 加速沙漏
	LabBuilt bool           // 建造了種子實驗室（植物育種家要先建造才能研究）
	// 大師技能（還沒學會時 Perks.Feast／Tide 是 false）
	Perks       academy.Perks
	FeastReady  time.Time // 可以再發動的時間（零值 = 沒發動過）
	FeastPlots  int       // 現在成熟的格數
	FeastTotal  int       // 預估收成數量（×倍數，不含貓咪加成）
	FeastSpace  int       // 倉庫剩餘空間
	AutoHarvest bool      // 開著自動收割機（或「改」，會先把作物收走）
	FeastHold   bool      // 自動收割機把作物留給豐收祭（2026-12-22）
	TideReady   time.Time
	TideEnd     time.Time // 大漁汛進行中時的結束時間（沒有進行中是零值）
}

// Academy 學院頁的資料。
func (s *GameService) Academy(ctx context.Context, playerID int64) (AcademyView, error) {
	return inTx(ctx, s, func(t *db.Tx) (AcademyView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return AcademyView{}, err
		}
		c, now := academy.Current(), s.now()
		v := AcademyView{Now: now, Enabled: c.Enabled, Level: farm.Level, MinLevel: c.MinLevel, Gold: farm.Gold,
			Levels: academyLevels(farm), Perks: perksOf(farm), Have: map[string]int{}}
		job, err := academyResearch(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		if job != nil {
			v.Job = &AcademyJobView{Branch: job.Branch, Target: job.TargetLevel, StartedAt: job.StartedAt, ReadyAt: job.ReadyAt, Ready: !now.Before(job.ReadyAt)}
		}
		list, err := inventory.ListItems(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		for _, it := range list {
			if it.Quality == "normal" && it.Mutation == "none" && inventory.IsMaterial(it.ItemCode) {
				v.Have[it.ItemCode] += it.Quantity
			}
		}
		v.Glasses = v.Have[balance.ItemHourglass]
		if v.LabBuilt, err = hasSeedLab(ctx, t, farm.ID); err != nil {
			return v, err
		}
		if !v.Perks.Feast && !v.Perks.Tide {
			return v, nil
		}
		_, st, err := lockedAcademy(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		v.FeastReady, v.TideReady = c.FeastReadyAt(st), c.TideReadyAt(st)
		if c.TideOn(st, now) {
			v.TideEnd = c.TideEnd(st)
		}
		if v.Perks.Feast {
			if err := t.QueryRow(ctx, `SELECT count(*)::int, coalesce(sum(remaining_quantity), 0)::int FROM farm_plots
				WHERE farm_id = $1 AND crop_type_id IS NOT NULL AND ready_at <= $2 AND ready_at > $3`,
				farm.ID, now, now.Add(-time.Duration(balance.WitherSeconds)*time.Second)).Scan(&v.FeastPlots, &v.FeastTotal); err != nil {
				return v, err
			}
			v.FeastTotal *= c.FeastMult
			used, err := inventory.TotalQuantity(ctx, t, farm.ID)
			if err != nil {
				return v, err
			}
			v.FeastSpace = max(0, farm.WarehouseCapacity-used)
			v.FeastHold = st.FeastHold
			for _, code := range []string{balance.MachineAutoHarvester, balance.ToolAutoHarvesterPlus} {
				on, err := s.toolEnabled(ctx, t, farm.ID, code)
				if err != nil {
					return v, err
				}
				v.AutoHarvest = v.AutoHarvest || on
			}
		}
		return v, nil
	})
}

// academyNeedText 素材清單，例如「木材 5、藥草 3」。
func academyNeedText(ctx context.Context, list []academy.Material) string {
	parts := make([]string, len(list))
	for i, m := range list {
		parts[i] = fmt.Sprintf("%s %d", txt(ctx, ItemName(m.Code, nil)), m.Qty)
	}
	return strings.Join(parts, txt(ctx, "、"))
}

// hasSeedLab 這座農場有沒有建造種子實驗室。
func hasSeedLab(ctx context.Context, t *db.Tx, farmID int64) (bool, error) {
	lab, err := labrepo.Get(ctx, t, farmID, false)
	return lab != nil, err
}

// StartResearch 開始研究 branch 到第 target 級（必須剛好是下一級，避免舊畫面重複按）：金幣與素材在同一筆交易扣除，缺一樣就都不扣。
func (s *GameService) StartResearch(ctx context.Context, playerID int64, branch string, target int) (ActionResult, error) {
	if !academy.ValidBranch(branch) {
		return ActionResult{}, gameerr.Validationf("沒有這條研究路線。")
	}
	c := academy.Current()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !c.Enabled {
			return ActionResult{}, gameerr.Validationf("農業學院目前暫停招生，已經學會的效果不受影響。")
		}
		if farm.Level < c.MinLevel {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能研究（目前 Lv.%d）。", c.MinLevel, farm.Level)
		}
		job, err := academyResearch(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if job != nil {
			return ActionResult{}, gameerr.Validationf("研究位正在使用中，先領取目前的研究。")
		}
		b, cur := academy.Branches[branch], academyLevels(farm).Of(branch)
		if branch == academy.Breed {
			if built, err := hasSeedLab(ctx, t, farm.ID); err != nil {
				return ActionResult{}, err
			} else if !built {
				return ActionResult{}, gameerr.Validationf("要先建造種子實驗室，才能研究%s。", b.Name)
			}
		}
		if cur >= academy.MaxLevel {
			return ActionResult{}, gameerr.Validationf("%s已經是最高等級 Lv.%d。", b.Name, cur)
		}
		if target != cur+1 {
			return ActionResult{}, gameerr.Validationf("%s目前是 Lv.%d，請重新整理後再開始研究。", b.Name, cur)
		}
		price, needs := c.Price(target), c.Needs(branch, target)
		var lack []string
		if farm.Gold < price {
			lack = append(lack, txf(ctx, "金幣（需要 %s，只有 %s）", numfmt.Comma(price), numfmt.Comma(farm.Gold)))
		}
		codes := make([]string, len(needs))
		for i, m := range needs {
			codes[i] = m.Code
		}
		have, err := inventory.Quantities(ctx, t, farm.ID, codes)
		if err != nil {
			return ActionResult{}, err
		}
		for _, m := range needs {
			if have[m.Code] < m.Qty {
				lack = append(lack, txf(ctx, "%s（需要 %d，只有 %d）", txt(ctx, ItemName(m.Code, nil)), m.Qty, have[m.Code]))
			}
		}
		if len(lack) > 0 {
			code := gameerr.InsufficientItems
			if farm.Gold < price {
				code = gameerr.InsufficientGold
			}
			return ActionResult{}, gameerr.New(code, "還不能研究%s Lv.%d，缺少：%s。素材可以到「⛰️ 山洞」探險取得。", b.Name, target, strings.Join(lack, txt(ctx, "、")))
		}
		for _, m := range needs {
			if ok, err := inventory.Remove(ctx, t, farm.ID, m.Code, m.Qty, "normal", "none"); err != nil {
				return ActionResult{}, err
			} else if !ok {
				return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "素材不足。")
			}
		}
		now := s.now()
		ready := now.Add(c.Duration(target))
		if _, err := t.Exec(ctx, `INSERT INTO academy_research (farm_id, branch, target_level, price, started_at, ready_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, farm.ID, branch, target, price, now, ready); err != nil {
			return ActionResult{}, err
		}
		farm.Gold -= price
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("學院研究：%s Lv.%d，金幣 -%d", b.Name, target, price)
		if len(needs) > 0 {
			desc += "、" + academyNeedText(context.Background(), needs)
		}
		if err := s.record(ctx, t, farm, rules.EvAcademyResearch, truncRunes(desc, 200), rec{GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🎓 開始研究%s Lv.%d，%s後完成。", b.Emoji+txt(ctx, b.Name), target, DurationLang(i18n.LangOf(ctx), int(c.Duration(target).Seconds()), false))
		if len(needs) > 0 {
			msg += txf(ctx, "\n用掉素材：%s", academyNeedText(ctx, needs))
		}
		return result(msg+GoldChangeLang(i18n.LangOf(ctx), farm.Gold, -price), farm.Gold, -price, "", 0), nil
	})
}

// NodeText 技能樹節點的說明（玩家的語言）。
func NodeText(lang string, n academy.Node) string {
	return n.Emoji + " " + i18n.Text(lang, n.Name) + i18n.Text(lang, "：") + i18n.Sprintf(lang, n.Desc, n.Args...)
}

// ClaimResearch 領取完成的研究：那條路線升 1 級，立刻生效；到 5 的倍數時說明解鎖的特效，四條都滿級時給稱號。
func (s *GameService) ClaimResearch(ctx context.Context, playerID int64) (ActionResult, error) {
	c := academy.Current()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		job, err := academyResearch(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		if job == nil {
			return ActionResult{}, gameerr.Validationf("目前沒有研究可以領取。")
		}
		now := s.now()
		if now.Before(job.ReadyAt) {
			return ActionResult{}, gameerr.Validationf("研究還沒完成，還需要 %s。", rules.FormatDuration(rules.RemainingSeconds(&job.ReadyAt, now)))
		}
		col, ok := academyColumns[job.Branch]
		if !ok {
			return ActionResult{}, fmt.Errorf("未知的研究路線 %q", job.Branch)
		}
		before := academyLevels(farm)
		switch job.Branch {
		case academy.Plant:
			farm.AcademyPlant = job.TargetLevel
		case academy.Ranch:
			farm.AcademyRanch = job.TargetLevel
		case academy.Craft:
			farm.AcademyCraft = job.TargetLevel
		case academy.Fish:
			farm.AcademyFish = job.TargetLevel
		case academy.Breed:
			farm.AcademyBreed = job.TargetLevel
		}
		if _, err := t.Exec(ctx, "DELETE FROM academy_research WHERE farm_id = $1", farm.ID); err != nil {
			return ActionResult{}, err
		}
		if err := s.saveFarm(ctx, t, farm, db.C(col, job.TargetLevel)); err != nil {
			return ActionResult{}, err
		}
		b := academy.Branches[job.Branch]
		if err := s.record(ctx, t, farm, rules.EvAcademyResearch, fmt.Sprintf("學院研究完成：%s升到 Lv.%d", b.Name, job.TargetLevel), rec{}); err != nil {
			return ActionResult{}, err
		}
		format, args := c.LevelText(job.Branch, job.TargetLevel)
		msg := txf(ctx, "🎓 %s升到 **Lv.%d**！目前：%s", b.Emoji+txt(ctx, b.Name), job.TargetLevel, txf(ctx, format, args...))
		for _, n := range c.NodesAt(job.Branch, job.TargetLevel) {
			msg += txf(ctx, "\n✨ 解鎖 %s", NodeText(i18n.LangOf(ctx), n))
		}
		if after := academyLevels(farm); after.Doctor() && !before.Doctor() {
			if err := titles.Grant(ctx, t, farm.ID, academy.DoctorTitle, academyTitleSource, now); err != nil {
				return ActionResult{}, err
			}
			msg += txf(ctx, "\n👑 四條路線全部滿級！獲得稱號「%s」，技能樹上的機率特效全部 ×%d。", academy.DoctorTitle, c.DoctorMult)
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// ---------- 大師技能 ----------

// HarvestFeast 豐收祭（種植 Lv.30）：立刻收成所有成熟的作物，數量 ×FeastMult。
// 沒有成熟的作物、或倉庫放不下全部時整筆回滾：不收成，也不算用掉次數。
func (s *GameService) HarvestFeast(ctx context.Context, playerID int64) (ActionResult, error) {
	c := academy.Current()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !perksOf(farm).Feast {
			return ActionResult{}, gameerr.Validationf("種植研究到 Lv.%d 才能發動豐收祭。", academy.MaxLevel)
		}
		tool, st, err := lockedAcademy(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if at := c.FeastReadyAt(st); now.Before(at) {
			return ActionResult{}, gameerr.Validationf("豐收祭還在冷卻中，還需要 %s。", rules.FormatDuration(rules.RemainingSeconds(&at, now)))
		}
		plots, err := s.plotsInState(ctx, t, farm, rules.PlotReady)
		if err != nil {
			return ActionResult{}, err
		}
		if len(plots) == 0 {
			return ActionResult{}, gameerr.Validationf("目前沒有成熟的作物，豐收祭沒有發動，也不算用掉次數。")
		}
		var details []HarvestDetail
		total, record := 0, ""
		if err := t.Bulk(ctx, func() error {
			for i, plot := range plots {
				crop, err := crops.Get(ctx, t, *plot.CropTypeID)
				if err != nil {
					return err
				}
				_, quantity, _, err := s.harvestLocked(ctx, t, farm, plot, crop, &details, harvestFeast)
				if gameerr.Is(err, gameerr.WarehouseFull) {
					rest := 0
					for _, p := range plots[i:] {
						rest += *p.RemainingQuantity * c.FeastMult
					}
					used, err := inventory.TotalQuantity(ctx, t, farm.ID)
					if err != nil {
						return err
					}
					return gameerr.New(gameerr.WarehouseFull, "倉庫放不下全部的收成，至少還要再清出 %d 個位置。豐收祭沒有發動，也不算用掉次數。",
						max(1, rest-(farm.WarehouseCapacity-used)))
				}
				if err != nil {
					return err
				}
				total += quantity
			}
			var err error
			record, err = s.recordNote(ctx, t, farm, "harvest_quantity", total)
			return err
		}); err != nil {
			return ActionResult{}, err
		}
		st.FeastAt = &now
		if err := saveSettingsTool(ctx, t, farm.ID, tool, academy.ToolCode, st.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		auto, err := s.autoPlant(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🎆 豐收祭！所有成熟的作物收成數量 ×%d\n", c.FeastMult) + HarvestSummaryLang(i18n.LangOf(ctx), details) + record
		if auto != "" {
			msg += "\n" + strings.TrimSpace(auto)
		}
		return result(msg, farm.Gold, 0, "", total), nil
	})
}

// feastHolding 自動收割機現在要不要把成熟的作物留給豐收祭（2026-12-22）：玩家開了「留給豐收祭」、而且豐收祭可以發動。
// 發動之後進入冷卻，自動收割機就照常收成，不用再改設定。
func feastHolding(farm *models.Farm, st academy.State, now time.Time) bool {
	return st.FeastHold && perksOf(farm).Feast && !now.Before(academy.Current().FeastReadyAt(st))
}

// SetFeastHold 設定自動收割機要不要把作物留給豐收祭。
func (s *GameService) SetFeastHold(ctx context.Context, playerID int64, on bool) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !perksOf(farm).Feast {
			return ActionResult{}, gameerr.Validationf("種植研究到 Lv.%d 才能發動豐收祭。", academy.MaxLevel)
		}
		tool, st, err := lockedAcademy(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		st.FeastHold = on
		if err := saveSettingsTool(ctx, t, farm.ID, tool, academy.ToolCode, st.Encode(), s.now()); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🚜 自動收割機照常收成，不再留給豐收祭。")
		if on {
			msg = txt(ctx, "🎆 豐收祭可以發動時，自動收割機會先把成熟的作物留在田裡（放到乾枯的還是會收，不會浪費）；發動後自動恢復收成。")
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// StartTide 大漁汛（釣魚 Lv.30）：TideMinutes 分鐘內拋竿的手動釣魚不會出現普通魚。
func (s *GameService) StartTide(ctx context.Context, playerID int64) (ActionResult, error) {
	c := academy.Current()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if !perksOf(farm).Tide {
			return ActionResult{}, gameerr.Validationf("釣魚研究到 Lv.%d 才能發動大漁汛。", academy.MaxLevel)
		}
		tool, st, err := lockedAcademy(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		if c.TideOn(st, now) {
			return ActionResult{}, gameerr.Validationf("大漁汛正在進行中。")
		}
		if at := c.TideReadyAt(st); now.Before(at) {
			return ActionResult{}, gameerr.Validationf("大漁汛還在冷卻中，還需要 %s。", rules.FormatDuration(rules.RemainingSeconds(&at, now)))
		}
		st.TideAt = &now
		if err := saveSettingsTool(ctx, t, farm.ID, tool, academy.ToolCode, st.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🌊 大漁汛開始！%d 分鐘內手動釣魚不會出現普通魚。這段期間拋竿釣到的魚不算週末釣魚大賽的成績。", c.TideMinutes),
			farm.Gold, 0, "", 0), nil
	})
}

// tideCovers 拋竿的時間 at 是不是在大漁汛期間。
func (s *GameService) tideCovers(ctx context.Context, t *db.Tx, farm *models.Farm, at time.Time) (bool, error) {
	if !perksOf(farm).Tide {
		return false, nil
	}
	_, st, err := lockedAcademy(ctx, t, farm.ID, false)
	return err == nil && academy.Current().TideOn(st, at), err
}

// ---------- 加工 ----------

// craftExtras 領取加工品時的學院特效：多 1 份、退回原料、每天第一次領取送沙漏（2026-12-22 起自動加工機領取也算：
// 開著自動領取時，加工品一完成就被領走，原本永遠拿不到）。回傳多給的成品數量與說明。
// 只有加工設施的配方才有（培育器培育稀有種子不算）；auto = 自動加工機領取。
func (r *RanchService) craftExtras(ctx context.Context, t *db.Tx, farm *models.Farm, order *models.CraftOrder, names map[string]string,
	auto bool, now time.Time) (int, []string, error) {
	p := perksOf(farm)
	if _, ok := balance.Recipes[order.RecipeCode]; !ok || (auto && !p.CraftMachine) {
		return 0, nil, nil
	}
	var extra []string
	bonus, rolls := 0, 1
	if order.Quantity >= balance.CraftMaxQuantity {
		rolls += p.FullRolls
	}
	for range rolls {
		if r.academyHit(p.CraftPct) {
			bonus += order.OutputQuantity / max(1, order.Quantity)
		}
	}
	if bonus > 0 {
		ok, err := r.giveExtraQ(ctx, t, farm, order.OutputCode, bonus, order.Quality)
		if err != nil {
			return 0, nil, err
		}
		if ok {
			extra = append(extra, txf(ctx, "多得 %d 個", bonus))
		} else {
			bonus = 0
		}
	}
	if len(order.Inputs) > 0 && r.academyHit(p.RefundPct) {
		codes := make([]string, 0, len(order.Inputs))
		for code := range order.Inputs {
			codes = append(codes, code)
		}
		slices.Sort(codes)
		code := codes[min(len(codes)-1, int(r.AcademyRng()*float64(len(codes))))]
		if ok, err := r.giveExtraQ(ctx, t, farm, code, 1, inputQuality(code, order.Quality)); err != nil {
			return 0, nil, err
		} else if ok {
			extra = append(extra, txf(ctx, "退回原料 %s +1", txt(ctx, ItemName(code, names))))
		}
	}
	if p.GlassPerDay > 0 {
		tool, st, err := lockedAcademy(ctx, t, farm.ID, true)
		if err != nil {
			return 0, nil, err
		}
		if n := st.GlassLeft(p.GlassPerDay, now); n > 0 {
			ok, err := r.giveExtra(ctx, t, farm, balance.ItemHourglass, n)
			if err != nil {
				return 0, nil, err
			}
			if ok { // 放不下時不送，當天清出空間後仍可再領
				st.GlassDay, st.GlassN = academy.Day(now), p.GlassPerDay
				if err := saveSettingsTool(ctx, t, farm.ID, tool, academy.ToolCode, st.Encode(), now); err != nil {
					return 0, nil, err
				}
				extra = append(extra, txf(ctx, "加速沙漏 +%d", n))
			}
		}
	}
	return bonus, extra, nil
}

// pickLine 新訂單排進比較早空下來的生產線：回傳線號、開始時間、那條線上的最後一張訂單（空著時 nil）。
func pickLine(active []models.CraftOrder, lines int, now time.Time) (int, time.Time, *models.CraftOrder) {
	line, start := 1, time.Time{}
	var after *models.CraftOrder
	for n := 1; n <= lines; n++ {
		end, last := now, (*models.CraftOrder)(nil)
		for i := range active {
			if active[i].Line == n && active[i].ReadyAt.After(end) {
				end, last = active[i].ReadyAt, &active[i]
			}
		}
		if n == 1 || end.Before(start) {
			line, start, after = n, end, last
		}
	}
	return line, start, after
}
