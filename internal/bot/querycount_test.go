package bot

// 面板每個步驟的 SQL 次數（Go 版新增）：與壓力測試（stress_test.go）相同的流程，記錄每一步實際執行的 SQL。
// FARMGM_SQL_DUMP=1 時印出每一步的 SQL 明細（找重複查詢用）；FARMGM_SQL_DUMP=seq 依執行順序列出。

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/dbtest"
)

// sqlShape SQL 的前 90 個字（同一種查詢歸成一類）。
func sqlShape(s string) string {
	if r := []rune(s); len(r) > 90 {
		return string(r[:90])
	}
	return s
}

// 加工、機器、建造、售價表與防守頁不能逐一物品、逐一土地查詢（2026-12-22：原本每頁 345～360 條，防守頁每格土地 1 條）。
func TestListPagesDoNotQueryPerItem(t *testing.T) {
	e := setup(t)
	db.CatalogTTL = 10 * time.Second
	db.CatalogClear()
	p := e.makePlayer(alice, guildA, "Alice")
	e.exec("UPDATE farms SET gold = 1000000, level = 30")
	e.exec(`INSERT INTO farm_buildings (farm_id, building_code, slot, built_at) SELECT id, 'mill', 1, now() FROM farms`)
	e.exec(`INSERT INTO farm_defenses (farm_id, device_code, slot, start_plot, acquired_at) SELECT id, 'scarecrow', 1, 1, now() FROM farms`)
	e.exec(`INSERT INTO inventory_items (farm_id, item_code, quality, mutation, quantity) SELECT id, 'wheat', 'normal', 'none', 30 FROM farms`)
	// 市集（2026-12-25）：上架很多商品、開很多收購單時，總覽、收購單、背包、販售頁的次數也不能跟著變多
	e.exec("UPDATE farms SET created_at = '2000-01-01'")
	e.exec(`INSERT INTO market_shops (farm_id, title, level, created_at, updated_at) SELECT id, 'x', 7, now(), now() FROM farms`)
	e.exec(`INSERT INTO market_listings (farm_id, kind, item_code, qty_total, qty_left, unit_price, list_fee, status, created_at, expires_at)
		SELECT id, 'material', 'wood', 5, 5, 100 + n, 0, 'open', now(), '2099-01-01' FROM farms, generate_series(1, 30) n`)
	b := e.makePlayer(bob, guildA, "Bob")
	e.exec(`INSERT INTO market_buy_orders (farm_id, kind, item_code, qty_total, qty_left, unit_price, created_at, expires_at)
		SELECT id, 'crop', 'wheat', 5, 5, n, now(), '2099-01-01' FROM farms, generate_series(1, 30) n WHERE player_id = $1`, b.panel.playerID)
	for _, page := range []string{"craft", "craft_prices", "build", "machines", "defense", "market", "market_orders", "market_mine",
		"market_list", "market_order_new", "backpack", "sell", "buffs", "discard"} {
		p.goPage(page) // 第一次讀遊戲目錄（之後有快取）
		dbtest.SQL.Start(t)
		p.goPage(page)
		if n := len(dbtest.SQL.Stop()); n > 25 {
			t.Errorf("%s：%d 條 SQL，超過上限 25", page, n)
		} else {
			t.Logf("%s：%d 條 SQL", page, n)
		}
	}
}

func TestPanelQueryCounts(t *testing.T) {
	e := setup(t)
	// 比照正式環境：遊戲目錄快取 10 秒（svctest 預設關閉，Cleanup 會還原）。自動簽到每天只查一次，不列入（維持 setup 的關閉）
	db.CatalogTTL = 10 * time.Second
	db.CatalogClear()
	p := e.makePlayer(alice, guildA, "Alice")
	dump := os.Getenv("FARMGM_SQL_DUMP") != ""
	counts := map[string]int{}
	step := func(name string, fn func()) {
		t.Helper()
		dbtest.SQL.Start(t)
		fn()
		stmts := dbtest.SQL.Stop()
		counts[name] = len(stmts)
		if os.Getenv("FARMGM_SQL_DUMP") == "seq" {
			fmt.Printf("===== %s：%d 條 SQL（依執行順序）\n", name, len(stmts))
			for _, s := range stmts {
				fmt.Printf("  %s\n", sqlShape(s))
			}
		} else if dump {
			byShape := map[string]int{}
			for _, s := range stmts {
				byShape[sqlShape(s)]++
			}
			keys := make([]string, 0, len(byShape))
			for k := range byShape {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				return byShape[keys[i]] > byShape[keys[j]] || byShape[keys[i]] == byShape[keys[j]] && keys[i] < keys[j]
			})
			fmt.Printf("===== %s：%d 條 SQL\n", name, len(stmts))
			for _, k := range keys {
				fmt.Printf("  %3d  %s\n", byShape[k], k)
			}
		}
	}
	step("切換到農田", func() { p.goPage("plots") })
	step("種滿農田", func() { p.choose("選擇作物", "wheat") })
	if !strings.Contains(p.Text, "種下") {
		t.Fatal(p.Text)
	}
	step("全部澆水", func() { p.click("全部澆水") })
	step("回總覽", func() { p.goPage("main") })
	step("商店", func() { p.goPage("shop") })
	step("選擇商品", func() { p.choose("選擇要買的商品", "seed:carrot") })
	step("買 5", func() { p.click("買 5") })
	step("排行榜", func() { p.goPage("board") })
	total := 0
	for _, n := range counts {
		total += n
	}
	t.Logf("SQL 次數：%v，合計 %d", counts, total)
	// 上限（2026-11-12 優化後的次數＋少許餘裕；優化前合計 169、買 5 為 39）。增加查詢時先確認是否必要，再調整這裡
	// 2026-11-15 +5：農田狀態多讀一次庭院擺設（農田圖下方的裝飾），每次讀農場狀態 +1
	// 2026-11-19 +3：農田頁有空地時讀種下後實際的生長時間（蚯蚓、灑水器效果與農場），種植選單顯示含加速的時間
	// 2026-11-20 +3：委託板增益（所屬群組最近 24 小時完成的委託），種植、澆水、收成、販售讀生效中的活動時各多 1 條
	// （Bulk 中只查一次）。新增時沒有測試資料庫可以實測，先預留 3 條，實測後可以收緊
	// 2026-11-24 +6：商店頁讀今天買了幾個消耗品（每日加價，game/dailyprice），商店、選擇商品、買 5 後重繪各多 1 條查詢
	// （若 DailyPrices 自己開交易，另加交易的開始與結束）。新增時沒有測試資料庫可以實測，實測後可以收緊
	if total > 162 {
		t.Errorf("SQL 合計 %d 條，超過上限 162", total)
	}
	if n := counts["買 5"]; n > 28 {
		t.Errorf("買 5：%d 條，超過上限 28（購買後的持有數量應與商店頁共用同一筆交易）", n)
	}
}
