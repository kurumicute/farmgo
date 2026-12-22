// Package staticgz 送出嵌入的靜態檔（監控網站與介紹網站共用），瀏覽器支援時用 gzip（2026-12-22）。
//
// 原本前端檔案都不壓縮：監控網站第一次開要下載約 1.5 MB（app.js 400 KB、ECharts 1 MB），壓縮後約 1/3。
// 只給公開的前端檔案使用；帶登入資料的 API 回應不壓縮（避免從壓縮後的長度猜出內容）。
package staticgz

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
	"time"
)

// minSize 小於這個大小的檔案不壓縮（省不了多少）。
const minSize = 1024

var (
	mu    sync.Mutex
	cache = map[string][]byte{} // ETag → 壓縮結果；nil 代表壓縮後沒有比較小
)

// Serve 送出 data。etag 是內容的雜湊（含雙引號），內容相同時必須相同；壓縮版的 ETag 另外加上 -gz。
// 嵌入檔的內容固定，每個檔案只壓縮一次。
func Serve(w http.ResponseWriter, r *http.Request, name, etag string, data []byte) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	if len(data) >= minSize && r.Header.Get("Range") == "" && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		if z := compressed(etag, data); z != nil {
			h.Set("Content-Encoding", "gzip")
			data, etag = z, strings.TrimSuffix(etag, `"`)+`-gz"`
		}
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// acceptsGzip Accept-Encoding 有列出 gzip，而且沒有用 q=0 拒絕。
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, q, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q = strings.ReplaceAll(q, " ", "")
		return q != "q=0" && !(strings.HasPrefix(q, "q=0.") && strings.Trim(q[4:], "0") == "")
	}
	return false
}

func compressed(etag string, data []byte) []byte {
	mu.Lock()
	defer mu.Unlock()
	if z, ok := cache[etag]; ok {
		return z
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression) // 等級是常數，不會失敗
	_, _ = zw.Write(data)
	_ = zw.Close()
	var z []byte
	if buf.Len() < len(data) {
		z = buf.Bytes()
	}
	cache[etag] = z
	return z
}
