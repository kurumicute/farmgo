package bot

// 種子實驗室（Go 版新增，2026-11-13）的面板測試：從農田頁進入、建造、鑑定、雜交、領取、種植與分享。

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/seedlab"
	"farmgm/internal/services"
)

func TestLabPageFlow(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID

	p.goPage("plots")
	p.click("種子實驗室")
	contains(t, p.Text, "🔒 種子實驗室在農場 **Lv.5** 開放")

	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	e.setGold(pid, 4_000)
	p.goPage("lab")
	contains(t, p.Text, "建造需要", "❌ 💰 金幣 4,000／5,000")
	if !p.button("建造實驗室").Disabled {
		t.Fatal("金幣不足時建造按鈕應停用")
	}
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	contains(t, p.Text, "再按一次「確認建造」")
	p.click("確認建造")
	contains(t, p.Text, "種子實驗室建造完成", "研究等級 **Lv.1**", "#1　空的")
	if len(p.panel.files) != 0 {
		t.Fatal("實驗室頁面不產生圖片")
	}

	// 鑑定兩顆小麥、一顆玉米
	e.admin.LabRng = func() float64 { return 0.9 }
	e.setInventory(pid, "seed_wheat", 2)
	e.setInventory(pid, "seed_corn", 1)
	p.goPage("lab")
	p.chooseModal("鑑定一般種子", "wheat", "1") // 有 2 顆可以鑑定：跳出數量輸入框（2026-11-19 批量鑑定）
	contains(t, p.Text, "鑑定完成：小麥種子")
	p.choose("鑑定一般種子", "wheat") // 只剩 1 顆：直接鑑定
	p.choose("鑑定一般種子", "corn")
	contains(t, p.Text, "種子庫 3／25 顆")
	p.button("種子庫（3）")

	// 雜交：配方隱藏（2026-11-14），還沒發現的配方只顯示數量；父本列出其他所有種子（小麥、玉米）
	p.click("雜交培育")
	contains(t, p.Text, "雜交配方（已發現 0/22", "還有 **22** 種配方沒有發現")
	if strings.Contains(p.Text, "黃金穀物") {
		t.Fatal("沒發現的配方不應該顯示：" + p.Text)
	}
	// 兩種以上作物時，母本選單下面是獨立的「♀ 🔎 篩選作物」選單（2026-11-30 改成和種子庫一樣）
	// 父本選單與篩選一開始就顯示（2026-12-09），選母本前後介面不跳動
	mothers := p.options("選擇母本")
	if len(mothers) != 3 || p.selectMenu("♀ 🔎 篩選作物") == nil || p.selectMenu("♂ 🔎 篩選作物") == nil ||
		len(p.options("選擇父本")) != 3 {
		t.Fatal(mothers)
	}
	// 可以先選父本；母本改選成同一顆時父本清掉
	p.choose("選擇父本", mothers[0])
	contains(t, p.Text, "♂ 父本：")
	p.choose("選擇母本", mothers[0])
	if strings.Contains(p.Text, "♂ 父本：") {
		t.Fatal("母本和父本不能是同一顆：" + p.Text)
	}
	p.choose("♀ 🔎 篩選作物", cropFilterPrefix+"corn")
	if got := p.options("選擇母本（只看玉米）"); len(got) != 1 || got[0] != mothers[2] {
		t.Fatal(got)
	}
	p.choose("♀ 🔎 篩選作物", cropFilterPrefix+cropFilterAll)
	p.choose("選擇母本", mothers[0])
	// 選了母本：父本選單下面另外一個篩選，母本的篩選還在，可以隨時改
	fathers := p.options("選擇父本")
	if len(fathers) != 2 || p.selectMenu("♂ 🔎 篩選作物") == nil || p.selectMenu("♀ 🔎 篩選作物") == nil {
		t.Fatal(fathers)
	}
	p.choose("♂ 🔎 篩選作物", cropFilterPrefix+"corn")
	if got := p.options("選擇父本（只看玉米）"); len(got) != 1 || got[0] != mothers[2] {
		t.Fatal(got)
	}
	p.choose("選擇父本", mothers[2]) // 玉米
	// 母本、父本都選好後還能改母本的篩選與母本（父本的篩選不受影響）
	p.choose("♀ 🔎 篩選作物", cropFilterPrefix+"wheat")
	if got := p.options("選擇母本（只看小麥）"); len(got) != 2 || p.selectMenu("選擇父本（只看玉米）") == nil {
		t.Fatal(got)
	}
	p.choose("選擇母本", mothers[1])
	p.choose("選擇母本", mothers[0])
	// 水晶催化劑是最後一列的切換按鈕，每按一次換下一個基因
	e.setInventory(pid, "crystal", 1)
	p.goPage("lab_cross")
	p.click("不使用水晶催化劑")
	contains(t, p.button("✓ 水晶催化").Label, "生長")
	contains(t, p.Text, "💎 水晶催化生長基因")
	for range seedlab.GeneOrder {
		p.click("水晶催化")
	}
	p.button("不使用水晶催化劑")
	p.choose("選擇父本", mothers[2])
	contains(t, p.Text, "➡️ 試驗雜交：**❔ 結果未知**")
	p.click("開始培育")
	contains(t, p.Text, "開始試驗雜交：小麥 × 玉米 → ❔ 結果未知", "研究槽")
	if strings.Contains(p.Text, "黃金穀物") {
		t.Fatal("培育中也不應該洩漏結果：" + p.Text)
	}
	// 開始後留在雜交頁（2026-12-18 玩家建議），母本、父本清空
	if p.button("開始培育") == nil || !p.button("開始培育").Disabled {
		t.Fatal("開始培育後應該留在雜交頁、還沒選母本父本")
	}
	p.goPage("lab")
	if !p.button("領取（0）").Disabled {
		t.Fatal("還沒完成時領取按鈕應停用")
	}

	e.admin.LabRng = func() float64 { return 0 }
	e.clock.Advance((3 * time.Hour).Seconds())
	p.goPage("lab")
	p.click("領取（1）")
	contains(t, p.Text, "雜交成功", "黃金穀物", "📖 發現新配方：小麥 × 玉米 → 黃金穀物")
	// 發現後配方表就看得到
	p.goPage("lab_cross")
	contains(t, p.Text, "雜交配方（已發現 1/22", "小麥 × 玉米 → **黃金穀物**", "還有 **21** 種配方沒有發現")
	p.goPage("lab")

	// 種子庫：選黃金穀物種到第 1 格
	p.click("種子庫")
	var gg string
	for _, id := range p.options("選擇種子") {
		var crop string
		if v := e.scalar("SELECT crop_code FROM lab_seeds WHERE id = $1", mustInt(t, id)); v != nil {
			crop = v.(string)
		}
		if crop == "golden_grain" {
			gg = id
		}
	}
	if gg == "" {
		t.Fatal(p.options("選擇種子"))
	}
	p.choose("選擇種子", gg)
	contains(t, p.Text, "選取的種子", "雜交作物")
	p.choose("種下這顆種子", "1")
	contains(t, p.Text, "種下特殊黃金穀物種子")
	p.goPage("plots")
	contains(t, p.Text, "黃金穀物")

	// 分享：同伺服器、已建造實驗室的玩家才會出現
	q := e.makePlayer(bob, guildA, "阿華")
	qid := q.panel.playerID
	p.goPage("lab_seeds")
	seeds := p.options("選擇種子")
	p.choose("選擇種子", seeds[0])
	if got := p.options("分享給同伺服器的玩家"); len(got) != 1 || got[0] != fmt.Sprint(qid) {
		t.Fatal(got)
	}
	p.choose("分享給同伺服器的玩家", fmt.Sprint(qid))
	contains(t, p.Text, "分享給", "今天已分享 1／5 顆")
	// 伺服器超過 25 人時，分享對象在選單內翻頁（2026-12-17 玩家反映少了特定人）
	for i := range 30 {
		e.makePlayer(fmt.Sprintf("9100000000000000%02d", i), guildA, fmt.Sprintf("路人%02d", i))
	}
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	seen := map[string]bool{}
	for range 2 {
		for _, id := range p.options("分享給同伺服器的玩家") {
			seen[id] = true
		}
		p.choose("分享給同伺服器的玩家", pageNext)
	}
	if !seen[fmt.Sprint(qid)] || len(seen) != 31+2 { // 31 位玩家＋上一頁、下一頁
		t.Fatal(len(seen), seen)
	}
	contains(t, p.Text, "選取的種子") // 翻頁不會取消選取的種子
	// 阿華沒有實驗室（Lv.1）：實驗室頁顯示朋友分享的種子，可以進種子庫種下
	q.goPage("lab")
	contains(t, q.Text, "🔒 種子實驗室在農場 **Lv.5** 開放", "種子庫裡有 **1** 顆朋友分享的特殊種子")
	q.click("種子庫（1）")
	q.choose("選擇種子", q.options("選擇種子")[0])
	q.choose("種下這顆種子", "1")
	contains(t, q.Text, "種下特殊")

	// 實驗室頁的圖鑑按鈕
	p.goPage("lab")
	p.click("特殊種子圖鑑")
	contains(t, p.Text, "圖鑑｜🧪 特殊種子", "黃金穀物種子")
	p.click("回實驗室")
	p.click("菇類圖鑑")
	contains(t, p.Text, "圖鑑｜🍄 菇類")
	e.checkLedger()
}

