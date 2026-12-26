package services

// 群組小鎮（Go 版新增，2026-11-29，Migration 0050；設計見「群組小鎮_流程圖.md」，規則在 game/town）。
//
// 同一個主群組（farms.home_group_id）的玩家捐金幣蓋小鎮建築，建好後整個群組有加成（boardBuffs 和委託板的增益
// 一起讀出，以虛擬活動加進生效中的活動）。建築靠維護基金每次扣一週維持運轉（2026-12-19 起所有建築共用一份基金，
// town_funds）；背景結算（SettleTowns）負責續約、
// 每週自動捐款、停工與降級，以及每週一結算上週的小鎮繁榮榜。捐款記成 town_donate 交易，不算進「淨賺金幣」。
//
// 鎖定順序：農場（依 farm_id 由小到大）→ 共用基金（town_funds）→ 建築列。小鎮頁讀取時的結算只鎖基金與建築列，
// 不會反過來等農場；動到建築的操作一律先鎖基金，所以同一個群組的建築列不會互相等待。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/cosmetics"
	eventrules "farmgm/internal/game/events"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/ranking"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/town"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/groups"
	"farmgm/internal/repositories/inventory"
	townrepo "farmgm/internal/repositories/town"
)

// TownBuildingView 小鎮頁的一棟建築。
type TownBuildingView struct {
	Code, Name, Emoji string
	Plot              int
	Level             int
	State             string // empty（空地）／funding（募集中）／active（運轉中）／stalled（停工）／paused（投票暫停，2026-12-19）
	Effect            int    // 目前的加成（百分比或萬分比）
	EffectText        string // 目前的加成說明（Lv.0 是 Lv.1 的加成）
	NextEffectText    string // 下一級的加成說明（已是最高等級時 ""）
	ActiveUntil       *time.Time
	DowngradeAt       *time.Time // 停工中時下一次降級的時間
	Upkeep            int        // 目前等級每 7 天的維護費（Lv.0 = Lv.1 的維護費，供參考）
	Progress          int
	Target            int  // 下一級的募集目標（0 = 已是最高等級）
	TargetLocked      bool // 目標已鎖定（有人捐過）
	TargetUntil       *time.Time
	WeekGold          int // 本週群組因這棟建築多賺的金幣（市集）
	WeekSeconds       int // 本週群組省下的生長秒數（風車）
	MyGold            int
	MySeconds         int
	LastWeekGold      int
	LastWeekSeconds   int
	Paused            bool       // 已投票暫停（運轉中時表示到期後不續約）
	PausedAt          *time.Time // 投票暫停的時間
	VoteAction        string     // 現在投票的用途：pause（暫停）／resume（恢復）；Lv.0 時 ""
	Voters            []string   // 這個用途目前有效的票（投票人的農場名稱，依投票時間）
	MyVote            bool       // 自己投了這個用途的票
}

// TownDonorView 本週捐款排行的一列。
type TownDonorView struct {
	Rank   int
	Name   string
	Badge  string // 名牌 emoji
	Amount int
	Mine   bool
}

// TownLogView 小鎮的一筆動態。
type TownLogView struct {
	Code, Name, Emoji, Kind string
	Level                   int
	At                      time.Time
}

// TownView 小鎮頁。
type TownView struct {
	Enabled      bool
	HasGroup     bool // 農場有主群組
	GroupID      int64
	GroupName    string
	Medal        int // 上週繁榮榜名次（1～3；0 = 沒有獎牌）
	BaseSales    int // 這週的基準銷售額 S（維護費）
	BuildBase    int // 建造費基準 B：成員昨天的平均收入（2026-12-21）
	Buildings    []TownBuildingView
	Fund         int // 共用維護基金（2026-12-19 起所有建築共用）
	TotalUpkeep  int // 所有蓋好的建築每 7 天的維護費合計
	FundRoom     int // 共用維護基金還能存多少（沒有蓋好的建築時 0）
	Autopay      int // 自己設定的每週自動捐款上限（0 = 沒有）
	Gold         int
	FarmLevel    int
	MinLevel     int
	MinDonation  int
	DailyCap     int // 0 = 不限
	DonatedToday int // 今天手動捐了多少
	Points       int // 可用的建設點
	GoldPerPoint int
	Reputation   ReputationInfo // 農場聲望（2026-12-25 起捐給小鎮的金幣也算）
	WeekDonated  int            // 本週群組捐款合計
	WeekRank     int            // 本週目前的繁榮榜名次（0 = 還沒有捐款）
	Donors       []TownDonorView
	Logs         []TownLogView
	FundWeeks    int
	StallDays    int
	VotesNeeded  int // 暫停／恢復建築需要幾票（小鎮成員比設定少時是全部成員）
	VoteHours    int // 一票的有效時間
}

var errTownDisabled = gameerr.Validationf("群組小鎮目前沒有開放。")

func errNoHomeGroup() error {
	return gameerr.Validationf("你的農場沒有主群組，不能參加群組小鎮。到 Discord 伺服器中開啟面板就會設定。")
}

// townBase 群組這週的基準銷售額 S（維護費）：建築列上已經是這週的就直接用，否則查一次（同一個 townBase 只查一次）；
// 以及建造費基準 B（成員昨天的平均收入，2026-12-21；同一個 townBase 只查一次）。
type townBase struct {
	groupID int64
	week    time.Time
	day     time.Time // 今天（台灣日期，台灣時區的 00:00；db.DateParam 取它的年月日）：B 看前一天
	sales   *int
	build   *int
}

func newTownBase(groupID int64, now time.Time) *townBase {
	l := now.In(clock.TaipeiTZ)
	return &townBase{groupID: groupID, week: town.WeekStart(now), day: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, clock.TaipeiTZ)}
}

// buildBase 建造費基準 B：成員昨天的平均淨賺金幣。
func (tb *townBase) buildBase(ctx context.Context, t *db.Tx) (int, error) {
	if tb.build == nil {
		v, err := townrepo.MemberIncome(ctx, t, tb.groupID, tb.day.AddDate(0, 0, -1))
		if err != nil {
			return 0, err
		}
		tb.build = &v
	}
	return *tb.build, nil
}

