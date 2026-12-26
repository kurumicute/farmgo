package bot

// 🧭 航海船商（Go 版新增，2026-12-26，規則見 services/sea.go）：出航中岸上的商店關門，只能跟船上的船商買，貴 MerchantPct%。
// 賣的東西沿用原本的頁面：魚餌、釣具在釣具商店頁（出航中換成船商的標題與價錢），船上道具在漁船頁。

import (
	"fmt"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/services"
)

// seaPrice 單價文字：在岸上是原價；船商的價錢有小數時照實顯示（普通蚯蚓 3 → 3.3），付錢時整筆進位。
func seaPrice(s services.SeaShop, price int) string {
	if !s.AtSea() {
		return money(price)
	}
	x := price * (100 + boat.Current().MerchantPct)
	text := money(x / 100)
	if x%100 != 0 {
		text += strings.TrimRight(fmt.Sprintf(".%02d", x%100), "0")
	}
	return text
}

// merchantLine 船商頁最下面、貼近按鈕的說明（在岸上時是 ""）。
func (p *Panel) merchantLine(s services.SeaShop) string {
	switch {
	case !s.AtSea():
		return ""
	case !s.Open:
		return p.f("⛵ 這艘船上沒有航海船商（漁船 Lv.%d 起才有），%s回岸後再買", boat.LevelMerchant, tsv(s.Until, "R"))
	}
	return p.f("🧭 航海船商：比岸上貴 **%d%%**，%s回岸後恢復原價", boat.Current().MerchantPct, tsv(s.Until, "R"))
}

// merchantNav 釣具商店的入口：出航中換成航海船商。
func (p *Panel) merchantNav(atSea bool, o btn) {
	label := p.s("釣具商店")
	if o.emoji = "🛒"; atSea {
		label, o.emoji = p.s("航海船商"), "🧭"
	}
	p.nav(label, "fish_shop", o)
}

// shopClosed 出航中的岸上商店（農場商店、特賣）：寫關門的說明、放航海船商的按鈕。回傳 true 時不放購買選單。
func (p *Panel) shopClosed(e *ui.Embed, until *time.Time, row int) bool {
	if until == nil {
		return false
	}
	p.picker = nil
	e.AddField(p.s("⛵ 出航中，岸上的商店不能買"), p.f("%s回岸後就能買。要補魚餌、船上道具，按「🧭 航海船商」。", tsv(*until, "R")), false)
	e.Footer = p.s("⛵ 出航中不能在岸上買東西，要補貨按「航海船商」") // 商店頁有大圖，貼近按鈕的只有 footer
	p.nav(p.s("航海船商"), "fish_shop", btn{emoji: "🧭", style: ui.Primary, row: row})
	return true
}
