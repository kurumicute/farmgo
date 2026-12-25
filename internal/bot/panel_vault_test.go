package bot

// 種子庫滿了的提示（2026-12-25）：實驗室、種子庫、總覽都要寫出來，鑑定選單留在原位並說明原因。

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"farmgm/internal/game/seedlab"
	"farmgm/internal/services"
)

func TestVaultFullNotice(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.setLevel(pid, 5)
	e.setGold(pid, 100_000)
	if _, err := e.admin.BuildSeedLab(context.Background(), pid); err != nil {
		t.Fatal(err)
	}
	e.setInventory(pid, "seed_wheat", 5)
	capacity := seedlab.LibraryCap(0)
	add := func(n int, status string) {
		e.exec(`INSERT INTO lab_seeds (farm_id, breeder_farm_id, crop_code, gene_growth, gene_yield, gene_quality, gene_mutation, status)
			SELECT id, id, 'wheat', 1, 1, 1, 1, $3 FROM farms, generate_series(1, $2) WHERE player_id = $1`, pid, n, status)
	}
	absent := func(where, text string) {
		t.Helper()
		if strings.Contains(text, "種子庫滿了") {
			t.Errorf("%s：還有空位時不該提示\n%s", where, text)
		}
	}

	// 還差 1 顆：沒有提示，可以鑑定
	add(capacity-1, "stored")
	for _, page := range []string{"main", "lab", "lab_seeds"} {
		p.goPage(page)
		absent(page, p.Text)
	}
	p.goPage("lab")
	if s := p.selectMenu("鑑定一般種子"); s == nil || s.Disabled {
		t.Fatalf("還有空位要能鑑定 %+v", s)
	}

	// 培育中的種子也算：剛好滿了
	add(1, "busy")
	full := fmt.Sprintf("種子庫滿了（%d", capacity)
	p.goPage("lab")
	contains(t, p.Text, full, "不能鑑定、育苗", "擴充 10 格")
	if p.selectMenu("鑑定一般種子") != nil {
		t.Fatal("滿了不能鑑定")
	}
	if s := p.selectMenu("空出位置才能鑑定種子"); s == nil || !s.Disabled || len(s.Options) == 0 {
		t.Fatalf("鑑定選單要留在原位並停用 %+v", s)
	}
	p.goPage("lab_seeds")
	contains(t, p.Text, full, "種下、分享或丟棄一些")
	p.goPage("main")
	contains(t, p.Text, full)
	p.click("種子庫") // 總覽的前往按鈕
	contains(t, p.Text, "✦ 種子庫 ✦", full)

	// 丟掉 1 顆之後提示消失
	e.exec(`DELETE FROM lab_seeds WHERE id = (SELECT max(s.id) FROM lab_seeds s JOIN farms f ON f.id = s.farm_id
		WHERE f.player_id = $1 AND s.status = 'stored')`, pid)
	for _, page := range []string{"main", "lab", "lab_seeds"} {
		p.goPage(page)
		absent(page, p.Text)
	}
}

// 英文畫面與已經擴充到滿級（沒有擴充價格）的說明。
func TestVaultFullText(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		for _, price := range []int{0, 10_000} {
			v := services.SeedLabView{Unlocked: true, Built: true, Capacity: 2, NextLibraryPrice: price, Slots: 1, FreeSlots: 1,
				Seeds:    []services.LabSeedView{{ID: 1, CropCode: "wheat", CropName: "小麥"}, {ID: 2, CropCode: "corn", CropName: "玉米"}},
				Identify: []services.LabIdentifyOption{{CropCode: "wheat", Name: "小麥", Have: 3, Fee: 10}}}
			for name, build := range map[string]func(p *Panel) string{
				"實驗室": func(p *Panel) string {
					emb, err := p.buildLab(context.Background(), v)
					if err != nil {
						t.Fatal(err)
					}
					return pageText(t, p, emb)
				},
				"種子庫": func(p *Panel) string {
					emb, err := p.buildLabSeeds(context.Background(), labSeedsData{lab: v})
					if err != nil {
						t.Fatal(err)
					}
					return pageText(t, p, emb)
				},
			} {
				text := build(offlinePanel(lang))
				want, expand := "種子庫滿了（2／2）", "擴充"
				if lang == "en" {
					want, expand = "Seed Vault is full (2/2)", "to add"
				}
				if !strings.Contains(text, want) {
					t.Errorf("%s %s：沒有提示\n%s", lang, name, text)
				}
				if i := strings.Index(text, want); strings.Contains(strings.SplitN(text[i:], "\n\n", 2)[0], expand) != (price > 0) {
					t.Errorf("%s %s：擴充說明不對（價格 %d）\n%s", lang, name, price, text)
				}
				checkEnglish(t, lang, name, text)
			}
		}
	}
}
