package bot

// 商隊貿易（Go 版新增，2026-12-11；規則見 game/caravan，服務見 services/caravan.go），入口在山洞頁。
//   - caravan      總覽：商隊在哪裡、領取、本週需求、馬車與第 2 支商隊
//   - caravan_load 裝貨：選貨物與數量、護衛，看費用後出發

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/farmimage"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/caravan"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/services"
)

// caravanScene 剛領取的商隊畫面（換頁或再出發後清掉）。
type caravanScene struct{ route, state string }

type caravanData struct {
	v     services.CaravanView
	image []byte
}

func (p *Panel) routeName(code string) string {
	r := caravan.Routes[code]
	return r.Emoji + " " + p.s(r.Name)
}

func (p *Panel) caravanImage(route, state string) []byte {
	return p.image(p.s("商隊"), func() ([]byte, error) { return farmimage.CaravanPNG(route, state) })
}

func (p *Panel) loadCaravan(ctx context.Context) (any, error) {
	v, err := p.svc().Caravan(ctx, p.playerID)
	return caravanData{v: v}, err
}

// caravanGoods 貨物清單的文字。
func (p *Panel) caravanGoods(v services.CaravanView, cargo []services.CaravanCargo) string {
	parts := make([]string, len(cargo))
	for i, x := range cargo {
		parts[i] = p.s(services.ItemName(x.Code, v.Names)) + " ×" + strconv.Itoa(x.Qty)
	}
	return strings.Join(parts, p.s("、"))
}

func (p *Panel) demandText(v services.CaravanView, route string) string {
	names := make([]string, len(v.Demand[route]))
	for i, code := range v.Demand[route] {
		names[i] = p.s(services.ItemName(code, v.Names))
	}
	return strings.Join(names, p.s("、"))
}

func (p *Panel) caravanRewards(rc caravan.RouteConfig) string {
	names := make([]string, len(rc.Drops))
	for i, d := range rc.Drops {
		names[i] = p.s(caravan.RewardName(d.Code))
	}
	return strings.Join(names, p.s("、"))
}

