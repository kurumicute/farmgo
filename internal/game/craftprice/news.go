package craftprice

// 市場消息（2026-12-05 使用者要求，Go 版新增）：每一期抽一則消息（天氣、豐收、流行…，不用真實節日），
// 消息提到的加工品這一期真的偏漲或偏跌，售價表的說明不再只是「隨機抽價」。
//   - 偏漲（Up）：在 總成本～上限 之間抽（一定不虧）；偏跌（Down）：在 下限～總成本 之間抽。
//   - 沒提到的加工品照舊在整個範圍內抽。範圍（-DownPct%～+UpPct%）不變。
//   - 消息也是以期數雜湊決定，所有程序算出的都一樣，不需要存資料庫。

import (
	"hash/fnv"
	"strconv"
)

// News 一則市場消息：標題與內文（中文，介面以 i18n 翻譯）、偏漲與偏跌的加工品代碼。
type News struct {
	Title, Body string
	Up, Down    []string
}

var (
	jams      = []string{"strawberry_jam", "tomato_jam", "grape_jam", "pumpkin_jam", "watermelon_jam", "mixed_jam"}
	breads    = []string{"flour", "bread", "shiitake_bread", "truffle_bread"}
	desserts  = []string{"cake", "strawberry_cake", "honey_cake", "glowcap_pie"}
	dairies   = []string{"cheese", "butter", "honey_milk"}
	mushDish  = []string{"shiitake_bread", "mushroom_soup", "enoki_pancake", "lingzhi_cake", "truffle_bread", "glowcap_pie"}
	allCrafts = func() []string {
		out := make([]string, 0, len(byOutput))
		for code := range byOutput {
			out = append(out, code)
		}
		return out
	}()
)

// NewsList 所有市場消息，每期依雜湊平均抽一則。順序會影響每期抽到哪一則，新增時加在最後。
var NewsList = []News{
	{"😌 市場風平浪靜", "最近沒什麼大新聞，加工品照平常的行情浮動。", nil, nil},
	{"💒 小鎮婚禮季", "好幾對新人同時辦喜宴，喜餅和甜點訂單爆量，蛋糕、草莓蛋糕、蜂蜜蛋糕和草莓果醬都漲價了！", []string{"cake", "strawberry_cake", "honey_cake", "strawberry_jam"}, nil},
	{"🧘 養生風潮", "鎮上流行起健康養生，靈芝養生糕、蜂蜜牛奶和蜂蜜蛋糕賣得特別好。", []string{"cake", "strawberry_cake", "honey_cake", "honey_milk", "lingzhi_cake"}, nil},
	{"🏷️ 商店週年慶大特價", "商人到處殺價，這幾天所有加工品都偏便宜，不急的話可以先囤著。", nil, allCrafts},
	{"🌀 颱風來襲", "颱風打壞了果園，水果運不進城，各種果醬和濃湯跟著漲價。", append(append([]string{}, jams...), "mushroom_soup"), nil},
	{"🌾 小麥大豐收", "到處都是麵粉，麵粉和麵包供過於求，價格下跌。", nil, breads},
	{"🍓 水果盛產", "今年水果長得特別好，果醬多到賣不完，價格下跌。", nil, jams},
	{"🍞 排隊名店爆紅", "城裡的麵包店上了新聞，麵包、蛋糕和派一出爐就被搶光，價格上漲。", append(append([]string{}, breads...), desserts...), nil},
	{"🎪 夜間嘉年華", "嘉年華在夜裡開張，會發光的發光菇派和金黃的南瓜果醬成了攤位人氣王，價格上漲。", []string{"pumpkin_jam", "glowcap_pie"}, nil},
	{"🏕️ 露營熱潮", "大家都跑去露營烤肉，番茄醬、美乃滋和奶油被搶購一空。", []string{"tomato_jam", "mayonnaise", "butter"}, nil},
	{"🐶 寵物博覽會", "寵物主人大量採購，寵物零食和幸運香包熱賣。", []string{"pet_treat", "lucky_sachet"}, nil},
	{"🐄 乳牛豐產", "牧場的牛奶多到喝不完，起司、奶油和蜂蜜牛奶價格下跌。", nil, dairies},
	{"🥶 寒流來襲", "天氣冷颼颼，熱呼呼的濃湯、煎餅和蜂蜜牛奶特別好賣。", []string{"mushroom_soup", "enoki_pancake", "honey_milk"}, nil},
	{"🍄 美食節目介紹菇料理", "電視介紹了菇類料理，香菇麵包、濃湯、松露麵包等菇料理全面漲價。", mushDish, nil},
	{"🎉 觀光旺季", "大批遊客湧進小鎮，伴手禮需求大增，果醬、起司和蛋糕都賣得不錯。", []string{"strawberry_jam", "grape_jam", "mixed_jam", "cheese", "cake", "honey_cake"}, nil},
}

// NewsOf 第 period 期的市場消息。
func NewsOf(period int64) News {
	h := fnv.New64a()
	_, _ = h.Write([]byte("craftnews:" + strconv.FormatInt(period, 10)))
	return NewsList[h.Sum64()%uint64(len(NewsList))]
}

// bias 這則消息對 code 的影響：1 偏漲、-1 偏跌、0 不影響。
func (n News) bias(code string) int {
	for _, c := range n.Up {
		if c == code {
			return 1
		}
	}
	for _, c := range n.Down {
		if c == code {
			return -1
		}
	}
	return 0
}
