package services

// ⛵ 組隊出航（Go 版新增，2026-12-22 使用者要求，Migration 0067；規則見 game/boat/party.go，設計見「組隊出航_流程圖.md」）。
//
//   - 招募（recruiting）→ 出發（sailing）→ 結算（settled）；船長解散、招募逾時、船長人機確認沒過是 cancelled。
//   - 鎖定順序固定「農場（編號小到大）→ 隊伍 → 隊員、魚」：只動自己的操作先鎖自己的農場再鎖隊伍；
//     出發、結算會動到所有人，先不加鎖讀出名單，再依編號鎖農場、鎖隊伍，然後重新檢查。
//   - 釣到魚時持有自己的農場鎖，結算要拿到所有人的農場鎖，所以結算中不會有新的魚放進魚艙。
//   - 只有隊員看得到魚艙與結算（PartyReport 用自己的農場查，不能指定別人的隊伍）。

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	"farmgm/internal/repositories/farms"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/groups"
	"farmgm/internal/repositories/inventory"
)

// 隊伍狀態。
const (
	partyRecruiting = "recruiting"
	partySailing    = "sailing"
	partySettled    = "settled"
)

// FishingView.Phase 的組隊用值：回到出航頁（Note 是說明）。
const PhaseParty = "party"

// phasePartyDepart 船長通過人機確認：這筆交易提交後再出發（出發要依序鎖所有人的農場，不能在已經鎖了自己的交易裡做）。
const phasePartyDepart = "party_depart"

type partyRow struct {
	ID           int64      `db:"id"`
	GroupID      int64      `db:"group_id"`
	CaptainFarm  int64      `db:"captain_farm_id"`
	Spot         int        `db:"spot"`
	Status       string     `db:"status"`
	Ticket       bool       `db:"ticket"`
	ShipLevel    int        `db:"ship_level"`
	HoldCapacity int        `db:"hold_capacity"`
	CreatedAt    time.Time  `db:"created_at"`
	ExpiresAt    time.Time  `db:"expires_at"`
	DepartedAt   *time.Time `db:"departed_at"`
	SettledAt    *time.Time `db:"settled_at"`
	BestFishID   *int64     `db:"best_fish_id"`
	SharePct     int        `db:"share_pct"` // 船員的魚錢幾 % 給船長（船長選的，2026-12-27，Migration 0074）
}

const partyCols = "p.id, p.group_id, p.captain_farm_id, p.spot, p.status, p.ticket, p.ship_level, p.hold_capacity, p.created_at, " +
	"p.expires_at, p.departed_at, p.settled_at, p.best_fish_id, p.share_pct"

// expired 招募時間到了、船長還沒出發。
func (p *partyRow) expired(now time.Time) bool {
	return p.Status == partyRecruiting && !now.Before(p.ExpiresAt)
}

type partyMemberRow struct {
	FarmID   int64      `db:"farm_id"`
	PlayerID int64      `db:"player_id"`
	Name     string     `db:"name"`
	Ready    bool       `db:"ready"`
	EndsAt   *time.Time `db:"ends_at"`
	LeftAt   *time.Time `db:"left_at"`
	Sold     int        `db:"sold"`
	Cut      int        `db:"cut"`
	Payout   int        `db:"payout"`
	Fishing  *string    `db:"fishing"` // 正在釣魚的狀態（casting／fighting；沒有時 nil）
}

// partyMembers 隊員，船長在最前面、其他依上船順序。名字一律用目前的農場名稱（2026-12-26，原本是註冊時的玩家名稱，改名後不會更新）。
func partyMembers(ctx context.Context, t *db.Tx, party *partyRow, now time.Time) ([]partyMemberRow, error) {
	return db.QueryStructs[partyMemberRow](ctx, t, `SELECT m.farm_id, f.player_id, f.name, m.ready, m.ends_at, m.left_at,
			m.sold, m.cut, m.payout,
			(SELECT s.status FROM fishing_sessions s WHERE s.farm_id = m.farm_id AND s.status = ANY($4)
				AND (s.status <> 'casting' OR s.react_deadline > $3) LIMIT 1) AS fishing
		FROM fishing_party_members m JOIN farms f ON f.id = m.farm_id
		WHERE m.party_id = $1 AND `+aboardSQL+` ORDER BY (m.farm_id = $2) DESC, m.joined_at, m.farm_id`, party.ID, party.CaptainFarm, now, fishing.ActiveStatuses)
}

func getParty(ctx context.Context, t *db.Tx, id int64, lock bool) (*partyRow, error) {
	sql := "SELECT " + partyCols + " FROM fishing_parties p WHERE p.id = $1"
	if lock {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[partyRow](ctx, t, sql, id)
}

// myParty 這座農場現在所在的隊伍（招募中，或出航了還沒結算）；沒有時回傳 nil。招募逾時的隊伍當作沒有。
func myParty(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (*partyRow, error) {
	p, err := db.QueryStruct[partyRow](ctx, t, "SELECT "+partyCols+` FROM fishing_party_members m JOIN fishing_parties p ON p.id = m.party_id
		WHERE m.farm_id = $1 AND m.active`, farmID)
	if err != nil || p == nil || p.expired(now) {
		return nil, err
	}
	return p, nil
}

// lockedParty 鎖定自己現在所在的隊伍（農場已鎖定）；招募逾時的在這裡解散，回傳 nil。
func lockedParty(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (*partyRow, error) {
	id, found, err := db.QueryValue[int64](ctx, t, "SELECT party_id FROM fishing_party_members WHERE farm_id = $1 AND active", farmID)
	if err != nil || !found {
		return nil, err
	}
	p, err := getParty(ctx, t, id, true)
	if err != nil || p == nil {
		return nil, err
	}
	if p.expired(now) {
		return nil, cancelParty(ctx, t, p.ID, now)
	}
	if p.Status != partyRecruiting && p.Status != partySailing { // 等鎖的時候已經解散或結算
		return nil, nil
	}
	return p, nil
}

// cancelParty 解散招募中的隊伍（隊伍已鎖定）：不扣費、不用掉出航券。記下時間，隊員看得到隊伍解散了（party_seat.go）。
func cancelParty(ctx context.Context, t *db.Tx, id int64, now time.Time) error {
	if _, err := t.Exec(ctx, "UPDATE fishing_parties SET status = 'cancelled' WHERE id = $1 AND status = 'recruiting'", id); err != nil {
		return err
	}
	_, err := t.Exec(ctx, "UPDATE fishing_party_members SET active = false, left_at = $2 WHERE party_id = $1 AND active", id, now)
	return err
}

// ---------- 魚艙 ----------

type holdInfo struct {
	ID       int64 `db:"id"`
	Capacity int   `db:"hold_capacity"`
	Count    int   `db:"count"`
}

func (h *holdInfo) full() bool { return h.Count >= h.Capacity }

// sailingHold 還在出航（沒結算）的隊伍的魚艙；party 是 0 或已經結算時回傳 nil（魚進自己的魚簍）。
func sailingHold(ctx context.Context, t *db.Tx, party int64) (*holdInfo, error) {
	if party == 0 {
		return nil, nil
	}
	return db.QueryStruct[holdInfo](ctx, t, `SELECT p.id, p.hold_capacity, (SELECT count(*)::int FROM farm_fish f WHERE f.party_id = p.id) AS count
		FROM fishing_parties p WHERE p.id = $1 AND p.status = 'sailing'`, party)
}

// hold 的 party_id 值（nil = 進魚簍）。
func (h *holdInfo) partyID() any {
	if h == nil {
		return nil
	}
	return h.ID
}

// UpgradeHold 升級共用魚艙：扣金幣、容量 +HoldStep，下一次組隊出航生效（不用有船）。
func (f *FishingService) UpgradeHold(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if need := boat.HoldFarmLevel(); farm.Level < need {
			return ActionResult{}, gameerr.Validationf("共用魚艙要農場 Lv.%d（目前 Lv.%d）。", need, farm.Level)
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		next := st.HoldLevel + 1
		if next > boat.HoldMax() {
			return ActionResult{}, gameerr.New(gameerr.AlreadyExists, "共用魚艙已經是最高等級了。")
		}
		price := boat.HoldPrice(next)
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %s，目前只有 %s。", numfmt.Comma(price), numfmt.Comma(farm.Gold))
		}
		farm.Gold -= price
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := f.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("共用魚艙升到 Lv.%d，金幣 -%d", next, price),
			rec{ItemCode: boat.HoldItemCode, Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		st.HoldLevel = next
		if err := saveBoat(ctx, t, farm.ID, tool, st, f.now()); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "📦 共用魚艙升到 Lv.%d：%d 格（花費 %s 金幣），下一次當船長時生效。", next, boat.HoldCapacity(next), numfmt.Comma(price)),
			farm.Gold, -price, "", 0), nil
	})
}

