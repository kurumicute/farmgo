package bot

// 動物競賽頁的 NPC 選手與自動報名（2026-12-25）；中英文都要能顯示。

import (
	"context"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	racing "farmgm/internal/game/race"
	"farmgm/internal/services"
)

func TestRacePageNPCAndAutoEntry(t *testing.T) {
	soon := time.Now().Add(2 * time.Hour)
	times := racing.MeetTimes{EntryClose: soon, BetClose: soon, RaceAt: soon.Add(time.Hour), HeatGap: 5 * time.Minute}
	base := services.RaceStatus{Enabled: true, Level: 10, MinLevel: 3, Gold: 100_000,
		Racer: &services.RaceRacer{ID: 1, Kind: racing.KindPony, Name: "Star", Style: racing.StyleLeader,
			Pot: racing.Stats{Speed: 80, Stamina: 80, Burst: 80}, Condition: 90}}
	entry := base
	entry.Meet = &services.RaceMeet{ID: 7, Status: "entry", Times: times, Entrants: 1}
	auto := entry
	r := *base.Racer
	r.AutoEntries = 4
	auto.Racer = &r
	betting := base
	heat := services.RaceHeat{ID: 1, No: 1, StartAt: soon, RevealAt: soon.Add(time.Hour), Lanes: []services.RaceLane{
		{Lane: 1, Name: "Star", Owner: "Farm", Kind: racing.KindPony, Style: racing.StyleLeader, Mine: true}}}
	for i, n := range racing.NPCs {
		heat.Lanes = append(heat.Lanes, services.RaceLane{Lane: i + 2, Name: n.Name, Owner: racing.NPCOwner, Kind: n.Kind, Style: n.Style, NPC: true})
	}
	betting.Meet = &services.RaceMeet{ID: 7, Status: "betting", Times: times, Entrants: 1, MyEntry: true, Heats: []services.RaceHeat{heat}}
	for _, lang := range []string{i18n.Default, "en"} {
		for name, x := range map[string]struct {
			v    services.RaceStatus
			want []string
		}{
			"報名中":  {entry, []string{"不夠時由 NPC 選手補滿", "自動報名（接下來 10 期）"}},
			"自動報名": {auto, []string{"自動報名：接下來 4 期", "取消自動報名"}},
			"下注中":  {betting, []string{"黑旋風", "（NPC）"}},
		} {
			p := offlinePanel(lang)
			e, err := p.buildRace(context.Background(), &x.v)
			if err != nil {
				t.Fatal(name, err)
			}
			text := pageText(t, p, e)
			for _, w := range x.want {
				if lang == i18n.Default && !strings.Contains(text, w) {
					t.Errorf("%s：畫面沒有「%s」\n%s", name, w, text)
				}
			}
			if m := chinese.FindAllString(text, -1); lang == "en" && m != nil {
				t.Errorf("%s：英文畫面還有中文 %q", name, m)
			}
		}
	}
}
