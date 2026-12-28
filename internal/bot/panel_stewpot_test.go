package bot

// 大鍋菜頁（2026-12-22）：從小鎮進入、開鍋、放食材、煮好、盛一碗、加湯、分享；繁中與英文都能顯示。

import (
	"context"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/game/stewpot"
	"farmgm/internal/services"
)

func TestStewPanel(t *testing.T) {
	e := setup(t)
	a := e.makePlayer(alice, guildA, "阿明")
	a.goPage("stew")
	contains(t, a.Text, "大鍋菜", "農場 Lv.2 以上才能參加")
	e.exec("UPDATE farms SET level = 5, warehouse_capacity = 5000")
	a.goPage("town")
	a.click("大鍋菜")
	contains(t, a.Text+a.Footer, "今天還沒有人開鍋", "0/200", "再放 **150** 金", "先選要煮的菜")
	if !a.button("主菜").Disabled {
		t.Fatal("選菜色前不能放食材")
	}
	a.choose("你是掌廚", stewpot.Seafood)
	a.click("主菜")
	contains(t, a.Footer, "你身上沒有可以放的食材")
	pid := a.panel.playerID
	e.setInventory(pid, "watermelon", 200)
	e.setInventory(pid, "egg", 60)
	e.setInventory(pid, "flour", 60)
	a.click("主菜")
	a.choose("選要放的食材", "watermelon")
	contains(t, a.Text, "這一格你還能放 **200** 金", "選擇要放的數量")
	a.click("放滿")
	contains(t, a.Text, "你是這一鍋的掌廚", "200/200 ✅", "煮好後可以盛一碗", "海鮮鍋")
	for _, x := range [][2]string{{"山珍牧場", "egg"}, {"主食", "flour"}} {
		a.click(x[0])
		a.choose("選要放的食材", x[1])
		a.click("放滿")
	}
	a.click("找人幫忙")
	contains(t, a.Text, "已分享到這個頻道")
	e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at)
		SELECT f.id, 'loach', 'common', 100, 200, now() FROM farms f, generate_series(1, 3)`)
	a.click("海味")
	a.choose("選要放的食材", "loach")
	a.click("放滿")
	contains(t, a.Text, "煮好了！", "下一鍋", "你有一碗，還沒盛")
	a.goPage("main")
	contains(t, a.Text, "大鍋菜煮好了")
	a.goPage("stew")
	// 身上有別的大鍋菜增益時，先提醒再吃
	e.exec(`INSERT INTO farm_effects (farm_id, effect_code, multiplier, started_at, expires_at) SELECT id, 'pot_garden', 1, $1, $2 FROM farms`,
		e.clock.Now(), e.clock.Now().Add(time.Hour))
	a.goPage("stew")
	a.click("盛一碗")
	contains(t, a.Text, "會被取代")
	a.click("確認吃掉")
	contains(t, a.Text, "上鉤等待 -15%", "你已經吃過這一鍋了")
	a.goPage("main")
	contains(t, a.Footer, "海鮮鍋：釣魚上鉤等待 -15%")

	// 沒出力的人加湯
	b := e.makePlayer(bob, guildA, "小美")
	e.exec("UPDATE farms SET level = 5 WHERE player_id = $1", b.panel.playerID)
	b.goPage("stew")
	contains(t, b.Text, "補放 150 金的食材")
	e.setInventory(b.panel.playerID, "shiitake", 5)
	b.click("加湯")
	b.choose("選加湯的食材", "shiitake")
	contains(t, b.Text, "現在可以盛一碗了", "你有一碗，還沒盛")
}

func TestStewPageTranslated(t *testing.T) {
	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	for _, lang := range []string{i18n.Default, "en"} {
		name := func(zh string) string { return zh }
		var slots []services.StewSlotView
		for i, s := range stewpot.Slots {
			slots = append(slots, services.StewSlotView{Slot: s, Amount: 100 * i, Target: 400, Room: 400 - 100*i, SpecialName: name("小麥"), SpecialEmoji: "wheat",
				Foods: []services.StewFood{{Code: "wheat", Name: name("小麥"), Have: 5, Pct: 150, Prices: []int{250, 250, 250, 250, 250}}}})
		}
		forest := stewpot.Dishes[1]
		done := &services.StewDone{ID: 1, Dish: stewpot.Dishes[0], Chef: "A", Until: now, Mine: 300, Bowl: true, BiteCap: 80}
		for range 9 {
			done.Cooks = append(done.Cooks, services.StewCook{Name: "A", Value: 300})
		}
		soup := *done
		soup.Bowl, soup.SoupNeed, soup.SoupFoods = false, 200, slots[0].Foods
		later := *done
		later.EatenDay = true
		eaten := *done
		eaten.EatenAt = &now
		base := services.StewView{Now: now, Enabled: true, HasGroup: true, GroupName: "S", Level: 5, MinLevel: 2, BowlNeed: 300, SlotLimit: 1, PlayerName: "A"}
		open := base
		open.Cooking, open.Slots, open.Done, open.Buff, open.BuffUntil = true, slots, done, &forest, now
		pot := open
		pot.PotID, pot.Dish, pot.Chef, pot.CookCount, pot.Done = 2, stewpot.Dishes[2], "A", 3, &soup
		relaxed := pot
		relaxed.Relaxed, relaxed.Mine, relaxed.Done = true, 300, &later
		closed := base
		closed.NextPotAt, closed.Done = now, &eaten
		locked := base
		locked.Locked = true
		for i, v := range []services.StewView{{}, {Enabled: true}, locked, open, pot, relaxed, closed} {
			for _, state := range [][3]string{{}, {stewpot.Forest, stewpot.Veg}, {stewpot.Forest, stewpot.Veg, "wheat"}, {stewpot.Forest, stewSoup}} {
				p := offlinePanel(lang)
				p.stewDish, p.stewSlot = state[0], state[1]
				if state[2] != "" {
					p.picker = &Picker{Key: "stew:" + state[1] + ":" + state[2], Label: p.s("放食材"), Verb: p.s("放")}
				}
				if i%2 == 1 {
					p.confirm = "stew_eat"
				}
				e, err := p.buildStew(context.Background(), v)
				if err != nil {
					t.Fatal(err)
				}
				checkEnglish(t, lang, "大鍋菜", pageText(t, p, e))
			}
			if v.HasGroup {
				p := offlinePanel(lang)
				checkEnglish(t, lang, "大鍋菜分享", pageText(t, p, p.stewCard(v)))
			}
		}
	}
}