// setBuild 填入建築的建造費基準 B（不存資料庫）。
func (tb *townBase) setBuild(ctx context.Context, t *db.Tx, list ...*town.Building) error {
	v, err := tb.buildBase(ctx, t)
	if err != nil {
		return err
	}
	for _, b := range list {
		if b != nil {
			b.BuildBase = v
		}
	}
	return nil
}

func (tb *townBase) get(ctx context.Context, t *db.Tx, known map[string]*town.Building) (int, error) {
	if tb.sales == nil {
		for _, b := range known {
			if b.BaseWeek != nil && b.BaseWeek.Equal(tb.week) {
				v := b.BaseSales
				tb.sales = &v
				return v, nil
			}
		}
		last7, last28, err := townrepo.Sales(ctx, t, tb.groupID, tb.week)
		if err != nil {
			return 0, err
		}
		v := town.BaseSales(last7, last28)
		tb.sales = &v
	}
	return *tb.sales, nil
}

// refresh 填入建造費基準 B；這週還沒算過 S 時更新（每週一換一次，同一週內固定）。
func (tb *townBase) refresh(ctx context.Context, t *db.Tx, b *town.Building) error {
	if err := tb.setBuild(ctx, t, b); err != nil {
		return err
	}
	if b.BaseWeek != nil && b.BaseWeek.Equal(tb.week) {
		return nil
	}
	sales, err := tb.get(ctx, t, nil)
	if err != nil {
		return err
	}
	week := tb.week
	b.BaseSales, b.BaseWeek = sales, &week
	return nil
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func sameBuilding(a, b *town.Building) bool {
	return a.Level == b.Level && a.Progress == b.Progress && a.Target == b.Target &&
		a.BaseSales == b.BaseSales && sameTime(a.ActiveUntil, b.ActiveUntil) && sameTime(a.StallFrom, b.StallFrom) &&
		sameTime(a.TargetUntil, b.TargetUntil) && sameTime(a.BaseWeek, b.BaseWeek) && sameTime(a.PausedAt, b.PausedAt)
}

// settleTown 讀取群組的建築與共用基金並依時間結算（不含自動捐款）：需要寫入時才鎖定基金與建築列（不鎖農場）。
func (s *GameService) settleTown(ctx context.Context, t *db.Tx, base *townBase, now time.Time) (map[string]*town.Building, int, error) {
	groupID := base.groupID
	list, err := townrepo.List(ctx, t, groupID, false)
	if err != nil {
		return nil, 0, err
	}
	fund, err := townrepo.Fund(ctx, t, groupID)
	if err != nil {
		return nil, 0, err
	}
	if _, err := base.get(ctx, t, list); err != nil {
		return nil, 0, err
	}
	dirty := false
	probe := fund
	for _, b := range town.Ordered(list) {
		c := *b
		if err := base.refresh(ctx, t, &c); err != nil {
			return nil, 0, err
		}
		town.Settle(&c, &probe, now)
		if !sameBuilding(&c, b) {
			dirty = true
			break
		}
	}
	if !dirty {
		if err := base.setBuild(ctx, t, town.Ordered(list)...); err != nil {
			return nil, 0, err
		}
		return list, fund, nil
	}
	if fund, err = townrepo.LockFund(ctx, t, groupID, now); err != nil {
		return nil, 0, err
	}
	if list, err = townrepo.List(ctx, t, groupID, true); err != nil {
		return nil, 0, err
	}
	ordered := town.Ordered(list)
	for _, b := range ordered {
		if err := base.refresh(ctx, t, b); err != nil {
			return nil, 0, err
		}
	}
	logs := town.SettleAll(ordered, &fund, now)
	if err := s.saveTown(ctx, t, groupID, ordered, fund, logs, now); err != nil {
		return nil, 0, err
	}
	return list, fund, nil
}

// saveTown 寫回建築、共用基金與動態（基金與建築都要已鎖定）。
func (s *GameService) saveTown(ctx context.Context, t *db.Tx, groupID int64, list []*town.Building, fund int, logs []town.Log, now time.Time) error {
	for _, b := range list {
		if err := townrepo.Save(ctx, t, b, now); err != nil {
			return err
		}
	}
	if err := townrepo.SaveFund(ctx, t, groupID, fund, now); err != nil {
		return err
	}
	return townrepo.AddLogs(ctx, t, groupID, logs)
}

func townState(b *town.Building, now time.Time) string {
	switch {
	case b.Level == 0 && b.Progress == 0 && b.Target == 0:
		return "empty"
	case b.Level == 0:
		return "funding"
	case b.Active(now):
		return "active"
	case b.Paused():
		return "paused"
	}
	return "stalled"
}

func townGroupName(ctx context.Context, t *db.Tx, groupID int64) (string, error) {
	g, err := groups.Get(ctx, t, groupID)
	if err != nil || g == nil {
		return "", err
	}
	return g.Name, nil
}

// Town 小鎮頁的資料。農場沒有主群組時 HasGroup = false（其他欄位為空）。
func (s *GameService) Town(ctx context.Context, playerID int64) (TownView, error) {
	c := town.Current()
	return inTx(ctx, s, func(t *db.Tx) (TownView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return TownView{}, err
		}
		v := TownView{Enabled: c.Enabled, Reputation: reputationInfo(farm.Reputation), Gold: farm.Gold, FarmLevel: farm.Level, MinLevel: c.MinLevel, MinDonation: c.MinDonation,
			DailyCap: c.DailyCap, GoldPerPoint: c.GoldPerPoint, FundWeeks: c.FundWeeks, StallDays: c.StallDays, VoteHours: c.VoteHours}
		if farm.HomeGroupID == nil {
			return v, nil
		}
		gid := *farm.HomeGroupID
		v.HasGroup, v.GroupID = true, gid
		now := s.now()
		week := town.WeekStart(now)
		if v.GroupName, err = townGroupName(ctx, t, gid); err != nil {
			return TownView{}, err
		}
		base := newTownBase(gid, now)
		list, fund, err := s.settleTown(ctx, t, base, now)
		if err != nil {
			return TownView{}, err
		}
		v.Fund, v.TotalUpkeep, v.FundRoom = fund, town.TotalUpkeep(town.Ordered(list)), town.FundRoom(town.Ordered(list), fund)
		if v.BaseSales, err = base.get(ctx, t, list); err != nil {
			return TownView{}, err
		}
		if v.BuildBase, err = base.buildBase(ctx, t); err != nil {
			return TownView{}, err
		}
		gains, err := townrepo.Gains(ctx, t, gid, farm.ID, week, week.AddDate(0, 0, -7))
		if err != nil {
			return TownView{}, err
		}
		if v.Autopay, err = townrepo.AutopayOf(ctx, t, farm.ID); err != nil {
			return TownView{}, err
		}
		members, err := townrepo.Members(ctx, t, gid)
		if err != nil {
			return TownView{}, err
		}
		v.VotesNeeded = town.VotesNeeded(members)
		votes, err := townrepo.Votes(ctx, t, gid, now.Add(-time.Duration(c.VoteHours)*time.Hour))
		if err != nil {
			return TownView{}, err
		}
		for _, d := range town.Open() {
			b := list[d.Code]
			if b == nil {
				b = &town.Building{GroupID: gid, Code: d.Code, BaseSales: v.BaseSales, BuildBase: v.BuildBase}
			}
			bv := TownBuildingView{Code: d.Code, Name: d.Name, Emoji: d.Emoji, Plot: d.Plot, Level: b.Level, State: townState(b, now),
				Effect: town.EffectOf(d.Code, b.Level), ActiveUntil: b.ActiveUntil, DowngradeAt: b.DowngradeAt(now),
				Upkeep: town.Upkeep(d.Code, max(1, b.Level), b.BaseSales), Progress: b.Progress,
				Target: b.NextTarget(), TargetLocked: b.Target > 0, TargetUntil: b.TargetUntil}
			bv.Paused, bv.PausedAt = b.Paused(), b.PausedAt
			if b.Level > 0 {
				bv.VoteAction = b.VoteAction()
				for _, vote := range votes {
					if vote.Code == d.Code && vote.Action == bv.VoteAction {
						bv.Voters = append(bv.Voters, vote.Name)
						bv.MyVote = bv.MyVote || vote.PlayerID == playerID
					}
				}
			}
			bv.EffectText = town.EffectText(d.Code, max(1, b.Level))
			if b.Level < town.MaxLevel {
				bv.NextEffectText = town.EffectText(d.Code, b.Level+1)
			}
			for _, g := range gains {
				if g.Code != d.Code {
					continue
				}
				switch {
				case g.Mine && g.Week.Equal(week):
					bv.MyGold, bv.MySeconds = g.Gold, g.Seconds
				case !g.Mine && g.Week.Equal(week):
					bv.WeekGold, bv.WeekSeconds = g.Gold, g.Seconds
				case !g.Mine:
					bv.LastWeekGold, bv.LastWeekSeconds = g.Gold, g.Seconds
				}
			}
			v.Buildings = append(v.Buildings, bv)
		}
		start, end, err := ranking.PeriodBounds("daily", now)
		if err != nil {
			return TownView{}, err
		}
		if v.DonatedToday, err = townrepo.ManualDonated(ctx, t, farm.ID, start, end); err != nil {
			return TownView{}, err
		}
		pts, err := townrepo.Points(ctx, t, farm.ID, false)
		if err != nil {
			return TownView{}, err
		}
		v.Points = town.Points(pts.DonatedTotal, pts.BonusPoints, pts.SpentPoints)
		donors, err := townrepo.Donors(ctx, t, gid, week, week.AddDate(0, 0, 7), 5)
		if err != nil {
			return TownView{}, err
		}
		for i, d := range donors {
			v.Donors = append(v.Donors, TownDonorView{Rank: i + 1, Name: d.Name, Badge: cosmetics.BadgeEmoji(d.Badge), Amount: d.Amount, Mine: d.FarmID == farm.ID})
		}
		totals, err := townrepo.WeekTotals(ctx, t, week, week.AddDate(0, 0, 7))
		if err != nil {
			return TownView{}, err
		}
		for i, g := range totals {
			if g.GroupID == gid {
				v.WeekRank, v.WeekDonated = i+1, g.Donated
			}
		}
		if rank, err := townrepo.RankOf(ctx, t, gid, week.AddDate(0, 0, -7)); err != nil {
			return TownView{}, err
		} else if rank <= 3 {
			v.Medal = rank
		}
		logs, err := townrepo.Logs(ctx, t, gid, now.AddDate(0, 0, -30), now.Add(time.Second), 5)
		if err != nil {
			return TownView{}, err
		}
		for _, l := range logs {
			d, _ := town.Find(l.Code)
			v.Logs = append(v.Logs, TownLogView{Code: l.Code, Name: d.Name, Emoji: d.Emoji, Kind: l.Kind, Level: l.Level, At: l.CreatedAt})
		}
		return v, nil
	})
}

