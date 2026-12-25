package services

// 群組合作訂單（Go 版新增，2026-12-06，Migration 0053；規則見 game/grouporder）。
//
//   - 每個群組同時最多一張（部分唯一索引 uq_group_orders_open）。逾時、產生下一張都在有人打開頁面時順便做，不需要背景工作；
//     兩個人同時打開時由唯一索引擋住（ON CONFLICT DO NOTHING），只會產生一張。
//   - 交貨：先鎖訂單列再鎖農場（同世界 Boss），扣物品（先扣品質最低的，同 NPC 訂單）、馬上發金幣（記成 sell）。
//   - 交齊：訂單改成 done；有交貨的人各自領完成獎勵（記成 quest_reward），領過的記 claimed_at，不會重複領。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/questboard"
	"farmgm/internal/game/reminder"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
)

type groupOrderRow struct {
	ID        int64           `db:"id"`
	GroupID   int64           `db:"group_id"`
	Client    string          `db:"client"`
	Items     json.RawMessage `db:"items"`
	Status    string          `db:"status"`
	CreatedAt time.Time       `db:"created_at"`
	ExpiresAt time.Time       `db:"expires_at"`
	EndedAt   *time.Time      `db:"ended_at"`
}

func (o groupOrderRow) lines() []grouporder.Line {
	var lines []grouporder.Line
	_ = json.Unmarshal(o.Items, &lines) // 格式錯誤時當成沒有物品（不會發生：只有這裡寫入）
	return lines
}

const groupOrderCols = "id, group_id, client, items, status, created_at, expires_at, ended_at"

// groupOrderEligible 合作訂單可以要的物品 → 基準售價：當季、商店買得到種子的作物（大家都種得出來）。
func (r *RanchService) groupOrderEligible(ctx context.Context, t *db.Tx) (map[string]int, error) {
	prices, err := r.unitSellPrices(ctx, t)
	if err != nil {
		return nil, err
	}
	list, err := crops.ListAll(ctx, t, true)
	if err != nil {
		return nil, err
	}
	now := r.now()
	out := map[string]int{}
	for _, c := range list {
		if c.ShopBuyable && seasons.Available(c.Seasons, c.HourStart, c.HourEnd, now) && prices[c.Code] > 0 {
			out[c.Code] = prices[c.Code]
		}
	}
	return out, nil
}

// groupOrderMembers 群組近 ActiveDays 天有玩的成員數（訂單份量用；不玩的人不算，2026-12-25）。
func groupOrderMembers(ctx context.Context, t *db.Tx, groupID int64, now time.Time) (int, error) {
	n, _, err := db.QueryValue[int](ctx, t, `SELECT count(*)::int FROM group_members m JOIN farms f ON f.player_id = m.player_id
		WHERE m.group_id = $1 AND f.updated_at >= $2`, groupID, now.AddDate(0, 0, -grouporder.ActiveDays))
	return n, err
}

// refreshGroupOrder 逾時的訂單改成 expired；沒有進行中的訂單、冷卻也過了時產生下一張。
func (r *RanchService) refreshGroupOrder(ctx context.Context, t *db.Tx, groupID int64) error {
	now := r.now()
	if _, err := t.Exec(ctx, `UPDATE group_orders SET status = 'expired', ended_at = expires_at
		WHERE group_id = $1 AND status = 'open' AND expires_at <= $2`, groupID, now); err != nil {
		return err
	}
	open, _, err := db.QueryValue[bool](ctx, t, "SELECT EXISTS (SELECT 1 FROM group_orders WHERE group_id = $1 AND status = 'open')", groupID)
	if err != nil || open {
		return err
	}
	last, _, err := db.QueryValue[*time.Time](ctx, t, "SELECT max(ended_at) FROM group_orders WHERE group_id = $1", groupID)
	if err != nil || (last != nil && now.Before(grouporder.NextAt(*last))) {
		return err
	}
	members, err := groupOrderMembers(ctx, t, groupID, now)
	if err != nil {
		return err
	}
	eligible, err := r.groupOrderEligible(ctx, t)
	if err != nil {
		return err
	}
	client, lines, ok := grouporder.Generate(eligible, members, r.TreasureRng)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	_, err = t.Exec(ctx, `INSERT INTO group_orders (group_id, client, items, status, created_at, expires_at)
		VALUES ($1, $2, $3::json, 'open', $4, $5) ON CONFLICT (group_id) WHERE status = 'open' DO NOTHING`,
		groupID, client, string(raw), now, grouporder.Expires(now))
	return err
}

