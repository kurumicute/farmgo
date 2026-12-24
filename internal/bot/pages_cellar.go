package bot

// 面板頁面：地下菇房（Go 版新增，2026-11-12；從「🌱 農田」頁進入）。

import (
	"context"
	"fmt"
	"strings"

	"farmgm/internal/bot/farmimage"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/services"
)

// Brown 地下菇房的顏色。
const Brown = 0x8B5A2B

func (p *Panel) loadCellar(ctx context.Context) (any, error) {
	return p.svc().MushroomCellar(ctx, p.playerID)
}

// cellarIntro 菇房介紹（也放在說明頁）。
func cellarIntro(cropNames map[string][]string) string {
	groups := map[string]string{"grain": "小麥、玉米", "veggie": "胡蘿蔔、番茄、南瓜", "fruit": "草莓、葡萄、西瓜等"}
	if cropNames != nil { // 管理網站可調整養分對應的作物：依目前設定列出
		for _, code := range mushroom.NutrientOrder {
			switch names := cropNames[code]; {
			case len(names) == 0 && code == mushroom.DefaultNutrient:
				groups[code] = "沒有作物時"
			case len(names) == 0:
				groups[code] = "目前沒有作物"
			case len(names) > 4:
				groups[code] = strings.Join(names[:3], "、") + "等"
			default:
				groups[code] = strings.Join(names, "、")
			}
		}
	}
	guarantee := "投滿保證一半以上是稀有菇"
	if !mushroom.Current().FullGuarantee {
		guarantee = "投越多越容易長出稀有菇"
	}
	return fmt.Sprintf("🍄 地下菇房的養分由上方農田所種下的作物決定：🌾 穀物（%s）長香菇／靈芝，"+
		"🥕 蔬菜（%s）長洋菇／松露，🍓 水果（%s）長金針菇／發光菇；雜交作物也分成這三類。\n"+
		"%d 個菇床不用種植、不用澆水，約 %s長好一批（每床 %d 朵），收成後自動開始下一批。"+
		"投入🪵木屑（每次探險都能帶回，古老森林最多）提高稀有菇機率，每床每批最多 %d 個，%s。",
		groups["grain"], groups["veggie"], groups["fruit"],
		mushroom.BedCount, mushroom.GrowHoursText(), mushroom.Yield(), mushroom.MaxSawdust, guarantee)
}