// townLogText 動態的說明（小鎮頁、捐款結果）。
func townLogText(ctx context.Context, name string, l town.Log) string {
	switch l.Kind {
	case town.LogBuilt:
		return txf(ctx, "🎉 %s蓋好了！（Lv.1）", name)
	case town.LogUpgrade:
		return txf(ctx, "🎉 %s升到 **Lv.%d**！", name, l.Level)
	case town.LogStall:
		return txf(ctx, "⚠️ %s停工了（維護基金不夠一週）", name)
	case town.LogRestart:
		return txf(ctx, "🔧 %s恢復運轉", name)
	case town.LogDowngrade:
		return txf(ctx, "📉 %s停工太久，降為 Lv.%d", name, l.Level)
	case town.LogPause:
		return txf(ctx, "⏸️ %s投票暫停（到期後不再扣維護費）", name)
	case town.LogResume:
		return txf(ctx, "▶️ %s投票恢復運轉", name)
	}
	return ""
}

// VoteTown 投票暫停／恢復一棟建築（2026-12-19 使用者要求）：建築沒暫停時投「暫停」，暫停中投「恢復」；
// 已經投過同一個用途時再按一次是收回。有效的票（VoteHours 小時內、投票人的主群組還是這個群組）到 VotesNeeded 張就執行，
// 並清空這棟建築的票。暫停的建築把已經付過的運轉期跑完，之後不續約、不扣維護費、不停工降級。
func (s *GameService) VoteTown(ctx context.Context, playerID int64, code string) (ActionResult, error) {
	d, err := checkTownBuilding(code)
	if err != nil {
		return ActionResult{}, err
	}
	c := town.Current()
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if farm.HomeGroupID == nil {
			return ActionResult{}, errNoHomeGroup()
		}
		if farm.Level < c.MinLevel {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能投票（目前 Lv.%d）。", c.MinLevel, farm.Level)
		}
		gid, now := *farm.HomeGroupID, s.now()
		base := newTownBase(gid, now)
		if _, _, err := s.settleTown(ctx, t, base, now); err != nil {
			return ActionResult{}, err
		}
		fund, err := townrepo.LockFund(ctx, t, gid, now)
		if err != nil {
			return ActionResult{}, err
		}
		b, err := townrepo.Lock(ctx, t, gid, code, now)
		if err != nil {
			return ActionResult{}, err
		}
		if err := base.setBuild(ctx, t, b); err != nil {
			return ActionResult{}, err
		}
		if b == nil || b.Level == 0 {
			return ActionResult{}, gameerr.Validationf("%s還沒蓋好，不需要暫停。", txt(ctx, d.Name))
		}
		action := b.VoteAction()
		members, err := townrepo.Members(ctx, t, gid)
		if err != nil {
			return ActionResult{}, err
		}
		need := town.VotesNeeded(members)
		since := now.Add(-time.Duration(c.VoteHours) * time.Hour)
		count := func() (int, bool, error) {
			votes, err := townrepo.Votes(ctx, t, gid, since)
			n, mine := 0, false
			for _, v := range votes {
				if v.Code == code && v.Action == action {
					n++
					mine = mine || v.PlayerID == playerID
				}
			}
			return n, mine, err
		}
		n, mine, err := count()
		if err != nil {
			return ActionResult{}, err
		}
		resume := action == town.VoteResume
		name := d.Emoji + " " + txt(ctx, d.Name)
		if mine {
			if err := townrepo.DeleteVote(ctx, t, gid, code, playerID); err != nil {
				return ActionResult{}, err
			}
			format := "已收回你對%s的暫停投票（目前 %d／%d 票）。"
			if resume {
				format = "已收回你對%s的恢復投票（目前 %d／%d 票）。"
			}
			return result(txf(ctx, format, name, n-1, need), farm.Gold, 0, "", 0), nil
		}
		if err := townrepo.SetVote(ctx, t, gid, code, playerID, action, now); err != nil {
			return ActionResult{}, err
		}
		if n, _, err = count(); err != nil {
			return ActionResult{}, err
		}
		if n < need {
			format := "🗳️ 你投票暫停%s（目前 %d／%d 票，每票 %d 小時內有效）。"
			if resume {
				format = "🗳️ 你投票恢復%s（目前 %d／%d 票，每票 %d 小時內有效）。"
			}
			return result(txf(ctx, format, name, n, need, c.VoteHours), farm.Gold, 0, "", 0), nil
		}
		var logs []town.Log
		if action == town.VotePause {
			logs = append(logs, b.Pause(now))
		} else {
			logs = append(logs, b.Resume(now))
		}
		logs = append(logs, town.Settle(b, &fund, now)...)
		if err := townrepo.ClearVotes(ctx, t, gid, code); err != nil {
			return ActionResult{}, err
		}
		if err := s.saveTown(ctx, t, gid, []*town.Building{b}, fund, logs, now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🗳️ 投票通過（%d／%d 票）：%s暫停。", n, need, name)
		switch {
		case resume:
			msg = txf(ctx, "🗳️ 投票通過（%d／%d 票）：%s恢復。", n, need, name)
		case b.Active(now):
			msg += txf(ctx, "已經付過的運轉期照常運轉到 %s，之後不再扣維護費，也不會停工降級。", taipeiFmt(*b.ActiveUntil, "01-02 15:04"))
		default:
			msg += txt(ctx, "之後不再扣維護費，也不會停工降級。")
		}
		for _, l := range logs[1:] {
			if line := townLogText(ctx, name, l); line != "" {
				msg += "\n" + line
			}
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

func townKindName(ctx context.Context, kind string) string {
	if kind == town.KindUpkeep {
		return txt(ctx, "維護基金")
	}
	return txt(ctx, "升級募集")
}

// checkTownBuilding 檢查功能有開放、建築存在且開放。
func checkTownBuilding(code string) (town.Def, error) {
	if !town.Current().Enabled {
		return town.Def{}, errTownDisabled
	}
	d, ok := town.Find(code)
	if !ok || !town.IsOpen(code) {
		return town.Def{}, gameerr.NotFoundf("沒有「%s」這棟建築。", code)
	}
	return d, nil
}

// DonateTown 捐金幣給小鎮：kind = upgrade（code 這棟建築的升級募集）或 upkeep（所有建築共用的維護基金，code 不使用）。
// 超過剩餘目標或基金上限的部分不扣。
func (s *GameService) DonateTown(ctx context.Context, playerID int64, code, kind string, amount int) (ActionResult, error) {
	var d town.Def
	switch kind {
	case town.KindUpgrade:
		var err error
		if d, err = checkTownBuilding(code); err != nil {
			return ActionResult{}, err
		}
	case town.KindUpkeep:
		if !town.Current().Enabled {
			return ActionResult{}, errTownDisabled
		}
	default:
		return ActionResult{}, gameerr.Validationf("不知道要捐給什麼（%s）。", kind)
	}
	c := town.Current()
	if amount < c.MinDonation {
		return ActionResult{}, gameerr.Validationf("一次最少要捐 %s 金幣。", numfmt.Comma(c.MinDonation))
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if farm.HomeGroupID == nil {
			return ActionResult{}, errNoHomeGroup()
		}
		if farm.Level < c.MinLevel {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能捐款給小鎮（目前 Lv.%d）。", c.MinLevel, farm.Level)
		}
		now := s.now()
		gid := *farm.HomeGroupID
		fund, err := townrepo.LockFund(ctx, t, gid, now)
		if err != nil {
			return ActionResult{}, err
		}
		base := newTownBase(gid, now)
		var list []*town.Building // 這次結算、寫回的建築
		if kind == town.KindUpkeep {
			all, err := townrepo.List(ctx, t, gid, true)
			if err != nil {
				return ActionResult{}, err
			}
			list = town.Ordered(all)
		} else {
			b, err := townrepo.Lock(ctx, t, gid, code, now)
			if err != nil {
				return ActionResult{}, err
			}
			list = []*town.Building{b}
		}
		for _, b := range list {
			if err := base.refresh(ctx, t, b); err != nil {
				return ActionResult{}, err
			}
		}
		logs := town.SettleAll(list, &fund, now)
		var room int
		if kind == town.KindUpkeep {
			if town.TotalUpkeep(list) == 0 {
				return ActionResult{}, gameerr.Validationf("小鎮還沒有蓋好的建築，不需要維護，請先捐款升級。")
			}
			if room = town.FundRoom(list, fund); room <= 0 {
				return ActionResult{}, gameerr.Validationf("維護基金已經存滿（最多 %d 次所有建築的維護費）。", c.FundWeeks)
			}
		} else {
			if list[0].Level >= town.MaxLevel {
				return ActionResult{}, gameerr.Validationf("%s已經是最高等級 Lv.%d。", d.Name, town.MaxLevel)
			}
			room = list[0].UpgradeRoom()
		}
		took := min(amount, room)
		start, end, err := ranking.PeriodBounds("daily", now)
		if err != nil {
			return ActionResult{}, err
		}
		today, err := townrepo.ManualDonated(ctx, t, farm.ID, start, end)
		if err != nil {
			return ActionResult{}, err
		}
		if c.DailyCap > 0 && today+took > c.DailyCap {
			return ActionResult{}, gameerr.Validationf("每天最多手動捐 %s 金幣，今天已經捐了 %s，還可以捐 %s。",
				numfmt.Comma(c.DailyCap), numfmt.Comma(today), numfmt.Comma(max(0, c.DailyCap-today)))
		}
		if farm.Gold < took {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：要捐 %d，目前只有 %d。", took, farm.Gold)
		}
		before, err := townrepo.Points(ctx, t, farm.ID, false)
		if err != nil {
			return ActionResult{}, err
		}
		var more []town.Log
		if kind == town.KindUpkeep {
			took, more = town.AddFund(list, &fund, took, now)
		} else {
			took, more = town.ApplyUpgrade(list[0], &fund, took, now)
		}
		logs = append(logs, more...)
		if err := s.saveTown(ctx, t, gid, list, fund, logs, now); err != nil {
			return ActionResult{}, err
		}
		target, name := town.FundCode, txt(ctx, town.FundName)
		if kind == town.KindUpgrade {
			target, name = d.Code, txt(ctx, d.Name)
		}
		levelUp, err := s.payTown(ctx, t, farm, gid, target, kind, took, false, now)
		if err != nil {
			return ActionResult{}, err
		}
		gained := (before.DonatedTotal+took)/c.GoldPerPoint - before.DonatedTotal/c.GoldPerPoint
		var msg string
		if kind == town.KindUpkeep {
			msg = txf(ctx, "🏘️ 捐給小鎮的共用維護基金 %s 金幣。", numfmt.Comma(took))
		} else {
			msg = txf(ctx, "🏘️ 捐給%s %s 金幣（%s）。", name, numfmt.Comma(took), townKindName(ctx, kind))
		}
		if took < amount {
			msg += txf(ctx, "\n超過的 %s 金幣沒有扣。", numfmt.Comma(amount-took))
		}
		for _, l := range more {
			if l.Kind != town.LogStall {
				ld, _ := town.Find(l.Code)
				msg += "\n" + townLogText(ctx, txt(ctx, ld.Name), l)
			}
		}
		if kind == town.KindUpkeep {
			msg += txf(ctx, "\n共用維護基金 %s（所有建築每週合計扣 %s）", numfmt.Comma(fund), numfmt.Comma(town.TotalUpkeep(list)))
		} else if b := list[0]; b.Level < town.MaxLevel && b.Target > 0 {
			msg += txf(ctx, "\n升級 Lv.%d：%s／%s", b.Level+1, numfmt.Comma(b.Progress), numfmt.Comma(b.Target))
		}
		if gained > 0 {
			msg += txf(ctx, "\n🎁 建設點 +%d", gained)
		}
		msg += levelUp
		return result(msg, farm.Gold, -took, "", 0), nil
	})
}

// payTown 扣金幣、寫交易紀錄與捐款紀錄、加農場聲望（農場已鎖定）。code 是建築代碼或 town.FundCode（共用維護基金）。
// 回傳聲望升級的說明（沒有升級時是空字串）。
func (s *GameService) payTown(ctx context.Context, t *db.Tx, farm *models.Farm, groupID int64, code, kind string, amount int, auto bool, now time.Time) (string, error) {
	farm.Gold -= amount
	if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return "", err
	}
	name, _ := town.Label(code)
	desc := fmt.Sprintf("捐給小鎮的%s %d 金幣（%s）", name, amount, townKindName(context.Background(), kind))
	switch {
	case auto:
		desc = fmt.Sprintf("每週自動捐給小鎮的共用維護基金 %d 金幣", amount)
	case code == town.FundCode:
		desc = fmt.Sprintf("捐給小鎮的共用維護基金 %d 金幣", amount)
	}
	if err := s.record(ctx, t, farm, rules.EvTownDonate, desc, rec{ItemCode: code, Quantity: amount, GoldDelta: -amount}); err != nil {
		return "", err
	}
	if err := townrepo.AddDonation(ctx, t, groupID, code, farm.ID, kind, amount, auto, now); err != nil {
		return "", err
	}
	return s.addReputation(ctx, t, farm, amount)
}

// SetTownAutopay 設定每週自動捐進共用維護基金的上限（weeklyMax = 0 取消）。只在有建築快到期、基金不夠時才扣，
// 依設定的金額比例分攤（2026-12-19 起每人一筆，所有建築共用）。
func (s *GameService) SetTownAutopay(ctx context.Context, playerID int64, weeklyMax int) (ActionResult, error) {
	c := town.Current()
	if !c.Enabled {
		return ActionResult{}, errTownDisabled
	}
	if weeklyMax < 0 || weeklyMax > 1_000_000_000_000 {
		return ActionResult{}, gameerr.Validationf("每週上限要在 0 到 1,000,000,000,000 之間。")
	}
	if weeklyMax > 0 && weeklyMax < c.MinDonation {
		return ActionResult{}, gameerr.Validationf("每週上限至少要 %s 金幣（0 = 取消）。", numfmt.Comma(c.MinDonation))
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if farm.HomeGroupID == nil {
			return ActionResult{}, errNoHomeGroup()
		}
		if weeklyMax > 0 && farm.Level < c.MinLevel {
			return ActionResult{}, gameerr.Validationf("農場 Lv.%d 以上才能捐款給小鎮（目前 Lv.%d）。", c.MinLevel, farm.Level)
		}
		if err := townrepo.SetAutopay(ctx, t, farm.ID, *farm.HomeGroupID, weeklyMax, s.now()); err != nil {
			return ActionResult{}, err
		}
		if weeklyMax == 0 {
			return result(txt(ctx, "🔁 已取消每週自動捐款。"), farm.Gold, 0, "", 0), nil
		}
		return result(txf(ctx, "🔁 每週最多自動捐 %s 金幣到共用維護基金：只在有建築快到期、基金不夠時才扣，和其他設定的玩家依金額比例分攤。",
			numfmt.Comma(weeklyMax)), farm.Gold, 0, "", 0), nil
	})
}

