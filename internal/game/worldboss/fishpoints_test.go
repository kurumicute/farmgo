package worldboss

import "testing"

// 2026-12-21 釣魚深化：捐魚積分依釣點打折（小溪 1、海岸 3、外海 12、深海 24），再多除 1.3。
func TestFishPoints(t *testing.T) {
	for _, c := range []struct{ base, spot, want int }{
		{130, 0, 10},    // 小溪：130 ÷ 13
		{131, 0, 11},    // 無條件進位
		{390, 1, 10},    // 海岸：390 ÷ 39
		{15600, 2, 100}, // 外海：15,600 ÷ 156
		{31200, 3, 100}, // 深海：31,200 ÷ 312
		{1, 3, 1},       // 至少 1 分
		{130, 9, 10},    // 不認得的釣點當小溪
	} {
		if got := FishPoints(c.base, 10, c.spot); got != c.want {
			t.Errorf("FishPoints(%d, 10, %d) = %d，要 %d", c.base, c.spot, got, c.want)
		}
	}
}
