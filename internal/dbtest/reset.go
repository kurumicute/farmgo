package dbtest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"farmgm/internal/db"
)

// GameTables 每個測試前清空的遊戲資料表（對應 Python tests/conftest.py 的 GAME_TABLES，另加 crop_genetics_settings）。
// 新增資料表時記得加入。
var GameTables = []string{
	"world_boss_reward_claims", "world_boss_contributions", "world_boss_supplies", "world_boss_events",
	"fair_votes", "fair_entries", // 品評會（Migration 0048）
	"group_pot_contribs", "group_pots", // 大鍋菜（Migration 0066）
	"group_order_contribs", "group_orders", // 群組合作訂單（Migration 0053）
	"race_bets", "race_entries", "race_heats", "race_meets", "farm_racers", // 動物競賽（Migration 0055；race_fund 只有一列，改成歸零）
	"market_official_fills", "market_trades", "market_buy_orders", "market_listing_seeds", "market_listings", "market_shops", "pollen_loans", // 玩家市集與借花粉（Migration 0058）
	"academy_research", "farm_caravans", // 農業學院、商隊貿易（Migration 0056）
	"farm_reminders", "farm_likes", "farm_popularity", "fishing_cup_entries", "fishing_cups", // 提醒私訊、參觀按讚、釣魚大賽（Migration 0052）
	"town_logs", "town_prosperity_weeks", "farm_town_points", "town_gains", "town_autopay", "town_donations", "town_buildings", // 群組小鎮（Migration 0050）
	"town_funds", "town_votes", // 群組小鎮的共用維護基金（Migration 0059）、投票暫停（0061）
	"aid_logs",                                   // 送禮與互助（Migration 0044）
	"farm_cosmetics", "auctions", "auction_bids", // 金幣回收第二波（Migration 0046）
	"lab_seed_shares", "lab_records", "lab_jobs", "seed_labs", "lab_seeds", // 種子實驗室（Migration 0039）
	"rumor_digs", "ruins_guardian_hits", "ruins_guardians", "ruins_contributions", "group_ruins",
	"world_boss_schedules", "daily_checkins", "farm_codex", "farm_achievements", "farm_titles", "weekly_shop_purchases",
	"ranking_awards", "ranking_settlements", "ranking_reward_rules", "game_events",
	"competition_awards", "competition_results", "competition_contributions", "competitions",
	"quest_claims", "quest_contributions", "quests", "admin_actions",
	"exploration_logs", "farm_explorations",
	"fishing_party_members", "fishing_parties", // 組隊出航（Migration 0067）
	"fish_shares", "farm_fish", "fishing_sessions", "farm_fishing_gear", "fishing_settings", "fishing_guards",
	"craft_orders", "farm_animals", "farm_buildings", "farm_defenses", "steal_records", "group_members", "groups",
	"gamble_prizes", "farm_daily_stats", "farm_stats", "farm_effects", "farm_tools", "game_transactions", "inventory_items",
	"farm_feedback", "farm_plots", "farms",
	"players", "feature_settings", "crop_genetics_settings",
}

var (
	resetOnce sync.Once
	resetSQL  string
	resetErr  error
)

// buildResetSQL 依資料庫的外鍵決定 DELETE 順序（被參照的表最後刪），再把序號歸 1（等同 TRUNCATE … RESTART IDENTITY，但快很多）。
func buildResetSQL(ctx context.Context, d *db.DB) (string, error) {
	in := map[string]bool{}
	for _, t := range GameTables {
		in[t] = true
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT c.conrelid::regclass::text, c.confrelid::regclass::text
		FROM pg_constraint c WHERE c.contype = 'f' AND c.connamespace = current_schema()::regnamespace`)
	if err != nil {
		return "", err
	}
	refs := map[string][]string{} // 子表 → 被參照的表
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return "", err
		}
		child, parent = strings.Trim(child, `"`), strings.Trim(parent, `"`)
		if in[child] && in[parent] && child != parent {
			refs[child] = append(refs[child], parent)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// 拓撲排序：沒有被其他未刪除表參照的先刪
	remaining := map[string]bool{}
	for t := range in {
		remaining[t] = true
	}
	var order []string
	for len(remaining) > 0 {
		var ready []string
		for t := range remaining {
			referenced := false
			for child := range remaining {
				for _, p := range refs[child] {
					if p == t {
						referenced = true
					}
				}
			}
			if !referenced {
				ready = append(ready, t)
			}
		}
		if len(ready) == 0 {
			return "", fmt.Errorf("外鍵有循環，無法決定清空順序")
		}
		sort.Strings(ready)
		for _, t := range ready {
			order = append(order, t)
			delete(remaining, t)
		}
	}
	seqs, err := db.QueryValues[string](ctx, d.Pool, `
		SELECT pg_get_serial_sequence(quote_ident(table_name), column_name) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = ANY($1)
		AND (is_identity = 'YES' OR column_default LIKE 'nextval%')`, GameTables)
	if err != nil {
		return "", err
	}
	stmts := make([]string, 0, len(order)+2)
	for _, t := range order {
		stmts = append(stmts, "DELETE FROM "+t)
	}
	stmts = append(stmts, "UPDATE race_fund SET balance = 0, burned_total = 0")
	if len(seqs) > 0 {
		parts := make([]string, len(seqs))
		for i, s := range seqs {
			parts[i] = fmt.Sprintf("setval('%s', 1, false)", s)
		}
		stmts = append(stmts, "SELECT "+strings.Join(parts, ", "))
	}
	return strings.Join(stmts, "; "), nil
}

// Reset 清空遊戲資料表並清空目錄快取、關閉目錄快取（測試預設）。作物／動物等目錄的重設在服務層測試夾具處理。
func Reset(t testing.TB, d *db.DB) {
	t.Helper()
	ctx := context.Background()
	resetOnce.Do(func() { resetSQL, resetErr = buildResetSQL(ctx, d) })
	if resetErr != nil {
		t.Fatal(resetErr)
	}
	if _, err := d.Pool.Exec(ctx, resetSQL); err != nil {
		t.Fatal(err)
	}
	db.CatalogTTL = 0
	db.CatalogClear()
}
