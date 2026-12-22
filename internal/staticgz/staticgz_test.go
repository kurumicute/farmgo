package staticgz

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServe(t *testing.T) {
	body := []byte(strings.Repeat("農場 farm ", 500))
	get := func(headers ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/static/app.js", nil)
		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		Serve(rec, req, "app.js", `"abc"`, body)
		return rec
	}
	plain := get()
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("ETag") != `"abc"` || !bytes.Equal(plain.Body.Bytes(), body) {
		t.Fatal("不支援 gzip 的瀏覽器要拿到原檔", plain.Code, plain.Header())
	}
	z := get("Accept-Encoding", "br, gzip;q=0.8")
	if z.Header().Get("Content-Encoding") != "gzip" || z.Header().Get("ETag") != `"abc-gz"` || z.Header().Get("Vary") != "Accept-Encoding" ||
		z.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || z.Body.Len() >= len(body) {
		t.Fatal(z.Header(), z.Body.Len())
	}
	zr, err := gzip.NewReader(z.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(zr); err != nil || !bytes.Equal(got, body) {
		t.Fatal("解壓縮後要和原檔相同", err)
	}
	// 沒有更新時回 304；要一部分內容（Range）時不壓縮
	if rec := get("Accept-Encoding", "gzip", "If-None-Match", `"abc-gz"`); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatal(rec.Code)
	}
	if rec := get("Accept-Encoding", "gzip", "Range", "bytes=0-9"); rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), body[:10]) {
		t.Fatal(rec.Code)
	}
	for _, refuse := range []string{"", "br", "gzip;q=0", "gzip; q=0.00", "identity"} {
		if rec := get("Accept-Encoding", refuse); rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Accept-Encoding: %q 不該壓縮", refuse)
		}
	}
}
