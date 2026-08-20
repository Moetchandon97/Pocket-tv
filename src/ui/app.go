package main

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const version = "3.1.1"

type view int

const (
	viewHome view = iota
	viewAll
	viewFavorites
	viewSearch
	viewPlaylists
	viewPlaylistChannels
	viewSettings
)

type overlay int

const (
	overlayNone overlay = iota
	overlayMessage
	overlayActions
	overlayUpdate
)

type listItem struct {
	catalog       *catalog
	channel       *channel
	favoriteIndex int
	name          string
	id            string
}

type keyboardPurpose int

const (
	keyboardSearch keyboardPurpose = iota
	keyboardPlaylistName
	keyboardPlaylistURL
)

type app struct {
	fb        *framebuffer
	paths     appPaths
	catalog   *catalog
	settings  settings
	favorites []favorite
	meta      map[string]string
	sources   []playlistSource
	custom    map[int]*catalog

	view                view
	homeSelected        int
	selected            int
	top                 int
	settingsRow         int
	items               []listItem
	query               string
	playlistIndex       int
	playlistSelected    int
	pendingPlaylistName string

	keyboard      bool
	keyboardMode  keyboardPurpose
	keyboardValue string
	keyboardLower bool
	kbRow         int
	kbCol         int

	overlay         overlay
	overlayTitle    string
	overlayMessage  string
	overlayOptions  []string
	overlaySelected int

	running bool
}

var homeItems = []struct {
	label string
	view  view
}{
	{"ALL CHANNELS", viewAll},
	{"FAVORITES", viewFavorites},
	{"SEARCH", viewSearch},
	{"MY PLAYLISTS", viewPlaylists},
	{"SETTINGS", viewSettings},
	{"QUIT", viewHome},
}

var keyboardRowsUpper = []string{"QWERTYUIOP", "ASDFGHJKL", "ZXCVBNM", "0123456789:/?&=.%_-@+"}
var keyboardRowsLower = []string{"qwertyuiop", "asdfghjkl", "zxcvbnm", "0123456789:/?&=.%_-@+"}

func newApp(fb *framebuffer, paths appPaths, cat *catalog) *app {
	a := &app{
		fb: fb, paths: paths, catalog: cat,
		settings: loadSettings(paths.settings), favorites: loadFavorites(paths.favorites),
		meta: readMeta(paths.meta), sources: loadPlaylistSources(paths.sources), custom: make(map[int]*catalog),
		view: viewHome, running: true,
	}
	if data, err := os.ReadFile(paths.notice); err == nil && len(data) > 0 {
		a.showMessage("POCKETTV", strings.TrimSpace(string(data)))
		_ = os.Remove(paths.notice)
	}
	a.restoreResume()
	return a
}

func (a *app) restoreResume() {
	lines, err := scanLines(a.paths.resume)
	if err != nil {
		return
	}
	_ = os.Remove(a.paths.resume)
	values := make(map[string]string)
	for _, line := range lines {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = value
		}
	}
	switch values["mode"] {
	case "all":
		a.setView(viewAll)
	case "favorites":
		a.setView(viewFavorites)
	case "search":
		a.query = values["value"]
		a.applySearch()
	case "playlist":
		if index, err := strconv.Atoi(values["value"]); err == nil {
			a.openPlaylist(index)
		}
	}
}

func (a *app) setView(next view) {
	a.view, a.selected, a.top = next, 0, 0
	a.items = nil
	switch next {
	case viewAll:
		if a.catalog != nil {
			a.items = make([]listItem, 0, len(a.catalog.channels))
			for i := range a.catalog.channels {
				ch := &a.catalog.channels[i]
				a.items = append(a.items, listItem{catalog: a.catalog, channel: ch, favoriteIndex: -1, name: ch.name, id: ch.id})
			}
		}
	case viewFavorites:
		a.rebuildFavoriteItems()
	case viewSearch:
		a.applySearch()
	case viewPlaylists:
		a.sources = loadPlaylistSources(a.paths.sources)
	}
}