// ---------- 上船條件 ----------

// crewBait 檢查出航的裝備（魚竿、魚線、魚餌），回傳裝備中的魚餌代碼。
func crewBait(ctx context.Context, t *db.Tx, farmID int64) (string, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
	if err != nil {
		return "", err
	}
	for _, k := range []string{"rod", "line"} {
		if _, ok := equipped[k]; !ok {
			return "", gameerr.Validationf("還沒有裝備%s，請先到「🛒 釣具商店」購買並裝備。", fishing.GearKindNames[k])
		}
	}
	if b, ok := equipped["bait"]; ok && b.Owned.Quantity > 0 {
		return b.Gear.Code, nil
	}
	return "", nil
}

// crewCheck 這座農場現在能不能上船（farm 已鎖定或只讀）；captain 是船長（船員的等級門檻較低、不看自己漁船的整備）。
func crewCheck(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, spot int, now time.Time, captain bool) error {
	bait, err := crewBait(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	tickets := 0
	if captain && st.Cooling(now) { // 🎫 有出航券就不看整備（2026-12-27）；平常不用多查一次
		if tickets, err = ticketCount(ctx, t, farm.ID, spot); err != nil {
			return err
		}
	}
	if err := st.CrewError(spot, farm.Level, bait, farm.Gold, now, captain, tickets); err != nil || spot != fishing.SpotLegend {
		return err
	}
	jigs, baits, err := legendBaits(ctx, t, farm.ID) // 🌠 傳說海域三種釣法都會用到：兩種餌都要帶
	if err != nil {
		return err
	}
	return boat.LegendBaitError(jigs, baits)
}

// partyContext 組隊出航的交易紀錄算在哪個群組：船的群組；不是那個群組成員的船員（2026-12-25 起不限群組）算在自己的主群組。
func partyContext(ctx context.Context, t *db.Tx, farm *models.Farm, p *partyRow) (rec, error) {
	if farm.HomeGroupID == nil || *farm.HomeGroupID != p.GroupID {
		member, err := groups.IsMember(ctx, t, p.GroupID, farm.PlayerID)
		if err != nil {
			return rec{}, err
		}
		if !member {
			return rec{SetContext: true, ContextGroupID: farm.HomeGroupID}, nil
		}
	}
	return ctxGroup(p.GroupID), nil
}

func ticketCount(ctx context.Context, t *db.Tx, farmID int64, spot int) (int, error) {
	return inventory.GetQuantity(ctx, t, farmID, boat.Ticket(spot), "normal", "none")
}

func (f *FishingService) partyGroup(farm *models.Farm) (int64, error) {
	if farm.HomeGroupID == nil {
		return 0, gameerr.Validationf("你的農場沒有主群組，不能組隊出航。到 Discord 伺服器中開啟面板就會設定。")
	}
	return *farm.HomeGroupID, nil
}

// joinReady 建立隊伍、上船共同的檢查：沒有在釣魚、沒有在別隊、條件都符合（農場已鎖定）。
func (f *FishingService) joinReady(ctx context.Context, t *db.Tx, farm *models.Farm, spot int, now time.Time, captain bool) (*models.FarmTool, boat.State, error) {
	if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
		return nil, boat.State{}, err
	}
	in, err := lockedParty(ctx, t, farm.ID, now)
	if err != nil {
		return nil, boat.State{}, err
	}
	if in != nil {
		return nil, boat.State{}, partyBusy(in)
	}
	tool, st, err := lockedBoat(ctx, t, farm.ID)
	if err != nil {
		return nil, st, err
	}
	return tool, st, crewCheck(ctx, t, farm, st, spot, now, captain)
}

func partyBusy(p *partyRow) error {
	if p.Status == partySailing {
		return gameerr.Validationf("上一趟組隊出航還沒結算，等大家都回航後再出航。")
	}
	return gameerr.Validationf("你已經在一艘船上等出發了，要先離開那艘船。")
}

// ---------- 建立、上船、離開 ----------

// CreateParty 當船長建立隊伍，開始招募（還不扣出航費、不用掉出航券）。
func (f *FishingService) CreateParty(ctx context.Context, playerID int64, spot int) (ActionResult, error) {
	if !boat.IsSea(spot) {
		return ActionResult{}, gameerr.Validationf("只有外海、深海、傳說海域要出航。")
	}
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		group, err := f.partyGroup(farm)
		if err != nil {
			return ActionResult{}, err
		}
		_, st, err := f.joinReady(ctx, t, farm, spot, now, true)
		if err != nil {
			return ActionResult{}, err
		}
		tickets, err := ticketCount(ctx, t, farm.ID, spot)
		if err != nil {
			return ActionResult{}, err
		}
		level, ticket, err := st.CaptainShip(spot, tickets, now)
		if err != nil {
			return ActionResult{}, err
		}
		c := boat.Current().Party
		id, err := db.InsertReturningID(ctx, t, "fishing_parties", db.C("group_id", group), db.C("captain_farm_id", farm.ID),
			db.C("spot", spot), db.C("ticket", ticket), db.C("ship_level", level), db.C("hold_capacity", boat.HoldCapacity(st.HoldLevel)),
			db.C("share_pct", c.Share(st.LowShare)), db.C("created_at", now), db.C("expires_at", now.Add(time.Duration(c.RecruitMinutes)*time.Minute)))
		if err != nil {
			return ActionResult{}, err
		}
		if err := db.Insert(ctx, t, "fishing_party_members", db.C("party_id", id), db.C("farm_id", farm.ID), db.C("joined_at", now)); err != nil {
			return ActionResult{}, err
		}
		if err := clearMissed(ctx, t, farm.ID, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🚢 開始招募去%s的船員！%d 分鐘內按「⛵ 出發」，時間到會自動解散（不扣出航費）。", fishing.SpotLabel(spot), c.RecruitMinutes),
			farm.Gold, 0, "", 0), nil
	})
}