// TestLabClonePanel 育苗頁（2026-11-15）：種子庫按「育苗」進入，選次數、加不加藥草；只要金幣就能育苗，領取後每次得到 1–3 顆。
func TestLabClonePanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.admin.LabRng = func() float64 { return 0.9 } // 基因都是 1 級：小麥售價 15 × 收成 2 個 × 38% = 11.4 → 每次育苗 12 金；0.9 → 每次 1 顆
	e.setInventory(pid, "seed_wheat", 1)
	p.goPage("lab")
	p.choose("鑑定一般種子", "wheat")
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	contains(t, p.Text, "🌱 育苗：12 金", "得到 1–3 顆")
	p.click("育苗")
	contains(t, p.Text, "✦ 育苗 ✦", "1 顆 70%、2 顆 20%、3 顆 10%", "1 顆 50%、2 顆 20%、3 顆 30%", "排程 **1** 次：12 金幣")
	if !p.button("加藥草（需要 1，持有 0）").Disabled {
		t.Fatal("沒有藥草時不能選加藥草")
	}
	p.choose("選擇育苗次數", "3")
	contains(t, p.Text, "排程 **3** 次：36 金幣", "預計得到 **3–9** 顆")
	p.click("開始育苗（36 金）")
	contains(t, p.Text, "開始育苗 ×3 次：小麥種子 第 1 代", "🌱 育苗 ×3 次：小麥 第 1 代")
	if e.gold(pid) != 100_000-5000-36-10 { // 建造 5,000、鑑定 10
		t.Fatal(e.gold(pid))
	}
	e.clock.Advance((3 * time.Hour).Seconds())
	p.goPage("lab")
	p.click("領取（1）")
	contains(t, p.Text, "育苗完成（3 次：1、1、1）", "種子庫 4／")

	// 排程上限 30 次（2026-12-09）：超過 25 項時次數選單內翻頁
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	p.click("育苗")
	if got := p.options("選擇育苗次數"); len(got) != 25 || got[0] != pagePrev || got[1] != "1" || got[24] != pageNext {
		t.Fatal(got)
	}
	p.choose("選擇育苗次數", pageNext)
	if got := p.options("選擇育苗次數（第 2/2 頁）"); len(got) != 9 || got[1] != "24" || got[7] != "30" {
		t.Fatal(got)
	}
	p.choose("選擇育苗次數", "30")
	contains(t, p.Text, "排程 **30** 次：360 金幣", "預計得到 **30–90** 顆")

	// 七彩星花育苗每次固定 1 顆（2026-12-09）：機率 0 本來會得到 3 顆，藥草不能用
	e.admin.LabRng = func() float64 { return 0 }
	prism := e.scalar(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, 'prism_flower', 1, 1, 1, 1 FROM farms WHERE player_id = $1 RETURNING id`, pid).(int64)
	e.setInventory(pid, "herb", 5)
	p.goPage("lab_seeds")
	p.choose("選擇種子", fmt.Sprint(prism))
	contains(t, p.Text, "固定得到 1 顆同基因的種子")
	p.click("育苗")
	contains(t, p.Text, "七彩星花育苗每次固定 **1** 顆")
	if !p.button("加藥草").Disabled {
		t.Fatal("七彩星花不能加藥草")
	}
	p.choose("選擇育苗次數", "3")
	// 育苗時間依作物生長時間（2026-12-09）：七彩星花 grow_seconds = 86400 → 每次 24 小時 × 5% = 72 分鐘，超過上限 45 分鐘，3 次 2 小時 15 分
	e.exec("UPDATE crop_types SET grow_seconds = 86400 WHERE code = 'prism_flower'")
	p.choose("選擇育苗次數", "3")
	contains(t, p.Text, "預計得到 **3** 顆", "約 2 小時 15 分")
	p.click("開始育苗")
	t.Log(p.Text)
	e.clock.Advance((2 * time.Hour).Seconds())
	p.goPage("lab")
	p.button("領取（0）")
	e.clock.Advance((16 * time.Minute).Seconds())
	p.goPage("lab")
	p.click("領取（1）")
	contains(t, p.Text, "育苗完成（3 次：1、1、1）：七彩星花種子")
	if _, err := e.admin.StartClone(e.ctx, pid, prism, 1, true); err == nil || !strings.Contains(err.Error(), "不需要加藥草") {
		t.Fatal(err)
	}
	e.checkLedger()
}

// TestFertilizerMultiSelect 施化肥頁的選單可以複選（2026-11-15；2026-12-15 從農田頁搬到「🧪 施肥」頁）：
// 勾選的每一格都施肥，最多選持有的數量。農田頁不再有化肥選單。
func TestFertilizerMultiSelect(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.waterWheat(p)
	e.setInventory(pid, "fertilizer", 2)
	p.goPage("plots")
	if p.selectMenu("勾選要施化肥的農田") != nil {
		t.Fatal("農田頁不應該有化肥選單")
	}
	p.click("施肥")
	s := p.selectMenu("勾選要施化肥的農田")
	if s == nil || s.MaxValues != 2 || len(s.Options) < 2 {
		t.Fatalf("%+v", s)
	}
	p.chooseMany("勾選要施化肥的農田", []string{"1", "2"})
	contains(t, p.Text, "已對第 1 格施化肥", "已對第 2 格施化肥")
	if n := e.scalar("SELECT count(*) FROM farm_plots p JOIN farms f ON f.id = p.farm_id WHERE f.player_id = $1 AND p.fertilized", pid); n != int64(2) {
		t.Fatal(n)
	}
	e.checkLedger()
}

// TestFertilizeAll 施化肥頁的「全部施肥」（2026-12-15）：化肥不夠時剩餘時間最久的先施；夠的時候全部施完。
func TestFertilizeAll(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.waterWheat(p)
	plots := e.scalar("SELECT count(*) FROM farm_plots p JOIN farms f ON f.id = p.farm_id WHERE f.player_id = $1", pid).(int64)
	if plots < 3 {
		t.Fatal(plots)
	}
	// 第 2 格剩最久，第 3 格第二久
	e.exec(`UPDATE farm_plots SET ready_at = ready_at + make_interval(hours => CASE plot_number WHEN 2 THEN 5 WHEN 3 THEN 3 ELSE 0 END)
		WHERE farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid)
	e.setInventory(pid, "fertilizer", 2)
	p.goPage("plots")
	p.click("施肥")
	p.click("施肥 2 格（化肥只有 2 個）")
	contains(t, p.Text, "已對 2 格施化肥（第 2、3 格）", "還有 "+fmt.Sprint(plots-2)+" 格沒施")
	if n := e.scalar(`SELECT string_agg(plot_number::text, ',' ORDER BY plot_number) FROM farm_plots p JOIN farms f ON f.id = p.farm_id
		WHERE f.player_id = $1 AND p.fertilized`, pid); n != "2,3" {
		t.Fatal(n)
	}
	e.setInventory(pid, "fertilizer", 10)
	p.goPage("fertilize")
	p.click(fmt.Sprintf("全部施肥（%d 格）", plots-2))
	if n := e.scalar("SELECT count(*) FROM farm_plots p JOIN farms f ON f.id = p.farm_id WHERE f.player_id = $1 AND NOT p.fertilized", pid); n != int64(0) {
		t.Fatal(n)
	}
	contains(t, p.Text, "目前沒有可以施肥的土地")
	e.checkLedger()
}