// ---------- 建設點商店 ----------

// TownShopItem 建設點可以換的一種道具。
type TownShopItem struct {
	Code, Name string
	Points     int // 一份要幾點
	Qty        int // 一份換幾個
	Price      int // 目前的商店價
}

// TownShopView 建設點商店。
type TownShopView struct {
	Points       int
	DonatedTotal int
	GoldPerPoint int
	PointValue   int
	Items        []TownShopItem
	Specials     []TownSpecialItem // 每週限量的道具（2026-12-26）
	Souvenirs    []TownSpecialItem // 小鎮收藏（名牌、稱號）
	HasBoat      bool              // 有漁船才能換船上道具
	SeaUntil     *time.Time        // 出航中：回岸的時間（人在海上，不能換）
}

// TownSpecialItem 建設點商店的一種限定商品。
type TownSpecialItem struct {
	town.Special
	Desc         string
	Points       int // 1 個要幾點
	Weekly, Left int // 每週上限、這週還能換幾個（收藏是 0）
	Owned        bool
	NeedBoat     bool // 船上道具，但還沒有漁船
}

func townShopItems() []TownShopItem {
	out := make([]TownShopItem, 0, len(town.RedeemItems()))
	for _, code := range town.RedeemItems() {
		it := balance.ItemOf(code)
		p, q := town.Bundle(it.Price)
		out = append(out, TownShopItem{Code: code, Name: it.Name, Points: p, Qty: q, Price: it.Price})
	}
	return out
}

