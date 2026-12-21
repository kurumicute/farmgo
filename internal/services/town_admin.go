package services

// 群組小鎮的捐獻紀錄（Bot）、管理網站的各群組建築一覽與管理員調整（Go 版新增，2026-11-29）。

import (
	"context"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/town"
	"farmgm/internal/repositories/groups"
	townrepo "farmgm/internal/repositories/town"
)

// ---------- 捐獻紀錄（Bot） ----------

// TownRecordsPerPage 捐獻紀錄每頁幾筆。
const TownRecordsPerPage = 10

// TownRecordView 一筆捐款紀錄。
type TownRecordView struct {
	At                time.Time
	Name, Badge       string // 捐款人的農場名稱與名牌 emoji
	Code, Emoji, What string // 建築代碼、圖示與名稱
	Kind              string // upgrade／upkeep
	Amount            int
	Auto              bool
	Mine              bool
}

// TownRecordsView 小鎮的捐獻紀錄頁。
type TownRecordsView struct {
	HasGroup  bool
	GroupName string
	MineOnly  bool // 只看自己的
	Rows      []TownRecordView
	Page      int // 修正後的頁碼（0 起算）
	Pages     int
	Total     int
	MyTotal   int // 自己累計捐了多少（所有群組）
}

// TownRecords 群組的捐款紀錄（新的在前，每頁 TownRecordsPerPage 筆）；mineOnly 時只列自己的。
func (s *GameService) TownRecords(ctx context.Context, playerID int64, page int, mineOnly bool) (TownRecordsView, error) {
	return inTx(ctx, s, func(t *db.Tx) (TownRecordsView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return TownRecordsView{}, err
		}
		v := TownRecordsView{MineOnly: mineOnly, Pages: 1}
		if farm.HomeGroupID == nil {
			return v, nil
		}
		gid := *farm.HomeGroupID
		v.HasGroup = true
		if v.GroupName, err = townGroupName(ctx, t, gid); err != nil {
			return TownRecordsView{}, err
		}
		pts, err := townrepo.Points(ctx, t, farm.ID, false)
		if err != nil {
			return TownRecordsView{}, err
		}
		v.MyTotal = pts.DonatedTotal
		only := int64(0)
		if mineOnly {
			only = farm.ID
		}
		page = max(page, 0)
		rows, total, err := townrepo.Records(ctx, t, gid, only, TownRecordsPerPage, page*TownRecordsPerPage)
		if err != nil {
			return TownRecordsView{}, err
		}
		v.Total = total
		v.Pages = max(1, (total+TownRecordsPerPage-1)/TownRecordsPerPage)
		if page >= v.Pages && total > 0 { // 頁碼超過（例如紀錄變少）：改讀最後一頁
			page = v.Pages - 1
			if rows, _, err = townrepo.Records(ctx, t, gid, only, TownRecordsPerPage, page*TownRecordsPerPage); err != nil {
				return TownRecordsView{}, err
			}
		}
		v.Page = min(page, v.Pages-1)
		for _, r := range rows {
			what, emoji := town.Label(r.Code)
			v.Rows = append(v.Rows, TownRecordView{At: r.CreatedAt, Name: r.Name, Badge: cosmetics.BadgeEmoji(r.Badge), Code: r.Code,
				Emoji: emoji, What: what, Kind: r.Kind, Amount: r.Amount, Auto: r.Auto, Mine: r.FarmID == farm.ID})
		}
		return v, nil
	})
}

// ---------- 管理網站：各群組建築一覽（唯讀） ----------

// TownBuildingJSON 管理網站的一棟建築。
type TownBuildingJSON struct {
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Emoji       string     `json:"emoji"`
	Open        bool       `json:"open"` // 這棟建築目前有沒有開放給玩家
	Level       int        `json:"level"`
	State       string     `json:"state"` // empty／funding／active／stalled
	EffectText  string     `json:"effect_text"`
	ActiveUntil *time.Time `json:"active_until"`
	StallFrom   *time.Time `json:"stall_from"`
	DowngradeAt *time.Time `json:"downgrade_at"`
	Upkeep      int        `json:"upkeep"`
	Progress    int        `json:"progress"`
	Target      int        `json:"target"` // 下一級的目標（已鎖定的或依目前 S 估算；最高等級時 0）
	Locked      bool       `json:"target_locked"`
	TargetUntil *time.Time `json:"target_until"`
	PausedAt    *time.Time `json:"paused_at"` // 投票暫停的時間（2026-12-19；null = 沒有暫停）
}