// SetPartyShare 船長選這一趟的分成（low = 收比較低的那一種；% 數是管理網站的設定），並記住給下次開船用。
// 出發前才能改；已經有船員上船時只能調低，不會讓人上船後才被多收（和 JoinParty 一樣鎖隊伍，不會同時有人上船）。
func (f *FishingService) SetPartyShare(ctx context.Context, playerID int64, low bool) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		p, err := lockedParty(ctx, t, farm.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if p == nil || p.Status != partyRecruiting {
			return ActionResult{}, gameerr.Validationf("這艘船已經出發或解散了。")
		}
		if p.CaptainFarm != farm.ID {
			return ActionResult{}, gameerr.Validationf("只有船長可以改分成。")
		}
		pct := boat.Current().Party.Share(low)
		if pct > p.SharePct {
			crew, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM fishing_party_members WHERE party_id = $1 AND farm_id <> $2", p.ID, farm.ID)
			if err != nil {
				return ActionResult{}, err
			}
			if crew > 0 {
				return ActionResult{}, gameerr.Validationf("已經有人上船了，這一趟的分成只能調低。")
			}
		}
		if _, err := t.Exec(ctx, "UPDATE fishing_parties SET share_pct = $2 WHERE id = $1", p.ID, pct); err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		st.LowShare = low
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "👑 船長分成改成 %d%%，下次開船也會照這個設定。", pct), farm.Gold, 0, "", 0), nil
	})
}

// JoinParty 上船（出航頁的選單、頻道的招募卡都用這個）：沒滿、條件都符合就能上，不限群組（2026-12-25 使用者要求）。
func (f *FishingService) JoinParty(ctx context.Context, playerID, partyID int64) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		peek, err := getParty(ctx, t, partyID, false)
		if err != nil {
			return ActionResult{}, err
		}
		if peek == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到這艘船。")
		}
		if peek.Status != partyRecruiting || peek.expired(now) {
			return ActionResult{}, gameerr.Validationf("這艘船已經出發或解散了。")
		}
		if mine, err := myParty(ctx, t, farm.ID, now); err != nil {
			return ActionResult{}, err
		} else if mine != nil && mine.ID == partyID {
			return result(txt(ctx, "你已經在這艘船上了。"), farm.Gold, 0, "", 0), nil
		}
		if _, _, err := f.joinReady(ctx, t, farm, peek.Spot, now, false); err != nil {
			return ActionResult{}, err
		}
		p, err := getParty(ctx, t, partyID, true) // 鎖隊伍：最後一個位子只有一個人搶得到
		if err != nil {
			return ActionResult{}, err
		}
		if p == nil || p.Status != partyRecruiting {
			return ActionResult{}, gameerr.Validationf("這艘船已經出發或解散了。")
		}
		n, _, err := db.QueryValue[int](ctx, t, "SELECT count(*)::int FROM fishing_party_members WHERE party_id = $1", partyID)
		if err != nil {
			return ActionResult{}, err
		}
		if n >= boat.MaxCrew(p.Spot) {
			return ActionResult{}, gameerr.Validationf("這艘船已經滿了（%d 人）。", n)
		}
		if err := db.Insert(ctx, t, "fishing_party_members", db.C("party_id", partyID), db.C("farm_id", farm.ID), db.C("joined_at", now)); err != nil {
			return ActionResult{}, err
		}
		if err := clearMissed(ctx, t, farm.ID, now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🙋 上船了！按「✅ 準備好了」，船長出發時才扣出航費 %s 金幣。", numfmt.Comma(boat.TripFee(p.Spot))), farm.Gold, 0, "", 0), nil
	})
}

// LeaveParty 招募中：船員離開、船長解散；出航中：提早下船（釣到的魚照樣分，出航費不退）。
func (f *FishingService) LeaveParty(ctx context.Context, playerID int64) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		p, err := lockedParty(ctx, t, farm.ID, now)
		if err != nil {
			return ActionResult{}, err
		}
		if p == nil {
			return result(txt(ctx, "你現在沒有在船上。"), farm.Gold, 0, "", 0), nil
		}
		if p.Status == partyRecruiting {
			msg, err := f.leaveRecruiting(ctx, t, farm.ID, p, now)
			return result(msg, farm.Gold, 0, "", 0), err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if st.OnParty(now) != p.ID {
			return result(txt(ctx, "你已經回航了，等大家都回來就會結算。"), farm.Gold, 0, "", 0), nil
		}
		if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return ActionResult{}, err
		}
		st.LeaveTrip()
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, "UPDATE fishing_party_members SET left_at = $3 WHERE party_id = $1 AND farm_id = $2", p.ID, farm.ID, now); err != nil {
			return ActionResult{}, err
		}
		return result(txt(ctx, "🏝️ 你先下船了。釣到的魚留在魚艙，結算時照樣分錢。"), farm.Gold, 0, "", 0), nil
	})
}

// leaveRecruiting 招募中離開（隊伍已鎖定）：船長離開就解散。
func (f *FishingService) leaveRecruiting(ctx context.Context, t *db.Tx, farmID int64, p *partyRow, now time.Time) (string, error) {
	if p.CaptainFarm == farmID {
		if err := cancelParty(ctx, t, p.ID, now); err != nil {
			return "", err
		}
		return txt(ctx, "隊伍解散了，沒有扣出航費。"), clearMissed(ctx, t, farmID, now) // 船長自己解散的，不用再說明
	}
	_, err := t.Exec(ctx, "DELETE FROM fishing_party_members WHERE party_id = $1 AND farm_id = $2", p.ID, farmID)
	return txt(ctx, "你離開了這艘船，沒有扣出航費。"), err
}

// ---------- 準備、人機確認、出發 ----------

// ReadyParty 船員按「準備好了」、船長按「出發」：先做一次人機確認（答對才算，見 AnswerFishingCheck）。
// 船長已經確認過（上次出發時有條件不符）就直接出發。
func (f *FishingService) ReadyParty(ctx context.Context, playerID int64) (FishingView, error) {
	now := f.now()
	v, err := inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		p, err := lockedParty(ctx, t, farm.ID, now)
		if err != nil {
			return FishingView{}, err
		}
		if p == nil || p.Status != partyRecruiting {
			return FishingView{Phase: PhaseParty, Note: txt(ctx, "這艘船已經出發或解散了。")}, nil
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if err := f.ensureNotFishing(ctx, t, farm, now); err != nil {
			return FishingView{}, err
		}
		if err := crewCheck(ctx, t, farm, st, p.Spot, now, farm.ID == p.CaptainFarm); err != nil {
			return FishingView{}, err
		}
		ready, _, err := db.QueryValue[bool](ctx, t, "SELECT ready FROM fishing_party_members WHERE party_id = $1 AND farm_id = $2", p.ID, farm.ID)
		if err != nil {
			return FishingView{}, err
		}
		if ready || !fishing.GuardEnabled {
			return f.partyReady(ctx, t, farm.ID, p)
		}
		guard, err := f.guardRow(ctx, t, farm)
		if err != nil {
			return FishingView{}, err
		}
		if guard.LockedUntil != nil && now.Before(*guard.LockedUntil) {
			return FishingView{}, gameerr.Validationf("人機確認沒有通過，釣魚暫停中，請稍後再試。")
		}
		st.PendingParty, st.PendingTrip = p.ID, 0
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return FishingView{}, err
		}
		note := txt(ctx, "✅ 上船前先做一次人機確認：答對就準備完成，船長出發時才扣出航費。")
		if p.CaptainFarm == farm.ID {
			note = txt(ctx, "⛵ 出航前先做一次人機確認：答對才出發、才扣出航費。")
		}
		return guardCheckView(ctx, t, guard, now, note)
	})
	return f.afterReady(ctx, playerID, v, err)
}

