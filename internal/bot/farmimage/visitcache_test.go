package farmimage

import (
	"bytes"
	"testing"
	"time"

	"farmgm/internal/services"
)

// 參觀圖片快取：同一個畫面階段（成長百分比不同）共用一張；換階段、加擺設就重畫。
func TestFarmPNGForVisitCache(t *testing.T) {
	ResetCache()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	wheat := "wheat"
	status := func(elapsed time.Duration, decor []string) services.FarmStatus {
		watered, ready := now.Add(-elapsed), now.Add(-elapsed).Add(100*time.Minute)
		return services.FarmStatus{Now: now, Decor: decor, Plots: []services.PlotInfo{
			{PlotNumber: 1, State: "growing", CropCode: &wheat, WateredAt: &watered, ReadyAt: &ready},
			{PlotNumber: 2, State: "empty"},
		}}
	}
	key := func(st services.FarmStatus) string {
		k, err := visitKey(st)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if key(status(time.Minute, nil)) != key(status(2*time.Minute, nil)) {
		t.Fatal("同一個階段應該共用快取")
	}
	if key(status(time.Minute, nil)) == key(status(95*time.Minute, nil)) {
		t.Fatal("換階段要重畫")
	}
	if key(status(time.Minute, nil)) == key(status(time.Minute, []string{"", "lamp"})) {
		t.Fatal("擺設不同要重畫")
	}
	a, err := FarmPNGForVisit(status(time.Minute, nil))
	if err != nil {
		t.Fatal(err)
	}
	b, err := FarmPNGForVisit(status(2*time.Minute, nil))
	if err != nil || !bytes.Equal(a, b) || len(visitCache) != 1 {
		t.Fatal("第二次直接用快取", err, len(visitCache))
	}
	plain, err := FarmPNGFromStatus(status(time.Minute, nil))
	if err != nil || !bytes.Equal(a, plain) {
		t.Fatal("內容要和沒有快取時相同", err)
	}
}

// 建築畫面快取：內容和沒有快取時相同；動物狀態、機器狀態改變時重畫，只有編號順序不同時共用。
func TestYardPNGCached(t *testing.T) {
	ResetCache()
	ws := services.WorkshopStatus{Counts: map[string]int{"barn": 1, "mill": 1}, Busy: map[string]*services.OrderView{}}
	animals := []services.AnimalView{{AnimalNo: 1, Code: "chicken", State: "hungry"}, {AnimalNo: 2, Code: "cow", State: "ready", ProductCode: "milk"}}
	png := func(ws services.WorkshopStatus, animals []services.AnimalView) []byte {
		t.Helper()
		got, err := YardPNGCached(ws, animals)
		if err != nil {
			t.Fatal(err)
		}
		want, err := YardPNG(ws, animals)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("內容要和沒有快取時相同", err)
		}
		return got
	}
	first := png(ws, animals)
	if again := png(ws, []services.AnimalView{animals[1], animals[0]}); !bytes.Equal(first, again) || len(visitCache) != 1 {
		t.Fatal("同一個畫面只畫一次", len(visitCache))
	}
	fed := []services.AnimalView{{AnimalNo: 1, Code: "chicken", State: "producing"}, animals[1]}
	if bytes.Equal(first, png(ws, fed)) {
		t.Fatal("動物狀態改變要重畫")
	}
	ws.Busy = map[string]*services.OrderView{"mill": {State: "in_progress", OutputCode: "flour"}}
	if bytes.Equal(first, png(ws, animals)) {
		t.Fatal("機器狀態改變要重畫")
	}
}