// GroupOrderLine 合作訂單的一種物品。
type GroupOrderLine struct {
	Code      string
	Name      string
	Qty       int
	Delivered int // 大家已經交了幾個（所有品質）
	Have      int // 自己可以交的數量（所有品質）
	Price     int // 基準售價（普通品質）
	// 條件是價值（2026-12-23）：需要、已交、自己持有的價值（金幣，依目前單價）；Most 是最多還能交幾個（交齊就停）
	Need, Done, HaveValue int
	Most                  int
	Full                  bool // 交齊了
	pile                  orderPile
}

// PayFor 交 units 個馬上拿到的金幣（先交品質低的）。
func (l GroupOrderLine) PayFor(units int) int { return grouporder.Pay(l.Price, l.pile.pointsOf(units)) }

// ValueOf 交 units 個的價值。
func (l GroupOrderLine) ValueOf(units int) int {
	return grouporder.Value(l.Price, l.pile.pointsOf(units))
}

// GroupOrderContrib 貢獻排行的一列。
type GroupOrderContrib struct {
	PlayerID int64  `db:"player_id"`
	Name     string `db:"name"`
	Quantity int    `db:"quantity"`
	Value    int    `db:"value"`
}

// GroupOrderView 群組合作訂單頁。
type GroupOrderView struct {
	Now          time.Time
	ID           int64 // 0 = 這個群組還沒有任何合作訂單
	Client       grouporder.Client
	Status       string // open／done／expired
	Expires      time.Time
	Ended        *time.Time
	NextAt       *time.Time // 沒有進行中的訂單時，下一張出現的時間
	Lines        []GroupOrderLine
	Top          []GroupOrderContrib // 前 5 名
	Contributors int
	Members      int  // 近 7 天有玩的成員數
	Reminding    bool // 已經開啟「合作訂單快到期」的提醒私訊
	MyQty        int
	MyValue      int
	MyPaid       int
	Claimable    int // 現在可以領的完成獎勵合計（所有交齊、還沒領的訂單）
	Gold         int
	// 交齊後給群組的增益（questboard 的難度）與結束時間；增益已經結束或還沒交齊時 BuffTiers 是空的（2026-12-17）
	BuffTiers []string
	BuffUntil time.Time
	// Market 自己手上不夠交齊的物品在市集目前的最低價（2026-12-25）
	Market map[string]MarketHint
}

// GroupOrder 群組合作訂單頁：顯示進行中的訂單（沒有時是最近結束的一張）；順便處理逾時與產生下一張。
func (r *RanchService) GroupOrder(ctx context.Context, groupID, playerID int64) (GroupOrderView, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (GroupOrderView, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return GroupOrderView{}, err
		}
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return GroupOrderView{}, err
		}
		if err := r.refreshGroupOrder(ctx, t, groupID); err != nil {
			return GroupOrderView{}, err
		}
		now := r.now()
		v := GroupOrderView{Now: now, Gold: farm.Gold}
		if v.Members, err = groupOrderMembers(ctx, t, groupID, now); err != nil {
			return v, err
		}
		if v.Reminding, err = remindingKind(ctx, t, farm.ID, reminder.KindCoop); err != nil {
			return v, err
		}
		if v.Claimable, err = r.claimableGroupOrders(ctx, t, groupID, playerID, now); err != nil {
			return v, err
		}
		o, err := db.QueryStruct[groupOrderRow](ctx, t, "SELECT "+groupOrderCols+` FROM group_orders WHERE group_id = $1
			ORDER BY status = 'open' DESC, created_at DESC, id DESC LIMIT 1`, groupID)
		if err != nil || o == nil {
			return v, err
		}
		v.ID, v.Client, v.Status, v.Expires, v.Ended = o.ID, grouporder.Clients[o.Client], o.Status, o.ExpiresAt, o.EndedAt
		if o.Status != "open" && o.EndedAt != nil {
			next := grouporder.NextAt(*o.EndedAt)
			v.NextAt = &next
			if until := grouporder.BuffUntil(*o.EndedAt); o.Status == "done" && now.Before(until) {
				v.BuffTiers, v.BuffUntil = grouporder.BuffTiers(o.ID), until
			}
		}
		var codes []string
		for _, l := range o.lines() {
			codes = append(codes, l.Code)
		}
		piles, err := r.orderPiles(ctx, t, farm.ID, codes)
		if err != nil {
			return v, err
		}
		prices, err := r.unitSellPrices(ctx, t)
		if err != nil {
			return v, err
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return v, err
		}
		for _, l := range o.lines() {
			pile, price := piles[l.Code], prices[l.Code]
			v.Lines = append(v.Lines, GroupOrderLine{Code: l.Code, Name: ItemName(l.Code, names), Qty: l.Qty, Delivered: l.Delivered,
				Have: pile.count(), Price: price, Need: l.Qty * price, Done: min(l.Qty*price, grouporder.Value(price, l.Progress())),
				HaveValue: grouporder.Value(price, pile.points()), Most: pile.unitsFor(l.Left()), Full: l.Left() == 0, pile: pile})
		}
		if v.Status == "open" {
			var short []string
			for _, l := range v.Lines {
				if !l.Full && l.HaveValue < l.Need-l.Done {
					short = append(short, l.Code)
				}
			}
			if v.Market, err = r.marketCheapest(ctx, t, farm, short); err != nil {
				return v, err
			}
		}
		all, err := db.QueryStructs[GroupOrderContrib](ctx, t, `SELECT c.player_id, coalesce(f.name, p.display_name) AS name,
			c.quantity, c.value FROM group_order_contribs c JOIN players p ON p.id = c.player_id
			LEFT JOIN farms f ON f.player_id = c.player_id
			WHERE c.order_id = $1 ORDER BY c.value DESC, c.updated_at, c.player_id`, o.ID)
		if err != nil {
			return v, err
		}
		v.Contributors = len(all)
		v.Top = all[:min(5, len(all))]
		if i := slices.IndexFunc(all, func(c GroupOrderContrib) bool { return c.PlayerID == playerID }); i >= 0 {
			v.MyQty, v.MyValue = all[i].Quantity, all[i].Value
		}
		if v.MyPaid, _, err = db.QueryValue[int](ctx, t, `SELECT coalesce(sum(paid), 0)::int FROM group_order_contribs
			WHERE order_id = $1 AND player_id = $2`, o.ID, playerID); err != nil {
			return v, err
		}
		return v, nil
	})
}