// afterReady 船長準備好了：在新的交易裡出發。
func (f *FishingService) afterReady(ctx context.Context, playerID int64, v FishingView, err error) (FishingView, error) {
	if err != nil || v.Phase != phasePartyDepart {
		return v, err
	}
	return f.departParty(ctx, playerID)
}

// partyReady 標記準備好（農場、隊伍已鎖定）；船長回傳 phasePartyDepart。
func (f *FishingService) partyReady(ctx context.Context, t *db.Tx, farmID int64, p *partyRow) (FishingView, error) {
	if _, err := t.Exec(ctx, "UPDATE fishing_party_members SET ready = true WHERE party_id = $1 AND farm_id = $2", p.ID, farmID); err != nil {
		return FishingView{}, err
	}
	if p.CaptainFarm == farmID {
		return FishingView{Phase: phasePartyDepart}, nil
	}
	return FishingView{Phase: PhaseParty, Note: txt(ctx, "✅ 準備好了！等船長出發。")}, nil
}

// answerParty 上船前的人機確認結果（農場已鎖定）：答對準備完成；答錯離開隊伍（船長答錯就解散），都不扣出航費。
func (f *FishingService) answerParty(ctx context.Context, t *db.Tx, farm *models.Farm, partyID int64, passed bool, now time.Time) (FishingView, error) {
	p, err := lockedParty(ctx, t, farm.ID, now)
	if err != nil {
		return FishingView{}, err
	}
	if p == nil || p.ID != partyID || p.Status != partyRecruiting {
		return FishingView{Phase: PhaseParty, Note: txt(ctx, "這艘船已經出發或解散了。")}, nil
	}
	if passed {
		return f.partyReady(ctx, t, farm.ID, p)
	}
	msg, err := f.leaveRecruiting(ctx, t, farm.ID, p, now)
	return FishingView{Note: msg}, err
}

// lockPartyFarms 依編號由小到大鎖定隊伍所有人的農場，再鎖隊伍；隊伍不存在時回傳 nil。
func lockPartyFarms(ctx context.Context, t *db.Tx, partyID int64) (*partyRow, map[int64]*models.Farm, error) {
	ids, err := db.QueryValues[int64](ctx, t, "SELECT farm_id FROM fishing_party_members m WHERE party_id = $1 AND "+aboardSQL+" ORDER BY farm_id", partyID)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[int64]*models.Farm, len(ids))
	for _, id := range ids {
		farm, err := farms.GetByID(ctx, t, id, true)
		if err != nil {
			return nil, nil, err
		}
		if farm != nil {
			out[id] = farm
		}
	}
	p, err := getParty(ctx, t, partyID, true)
	return p, out, err
}

// departParty 出發：船長和準備好、條件都符合的人一起扣出航費、開始冷卻；其他人留在岸上（不扣費）。出發後船長馬上拋第一竿（深海、傳說海域先選釣法）。
func (f *FishingService) departParty(ctx context.Context, playerID int64) (FishingView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (FishingView, error) {
		me, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return FishingView{}, err
		}
		mine, err := myParty(ctx, t, me.ID, now)
		if err != nil {
			return FishingView{}, err
		}
		if mine == nil || mine.Status != partyRecruiting {
			return FishingView{Phase: PhaseParty, Note: txt(ctx, "這艘船已經出發或解散了。")}, nil
		}
		p, crew, err := lockPartyFarms(ctx, t, mine.ID)
		if err != nil {
			return FishingView{}, err
		}
		captain := crew[me.ID]
		if p == nil || p.Status != partyRecruiting || p.expired(now) || captain == nil { // 等鎖的時候已經出發或解散
			return FishingView{Phase: PhaseParty, Note: txt(ctx, "這艘船已經出發或解散了。")}, nil
		}
		if p.CaptainFarm != me.ID {
			return FishingView{}, gameerr.Validationf("只有船長可以出發。")
		}
		if err := f.ensureNotFishing(ctx, t, captain, now); err != nil {
			return FishingView{}, err
		}
		members, err := partyMembers(ctx, t, p, now)
		if err != nil {
			return FishingView{}, err
		}
		_, bst, err := lockedBoat(ctx, t, captain.ID)
		if err != nil {
			return FishingView{}, err
		}
		tickets, err := ticketCount(ctx, t, captain.ID, p.Spot)
		if err != nil {
			return FishingView{}, err
		}
		level, ticket, err := bst.CaptainShip(p.Spot, tickets, now)
		if err != nil {
			return FishingView{}, err
		}
		storm := weather.Today(now).Code == weather.Storm
		aboard, names := 0, []string(nil)
		var ashore []string
		for _, m := range members {
			farm := crew[m.FarmID]
			if farm == nil { // 讀名單之後才上船的人：一定還沒準備好
				ashore = append(ashore, m.Name)
				if err := leaveAshore(ctx, t, p.ID, m.FarmID, now); err != nil {
					return FishingView{}, err
				}
				continue
			}
			tool, st, err := lockedBoat(ctx, t, farm.ID)
			if err != nil {
				return FishingView{}, err
			}
			isCaptain := farm.ID == p.CaptainFarm
			bad := crewCheck(ctx, t, farm, st, p.Spot, now, isCaptain)
			if _, known := gameerr.As(bad); bad != nil && (isCaptain || !known) {
				return FishingView{}, bad
			}
			if !isCaptain && (bad != nil || !m.Ready) {
				ashore = append(ashore, m.Name)
				if err := leaveAshore(ctx, t, p.ID, farm.ID, now); err != nil {
					return FishingView{}, err
				}
				continue
			}
			if _, err := f.settleAutoFish(ctx, t, farm); err != nil { // 和單人出航一樣，先把自動釣魚機結算到現在
				return FishingView{}, err
			}
			if err := f.boardParty(ctx, t, farm, tool, st, p, level, isCaptain && !ticket, storm, now); err != nil {
				return FishingView{}, err
			}
			aboard++
			names = append(names, m.Name)
		}
		if ticket {
			ok, err := inventory.Remove(ctx, t, captain.ID, boat.Ticket(p.Spot), 1, "normal", "none")
			if err != nil {
				return FishingView{}, err
			}
			if !ok {
				return FishingView{}, gameerr.New(gameerr.InsufficientItems, "%s用完了。", boat.ItemLabel(boat.Ticket(p.Spot)))
			}
		}
		if _, err := t.Exec(ctx, `UPDATE fishing_parties SET status = 'sailing', departed_at = $2, ticket = $3, ship_level = $4, hold_capacity = $5
			WHERE id = $1`, p.ID, now, ticket, level, boat.HoldCapacity(bst.HoldLevel)); err != nil {
			return FishingView{}, err
		}
		if _, bst, err = lockedBoat(ctx, t, captain.ID); err != nil { // 出發之後的狀態
			return FishingView{}, err
		}
		v, err := f.firstCast(ctx, t, captain, bst, now)
		if err != nil {
			return FishingView{}, err
		}
		v.Trip = txf(ctx, "⛵ %d 人一起出航到%s（每人出航費 %s 金幣）！%d 分鐘內釣到的魚都進共用魚艙。", aboard, fishing.SpotLabel(p.Spot),
			numfmt.Comma(boat.TripFee(p.Spot)), boat.Current().TripMinutes)
		if ticket {
			v.Trip += "\n" + txf(ctx, "%s用掉了 1 張", boat.ItemLabel(boat.Ticket(p.Spot)))
		}
		if len(ashore) > 0 {
			v.Trip += "\n" + txf(ctx, "🏝️ 留在岸上（還沒準備好或條件不符，沒有扣費）：%s", strings.Join(ashore, txt(ctx, "、")))
		}
		if storm {
			v.Trip += "\n" + txf(ctx, "⛈️ 暴風出航：傳說魚機率 %s%%，但魚的強力衝刺變多。", bpPctText(boat.StormLegendBP(p.Spot)))
		}
		slog.Info("組隊出航", "party", p.ID, "group", p.GroupID, "spot", p.Spot, "crew", len(names), "ticket", ticket)
		return v, nil
	})
}