// TownGroupJSON 管理網站一個群組的小鎮。
type TownGroupJSON struct {
	GroupID      int64              `json:"group_id"`
	Name         string             `json:"name"`
	BaseSales    int                `json:"base_sales"`
	BuildBase    int                `json:"build_base"` // 建造費基準 B：成員昨天的平均收入（2026-12-21）
	Levels       int                `json:"levels"`     // 繁榮度：所有建築的等級總和
	WeekDonated  int                `json:"week_donated"`
	WeekRank     int                `json:"week_rank"`      // 本週目前名次（0 = 本週沒有捐款）
	LastWeekRank int                `json:"last_week_rank"` // 上週繁榮榜名次（0 = 沒有上榜）
	Fund         int                `json:"fund"`           // 共用維護基金（2026-12-19 起所有建築共用）
	TotalUpkeep  int                `json:"total_upkeep"`   // 所有蓋好的建築每 7 天的維護費合計
	FundCap      int                `json:"fund_cap"`       // 共用維護基金的上限
	Buildings    []TownBuildingJSON `json:"buildings"`
}

func townBuildingJSON(b *town.Building, now time.Time) TownBuildingJSON {
	d, _ := town.Find(b.Code)
	return TownBuildingJSON{Code: b.Code, Name: d.Name, Emoji: d.Emoji, Open: town.IsOpen(b.Code), Level: b.Level,
		State: townState(b, now), EffectText: town.EffectText(b.Code, b.Level),
		ActiveUntil: b.ActiveUntil, StallFrom: b.StallFrom, DowngradeAt: b.DowngradeAt(now),
		Upkeep: b.Upkeep(), Progress: b.Progress, Target: b.NextTarget(), Locked: b.Target > 0, TargetUntil: b.TargetUntil,
		PausedAt: b.PausedAt}
}

// townGroupsJSON 依群組整理建築（每個群組列出所有建築，沒有建立的視為 Lv.0）。
func townGroupsJSON(list []*town.Building, names map[int64]string, funds, builds map[int64]int, totals []townrepo.GroupTotal,
	last []townrepo.GroupTotal, now time.Time) []TownGroupJSON {
	byGroup := map[int64]map[string]*town.Building{}
	var order []int64
	for _, b := range list {
		if byGroup[b.GroupID] == nil {
			byGroup[b.GroupID] = map[string]*town.Building{}
			order = append(order, b.GroupID)
		}
		byGroup[b.GroupID][b.Code] = b
	}
	out := make([]TownGroupJSON, 0, len(order))
	for _, gid := range order {
		g := TownGroupJSON{GroupID: gid, Name: names[gid], Fund: funds[gid], BuildBase: builds[gid]}
		all := make([]*town.Building, 0, len(town.Defs))
		for _, d := range town.Defs {
			b := byGroup[gid][d.Code]
			if b == nil {
				b = &town.Building{GroupID: gid, Code: d.Code}
			}
			b.BuildBase = builds[gid]
			if b.BaseSales > g.BaseSales {
				g.BaseSales = b.BaseSales
			}
			g.Levels += b.Level
			g.Buildings = append(g.Buildings, townBuildingJSON(b, now))
			all = append(all, b)
		}
		g.TotalUpkeep, g.FundCap = town.TotalUpkeep(all), town.FundCap(all)
		for i, x := range totals {
			if x.GroupID == gid {
				g.WeekRank, g.WeekDonated = i+1, x.Donated
			}
		}
		for i, x := range last {
			if x.GroupID == gid {
				g.LastWeekRank = i + 1
			}
		}
		out = append(out, g)
	}
	return out
}

// Towns 所有有小鎮建築的群組（依群組 ID）。
func (m *MonitorService) Towns(ctx context.Context) ([]TownGroupJSON, error) {
	now := m.Now()
	week := town.WeekStart(now)
	return readOnlyValue(ctx, m, func(t *db.Tx) ([]TownGroupJSON, error) {
		list, names, err := townrepo.AllBuildings(ctx, t)
		if err != nil {
			return nil, err
		}
		funds, err := townrepo.AllFunds(ctx, t)
		if err != nil {
			return nil, err
		}
		totals, err := townrepo.WeekTotals(ctx, t, week, week.AddDate(0, 0, 7))
		if err != nil {
			return nil, err
		}
		last, err := townrepo.Ranks(ctx, t, week.AddDate(0, 0, -7), 1000)
		if err != nil {
			return nil, err
		}
		builds, err := townrepo.AllMemberIncome(ctx, t, newTownBase(0, now).day.AddDate(0, 0, -1))
		if err != nil {
			return nil, err
		}
		return townGroupsJSON(list, names, funds, builds, totals, last, now), nil
	})
}

// TownRecordJSON 管理網站的一筆捐款。
type TownRecordJSON struct {
	CreatedAt time.Time `json:"created_at"`
	FarmID    int64     `json:"farm_id"`
	FarmName  string    `json:"farm_name"`
	Code      string    `json:"code"`
	Kind      string    `json:"kind"`
	Amount    int       `json:"amount"`
	Auto      bool      `json:"auto"`
}