// claimableGroupOrders 可以領的完成獎勵合計。
func (r *RanchService) claimableGroupOrders(ctx context.Context, t *db.Tx, groupID, playerID int64, now time.Time) (int, error) {
	values, err := db.QueryValues[int](ctx, t, `SELECT c.value FROM group_order_contribs c JOIN group_orders o ON o.id = c.order_id
		WHERE o.group_id = $1 AND c.player_id = $2 AND o.status = 'done' AND c.claimed_at IS NULL AND o.ended_at > $3`,
		groupID, playerID, now.AddDate(0, 0, -grouporder.ClaimDays))
	total := 0
	for _, v := range values {
		total += grouporder.Bonus(v)
	}
	return total, err
}

// DeliverGroupOrder 交貨：把 code 交到還差的價值（最多交到持有的數量；qty > 0 時最多交 qty 個，2026-12-19），馬上拿價值的 PayPct%。
func (r *RanchService) DeliverGroupOrder(ctx context.Context, groupID, playerID, orderID int64, code string, qty int) (ActionResult, error) {
	if qty < 0 {
		return ActionResult{}, gameerr.Validationf("數量必須大於 0。")
	}
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		o, err := db.QueryStruct[groupOrderRow](ctx, t, "SELECT "+groupOrderCols+" FROM group_orders WHERE id = $1 AND group_id = $2 FOR UPDATE",
			orderID, groupID)
		if err != nil {
			return ActionResult{}, err
		}
		if o == nil || o.Status != "open" || !now.Before(o.ExpiresAt) {
			return ActionResult{}, gameerr.Validationf("這張合作訂單已經結束了，重新整理看看下一張。")
		}
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		lines := o.lines()
		i := grouporder.Find(lines, code)
		if i < 0 {
			return ActionResult{}, gameerr.NotFoundf("這張合作訂單不需要這個物品。")
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		name := ItemName(code, names)
		left := lines[i].Left()
		if left == 0 {
			return ActionResult{}, gameerr.Validationf("%s已經交齊了，交別的物品吧。", name)
		}
		piles, err := r.orderPiles(ctx, t, farm.ID, []string{code})
		if err != nil {
			return ActionResult{}, err
		}
		pile := piles[code]
		take := pile.unitsFor(left)
		if qty > 0 { // 指定數量（2026-12-19 使用者要求）；0 = 交到還差的數量
			take = min(take, qty)
		}
		if take <= 0 {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "你沒有可以交的%s（黃金、珍稀變種不會被交出去）。", name)
		}
		points := pile.pointsOf(take)
		_, ok, err := removeStacks(ctx, t, farm.ID, pile.stacks, take)
		if err != nil {
			return ActionResult{}, err
		}
		if !ok {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "物品不足：%s。", name)
		}
		prices, err := r.unitSellPrices(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		value, pay := grouporder.Value(prices[code], points), grouporder.Pay(prices[code], points)
		farm.Gold += pay
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		client := grouporder.Clients[o.Client]
		if err := r.record(ctx, t, farm, rules.EvSell,
			truncRunes(fmt.Sprintf("群組合作訂單 #%d：交給%s %s ×%d，金幣 +%d", o.ID, client.Name, name, take, pay), 200),
			rec{ItemCode: code, Quantity: take, GoldDelta: pay}); err != nil {
			return ActionResult{}, err
		}
		lines[i].Add(take, points)
		done := grouporder.Done(lines)
		raw, err := json.Marshal(lines)
		if err != nil {
			return ActionResult{}, err
		}
		status, ended := "open", (*time.Time)(nil)
		if done {
			status, ended = "done", &now
		}
		if _, err := t.Exec(ctx, "UPDATE group_orders SET items = $2::json, status = $3, ended_at = $4 WHERE id = $1",
			o.ID, string(raw), status, ended); err != nil {
			return ActionResult{}, err
		}
		if _, err := t.Exec(ctx, `INSERT INTO group_order_contribs (order_id, player_id, quantity, value, paid, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (order_id, player_id) DO UPDATE SET
			quantity = group_order_contribs.quantity + EXCLUDED.quantity, value = group_order_contribs.value + EXCLUDED.value,
			paid = group_order_contribs.paid + EXCLUDED.paid, updated_at = EXCLUDED.updated_at`,
			o.ID, playerID, take, value, pay, now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "%s %s：「謝謝！」交出 %s ×%d，得到 💰 %d 金幣。", client.Emoji, txt(ctx, client.Name), name, take, pay)
		if points >= left && take < pile.count() { // 自己指定數量時不是「只差」這些
			msg += txf(ctx, "（%s已經交齊，剩下的留在倉庫）", name)
		}
		if done {
			msg += "\n" + txf(ctx, "🎉 合作訂單交齊了！有交貨的人可以領完成獎勵（交的價值 ×%d%%，交滿 %d 金幣的價值再加 %d 金幣）。",
				grouporder.BonusPct, grouporder.FlatMinValue, grouporder.FlatBonus)
			var buffs []string
			for _, tier := range grouporder.BuffTiers(o.ID) {
				buffs = append(buffs, questboard.TierEmoji[tier]+" "+txt(ctx, questboard.Buffs[tier].Text))
			}
			msg += "\n" + txf(ctx, "✨ 全伺服器獲得增益：%s，持續 %d 小時！", strings.Join(buffs, txt(ctx, "、")), grouporder.BuffHours)
		}
		return result(msg, farm.Gold, pay, code, take), nil
	})
}

