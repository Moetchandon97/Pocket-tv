package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPocketTVRuntimePaths(t *testing.T) {
	t.Setenv("POCKETTV_RUN_DIR", "")
	paths := newAppPaths("/mnt/SDCARD/App/PocketTV")
	if paths.runDir != "/tmp/pockettv" {
		t.Fatalf("unexpected runtime directory %q", paths.runDir)
	}
	wantLog := filepath.Join("/mnt/SDCARD/App/PocketTV", "data", "pockettv.log")
	if paths.log != wantLog {
		t.Fatalf("unexpected log path %q; want %q", paths.log, wantLog)
	}
}

func fixturePaths(t *testing.T) appPaths {
	t.Helper()
	root := t.TempDir()
	paths := newAppPaths(root)
	paths.runDir = filepath.Join(root, "run")
	paths.request = filepath.Join(paths.runDir, "play.req")
	paths.candidates = filepath.Join(paths.runDir, "play.candidates.tsv")
	paths.quit = filepath.Join(paths.runDir, "quit")
	paths.notice = filepath.Join(paths.runDir, "notice")
	paths.action = filepath.Join(paths.runDir, "ui.action")
	if err := paths.ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.streams), 0755); err != nil {
		t.Fatal(err)
	}
	streams := strings.Join([]string{
		"http://trt-720.test/live\tTRT 1 (720p)\tNews\t\t\tTRT1.tr\t",
		"http://trt-selected.test/live\tTRT 1 (480p)\tNews\t\t\tTRT1.tr\t",
		"http://trt-360.test/live\tTRT 1 (360p)\tNews\t\t\tTRT1.tr\t",
		"http://haber.test/live\tTRT Haber (720p)\tNews\t\t\tTRTHaber.tr\t",
		"http://rttr.test/live\tRTRTV (720p)\tGeneral\t\t\tRTRTV.ru\t",
		"http://dunya.test/live\tDünya TV (480p)\tNews\t\t\tDunya.tr\t",
	}, "\n") + "\n"
	logical := strings.Join([]string{
		"2\tTRT 1\tTRT1.tr",
		"4\tTRT Haber\tTRTHaber.tr",
		"5\tRTRTV\tRTRTV.ru",
		"6\tDünya TV\tDunya.tr",
	}, "\n") + "\n"
	if err := os.WriteFile(paths.streams, []byte(streams), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.logical, []byte(logical), 0644); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestCatalogSearchMatchesVisibleNames(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	results := cat.search("trt", 200)
	if len(results) != 3 {
		t.Fatalf("expected 3 TRT name matches, got %d", len(results))
	}
	if results[0].name != "TRT 1" || results[2].name != "RTRTV" {
		t.Fatalf("unexpected search results: %#v", results)
	}
	results = cat.search("dunya", 200)
	if len(results) != 1 || results[0].name != "Dünya TV" {
		t.Fatalf("Turkish search normalization failed: %#v", results)
	}
}

func TestCandidatesKeepSelectedThenLowestAlternatives(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	candidates := cat.buildCandidates(&cat.channels[0])
	if len(candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(candidates))
	}
	got := []string{candidates[0].url, candidates[1].url, candidates[2].url}
	want := []string{"http://trt-selected.test/live", "http://trt-360.test/live", "http://trt-720.test/live"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidate %d: want %s, got %s", i, want[i], got[i])
		}
	}
}

func TestPlaybackProtocolAndFavorites(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePlayback(paths, cat, &cat.channels[0], "search", "TRT"); err != nil {
		t.Fatal(err)
	}
	request, err := os.ReadFile(paths.request)
	if err != nil {
		t.Fatal(err)
	}
	if string(request) != "TRT 1\n" {
		t.Fatalf("unexpected request %q", request)
	}
	rows := readLines(paths.candidates)
	if len(rows) != 3 {
		t.Fatalf("expected 3 candidate rows, got %d", len(rows))
	}
	resume, err := os.ReadFile(paths.resume)
	if err != nil {
		t.Fatal(err)
	}
	if string(resume) != "mode=search\nvalue=TRT\n" {
		t.Fatalf("unexpected resume context %q", resume)
	}

	favorites := []favorite{{id: "TRT1.tr", name: "TRT 1", url: "http://trt-selected.test/live"}}
	if err := saveFavorites(paths.favorites, favorites); err != nil {
		t.Fatal(err)
	}
	loaded := loadFavorites(paths.favorites)
	if favoriteIndexForChannel(loaded, &cat.channels[0], cat.streamForChannel(&cat.channels[0])) != 0 {
		t.Fatal("favorite identity did not resolve by channel id")
	}
}

func TestCustomCatalogUsesURLFavoriteIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.tsv")
	rows := "https://one.example/480.m3u8\tSame TV (480p)\t\t\t\tSame.id\t\n" +
		"https://one.example/1080.m3u8\tSame TV (1080p)\t\t\t\tSame.id\t\n"
	if err := os.WriteFile(path, []byte(rows), 0644); err != nil {
		t.Fatal(err)
	}
	cat, err := loadCustomCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.channels) != 1 || cat.channels[0].id != "" {
		t.Fatalf("custom logical channel must use URL identity: %#v", cat.channels)
	}
	stream := cat.streamForChannel(&cat.channels[0])
	if stream == nil || stream.url != "https://one.example/480.m3u8" {
		t.Fatalf("lowest custom stream was not selected: %#v", stream)
	}
}