func (p *Panel) buildCaravan(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(caravanData)
	v, c := d.v, caravan.Current()
	e := &ui.Embed{Title: p.s("🐫 ✦ 商隊貿易 ✦"), Color: Gold}
	intro := p.s("載作物、加工品去遠方換素材和道具：貨越值錢，換回來越多。路上可能有盜賊，可以請護衛。")
	if v.Level < v.MinLevel {
		e.Description = intro + "\n\n" + p.f("🔒 農場 Lv.%d 以上才開放（目前 Lv.%d）。", v.MinLevel, v.Level)
		p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 0})
		p.navBack(0)
		return e, nil
	}
	free := v.FreeSlot()
	var routes []string
	var opts []option
	for _, code := range caravan.RouteOrder {
		rc, need := c.Routes[code], c.UnlockLevel(code)
		hours := p.dur(true, int(c.Duration(code, v.Storm).Seconds()))
		lock := ""
		if v.Level < need {
			lock = p.f("🔒 Lv.%d　", need)
		} else {
			opts = append(opts, option{p.s(caravan.Routes[code].Name), code, p.f("%s　本週需求：%s", hours, p.demandText(v, code)), caravan.Routes[code].Emoji})
		}
		routes = append(routes, p.f("%s**%s**　🕒 %s　🔥 %s\n　🎁 %s", lock, p.routeName(code), hours, p.demandText(v, code), p.caravanRewards(rc)))
	}
	wagon := p.f("🛒 馬車 **Lv.%d**／%d（載貨 %d 件）　🐫 商隊 %d／%d 支", v.Wagon, caravan.WagonMaxLevel, v.Capacity, v.Slots, caravan.MaxSlots)
	var now []string
	if v.Storm {
		now = append(now, p.f("⛈️ 今天有暴風，現在出發路程時間 +%d%%", c.StormPct))
	}
	for _, t := range v.Trips {
		if t.Ready {
			now = append(now, p.f("📦 第 %d 支商隊從 **%s** 回來了，等你領取", t.Slot, p.routeName(t.Route)))
		} else {
			now = append(now, p.f("🧭 第 %d 支商隊前往 **%s**，%s回來（護衛 %d 級）\n　📦 %s", t.Slot, p.routeName(t.Route), ts(&t.ReturnAt), t.Guard,
				cut(p.caravanGoods(v, t.Cargo), 200)))
		}
	}
	switch {
	case !v.Enabled:
		now = append(now, p.s("⏸️ 商隊貿易目前暫停出發，已經出發的商隊仍然可以領取。"))
	case free > 0:
		now = append(now, p.s("💤 有空著的商隊，選一條路線開始裝貨"))
	}
	e.Description = runes(sections(intro,
		Section{Title: p.f("🗺️ 路線（🔥 本週需求，載這些價值 ×%g）", float64(c.DemandPct)/100), Lines: routes},
		wagon,
		Section{Title: p.s("📌 目前"), Lines: now}), 4000)
	e.Footer = p.f("💳 金幣 %s", money(v.Gold))

	// 第 0 列：領取
	for _, t := range v.Trips {
		if !t.Ready {
			continue
		}
		id := t.ID
		p.button(p.f("領取：%s", p.s(caravan.Routes[t.Route].Name)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, func(ctx context.Context) (string, error) {
				r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "claim_caravan", func(ctx context.Context) (services.CaravanOutcome, error) {
					return p.svc().ClaimCaravan(ctx, p.playerID, id)
				})
				if err != nil {
					return "", err
				}
				p.caravanShown = &caravanScene{r.Route, farmimage.CaravanSafe}
				if r.Robbed {
					p.caravanShown.state = farmimage.CaravanRobbed
				}
				return r.Message, nil
			}, actOpts{noProgress: true, plain: true})
			return nil
		}, btn{emoji: "📦", row: 0, style: ui.Success})
	}
	// 重複上次（2026-12-25）：帶入上一次的路線、貨物與護衛，到裝貨頁確認後出發（庫存不夠的會自動減少）
	if last := v.Last; last != nil && v.Enabled && free > 0 && v.Level >= c.UnlockLevel(last.Route) {
		p.button(p.f("重複上次：%s", p.s(caravan.Routes[last.Route].Name)), func(ctx context.Context, it ui.Interaction) error {
			p.caravanRoute, p.caravanGuard, p.caravanShown = last.Route, last.Guard, nil
			p.caravanCargo = slices.Clone(last.Cargo)
			p.goTo(ctx, it, "caravan_load", "")
			return nil
		}, btn{emoji: "🔁", row: 0, style: ui.Primary})
	}
	// 第 1 列：選路線裝貨
	if v.Enabled && free > 0 {
		p.selectMenu(p.s("🐫 選擇路線，開始裝貨…"), opts, func(ctx context.Context, it ui.Interaction, code string) error {
			if p.caravanRoute != code {
				p.caravanGuard = 0
			}
			p.caravanRoute, p.caravanShown = code, nil
			p.goTo(ctx, it, "caravan_load", "")
			return nil
		}, 1, "")
	}
	// 第 2 列：永久升級（按兩次確認）
	purchase := func(key, label, emoji string, price int, run func(ctx context.Context) (services.ActionResult, error)) {
		confirming := p.confirm == key
		if confirming {
			label = p.f("確認花 %s 金", money(price))
		}
		style := ui.Secondary
		if confirming {
			style = ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if !confirming {
				p.confirm = key
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call(key, run), actOpts{noProgress: true})
			return nil
		}, btn{emoji: emoji, row: 2, disabled: v.Gold < price, style: style})
	}
	if price, ok := c.WagonUpgrade(v.Wagon); ok && v.Enabled {
		target := v.Wagon + 1
		purchase("caravan_wagon", p.f("馬車 Lv.%d（%s 金，載 %d 件）", target, money(price), c.Capacity(target)), "🛒", price,
			func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeWagon(ctx, p.playerID, target)
			})
	}
	if v.Slots < caravan.MaxSlots && v.Enabled {
		purchase("caravan_slot", p.f("購買第 %d 支商隊（%s 金）", caravan.MaxSlots, money(c.SlotPrice)), "🐫", c.SlotPrice,
			func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyCaravanSlot(ctx, p.playerID)
			})
	}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 3})
	p.navBack(3)

	switch { // 剛領取的結果 → 路上的商隊 → 沒有圖
	case p.caravanShown != nil:
		d.image = p.caravanImage(p.caravanShown.route, p.caravanShown.state)
	case len(v.Trips) > 0:
		d.image = p.caravanImage(v.Trips[0].Route, farmimage.CaravanTravel)
	}
	p.attachImage(e, d.image)
	return e, nil
}