func (p *Panel) buildCellar(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.MushroomCellarView)
	e := &ui.Embed{Title: p.s("🍄 ✦ 地下菇房 ✦"), Color: Brown}
	if !v.Unlocked {
		e.Description = p.f("🔒 地下菇房在農場 **Lv.%d** 開放（目前 Lv.%d），升級後不用建造就能直接使用。\n\n%s",
			v.UnlockLevel, v.Level, cellarIntro(v.CropNames))
		p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 0})
		p.navBack(0)
		return e, nil
	}
	// 2026-12-22 精簡：售價直接寫在會長出來的菇後面，不再列出全部 6 種
	species := func(name string) string {
		for _, code := range mushroom.SpeciesOrder {
			if mushroom.SpeciesMap[code].Name == name {
				return p.f("%s（%s 金）", p.s(name), money(balance.Goods[code].SellPrice))
			}
		}
		return p.s(name)
	}
	var nutrients []string
	for _, n := range v.Nutrients {
		nutrients = append(nutrients, p.f("%s **%d%%** → %s／✨%s", p.s(n.Name), n.Pct, species(n.CommonName), species(n.RareName)))
	}
	switch {
	case v.Remembered:
		nutrients = append(nutrients, p.s("🚜 農田剛被自動收割機收空，照收走的作物計算"))
	case v.Planted == 0:
		nutrients = []string{p.f("農田沒有作物，只會長 %s／✨%s", species("香菇"), species("靈芝"))}
	}
	if n := v.RareBonus(); n > 0 { // 木屑以外的加成（2026-12-22 起和菇床的機率一起顯示）
		var from []string
		for _, x := range []struct {
			name string
			pct  int
		}{{p.s("🧧 幸運香包"), v.SachetPct}, {p.s("🌧️ 連綿細雨"), v.DrizzlePct}, {p.s("🍄 菌絲作物"), v.SporePct}} {
			if x.pct > 0 {
				from = append(from, x.name)
			}
		}
		nutrients = append(nutrients, p.f("✨ 稀有菇機率 **+%d%%**（%s），已算進菇床", n, strings.Join(from, p.s("、"))))
	}
	var beds []string
	for _, b := range v.Beds {
		state := "⏳ " + tsv(b.ReadyAt)
		if b.Ready {
			state = p.s("✅ **可以收成**")
		}
		beds = append(beds, p.f("#%d　%s　%s　🪵 %d/%d　%s", b.No, bar(int(b.Progress*100), 100, 6), state,
			b.Sawdust, mushroom.MaxSawdust, b.RareText))
	}
	// 2026-11-16 解鎖後不再每次顯示整段介紹（未解鎖畫面與說明頁仍有完整介紹），只留一句；菇床狀態放在最後，貼近按鈕
	e.Description = sections(
		Section{Title: p.s("會長什麼菇（看農田種的作物）"), Lines: nutrients},
		Section{Title: p.f("菇床（🪵 木屑提高稀有菇機率，持有 %d）", v.Sawdust), Lines: beds},
	)
	e.Footer = p.s("長出什麼菇，收成那一刻才決定。")
	p.attachImage(e, p.image(p.s("地下菇房"), func() ([]byte, error) {
		return farmimage.CellarPNG(farmimage.CellarBedsFromView(v))
	}))

	free := 0
	for _, b := range v.Beds {
		free += mushroom.MaxSawdust - b.Sawdust
	}
	// 加速沙漏（2026-11-15）：所有生長中的菇床剩餘時間減少
	if v.Hourglasses > 0 {
		usable := false
		for _, b := range v.Beds {
			if !b.Ready && hourglass.Usable(b.ReadyAt.Sub(v.Now)) {
				usable = true
			}
		}
		p.button(p.f("加速沙漏（持有 %d）", v.Hourglasses), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("use_hourglass", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UseHourglass(ctx, p.playerID, "cellar")
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "⏳", row: 0, disabled: !usable})
	}
	p.button(p.f("收成（%d 床）", v.ReadyCount), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("harvest_mushrooms", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().HarvestMushrooms(ctx, p.playerID)
		}), actOpts{})
		return nil
	}, btn{emoji: "🧺", style: ui.Success, row: 0, disabled: v.ReadyCount == 0})
	p.button(p.s("木屑全部補滿"), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("add_sawdust", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().AddSawdust(ctx, p.playerID, 0, 0)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "🪵", style: ui.Primary, row: 0, disabled: v.Sawdust == 0 || free == 0})
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.goTo(ctx, it, "cellar", "")
		return nil
	}, btn{emoji: "🔄", row: 0})

	var options []option
	for _, b := range v.Beds {
		for n := 1; n <= min(v.Sawdust, mushroom.MaxSawdust-b.Sawdust); n++ {
			options = append(options, option{p.f("菇床 #%d 投入 %d 個木屑", b.No, n), fmt.Sprintf("%d:%d", b.No, n),
				p.s("投入後：") + mushroom.RareChanceText(b.Sawdust+n, v.RareBonus()), "🪵"})
		}
	}
	p.selectMenu(p.f("🪵 投入木屑（持有 %d）…", v.Sawdust), options, func(ctx context.Context, it ui.Interaction, value string) error {
		var bed, n int
		if _, err := fmt.Sscanf(value, "%d:%d", &bed, &n); err != nil {
			return nil
		}
		p.act(ctx, it, p.call("add_sawdust", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().AddSawdust(ctx, p.playerID, bed, n)
		}), actOpts{noProgress: true})
		return nil
	}, 1, "")
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 2})
	p.navBack(2)
	return e, nil
}