func (a *app) rebuildFavoriteItems() {
	a.items = make([]listItem, 0, len(a.favorites))
	for i, fav := range a.favorites {
		var owner *catalog
		var ch *channel
		if a.catalog != nil {
			ch = a.catalog.resolveFavorite(fav)
			if ch != nil {
				owner = a.catalog
			}
		}
		if ch == nil {
			owner, ch = a.resolveCustomFavorite(fav)
		}
		if ch == nil {
			owner, ch = fallbackCatalogForFavorite(fav)
		}
		name, id := fav.name, fav.id
		if ch != nil {
			name, id = ch.name, ch.id
		}
		a.items = append(a.items, listItem{catalog: owner, channel: ch, favoriteIndex: i, name: name, id: id})
	}
}

func (a *app) resolveCustomFavorite(fav favorite) (*catalog, *channel) {
	for index := range a.sources {
		cat, err := a.cachedPlaylist(index)
		if err != nil {
			continue
		}
		if ch := cat.resolveFavorite(fav); ch != nil {
			return cat, ch
		}
	}
	return nil, nil
}

func (a *app) applySearch() {
	a.view, a.selected, a.top = viewSearch, 0, 0
	a.items = nil
	if a.catalog == nil || strings.TrimSpace(a.query) == "" {
		return
	}
	for _, ch := range a.catalog.search(a.query, 200) {
		a.items = append(a.items, listItem{catalog: a.catalog, channel: ch, favoriteIndex: -1, name: ch.name, id: ch.id})
	}
}

func (a *app) showMessage(title, message string) {
	a.overlay = overlayMessage
	a.overlayTitle = title
	a.overlayMessage = message
	a.overlayOptions = nil
	a.overlaySelected = 0
}

func (a *app) selectedItem() *listItem {
	if a.selected < 0 || a.selected >= len(a.items) {
		return nil
	}
	return &a.items[a.selected]
}

func (a *app) openActions() {
	item := a.selectedItem()
	if item == nil {
		return
	}
	a.overlay, a.overlayTitle, a.overlayMessage, a.overlaySelected = overlayActions, truncateText(item.name, 34), "", 0
	favoriteLabel := "ADD FAVORITE"
	if a.isFavorite(item) {
		favoriteLabel = "REMOVE FAVORITE"
	}
	a.overlayOptions = []string{"PLAY CHANNEL", favoriteLabel, "CANCEL"}
}

func (a *app) isFavorite(item *listItem) bool {
	if item == nil || item.catalog == nil || item.channel == nil {
		return false
	}
	return favoriteIndexForChannel(a.favorites, item.channel, item.catalog.streamForChannel(item.channel)) >= 0
}

func (a *app) toggleFavorite(item *listItem) {
	if item == nil || item.catalog == nil || item.channel == nil {
		a.showMessage("FAVORITES", "CHANNEL RECORD WAS NOT FOUND.")
		return
	}
	ch := item.channel
	representative := item.catalog.streamForChannel(ch)
	if representative == nil || representative.url == "" {
		a.showMessage("FAVORITES", "CHANNEL STREAM WAS NOT FOUND.")
		return
	}
	index := favoriteIndexForChannel(a.favorites, ch, representative)
	message := "FAVORITE ADDED."
	if index >= 0 {
		a.favorites = append(a.favorites[:index], a.favorites[index+1:]...)
		message = "FAVORITE REMOVED."
	} else {
		a.favorites = append(a.favorites, favorite{id: ch.id, name: ch.name, url: representative.url})
	}
	if err := saveFavorites(a.paths.favorites, a.favorites); err != nil {
		a.favorites = loadFavorites(a.paths.favorites)
		a.showMessage("FAVORITES", "FAVORITE FILE COULD NOT BE WRITTEN.")
		a.logf("favorite write failed: %v", err)
		return
	}
	a.logf("favorite changed name=[%s] count=%d", ch.name, len(a.favorites))
	if a.view == viewFavorites {
		a.rebuildFavoriteItems()
		a.clampSelection()
	}
	a.showMessage("FAVORITES", message)
}