// TownShop 建設點商店的資料。
func (s *GameService) TownShop(ctx context.Context, playerID int64) (TownShopView, error) {
	c := town.Current()
	return inTx(ctx, s, func(t *db.Tx) (TownShopView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return TownShopView{}, err
		}
		pts, err := townrepo.Points(ctx, t, farm.ID, false)
		if err != nil {
			return TownShopView{}, err
		}
		v := TownShopView{Points: town.Points(pts.DonatedTotal, pts.BonusPoints, pts.SpentPoints), DonatedTotal: pts.DonatedTotal,
			GoldPerPoint: c.GoldPerPoint, PointValue: c.PointValue, Items: townShopItems()}
		return v, s.townSpecials(ctx, t, farm.ID, &v)
	})
}

// RedeemTownPoints 用建設點換道具（bundles 份）。
func (s *GameService) RedeemTownPoints(ctx context.Context, playerID int64, code string, bundles int) (ActionResult, error) {
	if !slices.Contains(town.RedeemItems(), code) {
		return ActionResult{}, gameerr.NotFoundf("建設點不能換「%s」。", code)
	}
	if bundles < 1 || bundles > 1000 {
		return ActionResult{}, gameerr.Validationf("一次可以換 1 到 1000 份。")
	}
	it := balance.ItemOf(code)
	per, qtyPer := town.Bundle(it.Price)
	need, qty := per*bundles, qtyPer*bundles
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if err := s.ashore(ctx, t, farm.ID); err != nil { // 出航中人在海上（sea.go，2026-12-26）
			return ActionResult{}, err
		}
		pts, err := townrepo.Points(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		have := town.Points(pts.DonatedTotal, pts.BonusPoints, pts.SpentPoints)
		if have < need {
			return ActionResult{}, gameerr.Validationf("建設點不足：需要 %d 點，目前只有 %d 點。", need, have)
		}
		if err := s.ensureItemSpace(ctx, t, farm, code, qty); err != nil {
			return ActionResult{}, err
		}
		if err := inventory.Add(ctx, t, farm.ID, code, qty, "normal", "none"); err != nil {
			return ActionResult{}, err
		}
		if err := townrepo.SpendPoints(ctx, t, farm.ID, need); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvExchange, fmt.Sprintf("用 %d 點建設點換 %d 個%s", need, qty, it.Name),
			rec{ItemCode: code, Quantity: qty}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🎁 用 %d 點建設點換到 %d 個%s（剩 %d 點）。", need, qty, it.Name, have-need), farm.Gold, 0, code, qty), nil
	})
}

