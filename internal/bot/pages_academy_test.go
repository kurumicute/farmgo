package bot

// 農業學院、商隊貿易的頁面（2026-12-11）：不需要資料庫，直接用假資料組畫面。

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/caravan"
	"farmgm/internal/services"
)

func offlinePanel(lang string) *Panel {
	return &Panel{cmds: &Commands{}, View: ui.NewView(time.Minute), lang: lang}
}

// pageText 畫面上所有文字（標題、說明、欄位、元件）。
func pageText(t *testing.T, p *Panel, e *ui.Embed) string {
	t.Helper()
	p.localize(e)
	if n := len([]rune(e.Description)); n > 4096 {
		t.Errorf("說明 %d 個字，超過 Discord 上限", n)
	}
	parts := []string{e.Title, e.Description, e.Footer}
	for _, f := range e.Fields {
		parts = append(parts, f.Name, f.Value)
	}
	for _, it := range p.View.Items() {
		switch x := it.(type) {
		case *ui.Button:
			parts = append(parts, x.Label)
		case *ui.Select:
			parts = append(parts, x.Placeholder)
			if len(x.Options) > 25 {
				t.Errorf("選單有 %d 項", len(x.Options))
			}
			for _, o := range x.Options {
				parts = append(parts, o.Label, o.Description)
			}
		}
	}
	return strings.Join(parts, "\n")
}

var chinese = regexp.MustCompile(`[\x{3400}-\x{9fff}]+`)

func academyViewAt(level int) services.AcademyView {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	lv := academy.Levels{Plant: level, Ranch: level, Craft: level, Fish: level}
	return services.AcademyView{Now: now, Enabled: true, Level: 20, MinLevel: 3, Gold: 10_000_000, Levels: lv,
		Perks: academy.Current().Perks(lv), Have: map[string]int{"wood": 50, "herb": 50, "stone": 50}, Glasses: 2}
}

func TestAcademyPage(t *testing.T) {
	for _, lang := range []string{i18n.Default, "en"} {
		job := academyViewAt(7)
		job.Job = &services.AcademyJobView{Branch: academy.Craft, Target: 8, StartedAt: job.Now, ReadyAt: job.Now.Add(8 * time.Hour)}
		done := academyViewAt(29)
		done.Job = &services.AcademyJobView{Branch: academy.Fish, Target: 30, StartedAt: job.Now, ReadyAt: job.Now, Ready: true}
		full := academyViewAt(30)
		full.FeastPlots, full.FeastTotal, full.FeastSpace, full.AutoHarvest = 12, 240, 500, true
		tide := academyViewAt(30)
		tide.TideEnd, tide.FeastReady = tide.Now.Add(time.Minute), tide.Now.Add(time.Hour)
		locked := academyViewAt(0)
		locked.Level = 1
		closed := academyViewAt(4)
		closed.Enabled = false
		for name, c := range map[string]struct {
			v       services.AcademyView
			confirm string
			want    string // 繁體中文畫面上要有的字
		}{
			"新玩家": {academyViewAt(0), "", "研究種植 Lv.1（1,250 金）"}, "第 5 級要素材": {academyViewAt(4), "", "素材："},
			"研究中": {job, "", "使用加速沙漏"}, "完成": {done, "", "領取研究"},
			"滿級": {full, "", "發動豐收祭"}, "確認豐收祭": {full, "academy_feast", "先按「留給豐收祭」"},
			"確認大漁汛": {full, "academy_tide", "不算"}, "大漁汛中": {tide, "", "大漁汛進行中"},
			"未開放": {locked, "", "Lv.3"}, "暫停": {closed, "", "暫停招生"},
		} {
			for _, b := range academy.BranchOrder {
				p := offlinePanel(lang)
				p.confirm, p.academyBranch = c.confirm, b
				e, err := p.buildAcademy(context.Background(), c.v)
				if err != nil {
					t.Fatal(name, err)
				}
				text := pageText(t, p, e)
				if lang == i18n.Default && b == academy.Plant && !strings.Contains(text, c.want) {
					t.Errorf("%s：畫面沒有「%s」\n%s", name, c.want, text)
				}
				if lang == "en" {
					if m := chinese.FindAllString(text, -1); m != nil {
						t.Errorf("%s／%s：英文畫面還有中文 %q", name, b, m)
					}
				}
				if strings.Contains(text, "%!") {
					t.Errorf("%s：格式錯誤\n%s", name, text)
				}
			}
		}
	}
}

