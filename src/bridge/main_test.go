package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestChooseVariantPrefersAVCAtOrBelow480(t *testing.T) {
	variants := []variant{
		{Height: 360, Bandwidth: 500_000, Codecs: "avc1.4d401e"},
		{Height: 480, Bandwidth: 900_000, Codecs: "avc1.4d401f"},
		{Height: 720, Bandwidth: 700_000, Codecs: "hvc1.1.6.L93"},
	}
	got, ok := chooseVariant(variants, "auto")
	if !ok || got.Height != 480 || isHEVC(got) {
		t.Fatalf("auto chose %#v, ok=%v", got, ok)
	}
}

func TestRewriteManifestKeepsOnlySelectedVariant(t *testing.T) {
	body := []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=400000,RESOLUTION=640x360,CODECS=\"avc1\"\nlow/index.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=1800000,RESOLUTION=1280x720,CODECS=\"avc1\"\nhigh/index.m3u8\n")
	base, _ := url.Parse("https://example.test/live/master.m3u8")
	got := string(rewriteManifest(body, base, target{Profile: "auto"}, "39099"))
	if !strings.Contains(got, "640x360") || strings.Contains(got, "1280x720") {
		t.Fatalf("unexpected selected manifest:\n%s", got)
	}
	if !strings.Contains(got, encodeTarget(target{URL: "https://example.test/live/low/index.m3u8", Profile: "auto"})) {
		t.Fatalf("relative variant URL was not rewritten:\n%s", got)
	}
}

func TestProxyRejectsOversizedManifest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, "#EXTM3U\n"+strings.Repeat("x", maxManifestSize))
	}))
	defer upstream.Close()

	req := httptest.NewRequest(http.MethodGet, "/p/"+encodeTarget(target{URL: upstream.URL}), nil)
	rec := httptest.NewRecorder()
	proxyHandler(upstream.Client(), "39099").ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "manifest too large") {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestProxyStreamsBodyAndHeaders(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=2-" {
			t.Errorf("range header not forwarded: %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("ETag", "test-tag")
		_, _ = io.WriteString(w, "stream-data")
	}))
	defer upstream.Close()

	req := httptest.NewRequest(http.MethodGet, "/p/"+encodeTarget(target{URL: upstream.URL}), nil)
	req.Header.Set("Range", "bytes=2-")
	rec := httptest.NewRecorder()
	proxyHandler(upstream.Client(), "39099").ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "stream-data" || rec.Header().Get("ETag") != "test-tag" {
		t.Fatalf("status=%d etag=%q body=%q", rec.Code, rec.Header().Get("ETag"), rec.Body.String())
	}
}
