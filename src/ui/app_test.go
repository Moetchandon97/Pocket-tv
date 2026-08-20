package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedIconMatchesTransparentOnionIcon(t *testing.T) {
	menuIcon, err := os.ReadFile(filepath.Join("..", "..", "res", "icon.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(menuIcon, embeddedIconPNG) {
		t.Fatal("embedded UI icon differs from res/icon.png")
	}
	if pocketTVIcon == nil || pocketTVIcon.width != 64 || pocketTVIcon.height != 64 {
		t.Fatalf("unexpected embedded icon: %#v", pocketTVIcon)
	}
	for _, index := range []int{0, 63, 63 * 64, 64*64 - 1} {
		if pocketTVIcon.pixels[index]>>24 != 0 {
			t.Fatal("app icon corners must be transparent")
		}
	}
}

func TestKeyboardUsesQWERTYLayout(t *testing.T) {
	wantUpper := []string{"QWERTYUIOP", "ASDFGHJKL", "ZXCVBNM", "0123456789:/?&=.%_-@+"}
	wantLower := []string{"qwertyuiop", "asdfghjkl", "zxcvbnm", "0123456789:/?&=.%_-@+"}
	if len(keyboardRowsUpper) != len(wantUpper) || len(keyboardRowsLower) != len(wantLower) {
		t.Fatalf("unexpected keyboard row count: upper=%d lower=%d", len(keyboardRowsUpper), len(keyboardRowsLower))
	}
	for i := range wantUpper {
		if keyboardRowsUpper[i] != wantUpper[i] || keyboardRowsLower[i] != wantLower[i] {
			t.Fatalf("keyboard row %d is not QWERTY: upper=%q lower=%q", i, keyboardRowsUpper[i], keyboardRowsLower[i])
		}
	}
}

func TestYActionMenuAddsFavorite(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(newOffscreenFramebuffer(), paths, cat)
	a.setView(viewAll)
	a.handle(inputEvent{code: keyY})
	if a.overlay != overlayActions {
		t.Fatalf("Y should open actions, got %v", a.overlay)
	}
	a.handle(inputEvent{code: keyDown})
	a.handle(inputEvent{code: keyA})
	if len(a.favorites) != 1 || a.favorites[0].id != "TRT1.tr" {
		t.Fatalf("favorite not added: %#v", a.favorites)
	}
	if len(loadFavorites(paths.favorites)) != 1 {
		t.Fatal("favorite was not persisted")
	}
}

func TestFavoriteCanBeReopenedAfterAppRestart(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	first := newApp(newOffscreenFramebuffer(), paths, cat)
	first.setView(viewAll)
	first.toggleFavorite(first.selectedItem())

	restarted := newApp(newOffscreenFramebuffer(), paths, cat)
	restarted.setView(viewFavorites)
	if len(restarted.items) != 1 {
		t.Fatalf("favorite missing after restart: %#v", restarted.items)
	}
	restarted.playSelected()
	rows := readLines(paths.candidates)
	if len(rows) == 0 || splitTSV(rows[0], 7)[0] != "http://trt-selected.test/live" {
		t.Fatalf("favorite did not queue its stream after restart: %#v", rows)
	}
}

func TestPreviewStatesRender640x480(t *testing.T) {
	for _, state := range []string{"home", "all", "favorites", "search", "settings", "keyboard", "playlist-keyboard", "playlists", "actions", "message"} {
		t.Run(state, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), state+".png")
			if err := renderPreview(state, path); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != screenWidth || img.Bounds().Dy() != screenHeight {
				t.Fatalf("unexpected preview size %v", img.Bounds())
			}
		})
	}
}

func TestPersistedFavoriteFallsBackToSavedURL(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	retired := favorite{id: "retired.example", name: "Retired Channel", url: "https://saved.example/retired.m3u8"}
	if err := saveFavorites(paths.favorites, []favorite{retired}); err != nil {
		t.Fatal(err)
	}
	a := newApp(newOffscreenFramebuffer(), paths, cat)
	a.setView(viewFavorites)
	if len(a.items) != 1 || a.items[0].catalog == nil || a.items[0].channel == nil {
		t.Fatalf("saved favorite did not receive playback fallback: %#v", a.items)
	}
	a.playSelected()
	if a.running {
		t.Fatal("favorite playback should exit the UI after queuing")
	}
	rows := readLines(paths.candidates)
	if len(rows) != 1 || splitTSV(rows[0], 7)[0] != retired.url {
		t.Fatalf("saved favorite URL was not queued: %#v", rows)
	}
}

func TestCustomPlaylistCanBeOpenedAndPlayed(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	source := playlistSource{label: "My Home TV", url: "https://lists.example/home.m3u"}
	if err := savePlaylistSources(paths.sources, []playlistSource{source}); err != nil {
		t.Fatal(err)
	}
	customRows := "https://custom.example/low.m3u8\tCustom One (480p)\tHome\t\t\tCustom.one\t\n" +
		"https://custom.example/high.m3u8\tCustom One (1080p)\tHome\t\t\tCustom.one\t\n" +
		"https://custom.example/two.m3u8\tCustom Two\tHome\t\t\t\t\n"
	if err := os.WriteFile(paths.playlistCache(0), []byte(customRows), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.playlistMarker(0), []byte(source.url+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	a := newApp(newOffscreenFramebuffer(), paths, cat)
	a.openPlaylist(0)
	if a.view != viewPlaylistChannels || len(a.items) != 2 {
		t.Fatalf("custom playlist did not open: view=%v items=%d", a.view, len(a.items))
	}
	a.playSelected()
	rows := readLines(paths.candidates)
	if len(rows) != 2 {
		t.Fatalf("expected selected custom stream plus alternate, got %d", len(rows))
	}
	if splitTSV(rows[0], 7)[0] != "https://custom.example/low.m3u8" {
		t.Fatalf("wrong representative custom stream: %q", rows[0])
	}
}

func TestPlaylistAddAndSyncRequest(t *testing.T) {
	paths := fixturePaths(t)
	cat, err := loadCatalog(paths)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(newOffscreenFramebuffer(), paths, cat)
	a.pendingPlaylistName = "Family List"
	a.keyboard = true
	a.keyboardMode = keyboardPlaylistURL
	a.keyboardValue = "https://lists.example/family.m3u"
	a.submitKeyboard()
	loaded := loadPlaylistSources(paths.sources)
	if len(loaded) != 1 || loaded[0].label != "Family List" {
		t.Fatalf("playlist source not saved: %#v", loaded)
	}
	a.overlay = overlayNone
	a.requestPlaylistSync(0)
	payload, err := os.ReadFile(paths.action)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "SYNC_PLAYLIST\n0\n" {
		t.Fatalf("unexpected sync request %q", payload)
	}
}
