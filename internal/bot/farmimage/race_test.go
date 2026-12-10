package farmimage

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	racing "farmgm/internal/game/race"
)

// 頒獎圖（設定 FARMGM_STYLE_PREVIEW=資料夾 時輸出 JPEG，平常只檢查能產生）：長名字縮字級或截斷、emoji 略過、不到 3 名也能畫。
func TestRacePodium(t *testing.T) {
	cases := map[string][]racing.PodiumSpot{
		"podium_basic": {{Kind: racing.KindPig, Owner: "阿明的快樂農場"}, {Kind: racing.KindPony, Owner: "小美"}, {Kind: racing.KindDuck, Owner: "Sunny Farm 🌻"}},
		"podium_long": {{Kind: racing.KindDuck, Owner: "這是一個非常非常非常非常長的農場名稱測試看看會不會超出木牌"},
			{Kind: racing.KindPig, Owner: "@everyone **粗體** <script>"}, {Kind: "unknown", Owner: "🐷🐷🐷"}},
		"podium_two": {{Kind: racing.KindPony, Owner: "冠軍"}, {Kind: racing.KindPig, Owner: ""}},
		"podium_max": {{Kind: racing.KindPony, Owner: "四十個字的農場名稱四十個字的農場名稱四十個字的農場名稱四十個字的農場名稱"},
			{Kind: racing.KindPig, Owner: "Happy Little Farm of Sunshine Valley"}, {Kind: racing.KindDuck, Owner: "十二個字的農場名稱測試一"}},
	}
	dir := os.Getenv("FARMGM_STYLE_PREVIEW")
	for name, spots := range cases {
		data, err := RacePodium(spots)
		if err != nil {
			t.Fatal(name, err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 1672 || cfg.Height != 941 {
			t.Fatal(name, cfg, err)
		}
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, name+".jpg"), data, 0o644)
		}
	}
	_, f, err := loadPodium()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(printable(f, " 🌻 小美\u200b🐷 ")); got != "小美" {
		t.Fatalf("emoji 與看不見的字元略過：%q", got)
	}
}