// TestPlotsLabFilterWithFertilizer 農田頁有化肥可用時，特殊種子的作物篩選仍是獨立的選單
// （2026-11-30 起化肥選單佔第 2 列時篩選要塞回種子選單第一項；2026-12-15 化肥搬到施肥頁後不再互相擠）。
func TestPlotsLabFilterWithFertilizer(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.waterWheat(p)
	e.exec(`UPDATE farm_plots SET crop_type_id = NULL, planted_at = NULL, watered_at = NULL, ready_at = NULL,
		remaining_quantity = NULL, quality = NULL, mutation = NULL
		WHERE plot_number = 3 AND farm_id = (SELECT id FROM farms WHERE player_id = $1)`, pid)
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, c, 3, 3, 3, 1 FROM farms, unnest(ARRAY['wheat', 'corn']) c WHERE player_id = $1`, pid)
	e.setInventory(pid, "fertilizer", 2)
	e.setInventory(pid, "earthworm", 1)
	p.goPage("plots")
	if p.selectMenu("篩選作物") == nil || p.selectMenu("勾選要施化肥的農田") != nil {
		t.Fatal("有化肥時篩選仍是獨立選單，農田頁沒有化肥選單")
	}
	if got := p.options("勾選特殊種子"); len(got) != 2 || slices.Contains(got, cropFilterPrefix) {
		t.Fatal(got)
	}
	p.click("施肥／蚯蚓")
	p.button("蚯蚓")
	p.button("施肥 2 格")
}

func mustInt(t *testing.T, s string) int64 {
	t.Helper()
	var n int64
	if _, err := fmt.Sscan(s, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 種子庫上限超過 25 顆時（管理網站可調到 200），種子庫與雜交頁的選單分頁顯示（2026-11-13 使用者要求）。
func TestLabSeedPages(t *testing.T) {
	e := setup(t)
	cfg, _ := featurecfg.DeepCopy(seedlab.DefaultValue())
	cfg["library_capacity"] = 30
	if _, err := e.admin.UpdateFeatureSettings(e.ctx, "root", seedlab.ConfigKey, cfg); err != nil { // 和管理網站一樣存進資料庫
		t.Fatal(err)
	}
	t.Cleanup(featurecfg.Reset)

	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 1_000_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 30)
	p.goPage("lab")
	p.chooseModal("鑑定一般種子", "wheat", "30") // 批量鑑定（2026-11-19）：一次鑑定 30 顆
	contains(t, p.Text, "鑑定完成：30 顆小麥種子")
	p.goPage("lab_seeds")
	contains(t, p.Text, "特殊種子 30／30（第 1/2 頁）")
	// 2026-12-03：翻頁改放在種子選單裡（每頁 23 顆＋上一頁、下一頁）
	if got := p.options("選擇種子"); len(got) != 25 || got[0] != pagePrev || got[24] != pageNext {
		t.Fatal(got)
	}
	p.choose("選擇種子", pagePrev)
	contains(t, p.Text, "（第 2/2 頁）")
	if got := p.options("選擇種子"); len(got) != 9 { // 30 − 23 = 7 顆＋2 個翻頁選項
		t.Fatal(len(got))
	}
	// 雜交頁：翻頁放在選單裡（每頁 23 顆，加上第一項「上一頁」、最後一項「下一頁」）
	p.goPage("lab_cross")
	if got := p.options("選擇母本"); len(got) != 25 || got[0] != pagePrev || got[24] != pageNext {
		t.Fatal(got)
	}
	p.choose("選擇母本", pageNext)
	mothers := p.options("選擇母本")
	if len(mothers) != 9 { // 30 − 23 = 7 顆＋2 個翻頁選項
		t.Fatal(len(mothers))
	}
	p.choose("選擇母本", mothers[1])
	if got := p.options("選擇父本"); len(got) != 25 { // 其他 29 顆都能配對，第一頁 23 顆＋2 個翻頁選項
		t.Fatal(len(got))
	}
	p.choose("選擇父本", pageNext)
	if got := p.options("選擇父本"); len(got) != 8 {
		t.Fatal(len(got))
	}
	// 選好母本後仍可把母本選單翻回第 1 頁改選
	p.choose("選擇母本", pagePrev)
	mothers = p.options("選擇母本")
	if len(mothers) != 25 {
		t.Fatal(len(mothers))
	}
	p.choose("選擇母本", mothers[1])
	contains(t, p.Text, "♀ 母本：", "母本選單共 2 頁（目前第 1 頁）")
	if got := p.options("選擇母本"); len(got) != 25 {
		t.Fatal(len(got))
	}
}

// 農田沒有空地時，種子庫仍顯示停用的「種下」選單與原因（以前選單會整個消失，玩家以為特殊種子不能種）。
func TestLabSeedNoEmptyPlot(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 1)
	p.goPage("lab")
	p.choose("鑑定一般種子", "wheat")
	p.goPage("plots")
	p.choose("選擇作物，種到", "wheat") // 種滿所有空地

	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	contains(t, p.Text, "農田目前沒有空地")
	s := p.selectMenu("農田沒有空地")
	if s == nil || !s.Disabled {
		t.Fatal("沒有空地時應顯示停用的種下選單")
	}
	if p.selectMenu("🌱 種下這顆種子（空地") != nil {
		t.Fatal("沒有空地時不應出現可用的種下選單")
	}
}

// TestPlantLabSeedsFromPlots 農田頁的特殊種子選單（2026-11-15）：沒有特殊種子時不顯示；勾選的每顆種到一格空地。
func TestPlantLabSeedsFromPlots(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	p.goPage("plots")
	if p.selectMenu("勾選特殊種子") != nil {
		t.Fatal("沒有特殊種子時不顯示")
	}
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, c, 3, 3, 3, 1 FROM farms, unnest(ARRAY['wheat', 'corn']) c WHERE player_id = $1`, pid)
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation, status)
		SELECT id, id, 'wheat', 1, 1, 1, 1, 'busy' FROM farms WHERE player_id = $1`, pid)
	p.goPage("plots")
	// 有兩種作物：直接列出全部種子，下面另外一列作物篩選選單（2026-11-30 改成和種子庫一樣），培育中的種子不算
	if c := p.selectMenu("篩選作物"); c == nil || len(c.Options) != 3 || !strings.Contains(c.Options[1].Label, "小麥（1 顆）") {
		t.Fatalf("%+v", c)
	}
	p.choose("篩選作物", cropFilterPrefix+"corn")
	if s := p.selectMenu("勾選特殊種子"); s == nil || len(s.Options) != 1 || !strings.Contains(p.selectMenu("篩選作物").Placeholder, "只看 玉米") {
		t.Fatalf("%+v", s)
	}
	p.choose("篩選作物", cropFilterPrefix+cropFilterAll)
	s := p.selectMenu("勾選特殊種子")
	if s == nil || len(s.Options) != 2 || s.MaxValues != 2 {
		t.Fatalf("培育中的種子不列出：%+v", s)
	}
	p.chooseMany("勾選特殊種子", []string{s.Options[0].Value, s.Options[1].Value})
	contains(t, p.Text, "種下 2 顆特殊種子", "已在第 1 格種下特殊小麥種子", "已在第 2 格種下特殊玉米種子")
	p.goPage("plots")
	if p.selectMenu("勾選特殊種子") != nil {
		t.Fatal("種完後沒有可種的特殊種子時不顯示")
	}
	e.checkLedger()
}

// TestPlantLabSeedsFromPlotsPaged 特殊種子超過 25 顆時，農田頁的選單可以在選單內翻頁，種到後面頁的種子（2026-11-16）。
func TestPlantLabSeedsFromPlotsPaged(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, 'wheat', 1 + g % 5, 1, 1, 1 FROM farms, generate_series(1, 30) g WHERE player_id = $1`, pid)
	p.goPage("plots")
	if got := p.options("勾選特殊種子"); len(got) != 25 || got[0] != pagePrev || got[24] != pageNext {
		t.Fatal(got)
	}
	contains(t, p.selectMenu("勾選特殊種子").Placeholder, "第 1/2 頁")
	p.chooseMany("勾選特殊種子", []string{pageNext})
	got := p.options("勾選特殊種子")
	if len(got) != 9 { // 30 − 23 = 7 顆＋2 個翻頁選項
		t.Fatal(len(got))
	}
	contains(t, p.selectMenu("勾選特殊種子").Placeholder, "第 2/2 頁")
	last := got[7]
	before := e.scalar(`SELECT status FROM lab_seeds WHERE id = $1`, last)
	p.chooseMany("勾選特殊種子", []string{last, pageNext}) // 同時勾翻頁選項時只種種子
	contains(t, p.Text, "已在第 1 格種下特殊小麥種子")
	if after := e.scalar(`SELECT status FROM lab_seeds WHERE id = $1`, last); after == before {
		t.Fatal("第 2 頁的種子應該已經種下")
	}
	e.checkLedger()
}