// TownLogJSON 管理網站的一筆建築動態。
type TownLogJSON struct {
	CreatedAt time.Time `json:"created_at"`
	Code      string    `json:"code"`
	Kind      string    `json:"kind"`
	Level     int       `json:"level"`
}

// TownAutopayJSON 管理網站的一筆自動捐款設定。
type TownAutopayJSON struct {
	FarmID    int64  `json:"farm_id"`
	FarmName  string `json:"farm_name"`
	Code      string `json:"code"`
	WeeklyMax int    `json:"weekly_max"`
}

// TownDetailJSON 管理網站一個群組的小鎮詳情。
type TownDetailJSON struct {
	TownGroupJSON
	Records      []TownRecordJSON  `json:"records"` // 最近 100 筆捐款
	RecordsTotal int               `json:"records_total"`
	Logs         []TownLogJSON     `json:"logs"` // 最近 50 筆動態
	Autopay      []TownAutopayJSON `json:"autopay"`
}

// TownDetail 一個群組的小鎮詳情；群組不存在時回傳 nil。
func (m *MonitorService) TownDetail(ctx context.Context, groupID int64) (*TownDetailJSON, error) {
	now := m.Now()
	week := town.WeekStart(now)
	return readOnlyValue(ctx, m, func(t *db.Tx) (*TownDetailJSON, error) {
		g, err := groups.Get(ctx, t, groupID)
		if err != nil || g == nil {
			return nil, err
		}
		list, err := townrepo.List(ctx, t, groupID, false)
		if err != nil {
			return nil, err
		}
		all := make([]*town.Building, 0, len(town.Defs))
		for _, d := range town.Defs {
			if b := list[d.Code]; b != nil {
				all = append(all, b)
			} else {
				all = append(all, &town.Building{GroupID: groupID, Code: d.Code})
			}
		}
		totals, err := townrepo.WeekTotals(ctx, t, week, week.AddDate(0, 0, 7))
		if err != nil {
			return nil, err
		}
		last, err := townrepo.Ranks(ctx, t, week.AddDate(0, 0, -7), 1000)
		if err != nil {
			return nil, err
		}
		fund, err := townrepo.Fund(ctx, t, groupID)
		if err != nil {
			return nil, err
		}
		build, err := newTownBase(groupID, now).buildBase(ctx, t)
		if err != nil {
			return nil, err
		}
		out := &TownDetailJSON{TownGroupJSON: townGroupsJSON(all, map[int64]string{groupID: g.Name}, map[int64]int{groupID: fund},
			map[int64]int{groupID: build}, totals, last, now)[0],
			Records: []TownRecordJSON{}, Logs: []TownLogJSON{}, Autopay: []TownAutopayJSON{}}
		records, total, err := townrepo.Records(ctx, t, groupID, 0, 100, 0)
		if err != nil {
			return nil, err
		}
		out.RecordsTotal = total
		for _, r := range records {
			out.Records = append(out.Records, TownRecordJSON{r.CreatedAt, r.FarmID, r.Name, r.Code, r.Kind, r.Amount, r.Auto})
		}
		logs, err := townrepo.Logs(ctx, t, groupID, time.Time{}, now.Add(time.Second), 50)
		if err != nil {
			return nil, err
		}
		for _, l := range logs {
			out.Logs = append(out.Logs, TownLogJSON{l.CreatedAt, l.Code, l.Kind, l.Level})
		}
		autopay, err := townrepo.AutopayNamed(ctx, t, groupID)
		if err != nil {
			return nil, err
		}
		for _, a := range autopay {
			out.Autopay = append(out.Autopay, TownAutopayJSON{a.FarmID, a.FarmName, a.Code, a.WeeklyMax})
		}
		return out, nil
	})
}

// ---------- 管理網站：調整建築 ----------

// TownAdjust 管理員調整一棟建築（nil 表示不改）。
type TownAdjust struct {
	Level    *int     // 0～10；改等級時清除升級募集的目標（進度保留）
	RunHours *float64 // 從現在起運轉幾小時（0 = 立刻停工，從現在開始算降級）；Lv.0 時不能設定
	Fund     *int     // 群組的共用維護基金（所有建築共用，改這棟時一起改）
	Progress *int     // 升級募集進度
	Paused   *bool    // 暫停（true）或恢復（false），同投票通過；這棟建築的票一起清空（2026-12-19）
	Reason   string
}

func townSnapshot(b *town.Building, fund int) map[string]any {
	return map[string]any{"level": b.Level, "active_until": b.ActiveUntil, "fund": fund, "progress": b.Progress, "paused_at": b.PausedAt}
}