func TestCaravanPages(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	demand := map[string][]string{}
	for _, r := range caravan.RouteOrder {
		demand[r] = caravan.Demand(r, now)
	}
	base := services.CaravanView{Now: now, Enabled: true, Level: 20, MinLevel: 3, Gold: 1_000_000, Wagon: 2, Capacity: 60, Slots: 1, Demand: demand,
		Names: map[string]string{"wheat": "小麥"},
		Goods: []services.CaravanGood{{Code: "bread", Name: "麵包", Have: 30, Price: 900}, {Code: "wheat", Name: "小麥", Have: 5, Price: 10}}}
	trip := services.CaravanTrip{ID: 1, Slot: 1, Route: caravan.Snow, Cargo: []services.CaravanCargo{{Code: "bread", Qty: 10}}, Value: 9_000, Guard: 1,
		DepartAt: now, ReturnAt: now.Add(time.Hour)}
	for _, lang := range []string{i18n.Default, "en"} {
		check := func(name string, p *Panel, build func() (*ui.Embed, error), want string) {
			t.Helper()
			e, err := build()
			if err != nil {
				t.Fatal(name, err)
			}
			text := pageText(t, p, e)
			if lang == i18n.Default && !strings.Contains(text, want) {
				t.Errorf("%s：畫面沒有「%s」\n%s", name, want, text)
			}
			if m := chinese.FindAllString(text, -1); lang == "en" && m != nil {
				t.Errorf("%s：英文畫面還有中文 %q", name, m)
			}
			if strings.Contains(text, "%!") {
				t.Errorf("%s：格式錯誤\n%s", name, text)
			}
		}
		overview := func(v services.CaravanView, confirm, want string) {
			t.Helper()
			p := offlinePanel(lang)
			p.confirm = confirm
			check("總覽："+want, p, func() (*ui.Embed, error) { return p.buildCaravan(context.Background(), caravanData{v: v}) }, want)
		}
		overview(base, "", "選擇路線")
		overview(base, "caravan_wagon", "確認花")
		away, back, low := base, base, base
		away.Trips = []services.CaravanTrip{trip}
		ready := trip
		ready.Ready = true
		back.Trips, back.Storm = []services.CaravanTrip{ready}, true
		low.Level = 1
		overview(away, "", "第 1 支商隊前往")
		overview(back, "", "領取：雪山小城")
		overview(low, "", "Lv.3")
		repeat := base
		repeat.Last = &trip
		{ // 重複上次、一鍵裝貨（2026-12-25）
			p := offlinePanel(lang)
			check("重複上次", p, func() (*ui.Embed, error) { return p.buildCaravan(context.Background(), caravanData{v: repeat}) }, "重複上次：雪山小城")
			p.caravanRoute = caravan.Snow
			check("空車", p, func() (*ui.Embed, error) { return p.buildCaravanLoad(context.Background(), caravanData{v: base}) }, "一鍵裝貨")
		}

		// 裝貨：超過庫存與載貨量的數量會修正；貨物太少不能出發
		p := offlinePanel(lang)
		p.caravanRoute, p.caravanGuard = caravan.Snow, 2
		p.caravanCargo = []services.CaravanCargo{{Code: "bread", Qty: 99}, {Code: "gone", Qty: 3}}
		check("裝貨", p, func() (*ui.Embed, error) { return p.buildCaravanLoad(context.Background(), caravanData{v: base}) }, "載貨 30／60 件")
		if len(p.caravanCargo) != 1 || p.caravanCargo[0].Qty != 30 {
			t.Fatalf("貨物要修正成庫存數量：%+v", p.caravanCargo)
		}
		depart := func(p *Panel) bool {
			for _, it := range p.View.Items() {
				if b, ok := it.(*ui.Button); ok && b.Emoji == "🐫" && b.Style == ui.Success {
					return !b.Disabled
				}
			}
			t.Fatal("沒有出發按鈕")
			return false
		}
		if !depart(p) {
			t.Error("30 個麵包應該可以出發")
		}
		p = offlinePanel(lang)
		p.caravanRoute, p.caravanCargo = caravan.Port, []services.CaravanCargo{{Code: "wheat", Qty: 1}}
		check("貨物太少", p, func() (*ui.Embed, error) { return p.buildCaravanLoad(context.Background(), caravanData{v: base}) }, "貨物價值至少要")
		if depart(p) {
			t.Error("貨物太少時不能出發")
		}
	}
}