// ClaimGroupOrders 領取這個群組所有交齊、還沒領的合作訂單完成獎勵。
func (r *RanchService) ClaimGroupOrders(ctx context.Context, groupID, playerID int64) (ActionResult, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (ActionResult, error) {
		if err := requireMember(ctx, t, groupID, playerID); err != nil {
			return ActionResult{}, err
		}
		now := r.now()
		type row struct {
			OrderID int64 `db:"order_id"`
			Value   int   `db:"value"`
		}
		rows, err := db.QueryStructs[row](ctx, t, `SELECT c.order_id, c.value FROM group_order_contribs c JOIN group_orders o ON o.id = c.order_id
			WHERE o.group_id = $1 AND c.player_id = $2 AND o.status = 'done' AND c.claimed_at IS NULL AND o.ended_at > $3
			ORDER BY c.order_id FOR UPDATE OF c`, groupID, playerID, now.AddDate(0, 0, -grouporder.ClaimDays))
		if err != nil {
			return ActionResult{}, err
		}
		if len(rows) == 0 {
			return ActionResult{}, gameerr.Validationf("沒有可以領的合作訂單獎勵（訂單交齊後 %d 天內，有交貨的人才能領）。", grouporder.ClaimDays)
		}
		farm, err := r.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		total := 0
		for _, x := range rows {
			bonus := grouporder.Bonus(x.Value)
			if _, err := t.Exec(ctx, `UPDATE group_order_contribs SET bonus = $3, claimed_at = $4, updated_at = $4
				WHERE order_id = $1 AND player_id = $2`, x.OrderID, playerID, bonus, now); err != nil {
				return ActionResult{}, err
			}
			total += bonus
			farm.Gold += bonus
			if err := r.record(ctx, t, farm, rules.EvQuestReward, fmt.Sprintf("群組合作訂單 #%d 完成獎勵，金幣 +%d", x.OrderID, bonus),
				rec{GoldDelta: bonus}); err != nil {
				return ActionResult{}, err
			}
		}
		if err := r.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🎁 領到合作訂單完成獎勵 💰 %d 金幣！", total), farm.Gold, total, "", 0), nil
	})
}