// leaveAshore 出發時留在岸上：資料留著（ends_at 是 NULL），讓玩家知道自己沒上船（party_seat.go；2026-12-25 之前直接刪除，玩家看不出來）。
func leaveAshore(ctx context.Context, t *db.Tx, partyID, farmID int64, now time.Time) error {
	_, err := t.Exec(ctx, "UPDATE fishing_party_members SET active = false, left_at = $3 WHERE party_id = $1 AND farm_id = $2", partyID, farmID, now)
	return err
}

// boardParty 一個人正式出發：扣出航費、記錄出航（次數、冷卻、回航時間）。
func (f *FishingService) boardParty(ctx context.Context, t *db.Tx, farm *models.Farm, tool *models.FarmTool, st boat.State, p *partyRow,
	shipLevel int, ownBoat, storm bool, now time.Time) error {
	fee := boat.TripFee(p.Spot)
	farm.Gold -= fee
	if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return err
	}
	r, err := partyContext(ctx, t, farm, p)
	if err != nil {
		return err
	}
	r.ItemCode, r.GoldDelta = boat.TripItemCode, -fee
	if err := f.record(ctx, t, farm, rules.EvFishingBuy, fmt.Sprintf("組隊出航到%s，出航費 -%d", fishing.SpotLabel(p.Spot), fee), r); err != nil {
		return err
	}
	st.DepartParty(p.Spot, storm, now, p.ID, shipLevel, ownBoat)
	// 目前的釣法在這個釣點不能用時自動換成能用的：沒有船的人上船前還不能換釣法，不換就拋不了竿
	bait, err := crewBait(ctx, t, farm.ID)
	if err != nil {
		return err
	}
	if fishing.MethodError(fishing.MethodOrDefault(st.Method), p.Spot, bait) != "" {
		if st.Method = fishing.MethodBottom; fishing.IsLure(bait) {
			st.Method = fishing.MethodLure
		}
	}
	if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
		return err
	}
	if err := f.questTrip(ctx, t, farm, now); err != nil {
		return err
	}
	_, err = t.Exec(ctx, "UPDATE fishing_party_members SET ready = true, fee = $3, ends_at = $4 WHERE party_id = $1 AND farm_id = $2",
		p.ID, farm.ID, fee, st.TripEnd())
	return err
}

// ---------- 結算 ----------

// SettleParty 結算一隊（重複呼叫、同時呼叫都只結算一次）：所有人都回航，而且沒有人還在拉這趟的魚（最多再等 GraceMinutes 分鐘）。
// 回傳這次有沒有結算。
func (f *FishingService) SettleParty(ctx context.Context, partyID int64) (bool, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (bool, error) {
		p, crew, err := lockPartyFarms(ctx, t, partyID)
		if err != nil || p == nil || p.Status != partySailing {
			return false, err
		}
		members, err := partyMembers(ctx, t, p, now)
		if err != nil {
			return false, err
		}
		var last time.Time // 最後一個人的回航時間
		for _, m := range members {
			end := *p.DepartedAt
			switch {
			case m.LeftAt != nil:
				end = *m.LeftAt
			case m.EndsAt != nil:
				end = *m.EndsAt
			}
			if now.Before(end) {
				return false, nil
			}
			if end.After(last) {
				last = end
			}
		}
		if now.Before(last.Add(time.Duration(boat.Current().Party.GraceMinutes) * time.Minute)) {
			for _, m := range members {
				row, err := fishrepo.ActiveSession(ctx, t, m.FarmID, true)
				if err != nil {
					return false, err
				}
				if row, err = expire(ctx, t, row, now); err != nil {
					return false, err
				}
				if row != nil && readBoatInfo(row.State).Party == p.ID {
					return false, nil // 還在拉這趟的魚
				}
			}
		}
		rows, err := db.QueryStructs[models.FarmFish](ctx, t, "SELECT * FROM farm_fish WHERE party_id = $1 AND sold_at IS NULL ORDER BY id FOR UPDATE", p.ID)
		if err != nil {
			return false, err
		}
		fish := make([]boat.HoldFish, len(rows))
		count := map[int64]int{}
		for i, r := range rows {
			fish[i] = boat.HoldFish{ID: r.ID, Farm: r.FarmID, Price: r.Price, Weight: r.WeightG}
			count[r.FarmID]++
		}
		best, shares := boat.Split(fish, p.CaptainFarm, p.SharePct)
		var bestID *int64
		if best != nil { // 最貴的一條：釣到的人帶走（魚簍滿了也放得進去）
			bestID = &best.ID
			count[best.Farm]--
			if _, err := t.Exec(ctx, "UPDATE farm_fish SET party_id = NULL WHERE id = $1", best.ID); err != nil {
				return false, err
			}
			if _, err := t.Exec(ctx, "UPDATE farm_fish SET sold_at = $2, sold_price = price WHERE party_id = $1 AND sold_at IS NULL", p.ID, now); err != nil {
				return false, err
			}
		}
		for _, m := range members {
			farm, s := crew[m.FarmID], shares[m.FarmID]
			if farm == nil { // 農場在讀名單之後刪除：外鍵已經把隊員與魚一起刪掉，不會走到這裡
				continue
			}
			if err := f.payShare(ctx, t, farm, p, s, count[m.FarmID]); err != nil {
				return false, err
			}
			if _, err := t.Exec(ctx, "UPDATE fishing_party_members SET active = false, sold = $3, cut = $4, payout = $5 WHERE party_id = $1 AND farm_id = $2",
				p.ID, m.FarmID, s.Sold, s.Cut, s.Payout); err != nil {
				return false, err
			}
		}
		if _, err := t.Exec(ctx, "UPDATE fishing_parties SET status = 'settled', settled_at = $2, best_fish_id = $3 WHERE id = $1", p.ID, now, bestID); err != nil {
			return false, err
		}
		slog.Info("組隊出航結算", "party", p.ID, "group", p.GroupID, "crew", len(members), "fish", len(rows))
		return true, nil
	})
}

