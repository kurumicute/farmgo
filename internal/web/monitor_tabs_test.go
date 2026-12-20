package web

// 監控網站的分頁（2026-12-20）：左側選單的每個 data-tab 都要有對應的面板，也要登記在 app.js 的 TAB_META，
// 否則 showTab 認不得、點了會跳回儀表板（玩家市集曾經漏加）。不需要資料庫。

import (
	"regexp"
	"testing"
)

func TestMonitorTabsRegistered(t *testing.T) {
	html, err := staticFS.ReadFile("static/monitor/index.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := staticFS.ReadFile("static/monitor/app.js")
	if err != nil {
		t.Fatal(err)
	}
	meta := regexp.MustCompile(`(?s)const TAB_META = \{(.*?)\n  \};`).FindSubmatch(js)
	if meta == nil {
		t.Fatal("app.js 找不到 TAB_META")
	}
	tabs := regexp.MustCompile(`<button type="button" data-tab="([a-z_]+)"`).FindAllSubmatch(html, -1)
	if len(tabs) < 10 {
		t.Fatal("index.html 的分頁太少", len(tabs))
	}
	for _, m := range tabs {
		name := string(m[1])
		if !regexp.MustCompile(`(?m)^\s+` + name + `: \[`).Match(meta[1]) {
			t.Errorf("分頁 %s 沒有登記在 app.js 的 TAB_META（點了會跳回儀表板）", name)
		}
		if !regexp.MustCompile(`data-tab-panel="` + name + `"`).Match(html) {
			t.Errorf("分頁 %s 沒有對應的 data-tab-panel", name)
		}
	}
}
