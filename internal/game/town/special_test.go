package town

import (
	"encoding/json"
	"testing"
	"time"

	"farmgm/internal/clock"
	"farmgm/internal/game/cosmetics"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/featurecfg"
)

func TestSpecials(t *testing.T) {
	for _, sp := range Specials {
		if _, p, w, ok := SpecialOf(sp.Code); !ok || p <= 0 || w <= 0 {
			t.Fatal(sp, p, w)
		}
		if _, known := exploration.Materials[sp.Code]; sp.Kind == KindItem && (!known || sp.Name == "") {
			t.Fatal("沒有這種道具", sp)
		}
	}
	for _, sp := range Souvenirs {
		if _, p, w, ok := SpecialOf(sp.Code); !ok || p <= 0 || w != 0 {
			t.Fatal(sp, p, w)
		}
		if b, known := cosmetics.FindBadge(sp.Code); sp.Kind == KindBadge && (!known || b.Name != sp.Name || b.Emoji != sp.Emoji || b.DefaultPrice != 0) {
			t.Fatal("名牌資料不一致", sp, b)
		}
	}
	// 設定：數量不對要擋下；舊快照沒有這些欄位時用預設值
	t.Cleanup(featurecfg.Reset)
	v := defaults()
	v["special_points"] = []any{1, 2}
	if _, err := ValidateConfig(v); err == nil {
		t.Fatal("點數要每種都有")
	}
	for _, k := range []string{"special_points", "special_weekly", "souvenir_points"} {
		delete(v, k)
	}
	if c, err := parse(v); err != nil || c.SpecialPoints[4] != 15 || c.SpecialWeekly[4] != 2 || c.SouvenirPoints[2] != 300 {
		t.Fatal(c, err)
	}
}

func TestShopStateWeek(t *testing.T) {
	sun := time.Date(2026, 12, 27, 23, 59, 0, 0, clock.TaipeiTZ)
	st := ParseShop(nil, sun)
	st.Used["x"] = 2
	data, err := json.Marshal(st.Encode()) // 和資料庫一樣經過 JSON：數字會變成 float64
	raw := map[string]any{}
	if err != nil || json.Unmarshal(data, &raw) != nil {
		t.Fatal(err)
	}
	if got := ParseShop(raw, sun); got.Left("x", 3) != 1 || got.CheckWeekly(Special{Code: "x"}, 3, 1) != nil || got.CheckWeekly(Special{Code: "x"}, 3, 2) == nil {
		t.Fatal(got)
	}
	if got := ParseShop(raw, sun.Add(time.Minute)); got.Left("x", 3) != 3 { // 週一 00:00 重置
		t.Fatal(got)
	}
}
