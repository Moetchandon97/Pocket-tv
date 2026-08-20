package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func appDir() string {
	if value := os.Getenv("APP_DIR"); value != "" {
		return value
	}
	if executable, err := os.Executable(); err == nil {
		return filepath.Dir(filepath.Dir(executable))
	}
	return "/mnt/SDCARD/App/PocketTV"
}

func run() error {
	paths := newAppPaths(appDir())
	if err := paths.ensure(); err != nil {
		return err
	}
	values := loadSettings(paths.settings)
	fb, err := openFramebuffer(values["flip"] == "1")
	if err != nil {
		return err
	}
	defer fb.close()

	loading := &app{fb: fb}
	loading.renderBusy("LOADING POCKETTV", "READING LOCAL CHANNEL DATABASE")
	cat, catalogErr := loadCatalog(paths)
	a := newApp(fb, paths, cat)
	if catalogErr != nil && !errors.Is(catalogErr, os.ErrNotExist) {
		a.logf("catalog load failed: %v", catalogErr)
	}
	a.render()

	events, inputFile, err := readInput("/dev/input/event0")
	if err != nil {
		a.showMessage("INPUT ERROR", "GAMEPAD COULD NOT BE OPENED.")
		a.render()
		return err
	}
	defer inputFile.Close()
	for a.running {
		event, ok := <-events
		if !ok {
			return errors.New("gamepad input closed")
		}
		a.handle(event)
		if a.running {
			a.render()
		}
	}
	return nil
}

func renderPreview(state, output string) error {
	fb := newOffscreenFramebuffer()
	streams := []stream{
		{line: 1, url: "https://example.test/trt1.m3u8", name: "TRT 1 (480p)", id: "TRT1.tr"},
		{line: 2, url: "https://example.test/trthaber.m3u8", name: "TRT Haber (720p)", id: "TRTHaber.tr"},
		{line: 3, url: "https://example.test/halk.m3u8", name: "Halk TV (1080p)", id: "HalkTV.tr"},
		{line: 4, url: "https://example.test/tv8.m3u8", name: "TV8 (576p)", id: "TV8.tr"},
		{line: 5, url: "https://example.test/kanald.m3u8", name: "Kanal D (720p)", id: "KanalD.tr"},
		{line: 6, url: "https://example.test/ntv.m3u8", name: "NTV (480p)", id: "NTV.tr"},
		{line: 7, url: "https://example.test/show.m3u8", name: "Show TV (720p)", id: "ShowTV.tr"},
		{line: 8, url: "https://example.test/atv.m3u8", name: "ATV (720p)", id: "ATV.tr"},
	}
	channels := make([]channel, len(streams))
	cat := &catalog{streams: streams, streamRowsByID: make(map[string][]int), channelByID: make(map[string]int), channelByLine: make(map[int]int), channelByURL: make(map[string]int)}
	for i, s := range streams {
		channels[i] = channel{streamLine: s.line, name: displayChannelName(s.name), id: s.id}
		cat.streamRowsByID[s.id] = []int{i}
		cat.channelByID[s.id] = i
		cat.channelByLine[s.line] = i
		cat.channelByURL[s.url] = i
	}
	cat.channels = channels
	a := &app{fb: fb, catalog: cat, settings: defaultSettings(), meta: map[string]string{"channels": "11467", "streams": "16589"}, favorites: []favorite{{id: "TRT1.tr", name: "TRT 1", url: streams[0].url}}, sources: []playlistSource{{label: "HOME IPTV", url: "https://example.test/home.m3u"}, {label: "SPORTS LIST", url: "https://example.test/sports.m3u"}}, custom: make(map[int]*catalog), view: viewHome, running: true}
	switch state {
	case "all":
		a.setView(viewAll)
		a.selected = 2
	case "favorites":
		a.setView(viewFavorites)
	case "search":
		a.query = "TRT"
		a.applySearch()
	case "settings":
		a.view = viewSettings
		a.settingsRow = 2
	case "keyboard":
		a.openSearchKeyboard()
		a.query = "TRT"
		a.keyboardValue = "TRT"
	case "playlist-keyboard":
		a.openPlaylistURLKeyboard()
	case "playlists":
		a.view = viewPlaylists
		a.playlistSelected = 1
	case "actions":
		a.setView(viewAll)
		a.openActions()
	case "message":
		a.showMessage("FAVORITES", "FAVORITE ADDED.")
	case "home":
	default:
		return fmt.Errorf("unknown preview state %q", state)
	}
	a.render()
	return fb.savePNG(output)
}

func displayChannelName(value string) string {
	for _, suffix := range []string{" (360p)", " (480p)", " (576p)", " (720p)", " (1080p)"} {
		value = stringsReplace(value, suffix, "")
	}
	return value
}

func stringsReplace(value, old, replacement string) string {
	for {
		i := indexString(value, old)
		if i < 0 {
			return value
		}
		value = value[:i] + replacement + value[i+len(old):]
	}
}

func indexString(value, needle string) int {
	if needle == "" {
		return 0
	}
	for i := 0; i+len(needle) <= len(value); i++ {
		if value[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("PocketTV " + version)
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--render-preview" {
		if err := renderPreview(os.Args[2], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "PocketTV UI:", err)
		os.Exit(1)
	}
}