// ---------- 小鎮繁榮榜 ----------

// TownBoardRow 繁榮榜的一列。
type TownBoardRow struct {
	Rank    int
	GroupID int64
	Name    string // 匿名顯示時為 ""
	Donated int
	Levels  int // 繁榮度：所有建築的等級總和
	Mine    bool
}

// TownBoardView 小鎮繁榮榜。
type TownBoardView struct {
	WeekStart time.Time
	Rows      []TownBoardRow // 本週前 10 名
	Mine      *TownBoardRow  // 自己的群組（不在前 10 名時另外列出；還沒有捐款時 nil）
	LastWeek  []TownBoardRow // 上週前 3 名
	Bonus     [3]int         // 前 3 名的建設點加碼 %
}

func townBoardRows(list []townrepo.GroupTotal, mine int64, anonymous bool) []TownBoardRow {
	out := make([]TownBoardRow, 0, len(list))
	for i, g := range list {
		r := TownBoardRow{Rank: i + 1, GroupID: g.GroupID, Name: g.Name, Donated: g.Donated, Levels: g.Levels, Mine: g.GroupID == mine}
		if anonymous && !r.Mine {
			r.Name = ""
		}
		out = append(out, r)
	}
	return out
}

// TownBoard 小鎮繁榮榜（跨群組，依本週捐款總額排名）。
func (s *GameService) TownBoard(ctx context.Context, playerID int64) (TownBoardView, error) {
	c := town.Current()
	return inTx(ctx, s, func(t *db.Tx) (TownBoardView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return TownBoardView{}, err
		}
		mine := int64(0)
		if farm.HomeGroupID != nil {
			mine = *farm.HomeGroupID
		}
		week := town.WeekStart(s.now())
		v := TownBoardView{WeekStart: week, Bonus: c.RankBonus}
		totals, err := townrepo.WeekTotals(ctx, t, week, week.AddDate(0, 0, 7))
		if err != nil {
			return TownBoardView{}, err
		}
		all := townBoardRows(totals, mine, c.Anonymous)
		v.Rows = all[:min(len(all), 10)]
		for i := range all {
			if all[i].Mine {
				v.Mine = &all[i]
			}
		}
		last, err := townrepo.Ranks(ctx, t, week.AddDate(0, 0, -7), 3)
		if err != nil {
			return TownBoardView{}, err
		}
		v.LastWeek = townBoardRows(last, mine, c.Anonymous)
		return v, nil
	})
}