// AdjustTownBuilding 管理員調整群組小鎮的一棟建築（寫入管理操作紀錄）。
func (a *AdminService) AdjustTownBuilding(ctx context.Context, actor string, groupID int64, code string, in TownAdjust) (TownBuildingJSON, error) {
	if _, ok := town.Find(code); !ok {
		return TownBuildingJSON{}, gameerr.NotFoundf("沒有「%s」這棟建築。", code)
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return TownBuildingJSON{}, err
	}
	switch {
	case in.Level == nil && in.RunHours == nil && in.Fund == nil && in.Progress == nil && in.Paused == nil:
		return TownBuildingJSON{}, gameerr.Validationf("沒有要調整的項目。")
	case in.Level != nil && (*in.Level < 0 || *in.Level > town.MaxLevel):
		return TownBuildingJSON{}, gameerr.Validationf("等級要在 0～%d 之間。", town.MaxLevel)
	case in.RunHours != nil && (*in.RunHours < 0 || *in.RunHours > 24*365):
		return TownBuildingJSON{}, gameerr.Validationf("運轉時間要在 0～8,760 小時之間。")
	case in.Fund != nil && (*in.Fund < 0 || *in.Fund > 1_000_000_000_000):
		return TownBuildingJSON{}, gameerr.Validationf("維護基金要在 0～1,000,000,000,000 之間。")
	case in.Progress != nil && (*in.Progress < 0 || *in.Progress > 1_000_000_000_000):
		return TownBuildingJSON{}, gameerr.Validationf("升級募集進度要在 0～1,000,000,000,000 之間。")
	}
	return inTx(ctx, a.GameService, func(t *db.Tx) (TownBuildingJSON, error) {
		g, err := groups.Get(ctx, t, groupID)
		if err != nil {
			return TownBuildingJSON{}, err
		}
		if g == nil {
			return TownBuildingJSON{}, gameerr.NotFoundf("找不到群組 #%d。", groupID)
		}
		now := a.now()
		fund, err := townrepo.LockFund(ctx, t, groupID, now)
		if err != nil {
			return TownBuildingJSON{}, err
		}
		b, err := townrepo.Lock(ctx, t, groupID, code, now)
		if err != nil {
			return TownBuildingJSON{}, err
		}
		if err := newTownBase(groupID, now).refresh(ctx, t, b); err != nil {
			return TownBuildingJSON{}, err
		}
		before := townSnapshot(b, fund)
		if in.Level != nil && *in.Level != b.Level {
			b.Level = *in.Level
			b.Target, b.TargetUntil = 0, nil
			if b.Level == 0 {
				b.ActiveUntil, b.StallFrom = nil, nil
			}
		}
		if in.RunHours != nil {
			if b.Level == 0 {
				return TownBuildingJSON{}, gameerr.Validationf("Lv.0 的建築不能設定運轉時間。")
			}
			until := now.Add(time.Duration(*in.RunHours * float64(time.Hour)))
			b.ActiveUntil = &until
			b.StallFrom = nil
			if *in.RunHours == 0 { // 立刻停工，從現在開始算降級
				b.StallFrom = &until
			}
		}
		if in.Fund != nil {
			fund = *in.Fund
			if err := townrepo.SaveFund(ctx, t, groupID, fund, now); err != nil {
				return TownBuildingJSON{}, err
			}
		}
		if in.Progress != nil {
			b.Progress = *in.Progress
		}
		var logs []town.Log
		if in.Paused != nil && *in.Paused != b.Paused() {
			if b.Level == 0 {
				return TownBuildingJSON{}, gameerr.Validationf("Lv.0 的建築不能暫停。")
			}
			if *in.Paused {
				logs = append(logs, b.Pause(now))
			} else {
				logs = append(logs, b.Resume(now))
				logs = append(logs, town.Settle(b, &fund, now)...)
				if err := townrepo.SaveFund(ctx, t, groupID, fund, now); err != nil {
					return TownBuildingJSON{}, err
				}
			}
			if err := townrepo.ClearVotes(ctx, t, groupID, code); err != nil {
				return TownBuildingJSON{}, err
			}
		}
		if err := townrepo.Save(ctx, t, b, now); err != nil {
			return TownBuildingJSON{}, err
		}
		if err := townrepo.AddLogs(ctx, t, groupID, logs); err != nil {
			return TownBuildingJSON{}, err
		}
		details := withReason(map[string]any{"code": code, "before": before, "after": townSnapshot(b, fund)}, reason)
		if err := a.audit(ctx, t, actor, "adjust_town_building", "town", &groupID, details); err != nil {
			return TownBuildingJSON{}, err
		}
		return townBuildingJSON(b, now), nil
	})
}