func (a *app) removeFavorite(index int) {
	if index < 0 || index >= len(a.favorites) {
		a.showMessage("FAVORITES", "FAVORITE RECORD WAS NOT FOUND.")
		return
	}
	a.favorites = append(a.favorites[:index], a.favorites[index+1:]...)
	if err := saveFavorites(a.paths.favorites, a.favorites); err != nil {
		a.favorites = loadFavorites(a.paths.favorites)
		a.showMessage("FAVORITES", "FAVORITE FILE COULD NOT BE WRITTEN.")
		return
	}
	a.rebuildFavoriteItems()
	a.clampSelection()
	a.showMessage("FAVORITES", "FAVORITE REMOVED.")
}

func (a *app) playSelected() {
	item := a.selectedItem()
	if item == nil || item.channel == nil || item.catalog == nil {
		a.showMessage("PLAYBACK", "CHANNEL STREAM IS NO LONGER AVAILABLE.")
		return
	}
	a.renderBusy("PREPARING STREAM", item.name)
	mode := "all"
	if a.view == viewFavorites {
		mode = "favorites"
	} else if a.view == viewSearch {
		mode = "search"
	} else if a.view == viewPlaylistChannels {
		mode = "playlist"
	}
	query := ""
	if mode == "search" {
		query = a.query
	} else if mode == "playlist" {
		query = strconv.Itoa(a.playlistIndex)
	}
	if err := writePlayback(a.paths, item.catalog, item.channel, mode, query); err != nil {
		a.logf("playback request failed name=[%s] error=%v", item.name, err)
		a.showMessage("PLAYBACK", "PLAYBACK REQUEST COULD NOT BE CREATED.")
		return
	}
	a.logf("playback queued name=[%s] line=%d", item.name, item.channel.streamLine)
	a.running = false
}

func (a *app) moveList(delta int) {
	if len(a.items) == 0 {
		return
	}
	a.selected += delta
	if a.selected < 0 {
		a.selected = 0
	}
	if a.selected >= len(a.items) {
		a.selected = len(a.items) - 1
	}
	const visible = 7
	if a.selected < a.top {
		a.top = a.selected
	}
	if a.selected >= a.top+visible {
		a.top = a.selected - visible + 1
	}
}

func (a *app) clampSelection() {
	if len(a.items) == 0 {
		a.selected, a.top = 0, 0
		return
	}
	if a.selected >= len(a.items) {
		a.selected = len(a.items) - 1
	}
	if a.top > a.selected {
		a.top = a.selected
	}
}

func (a *app) handle(event inputEvent) {
	if a.keyboard {
		a.handleKeyboard(event)
		return
	}
	if a.overlay != overlayNone {
		a.handleOverlay(event)
		return
	}
	switch a.view {
	case viewHome:
		a.handleHome(event)
	case viewAll, viewFavorites, viewSearch, viewPlaylistChannels:
		a.handleList(event)
	case viewPlaylists:
		a.handlePlaylists(event)
	case viewSettings:
		a.handleSettings(event)
	}
}

func (a *app) handleHome(event inputEvent) {
	switch event.code {
	case keyUp:
		if a.homeSelected > 0 {
			a.homeSelected--
		}
	case keyDown:
		if a.homeSelected < len(homeItems)-1 {
			a.homeSelected++
		}
	case keyA, keyStart:
		if a.homeSelected == len(homeItems)-1 {
			a.quit()
			return
		}
		next := homeItems[a.homeSelected].view
		if next != viewSettings && next != viewSearch && next != viewPlaylists && a.catalog == nil {
			a.showMessage("DATABASE", "CHANNEL DATABASE IS NOT INSTALLED. OPEN SETTINGS AND UPDATE IT.")
			return
		}
		if next == viewSearch {
			a.openSearchKeyboard()
		} else {
			a.setView(next)
		}
	case keyX:
		a.openSearchKeyboard()
	case keyB, keyMenu:
		a.quit()
	}
}