func (p *Panel) loadCaravanLoad(ctx context.Context) (any, error) {
	if !slices.Contains(caravan.RouteOrder, p.caravanRoute) {
		return nil, gameerr.Validationf("請先選擇商隊的路線。")
	}
	return p.loadCaravan(ctx)
}

// trimCargo 依目前的庫存與載貨量修正已選的貨物（別的操作可能已經賣掉或用掉）。
func trimCargo(v services.CaravanView, cargo []services.CaravanCargo) []services.CaravanCargo {
	left := v.Capacity
	var out []services.CaravanCargo
	for _, x := range cargo {
		i := slices.IndexFunc(v.Goods, func(g services.CaravanGood) bool { return g.Code == x.Code })
		if i < 0 {
			continue
		}
		if n := min(x.Qty, v.Goods[i].Have, left); n > 0 {
			out = append(out, services.CaravanCargo{Code: x.Code, Qty: n})
			left -= n
		}
	}
	return out
}

func (p *Panel) buildCaravanLoad(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(caravanData)
	v, c, route := d.v, caravan.Current(), p.caravanRoute
	p.caravanCargo = trimCargo(v, p.caravanCargo)
	p.caravanGuard = min(max(p.caravanGuard, 0), caravan.GuardMax)
	cargo, guard := slices.Clone(p.caravanCargo), p.caravanGuard
	rc, q := c.Routes[route], v.Quote(route, cargo, guard)

	e := &ui.Embed{Title: p.f("🐫 裝貨：%s", p.routeName(route)), Color: Gold}
	lines := []string{
		p.s(caravan.Routes[route].Desc),
		p.f("🔥 本週需求（價值 ×%g）：**%s**", float64(c.DemandPct)/100, p.demandText(v, route)),
		p.f("🎁 可能換到：%s", p.caravanRewards(rc)),
		p.f("🎲 每 %s 價值多抽 1 次獎", money(rc.Unit)),
		p.s("只會載走普通品質的貨物，貨物換成獎勵後不會退還。"),
	}
	var list []string
	for _, x := range cargo {
		i := slices.IndexFunc(v.Goods, func(g services.CaravanGood) bool { return g.Code == x.Code })
		hot := slices.Contains(v.Demand[route], x.Code)
		mark := "📦"
		if hot {
			mark = "🔥"
		}
		list = append(list, p.f("%s %s ×%d　價值 %s", mark, p.s(v.Goods[i].Name), x.Qty, money(int(c.ItemValue(v.Goods[i].Price, x.Qty, hot)))))
	}
	if len(list) == 0 {
		list = []string{p.s("還沒有貨物，按「一鍵裝貨」或從下方選單挑選。")}
	} else if len(list) > 12 {
		list = append(list[:12], p.f("…等 %d 種", len(cargo)))
	}
	cost := []string{
		p.f("📦 載貨 %d／%d 件　貨物價值 **%s**　預計抽獎 **%d** 次", q.Pieces, v.Capacity, money(int(q.Value)), q.Draws),
		p.f("🛤️ 路費 %s　🛡️ 護衛 %d 級 %s（盜賊機率 %d%%，被搶獎勵少 %d～%d%%）", money(int(q.Toll)), guard, money(int(q.Guard)), c.Rob[guard], c.LossMin, c.LossMax),
		p.f("🕒 路程 %s", p.dur(true, int(c.Duration(route, v.Storm).Seconds()))),
	}
	if v.Storm {
		cost = append(cost, p.f("⛈️ 今天有暴風，路程時間已經 +%d%%", c.StormPct))
	}
	ok := len(cargo) > 0
	if least := c.MinValue(route); ok && q.Value < least {
		cost, ok = append(cost, p.f("❌ 貨物價值至少要 %s 才能出發", money(int(least)))), false
	}
	if ok && int64(v.Gold) < q.Cost() {
		cost, ok = append(cost, p.f("❌ 金幣不足，還差 %s", money(int(q.Cost())-v.Gold))), false
	}
	if v.FreeSlot() == 0 {
		cost, ok = append(cost, p.s("❌ 所有商隊都還沒回來或還沒領取")), false
	}
	e.Description = runes(sections(
		Section{Lines: lines},
		Section{Title: p.s("📦 這一趟的貨物"), Lines: list},
		Section{Title: p.s("💰 費用"), Lines: cost}), 4000)
	e.Footer = p.f("💳 金幣 %s", money(v.Gold))

	// 第 0 列：貨物（本週需求在前，其餘價格高的在前，最多 25 種）
	goods := slices.Clone(v.Goods)
	slices.SortStableFunc(goods, func(a, b services.CaravanGood) int {
		ha, hb := slices.Contains(v.Demand[route], a.Code), slices.Contains(v.Demand[route], b.Code)
		switch {
		case ha == hb:
			return 0
		case ha:
			return -1
		}
		return 1
	})
	var opts []option
	for _, g := range goods {
		emoji := "📦"
		if slices.Contains(v.Demand[route], g.Code) {
			emoji = "🔥"
		}
		opts = append(opts, option{p.s(g.Name), g.Code, p.f("有 %d 個　每個 %s 金", g.Have, money(g.Price)), emoji})
	}
	p.selectMenu(p.s("📦 選擇貨物，再輸入數量（可以選很多種）…"), opts, func(ctx context.Context, it ui.Interaction, code string) error {
		i := slices.IndexFunc(goods, func(g services.CaravanGood) bool { return g.Code == code })
		if i < 0 {
			return nil
		}
		room := v.Capacity
		for _, x := range cargo {
			if x.Code != code {
				room -= x.Qty
			}
		}
		most := min(goods[i].Have, room)
		if most < 1 {
			return it.SendMessage(ctx, ui.Message{Content: ptr(p.f("馬車已經滿了（%d 件），先清空或升級馬車。", v.Capacity)), Ephemeral: true})
		}
		return it.SendModal(ctx, p.quantityModal(p.s(goods[i].Name), p.f("數量（最多 %d）", most), most, func(ctx context.Context, mit ui.Interaction, n int) {
			next := slices.DeleteFunc(slices.Clone(p.caravanCargo), func(x services.CaravanCargo) bool { return x.Code == code })
			p.caravanCargo = append(next, services.CaravanCargo{Code: code, Qty: n})
			p.refresh(ctx, mit, "", nil, p.s("重繪"), time.Time{})
		}))
	}, 0, "")
	// 第 1 列：護衛
	var guards []option
	for n := 0; n <= caravan.GuardMax; n++ {
		label := p.s("不請護衛")
		if n > 0 {
			label = p.f("%d 級護衛", n)
		}
		guards = append(guards, option{label, strconv.Itoa(n), p.f("%s 金　盜賊機率 %d%%", money(int(c.GuardFee(q.Value, n))), c.Rob[n]), "🛡️"})
	}
	p.selectMenu(p.s("🛡️ 選擇護衛…"), guards, func(ctx context.Context, it ui.Interaction, val string) error {
		p.caravanGuard, _ = strconv.Atoi(val)
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 1, strconv.Itoa(guard))
	// 第 2 列：出發
	p.button(p.f("出發（%s 金）", money(int(q.Cost()))), func(ctx context.Context, it ui.Interaction) error {
		depart := p.call("depart_caravan", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().DepartCaravan(ctx, p.playerID, route, cargo, guard, q.Cost())
		})
		p.act(ctx, it, func(ctx context.Context) (string, error) {
			msg, err := depart(ctx)
			if err == nil {
				p.caravanCargo = nil
			}
			return msg, err
		}, actOpts{noProgress: true, page: "caravan"})
		return nil
	}, btn{emoji: "🐫", row: 2, disabled: !ok || !v.Enabled, style: ui.Success})
	p.button(p.s("一鍵裝貨"), func(ctx context.Context, it ui.Interaction) error {
		p.caravanCargo = v.AutoLoad(route)
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: "📦", row: 2, disabled: len(v.Goods) == 0, style: ui.Primary})
	p.button(p.s("清空貨物"), func(ctx context.Context, it ui.Interaction) error {
		p.caravanCargo = nil
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: "🧹", row: 2, disabled: len(cargo) == 0})
	p.nav(p.s("回商隊"), "caravan", btn{emoji: "🐫", row: 3})
	p.navBack(3)
	p.attachImage(e, p.caravanImage(route, farmimage.CaravanPlace))
	return e, nil
}