// payShare 發一個人的錢：先記賣魚的全額，再記分給船長（或船長收到）的部分，兩筆合起來就是實拿。
func (f *FishingService) payShare(ctx context.Context, t *db.Tx, farm *models.Farm, p *partyRow, s boat.Share, fish int) error {
	where, err := partyContext(ctx, t, farm, p)
	if err != nil {
		return err
	}
	cut, desc := -s.Cut, fmt.Sprintf("組隊出航：分給船長 %d 金幣", s.Cut)
	if farm.ID == p.CaptainFarm {
		cut, desc = s.Cut, fmt.Sprintf("組隊出航：船長收到 %d 金幣", s.Cut)
	}
	for _, x := range []struct {
		ev   rules.EventType
		gold int
		qty  int
		desc string
	}{{rules.EvFishSell, s.Sold, fish, fmt.Sprintf("組隊出航結算：賣掉 %d 隻魚，獲得 %d 金幣", fish, s.Sold)}, {rules.EvCrewShare, cut, 0, desc}} {
		if x.gold == 0 {
			continue
		}
		farm.Gold += x.gold
		if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return err
		}
		r := where
		r.GoldDelta, r.Quantity = x.gold, x.qty
		if err := f.record(ctx, t, farm, x.ev, x.desc, r); err != nil {
			return err
		}
	}
	return nil
}