func (a *app) handleList(event inputEvent) {
	switch event.code {
	case keyUp:
		a.moveList(-1)
	case keyDown:
		a.moveList(1)
	case keyLeft, keyL1:
		a.moveList(-7)
	case keyRight:
		a.moveList(7)
	case keyA, keyStart:
		a.playSelected()
	case keyY:
		a.openActions()
	case keyX:
		a.openSearchKeyboard()
	case keyB, keyR1:
		if a.view == viewPlaylistChannels {
			a.setView(viewPlaylists)
		} else {
			a.setView(viewHome)
		}
	case keyMenu:
		a.quit()
	}
}

func (a *app) handlePlaylists(event inputEvent) {
	count := len(a.sources) + 1
	switch event.code {
	case keyUp:
		if a.playlistSelected > 0 {
			a.playlistSelected--
		}
	case keyDown:
		if a.playlistSelected < count-1 {
			a.playlistSelected++
		}
	case keyA, keyStart:
		if a.playlistSelected == len(a.sources) {
			a.openPlaylistNameKeyboard()
		} else {
			a.openPlaylist(a.playlistSelected)
		}
	case keyY:
		if a.playlistSelected < len(a.sources) {
			a.requestPlaylistSync(a.playlistSelected)
		}
	case keyX:
		a.openPlaylistNameKeyboard()
	case keyB, keyR1:
		a.setView(viewHome)
	case keyMenu:
		a.quit()
	}
}

func (a *app) handleSettings(event inputEvent) {
	const count = 7
	switch event.code {
	case keyUp:
		if a.settingsRow > 0 {
			a.settingsRow--
		}
	case keyDown:
		if a.settingsRow < count-1 {
			a.settingsRow++
		}
	case keyB, keyR1:
		a.setView(viewHome)
	case keyMenu:
		a.quit()
	case keyX:
		a.openSearchKeyboard()
	case keyA, keyStart:
		switch a.settingsRow {
		case 0:
			profiles := []string{"auto", "safe", "quality", "original"}
			current := a.settings["stream_profile"]
			for i, profile := range profiles {
				if current == profile {
					a.settings["stream_profile"] = profiles[(i+1)%len(profiles)]
					break
				}
			}
		case 1:
			a.toggleSetting("auto_fallback")
		case 2:
			a.toggleSetting("flip")
			a.fb.flip = a.settings["flip"] == "1"
		case 3:
			a.toggleSetting("letterbox")
		case 4:
			a.overlay, a.overlayTitle, a.overlayMessage = overlayUpdate, "UPDATE DATABASE", "WI-FI IS REQUIRED. REPLACE THE LOCAL CHANNEL DATABASE?"
			a.overlayOptions, a.overlaySelected = []string{"UPDATE NOW", "CANCEL"}, 0
			return
		case 5:
			channels, streams := a.meta["channels"], a.meta["streams"]
			if channels == "" {
				channels = "NOT INSTALLED"
			}
			if streams == "" {
				streams = "0"
			}
			a.showMessage("DATABASE", channels+" CHANNELS / "+streams+" STREAMS")
			return
		case 6:
			a.setView(viewHome)
			return
		}
		if err := saveSettings(a.paths.settings, a.settings); err != nil {
			a.showMessage("SETTINGS", "SETTINGS COULD NOT BE SAVED.")
		}
	}
}

func (a *app) toggleSetting(key string) {
	if a.settings[key] == "1" {
		a.settings[key] = "0"
	} else {
		a.settings[key] = "1"
	}
}

func (a *app) openSearchKeyboard() {
	a.keyboard, a.keyboardMode, a.keyboardLower = true, keyboardSearch, false
	a.keyboardValue, a.kbRow, a.kbCol = a.query, 0, 0
}

func (a *app) openPlaylistNameKeyboard() {
	a.keyboard, a.keyboardMode, a.keyboardLower = true, keyboardPlaylistName, false
	a.keyboardValue, a.pendingPlaylistName, a.kbRow, a.kbCol = "", "", 0, 0
}

func (a *app) openPlaylistURLKeyboard() {
	a.keyboard, a.keyboardMode, a.keyboardLower = true, keyboardPlaylistURL, true
	a.keyboardValue, a.kbRow, a.kbCol = "https://", 0, 0
}