// TestLabSeedsCropFilter 種子庫依作物篩選（2026-11-17）：同作物排在一起，選了作物只顯示那種作物；選了種子後可以取消選取。
func TestLabSeedsCropFilter(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation)
		SELECT id, id, c, 1, 1, 1, 1 FROM farms, unnest(ARRAY['wheat', 'corn', 'wheat', 'corn', 'wheat']) c WHERE player_id = $1`, pid)
	p.goPage("lab_seeds")
	f := p.selectMenu("篩選作物")
	if f == nil || len(f.Options) != 3 || !strings.Contains(f.Options[0].Label, "全部作物（5 顆）") {
		t.Fatalf("%+v", f)
	}
	seeds := p.selectMenu("選擇種子")
	if seeds == nil || len(seeds.Options) != 5 || seeds.Options[0].Label != "小麥 第 1 代" || seeds.Options[3].Label != "玉米 第 1 代" {
		t.Fatalf("同作物應排在一起：%+v", seeds)
	}
	p.choose("篩選作物", cropFilterPrefix+"corn")
	contains(t, p.Text, "只看 玉米 2 顆")
	if s := p.selectMenu("選擇種子"); len(s.Options) != 2 || s.Options[0].Label != "玉米 第 1 代" {
		t.Fatalf("%+v", s)
	}
	p.choose("選擇種子", p.options("選擇種子")[0])
	if p.selectMenu("篩選作物") != nil {
		t.Fatal("選了種子後篩選選單讓位給種下選單")
	}
	p.click("取消選取")
	if p.selectMenu("篩選作物") == nil {
		t.Fatal("取消選取後回到篩選")
	}
	// 選了種子後，種子選單第一項「換其他作物的種子」：取消選取、篩選選單回來，篩選仍是玉米（2026-12-18 玩家反映）
	if slices.Contains(p.options("選擇種子"), labRefilter) {
		t.Fatal("還沒選種子時篩選選單就在，不用多一項")
	}
	p.choose("選擇種子", p.options("選擇種子")[0])
	if o := p.options("選擇種子"); o[0] != labRefilter || len(o) != 3 {
		t.Fatalf("%v", o)
	}
	p.choose("選擇種子", labRefilter)
	if f := p.selectMenu("篩選作物"); f == nil || !strings.Contains(f.Placeholder, "只看 玉米") {
		t.Fatalf("%+v", f)
	}
	p.choose("篩選作物", cropFilterPrefix+"wheat")
	contains(t, p.Text, "只看 小麥 3 顆")
}

// 丟棄不要的特殊種子（2026-11-20）：從種子庫進入、勾選、按兩次確認；選了種子再進入會預先勾選；不能丟別人的種子。
func TestLabDiscardSeeds(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 3)
	e.setInventory(pid, "seed_corn", 1)
	p.goPage("lab")
	p.chooseModal("鑑定一般種子", "wheat", "3")
	p.choose("鑑定一般種子", "corn")
	p.goPage("lab_seeds")
	contains(t, p.Text, "特殊種子 4／25")

	p.click("丟棄種子")
	contains(t, p.Text, "丟棄特殊種子", "不能復原")
	if !p.button("丟棄 0 顆").Disabled {
		t.Fatal("沒有勾選時丟棄按鈕應停用")
	}
	ids := p.options("勾選要丟棄的種子")
	if len(ids) != 4 {
		t.Fatal(ids)
	}
	p.chooseMany("勾選要丟棄的種子", ids[:2])
	contains(t, p.Text, "準備丟棄 2 顆")
	// 篩選玉米後勾選，前面勾的小麥要保留
	p.choose("篩選作物", cropFilterPrefix+"corn")
	corn := p.options("勾選要丟棄的種子")
	if len(corn) != 1 {
		t.Fatal(corn)
	}
	p.chooseMany("勾選要丟棄的種子", corn)
	contains(t, p.Text, "準備丟棄 3 顆")
	p.click("清除勾選")
	contains(t, p.Text, "用下方選單勾選要丟棄的種子")
	p.choose("篩選作物", cropFilterPrefix+cropFilterAll)
	p.chooseMany("勾選要丟棄的種子", ids[:2])
	p.click("丟棄 2 顆")
	contains(t, p.Text, "再按一次「確認丟棄」")
	p.click("確認丟棄 2 顆")
	contains(t, p.Text, "已丟棄 2 顆特殊種子")
	p.goPage("lab_seeds")
	contains(t, p.Text, "特殊種子 2／25")

	// 選了種子再按「丟棄種子」：預先勾選那一顆
	left := p.options("選擇種子")
	p.choose("選擇種子", left[0])
	p.click("丟棄種子")
	contains(t, p.Text, "準備丟棄 1 顆")
	p.click("丟棄 1 顆")
	p.click("確認丟棄 1 顆")
	contains(t, p.Text, "已丟棄 1 顆特殊種子")

	// 不能丟別人的種子、已經丟掉的種子
	b := e.makePlayer(bob, guildA, "阿華")
	id, _ := strconv.ParseInt(left[1], 10, 64)
	if _, err := e.admin.DiscardLabSeeds(e.ctx, b.panel.playerID, []int64{id}); err == nil || !strings.Contains(err.Error(), "找不到這顆種子") {
		t.Fatal(err)
	}
	gone, _ := strconv.ParseInt(left[0], 10, 64)
	if _, err := e.admin.DiscardLabSeeds(e.ctx, pid, []int64{id, gone}); err == nil || !strings.Contains(err.Error(), "已經種下或用掉了") {
		t.Fatal(err)
	}
	p.goPage("lab_seeds")
	contains(t, p.Text, "特殊種子 1／25") // 失敗時整筆交易不生效，另一顆還在
}

// 突變研究要按兩次確認（2026-12-10 使用者要求）：第一次只顯示成功率與消耗，第二次才開始。
func TestLabMutateConfirm(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 1)
	e.setInventory(pid, seedlab.MatCrystal, seedlab.Current().MutateCrystal)
	p.goPage("lab")
	p.choose("鑑定一般種子", "wheat")
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	p.click("突變研究")
	contains(t, p.Text, "要讓小麥種子做突變研究嗎", "成功時種子帶上一種突變", "再按一次「確認突變研究」")
	if n := e.scalar("SELECT count(*)::int FROM lab_jobs"); n != int32(0) {
		t.Fatal("第一次只確認，不開始研究")
	}
	p.click("確認突變研究")
	if n := e.scalar("SELECT count(*)::int FROM lab_jobs"); n != int32(1) {
		t.Fatal("第二次才開始研究")
	}
}

// TestLabCancelPanel 取消研究（2026-12-16）：還在計時的研究可以取消，種子放回種子庫，材料與金幣全部退回。
func TestLabCancelPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	if !p.button("取消研究").Disabled {
		t.Fatal("沒有進行中的研究時不能取消")
	}
	e.exec("UPDATE seed_labs SET extra_slots = 1") // 兩個研究槽
	e.setInventory(pid, "seed_wheat", 2)
	if _, err := e.admin.IdentifySeeds(e.ctx, pid, "wheat", 2); err != nil {
		t.Fatal(err)
	}
	e.setInventory(pid, "crystal", 2)
	e.setInventory(pid, "ancient_core", 1)
	stored := func() int64 {
		return e.scalar("SELECT count(*) FROM lab_seeds WHERE status = 'stored'").(int64)
	}
	seeds := func() []string {
		p.goPage("lab_seeds")
		return p.options("選擇種子")
	}
	// 研究槽 #1 突變研究＋古木核心、#2 育苗 ×2
	p.choose("選擇種子", seeds()[0])
	p.click("突變研究＋古木核心")
	p.click("確認突變＋古木核心")
	p.choose("選擇種子", seeds()[0])
	p.click("育苗")
	p.choose("選擇育苗次數", "2")
	before := e.gold(pid)
	p.click("開始育苗")
	fee := before - e.gold(pid)
	if stored() != 0 {
		t.Fatal("兩顆種子都在研究中", stored(), p.Text)
	}

	p.goPage("lab")
	p.click("取消研究")
	contains(t, p.Text, "#1　☢️ 突變研究：小麥", "水晶 ×2", "古木核心 ×1", "#2　🌱 育苗 ×2 次：小麥", fmt.Sprintf("💰 %d 金幣", fee))
	p.choose("選要取消的研究", "2")
	p.click("確定取消研究槽 #2")
	contains(t, p.Text, "已取消研究槽 #2 的育苗", fmt.Sprintf("退回：%d 金幣", fee))
	if fee <= 0 || e.gold(pid) != before || stored() != 1 {
		t.Fatal(e.gold(pid), before, fee)
	}
	p.goPage("lab")
	p.click("取消研究")
	p.choose("選要取消的研究", "1")
	p.click("確定取消研究槽 #1")
	contains(t, p.Text, "已取消研究槽 #1 的突變研究", "水晶 ×2", "古木核心 ×1")
	p.goPage("lab")
	contains(t, p.Text, "💎水晶 2", "古木核心 1", "#1　空的")
	if stored() != 2 {
		t.Fatal("種子要放回種子庫")
	}
	p.goPage("lab")
	if !p.button("取消研究").Disabled {
		t.Fatal("全部取消後按鈕要停用")
	}
	// 已完成的研究不能取消（要領取）
	e.setInventory(pid, "crystal", 2)
	p.choose("選擇種子", seeds()[0])
	p.click("突變研究")
	p.click("確認突變研究")
	e.clock.Advance((24 * time.Hour).Seconds())
	if _, err := e.admin.CancelLabJob(e.ctx, pid, 1); err == nil || !strings.Contains(err.Error(), "已經完成") {
		t.Fatal(err)
	}
	e.checkLedger()
}

// TestAutoPlanterPlusPanel 自動播種機-改（2026-12-19）：種子庫選種子可以鎖定不被播種機種下，設定頁勾選作物、解除鎖定。
func TestAutoPlanterPlusPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	p.goPage("lab")
	p.click("建造實驗室")
	p.click("確認建造")
	e.setInventory(pid, "seed_wheat", 1)
	p.goPage("lab")
	p.choose("鑑定一般種子", "wheat")
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	if strings.Contains(strings.Join(p.labels(), ","), "播種機不種這顆") {
		t.Fatal("沒有自動播種機-改時不顯示鎖定按鈕")
	}
	for _, code := range []string{"auto_planter", "auto_planter_plus"} {
		e.exec("INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at) SELECT id, $2, true, now() FROM farms WHERE player_id = $1", pid, code)
	}
	p.goPage("lab_seeds")
	p.choose("選擇種子", p.options("選擇種子")[0])
	p.click("播種機不種這顆")
	contains(t, p.Text, "已鎖定 1 顆種子", "🔒 已鎖定：自動播種機-改不會種下這顆種子")
	p.button("讓播種機種這顆")

	p.goPage("backpack")
	p.click("播種機-改設定")
	contains(t, p.Text, "自動播種機-改設定", "種：全部", "鎖定 1 顆特殊種子", "🔒 鎖定的特殊種子")
	if got := p.options("勾選自動播種機-改要種的作物"); !slices.Equal(got, []string{"wheat"}) {
		t.Fatal(got)
	}
	p.chooseMany("勾選要解除鎖定的種子", p.options("勾選要解除鎖定的種子"))
	contains(t, p.Text, "已解除鎖定 1 顆種子")
	if p.selectMenu("勾選要解除鎖定的種子") != nil {
		t.Fatal("沒有鎖定的種子時不顯示解除選單")
	}
}

// TestAutoPlanterPlusPaged 超過 25 種作物、超過 25 顆鎖定種子時分頁（2026-12-29 玩家反映選不到後面的作物）；
// 每一頁分開儲存，別頁的勾選不變。
func TestAutoPlanterPlusPaged(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec("INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at) SELECT id, 'auto_planter_plus', true, now() FROM farms WHERE player_id = $1", pid)
	all := e.scalar("SELECT string_agg(code, ',') FROM crop_types WHERE active").(string)
	total := len(strings.Split(all, ","))
	if total <= 25 {
		t.Fatal(total)
	}
	for _, c := range strings.Split(all, ",") {
		e.setInventory(pid, "seed_"+c, 1)
	}
	selected := func() (on []string) {
		for _, o := range must[services.AutoPlanterView](t)(e.admin.AutoPlanter(e.ctx, pid)).Options {
			if o.Selected {
				on = append(on, o.Code)
			}
		}
		return on
	}
	p.goPage("auto_planter")
	contains(t, p.Text, "種：全部", fmt.Sprintf("共 %d 種作物，分成 2 頁", total))
	first := p.options("勾選要種的作物（可複選，第 1/2 頁）")
	if len(first) != 25 || !p.selectMenu("勾選要種的作物").AllowNone {
		t.Fatal(first)
	}
	// 第 1 頁只取消 1 種：第 2 頁的作物不受影響（原本會全部變成不種）
	p.chooseMany("勾選要種的作物", first[1:])
	if got := selected(); len(got) != total-1 || slices.Contains(got, first[0]) {
		t.Fatal(len(got), total, got)
	}
	p.click("作物下一頁")
	second := p.options("勾選要種的作物（可複選，第 2/2 頁）")
	if len(second) != total-25 {
		t.Fatal(second)
	}
	p.chooseMany("勾選要種的作物", second[:1])
	if got := selected(); len(got) != 24+1 || !slices.Contains(got, second[0]) || slices.Contains(got, second[1]) {
		t.Fatal(got)
	}
	contains(t, p.Text, "自動播種機-改只種：")
	// 整頁都取消：只種第 2 頁的那一種
	p.click("作物上一頁")
	p.chooseMany("勾選要種的作物（可複選，第 1/2 頁）", nil)
	if got := selected(); !slices.Equal(got, second[:1]) {
		t.Fatal(got)
	}
	// 一種都不剩時擋下來，設定不變
	p.click("作物下一頁")
	p.chooseMany("勾選要種的作物（可複選，第 2/2 頁）", nil)
	if got := selected(); !slices.Equal(got, second[:1]) {
		t.Fatal(got)
	}
}