// SettleFishingParties 背景工作（每 60 秒）：解散招募逾時的隊伍、結算都回航的隊伍；回傳結算了幾隊。
// 單一隊伍失敗只記錄，不影響其他隊伍（下一輪會再試）。
func (f *FishingService) SettleFishingParties(ctx context.Context) (int, error) {
	now := f.now()
	due, err := inTx(ctx, f.GameService, func(t *db.Tx) ([]int64, error) {
		old, err := db.QueryValues[int64](ctx, t, `SELECT id FROM fishing_parties WHERE status = 'recruiting' AND expires_at <= $1
			ORDER BY id LIMIT 200 FOR UPDATE SKIP LOCKED`, now)
		if err != nil {
			return nil, err
		}
		for _, id := range old {
			if err := cancelParty(ctx, t, id, now); err != nil {
				return nil, err
			}
		}
		return db.QueryValues[int64](ctx, t, `SELECT p.id FROM fishing_parties p WHERE p.status = 'sailing' AND NOT EXISTS (
			SELECT 1 FROM fishing_party_members m WHERE m.party_id = p.id AND m.left_at IS NULL AND m.ends_at > $1) ORDER BY p.id LIMIT 200`, now)
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range due {
		ok, err := f.SettleParty(ctx, id)
		if err != nil {
			slog.Error("組隊出航結算失敗", "party", id, "error", err)
			continue
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// SettleMyParty 打開釣魚頁、出航頁、結算頁之前先結算自己那一隊（還沒到時間就什麼都不做），不用等背景每 60 秒的結算。
// 面板在讀取整頁的共用交易（RunBatch）之前呼叫：在裡面可能已經鎖了自己的農場，再鎖別人的會打亂鎖定順序。
func (f *FishingService) SettleMyParty(ctx context.Context, playerID int64) error {
	now := f.now()
	id, err := inTx(ctx, f.GameService, func(t *db.Tx) (int64, error) {
		id, _, err := db.QueryValue[int64](ctx, t, `SELECT p.id FROM farms f JOIN fishing_party_members m ON m.farm_id = f.id AND m.active
			JOIN fishing_parties p ON p.id = m.party_id AND p.status = 'sailing'
			WHERE f.player_id = $1 AND NOT EXISTS (SELECT 1 FROM fishing_party_members x WHERE x.party_id = p.id AND x.left_at IS NULL AND x.ends_at > $2)`,
			playerID, now)
		return id, err
	})
	if err != nil || id == 0 {
		return err
	}
	_, err = f.SettleParty(ctx, id)
	return err
}

// ---------- 畫面資料 ----------

// 隊員現在的狀態（面板顯示用）。
const (
	CrewFighting = "fighting" // 拉魚中
	CrewWaiting  = "waiting"  // 等上鉤
	CrewIdle     = "idle"     // 沒在釣
	CrewBack     = "back"     // 已回航
	CrewLeft     = "left"     // 提早下船
)

// CrewMember 隊員。
type CrewMember struct {
	Name    string
	Captain bool
	Me      bool
	Ready   bool
	State   string // 出航中的狀態（Crew*）
}

func crewMembers(rows []partyMemberRow, p *partyRow, farmID int64, now time.Time) []CrewMember {
	out := make([]CrewMember, len(rows))
	for i, m := range rows {
		x := CrewMember{Name: m.Name, Captain: m.FarmID == p.CaptainFarm, Me: m.FarmID == farmID, Ready: m.Ready, State: CrewIdle}
		switch {
		case m.LeftAt != nil:
			x.State = CrewLeft
		case m.Fishing != nil && *m.Fishing == "fighting":
			x.State = CrewFighting
		case m.Fishing != nil:
			x.State = CrewWaiting
		case m.EndsAt != nil && !now.Before(*m.EndsAt):
			x.State = CrewBack
		}
		out[i] = x
	}
	return out
}

// CrewCatch 這一趟釣到的好魚（史詩、傳說；2026-12-24 起也包含自己的）。
type CrewCatch struct {
	Name   string    `db:"name"`
	Fish   string    `db:"fish"`
	Emoji  string    `db:"emoji"`
	Rarity string    `db:"rarity"`
	Price  int       `db:"price"`
	At     time.Time `db:"caught_at"`
	Mine   bool      `db:"mine"` // 自己釣到的
}

// CrewCatchLimit 釣魚畫面最多顯示幾筆好魚（加上自己的魚之後 3 → 5）。
const CrewCatchLimit = 5

// CrewView 釣魚畫面上方的隊伍資訊。
type CrewView struct {
	Spot     int
	Ship     int        // 這艘船的等級：全船都有它的效果（道具各用各的）
	EndsAt   *time.Time // 自己的回航時間
	Hold     int
	Capacity int
	Members  []CrewMember
	Recent   []CrewCatch
}

// Full 魚艙滿了。
func (c *CrewView) Full() bool { return c.Hold >= c.Capacity }

// crewView 出航中（還沒結算）的隊伍資訊；不是隊員、已經結算時回傳 nil。
func crewView(ctx context.Context, t *db.Tx, partyID, farmID int64, now time.Time) (*CrewView, error) {
	hold, err := sailingHold(ctx, t, partyID)
	if err != nil || hold == nil {
		return nil, err
	}
	p, err := getParty(ctx, t, partyID, false)
	if err != nil || p == nil {
		return nil, err
	}
	rows, err := partyMembers(ctx, t, p, now)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rows, func(m partyMemberRow) bool { return m.FarmID == farmID })
	if i < 0 {
		return nil, nil
	}
	v := &CrewView{Spot: p.Spot, Ship: p.ShipLevel, EndsAt: rows[i].EndsAt, Hold: hold.Count, Capacity: hold.Capacity, Members: crewMembers(rows, p, farmID, now)}
	v.Recent, err = db.QueryStructs[CrewCatch](ctx, t, `SELECT fa.name, ft.name AS fish, ft.emoji, f.rarity, f.price, f.caught_at,
		f.farm_id = $2 AS mine
		FROM farm_fish f JOIN fish_types ft ON ft.code = f.fish_code JOIN farms fa ON fa.id = f.farm_id
		WHERE f.party_id = $1 AND f.rarity IN ('epic', 'legendary') ORDER BY f.id DESC LIMIT $3`, partyID, farmID, CrewCatchLimit)
	return v, err
}

// PartyOption 組隊出航的按鈕（當船長）。
type PartyOption struct {
	Spot   int
	Label  string
	Fee    int
	Ticket bool // 出發時會用掉 1 張出航券
	Ready  bool
	Reason string
}

// OpenParty 招募中的船。
type OpenParty struct {
	ID        int64     `db:"id"`
	Captain   string    `db:"captain"`
	Spot      int       `db:"spot"`
	Crew      int       `db:"crew"`
	Capacity  int       `db:"hold_capacity"`
	ExpiresAt time.Time `db:"expires_at"`
	Elsewhere bool      `db:"elsewhere"` // 不是自己所在群組的船
	SharePct  int       `db:"share_pct"` // 船員的魚錢幾 % 給船長
}

// PartyRoom 自己在的、正在等出發的船。
type PartyRoom struct {
	ID        int64
	Spot      int
	Captain   string
	IsCaptain bool // 我是船長
	Ready     bool // 我準備好了
	Members   []CrewMember
	MaxCrew   int
	Capacity  int // 魚艙容量
	Enough    int // 這些人大約需要幾格
	Fee       int
	Ticket    bool // 出發時會用掉 1 張出航券
	SharePct  int  // 船員的魚錢幾 % 給船長
	ExpiresAt time.Time
	Signal    string // 隊伍目前的狀態（PartySignal），面板用來判斷要不要更新
	Blocked   string // 船員：現在出發會留在岸上的原因（魚餌用完等；可以上船時是 ""）
}

// SailView 出航頁。
type SailView struct {
	Now         time.Time
	Gold        int
	FarmLevel   int
	PlayerName  string
	HasGroup    bool
	Active      bool // 正在釣魚
	TripsLeft   int
	TripsPerDay int
	NextTripAt  *time.Time
	OnTrip      bool // 出航中（單人或組隊）
	SpotLabel   string
	TripEndsAt  time.Time
	StormToday  bool
	Solo        []TripOption // 單人（要有船）
	Party       []PartyOption
	Tickets     map[int]int // 釣點 → 出航券張數
	Open        []OpenParty // 招募中的船（不限群組，自己所在群組的排前面）
	Room        *PartyRoom  // 自己在等出發的船
	Crew        *CrewView   // 組隊出航中（或等隊友回航結算）
	Result      int64       // 可以看的最近一次結算（0 = 沒有）
	ResultNew   bool        // 還沒看過
	ServiceFee  int         // 🔧 要保養才能用自己的船時的保養費
	Free        int         // 魚簍空位（單人出航前提醒用）
	BasketWarn  int
	Missed      string // 🏝️ 沒上船的說明（留在岸上、隊伍解散；沒有時是 ""）
	// 🌠 傳說海域（2026-12-28）
	LegendVisited bool // 今天已經去過
	LegendBaitLow bool // 深海誘餌、龍涎香餌可能不夠一趟用
}

// SailPage 出航頁：單人、組隊、招募中的船、自己的隊伍。
func (f *FishingService) SailPage(ctx context.Context, playerID int64) (SailView, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (SailView, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return SailView{}, err
		}
		tool, err := settingsTool(ctx, t, farm.ID, boat.ToolCode, false)
		if err != nil {
			return SailView{}, err
		}
		st := boat.Parse(toolSettings(tool))
		v := SailView{Now: now, Gold: farm.Gold, FarmLevel: farm.Level, HasGroup: farm.HomeGroupID != nil, TripsLeft: st.TripsLeft(now),
			TripsPerDay: boat.Current().TripsPerDay, OnTrip: st.OnTrip(now), StormToday: weather.Today(now).Code == weather.Storm,
			Tickets: map[int]int{}, BasketWarn: boat.Current().BasketWarn}
		if v.OnTrip {
			v.SpotLabel, v.TripEndsAt = fishing.SpotLabel(st.TripSpot), st.TripEnd()
		}
		if end := st.CooldownEnd(); !end.IsZero() && now.Before(end) {
			v.NextTripAt = &end
		}
		if st.Level >= boat.LevelOffshore && st.NeedsService() {
			v.ServiceFee = st.ServiceFee()
		}
		active, err := fishrepo.ActiveSession(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		v.Active = active != nil && !needsExpire(active, now)
		capacity, err := f.fishBasketCapacity(ctx, t, farm)
		if err != nil {
			return v, err
		}
		n, err := fishrepo.BasketCount(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		v.Free = capacity - n
		p, err := myParty(ctx, t, farm.ID, now)
		if err != nil {
			return v, err
		}
		if p != nil {
			return f.sailParty(ctx, t, farm, st, p, v, now)
		}
		if !v.OnTrip {
			seat, err := partySeat(ctx, t, farm.ID, now)
			if err != nil {
				return v, err
			}
			v.Missed = missedNote(ctx, seat)
		}
		if v.Result, v.ResultNew, err = lastResult(ctx, t, farm.ID, now); err != nil {
			return v, err
		}
		bait, gearErr := crewBait(ctx, t, farm.ID)
		if _, known := gameerr.As(gearErr); gearErr != nil && !known {
			return v, gearErr
		}
		v.Solo = tripOptions(st, bait, farm.Gold, now)
		jigs, baits, err := legendBaits(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		v.LegendVisited, v.LegendBaitLow = st.LegendVisited(now), baits > 0 && baits < boat.LegendBaitWarn
		for _, spot := range []int{fishing.SpotOffshore, fishing.SpotAbyss, fishing.SpotLegend} {
			tickets, err := ticketCount(ctx, t, farm.ID, spot)
			if err != nil {
				return v, err
			}
			v.Tickets[spot] = tickets
			o := PartyOption{Spot: spot, Label: fishing.SpotLabel(spot), Fee: boat.TripFee(spot)}
			why := gearErr
			if why == nil {
				why = st.CrewError(spot, farm.Level, bait, farm.Gold, now, true, tickets)
			}
			if why == nil && spot == fishing.SpotLegend {
				why = boat.LegendBaitError(jigs, baits)
			}
			_, ticket, shipErr := st.CaptainShip(spot, tickets, now)
			if why == nil {
				why = shipErr
			}
			if o.Ticket = ticket; why != nil {
				o.Reason = why.Error()
			} else {
				o.Ready = v.HasGroup
			}
			v.Party = append(v.Party, o)
		}
		// 招募中的船：不限群組（2026-12-25），自己所在群組（主群組，或自己是成員）的排前面
		v.Open, err = db.QueryStructs[OpenParty](ctx, t, `SELECT p.id, fa.name AS captain, p.spot, p.hold_capacity, p.expires_at, p.share_pct,
				(SELECT count(*)::int FROM fishing_party_members m WHERE m.party_id = p.id) AS crew,
				p.group_id IS DISTINCT FROM $1 AND NOT EXISTS (SELECT 1 FROM group_members gm WHERE gm.group_id = p.group_id AND gm.player_id = $3) AS elsewhere
			FROM fishing_parties p JOIN farms fa ON fa.id = p.captain_farm_id
			WHERE p.status = 'recruiting' AND p.expires_at > $2 ORDER BY elsewhere, p.id LIMIT 25`, farm.HomeGroupID, now, farm.PlayerID)
		return v, err
	})
}

// sailParty 自己在隊伍裡時的出航頁：等出發的船，或出航中的隊伍。
func (f *FishingService) sailParty(ctx context.Context, t *db.Tx, farm *models.Farm, st boat.State, p *partyRow, v SailView, now time.Time) (SailView, error) {
	if p.Status == partySailing {
		var err error
		v.Crew, err = crewView(ctx, t, p.ID, farm.ID, now)
		return v, err
	}
	signal, err := partySignal(ctx, t, farm.PlayerID, now) // 比隊員清單先讀：中間有變化時，下次檢查會再更新一次
	if err != nil {
		return v, err
	}
	rows, err := partyMembers(ctx, t, p, now)
	if err != nil {
		return v, err
	}
	room := &PartyRoom{ID: p.ID, Spot: p.Spot, IsCaptain: p.CaptainFarm == farm.ID, Members: crewMembers(rows, p, farm.ID, now), MaxCrew: boat.MaxCrew(p.Spot),
		Capacity: p.HoldCapacity, Enough: boat.HoldEnough(len(rows)), Fee: boat.TripFee(p.Spot), Ticket: p.Ticket, SharePct: p.SharePct,
		ExpiresAt: p.ExpiresAt, Signal: signal}
	for _, m := range rows {
		if m.FarmID == p.CaptainFarm {
			room.Captain = m.Name
		}
		if m.FarmID == farm.ID {
			room.Ready = m.Ready
		}
	}
	if room.IsCaptain { // 招募中升級魚艙、保養好船或拿到出航券都會影響出發
		room.Capacity = boat.HoldCapacity(st.HoldLevel)
		room.Ticket = !st.OwnBoatReady(p.Spot, now)
	} else if room.Blocked, err = crewBlocked(ctx, t, farm, st, p.Spot, now); err != nil {
		return v, err
	}
	v.Room = room
	return v, nil
}

// lastResult 最近一次可以看的結算（保留 ResultDays 天）。
func lastResult(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (id int64, unseen bool, err error) {
	type row struct {
		ID     int64 `db:"id"`
		Unseen bool  `db:"unseen"`
	}
	r, err := db.QueryStruct[row](ctx, t, `SELECT p.id, m.seen_at IS NULL AS unseen FROM fishing_party_members m JOIN fishing_parties p ON p.id = m.party_id
		WHERE m.farm_id = $1 AND m.ends_at IS NOT NULL AND p.status = 'settled' AND p.settled_at > $2 ORDER BY p.id DESC LIMIT 1`, farmID,
		now.AddDate(0, 0, -boat.Current().Party.ResultDays))
	if err != nil || r == nil {
		return 0, false, err
	}
	return r.ID, r.Unseen, nil
}

// PartySignal 等出發時偵測有沒有變化（有人上船、準備好、出發、解散、船長改了分成）：內容一樣就不用重畫面板。
func (f *FishingService) PartySignal(ctx context.Context, playerID int64) (string, error) {
	return inTx(ctx, f.GameService, func(t *db.Tx) (string, error) { return partySignal(ctx, t, playerID, f.now()) })
}

func partySignal(ctx context.Context, t *db.Tx, playerID int64, now time.Time) (string, error) {
	s, _, err := db.QueryValue[string](ctx, t, `SELECT p.id || ':' || p.status || ':' || p.share_pct || ':' || coalesce((SELECT string_agg(x.farm_id || (CASE WHEN x.ready THEN '+' ELSE '-' END), ',' ORDER BY x.farm_id)
				FROM fishing_party_members x WHERE x.party_id = p.id), '')
			FROM farms f JOIN fishing_party_members m ON m.farm_id = f.id AND m.active JOIN fishing_parties p ON p.id = m.party_id
			WHERE f.player_id = $1 AND (p.status <> 'recruiting' OR p.expires_at > $2)`, playerID, now)
	return s, err
}

// PartyShare 結算（或魚艙清單）裡的一個人。
type PartyShare struct {
	FarmID  int64
	Name    string
	Captain bool
	Me      bool
	Counts  map[string]int // 稀有度 → 幾條（含帶走的那條）
	Fish    int
	Sold    int // 賣出（結算前是目前的魚價合計）
	Cut     int // 給船長的錢（船長是收到的）
	Payout  int
}

// PartyFish 魚艙裡的一條魚。
type PartyFish struct {
	FishView
	FarmID int64
	Owner  string
	Best   bool
}

// PartyReport 魚艙清單（出航中）或結算畫面。
type PartyReport struct {
	ID         int64
	Spot       int
	Settled    bool
	Capacity   int
	EndsAt     *time.Time // 出航中：自己的回航時間
	DepartedAt time.Time
	Counts     map[string]int
	Sold       int
	Members    []PartyShare
	Fish       []PartyFish // 依價值排序
	Best       *PartyFish
	SharePct   int
	PlayerName string
}

// PartyReport 目前這趟的魚艙，或最近一次的結算；只看得到自己在裡面的隊伍。
func (f *FishingService) PartyReport(ctx context.Context, playerID int64) (PartyReport, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (PartyReport, error) {
		farm, err := f.farmOf(ctx, t, playerID)
		if err != nil {
			return PartyReport{}, err
		}
		p, err := myParty(ctx, t, farm.ID, now)
		if err != nil {
			return PartyReport{}, err
		}
		if p == nil || p.Status != partySailing {
			id, unseen, err := lastResult(ctx, t, farm.ID, now)
			if err != nil {
				return PartyReport{}, err
			}
			if id == 0 {
				return PartyReport{}, gameerr.NotFoundf("沒有可以看的組隊出航結算（只保留 %d 天）。", boat.Current().Party.ResultDays)
			}
			if p, err = getParty(ctx, t, id, false); err != nil || p == nil {
				return PartyReport{}, err
			}
			if unseen {
				if _, err := t.Exec(ctx, "UPDATE fishing_party_members SET seen_at = $3 WHERE party_id = $1 AND farm_id = $2 AND seen_at IS NULL", p.ID, farm.ID, now); err != nil {
					return PartyReport{}, err
				}
			}
		}
		return partyReport(ctx, t, p, farm.ID, now)
	})
}

func partyReport(ctx context.Context, t *db.Tx, p *partyRow, farmID int64, now time.Time) (PartyReport, error) {
	rows, err := partyMembers(ctx, t, p, now)
	if err != nil {
		return PartyReport{}, err
	}
	fish, err := fishrepo.PartyFish(ctx, t, p.ID, p.BestFishID)
	if err != nil {
		return PartyReport{}, err
	}
	r := PartyReport{ID: p.ID, Spot: p.Spot, Settled: p.Status == partySettled, Capacity: p.HoldCapacity, DepartedAt: *p.DepartedAt,
		Counts: map[string]int{}, SharePct: p.SharePct}
	at := map[int64]int{}
	for i, m := range rows {
		at[m.FarmID] = i
		x := PartyShare{FarmID: m.FarmID, Name: m.Name, Captain: m.FarmID == p.CaptainFarm, Me: m.FarmID == farmID, Counts: map[string]int{},
			Sold: m.Sold, Cut: m.Cut, Payout: m.Payout}
		if x.Me {
			r.EndsAt, r.PlayerName = m.EndsAt, m.Name
		}
		r.Members = append(r.Members, x)
		r.Sold += m.Sold
	}
	for _, x := range fish {
		i, ok := at[x.Fish.FarmID]
		if !ok {
			continue
		}
		m := &r.Members[i]
		pf := PartyFish{FishView: NewFishView(x.Fish, x.Type), FarmID: m.FarmID, Owner: m.Name, Best: p.BestFishID != nil && *p.BestFishID == x.Fish.ID}
		r.Counts[x.Fish.Rarity]++
		m.Counts[x.Fish.Rarity]++
		m.Fish++
		if !r.Settled {
			m.Sold += x.Fish.Price
			r.Sold += x.Fish.Price
		}
		r.Fish = append(r.Fish, pf)
		if pf.Best {
			r.Best = &r.Fish[len(r.Fish)-1]
		}
	}
	return r, nil
}