// ---------- 背景結算 ----------

// SettleTowns 群組小鎮的背景結算：上週的繁榮榜（每週一次）、續約（含每週自動捐款）、停工與降級、目標鎖定到期。
// 回傳這次處理的建築數。可以重複呼叫。功能關閉時不結算（也不扣自動捐款）。
func (s *GameService) SettleTowns(ctx context.Context) (int, error) {
	if !town.Current().Enabled {
		return 0, nil
	}
	now := s.now()
	if err := s.settleProsperity(ctx, now); err != nil {
		return 0, err
	}
	due, err := inTx(ctx, s, func(t *db.Tx) ([][2]any, error) { return townrepo.Due(ctx, t, now, town.RenewBefore) })
	if err != nil {
		return 0, err
	}
	for _, d := range due {
		if err := s.settleTownBuilding(ctx, d[0].(int64), d[1].(string), now); err != nil {
			return 0, err
		}
	}
	return len(due), nil
}

// settleProsperity 上週的繁榮榜還沒結算時寫入名次，前 3 名的捐款玩家加碼建設點。
func (s *GameService) settleProsperity(ctx context.Context, now time.Time) error {
	week := town.WeekStart(now)
	last := week.AddDate(0, 0, -7)
	c := town.Current()
	_, err := inTx(ctx, s, func(t *db.Tx) (struct{}, error) {
		done, err := townrepo.Settled(ctx, t, last)
		if err != nil || done {
			return struct{}{}, err
		}
		totals, err := townrepo.WeekTotals(ctx, t, last, week)
		if err != nil || len(totals) == 0 {
			return struct{}{}, err
		}
		if err := townrepo.SaveRanks(ctx, t, last, totals); err != nil {
			return struct{}{}, err
		}
		for i := 0; i < len(totals) && i < 3; i++ {
			pct := town.RankBonusPct(i + 1)
			if pct == 0 {
				continue
			}
			donors, err := townrepo.Donors(ctx, t, totals[i].GroupID, last, week, 0)
			if err != nil {
				return struct{}{}, err
			}
			for _, d := range donors {
				if bonus := d.Amount / c.GoldPerPoint * pct / 100; bonus > 0 {
					if err := townrepo.AddBonus(ctx, t, d.FarmID, bonus); err != nil {
						return struct{}{}, err
					}
				}
			}
		}
		return struct{}{}, nil
	})
	return err
}