func (a *app) keyboardRows() []string {
	if a.keyboardLower {
		return keyboardRowsLower
	}
	return keyboardRowsUpper
}

func (a *app) keyboardLimit() int {
	switch a.keyboardMode {
	case keyboardPlaylistName:
		return 24
	case keyboardPlaylistURL:
		return 180
	default:
		return 32
	}
}

func (a *app) handleKeyboard(event inputEvent) {
	rows := a.keyboardRows()
	rowLen := len([]rune(rows[a.kbRow]))
	switch event.code {
	case keyLeft:
		a.kbCol = (a.kbCol - 1 + rowLen) % rowLen
	case keyRight:
		a.kbCol = (a.kbCol + 1) % rowLen
	case keyUp:
		a.kbRow = (a.kbRow - 1 + len(rows)) % len(rows)
		a.kbCol %= len([]rune(rows[a.kbRow]))
	case keyDown:
		a.kbRow = (a.kbRow + 1) % len(rows)
		a.kbCol %= len([]rune(rows[a.kbRow]))
	case keyA:
		if len([]rune(a.keyboardValue)) < a.keyboardLimit() {
			a.keyboardValue += string([]rune(rows[a.kbRow])[a.kbCol])
		}
	case keyY:
		if a.keyboardMode != keyboardPlaylistURL && len([]rune(a.keyboardValue)) < a.keyboardLimit() {
			a.keyboardValue += " "
		}
	case keyB:
		runes := []rune(a.keyboardValue)
		if len(runes) > 0 {
			a.keyboardValue = string(runes[:len(runes)-1])
		}
	case keyX:
		a.keyboardLower = !a.keyboardLower
	case keyStart:
		a.submitKeyboard()
	case keyMenu, keyR1:
		a.keyboard = false
	}
}

func (a *app) submitKeyboard() {
	value := strings.TrimSpace(a.keyboardValue)
	if value == "" {
		a.keyboard = false
		a.showMessage("INPUT", "ENTER A VALUE.")
		return
	}
	switch a.keyboardMode {
	case keyboardSearch:
		a.keyboard = false
		a.query = value
		a.applySearch()
		if len(a.items) == 0 {
			a.showMessage("SEARCH", "NO CHANNELS FOUND FOR: "+a.query)
		}
	case keyboardPlaylistName:
		a.pendingPlaylistName = value
		a.openPlaylistURLKeyboard()
	case keyboardPlaylistURL:
		parsed, err := url.Parse(value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			a.keyboard = false
			a.showMessage("MY PLAYLISTS", "ENTER A VALID HTTP OR HTTPS PLAYLIST URL.")
			return
		}
		for _, source := range a.sources {
			if source.url == value {
				a.keyboard = false
				a.showMessage("MY PLAYLISTS", "THIS PLAYLIST URL IS ALREADY SAVED.")
				return
			}
		}
		a.sources = append(a.sources, playlistSource{label: a.pendingPlaylistName, url: value})
		if err := savePlaylistSources(a.paths.sources, a.sources); err != nil {
			a.sources = loadPlaylistSources(a.paths.sources)
			a.keyboard = false
			a.showMessage("MY PLAYLISTS", "PLAYLIST COULD NOT BE SAVED.")
			return
		}
		a.keyboard = false
		a.playlistSelected = len(a.sources) - 1
		a.view = viewPlaylists
		a.showMessage("MY PLAYLISTS", "PLAYLIST SAVED. PRESS A TO DOWNLOAD ITS CHANNELS.")
	}
}

func (a *app) handleOverlay(event inputEvent) {
	if a.overlay == overlayMessage {
		if event.code == keyA || event.code == keyB || event.code == keyStart || event.code == keyMenu {
			a.overlay = overlayNone
		}
		return
	}
	if len(a.overlayOptions) == 0 {
		a.overlay = overlayNone
		return
	}
	switch event.code {
	case keyUp:
		if a.overlaySelected > 0 {
			a.overlaySelected--
		}
	case keyDown:
		if a.overlaySelected < len(a.overlayOptions)-1 {
			a.overlaySelected++
		}
	case keyB, keyMenu, keyY:
		a.overlay = overlayNone
	case keyA, keyStart:
		kind, choice := a.overlay, a.overlaySelected
		a.overlay = overlayNone
		if kind == overlayUpdate {
			if choice == 0 {
				a.requestUpdate()
			}
			return
		}
		item := a.selectedItem()
		if item == nil {
			return
		}
		switch choice {
		case 0:
			a.playSelected()
		case 1:
			a.toggleFavorite(item)
		}
	}
}