// settleTownBuilding 結算一棟建築；快到期、共用基金不夠這棟的維護費時，向設定自動捐款的玩家依比例扣款。
// 鎖定順序和捐款相同：先鎖農場（farm_id 由小到大），再鎖共用基金、建築。
func (s *GameService) settleTownBuilding(ctx context.Context, groupID int64, code string, now time.Time) error {
	if _, ok := town.Find(code); !ok {
		return nil
	}
	_, err := inTx(ctx, s, func(t *db.Tx) (struct{}, error) {
		subs, err := townrepo.AutopayFor(ctx, t, groupID)
		if err != nil {
			return struct{}{}, err
		}
		payers := make([]*models.Farm, 0, len(subs))
		for _, sub := range subs { // AutopayFor 依 farm_id 排序
			f, err := farms.GetByID(ctx, t, sub.FarmID, true)
			if err != nil {
				return struct{}{}, err
			}
			if f != nil && f.HomeGroupID != nil && *f.HomeGroupID == groupID {
				payers = append(payers, f)
			}
		}
		fund, err := townrepo.LockFund(ctx, t, groupID, now)
		if err != nil {
			return struct{}{}, err
		}
		b, err := townrepo.Lock(ctx, t, groupID, code, now)
		if err != nil || b == nil {
			return struct{}{}, err
		}
		week := town.WeekStart(now)
		if err := newTownBase(groupID, now).refresh(ctx, t, b); err != nil {
			return struct{}{}, err
		}
		logs := town.Settle(b, &fund, now)
		upkeep := b.Upkeep()
		renew := b.Level > 0 && !b.Paused() && fund < upkeep && (b.ActiveUntil == nil || b.ActiveUntil.Sub(now) < town.RenewBefore)
		if renew && len(payers) > 0 && town.IsOpen(code) {
			caps := make([]int, len(payers))
			for i, f := range payers {
				used, err := townrepo.AutoDonated(ctx, t, f.ID, week)
				if err != nil {
					return struct{}{}, err
				}
				limit := 0
				for _, sub := range subs {
					if sub.FarmID == f.ID {
						limit += sub.WeeklyMax
					}
				}
				caps[i] = max(0, min(limit-used, f.Gold))
			}
			for i, share := range town.Split(upkeep-fund, caps) {
				if share <= 0 {
					continue
				}
				if _, err := s.payTown(ctx, t, payers[i], groupID, town.FundCode, town.KindUpkeep, share, true, now); err != nil {
					return struct{}{}, err
				}
				fund += share
			}
			logs = append(logs, town.Settle(b, &fund, now)...)
		}
		return struct{}{}, s.saveTown(ctx, t, groupID, []*town.Building{b}, fund, logs, now)
	})
	return err
}

// ---------- 加成與收益 ----------

// townBuff 運轉中的建築帶來的加成（boardBuffs 讀出 level 後呼叫）。
func townBuff(code string, level int) *eventrules.Event {
	d, ok := town.Find(code)
	if !ok || !town.Current().Enabled || !town.IsOpen(code) || level <= 0 {
		return nil
	}
	return d.Event(level)
}

func appliedHas(b eventrules.Bonus, id int64) bool {
	return slices.ContainsFunc(b.Applied, func(a eventrules.Applied) bool { return a.ID == id })
}

// withoutEvent 去掉某個活動後的生效清單（計算建築帶來多少加成用）。
func withoutEvent(active []*eventrules.Event, id int64) []*eventrules.Event {
	return slices.DeleteFunc(slices.Clone(active), func(e *eventrules.Event) bool { return e.ID == id })
}

type townGainKey struct {
	groupID int64
	code    string
	farmID  int64
	week    time.Time
}

// townGainBuf 一鍵操作中累積的建築收益，離開 Bulk 時每個 key 一條 UPSERT。
type townGainBuf struct {
	sums  map[townGainKey][2]int
	order []townGainKey
}

func (b *townGainBuf) Flush(ctx context.Context, t *db.Tx) error {
	for _, k := range b.order {
		v := b.sums[k]
		if _, err := t.ExecNoFlush(ctx, townrepo.AddGainSQL, k.groupID, k.code, k.farmID, db.DateParam(k.week), v[0], v[1]); err != nil {
			return err
		}
	}
	return nil
}

type townGainBufKey struct{}

// addTownGain 累計建築帶來的收益（gold：市集多賺的金幣；seconds：風車省下的生長秒數）。
func (s *GameService) addTownGain(ctx context.Context, t *db.Tx, farm *models.Farm, code string, gold, seconds int) error {
	if farm.HomeGroupID == nil || (gold <= 0 && seconds <= 0) {
		return nil
	}
	k := townGainKey{*farm.HomeGroupID, code, farm.ID, town.WeekStart(s.now())}
	if buf, ok := db.Deferred(t, townGainBufKey{}, func() *townGainBuf { return &townGainBuf{sums: map[townGainKey][2]int{}} }); ok {
		v, seen := buf.sums[k]
		if !seen {
			buf.order = append(buf.order, k)
		}
		buf.sums[k] = [2]int{v[0] + gold, v[1] + seconds}
		return nil
	}
	return townrepo.AddGain(ctx, t, k.groupID, code, farm.ID, k.week, gold, seconds)
}

// townNews 日報的小鎮消息（day 當天的升級、停工、降級；週日另外有這週的繁榮榜名次）。
func townNews(ctx context.Context, t *db.Tx, groupID int64, start, end time.Time) ([]string, error) {
	logs, err := townrepo.Logs(ctx, t, groupID, start, end, 20)
	if err != nil {
		return nil, err
	}
	var out []string
	slices.Reverse(logs)
	for _, l := range logs {
		d, _ := town.Find(l.Code)
		// 日報依群組與日期快取，一律用中文產生（英文介面由逐詞補翻譯處理）
		if line := townLogText(context.Background(), d.Emoji+" 小鎮的"+d.Name, town.Log{Code: l.Code, Kind: l.Kind, Level: l.Level}); line != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if start.In(clock.TaipeiTZ).Weekday() == time.Sunday {
		week := town.WeekStart(start)
		totals, err := townrepo.WeekTotals(ctx, t, week, week.AddDate(0, 0, 7))
		if err != nil {
			return nil, err
		}
		for i, g := range totals {
			if g.GroupID == groupID && i < 3 {
				out = append(out, fmt.Sprintf("🏆 本週小鎮繁榮榜：本群組第 **%d** 名（捐款 %s 金）！", i+1, numfmt.Comma(g.Donated)))
			}
		}
	}
	return out, nil
}