func (a *app) cachedPlaylist(index int) (*catalog, error) {
	if index < 0 || index >= len(a.sources) {
		return nil, fmt.Errorf("playlist index %d is out of range", index)
	}
	if cat := a.custom[index]; cat != nil {
		return cat, nil
	}
	marker, err := os.ReadFile(a.paths.playlistMarker(index))
	if err != nil || strings.TrimSpace(string(marker)) != a.sources[index].url {
		return nil, os.ErrNotExist
	}
	cat, err := loadCustomCatalog(a.paths.playlistCache(index))
	if err != nil {
		return nil, err
	}
	a.custom[index] = cat
	return cat, nil
}

func (a *app) playlistReady(index int) bool {
	if index < 0 || index >= len(a.sources) {
		return false
	}
	marker, err := os.ReadFile(a.paths.playlistMarker(index))
	if err != nil || strings.TrimSpace(string(marker)) != a.sources[index].url {
		return false
	}
	info, err := os.Stat(a.paths.playlistCache(index))
	return err == nil && info.Size() > 0
}

func (a *app) openPlaylist(index int) {
	cat, err := a.cachedPlaylist(index)
	if err != nil {
		a.requestPlaylistSync(index)
		return
	}
	a.view, a.playlistIndex, a.selected, a.top = viewPlaylistChannels, index, 0, 0
	a.items = make([]listItem, 0, len(cat.channels))
	for i := range cat.channels {
		ch := &cat.channels[i]
		a.items = append(a.items, listItem{catalog: cat, channel: ch, favoriteIndex: -1, name: ch.name, id: a.sources[index].label})
	}
}

func (a *app) requestPlaylistSync(index int) {
	if index < 0 || index >= len(a.sources) {
		a.showMessage("MY PLAYLISTS", "PLAYLIST RECORD WAS NOT FOUND.")
		return
	}
	a.renderBusy("DOWNLOADING PLAYLIST", a.sources[index].label)
	payload := "SYNC_PLAYLIST\n" + strconv.Itoa(index) + "\n"
	if err := atomicWrite(a.paths.action, []byte(payload), 0644); err != nil {
		a.showMessage("MY PLAYLISTS", "PLAYLIST REQUEST COULD NOT BE CREATED.")
		return
	}
	a.running = false
}

func (a *app) requestUpdate() {
	a.renderBusy("UPDATING DATABASE", "KEEP WI-FI CONNECTED")
	if err := atomicWrite(a.paths.action, []byte("UPDATE_DB\n"), 0644); err != nil {
		a.showMessage("DATABASE", "UPDATE REQUEST COULD NOT BE CREATED.")
		return
	}
	a.running = false
}

func (a *app) quit() {
	if err := atomicWrite(a.paths.quit, nil, 0644); err != nil {
		a.logf("quit marker failed: %v", err)
	}
	a.running = false
}

func (a *app) logf(format string, values ...any) {
	f, err := os.OpenFile(a.paths.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s ui %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, values...))
}

func profileLabel(profile string) string {
	switch profile {
	case "safe":
		return "SAFE / LOWEST"
	case "quality":
		return "QUALITY / 720P"
	case "original":
		return "ORIGINAL"
	default:
		return "AUTO / 480P"
	}
}

func onOff(value string) string {
	if value == "1" {
		return "ON"
	}
	return "OFF"
}

func (a *app) statusText() string {
	if a.catalog == nil {
		return "DATABASE REQUIRED"
	}
	return strconv.Itoa(len(a.catalog.channels)) + " CHANNELS"
}
