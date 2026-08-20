package main

import "strings"

var (
	colorBG       = rgb(15, 17, 22)
	colorPanel    = rgb(25, 28, 35)
	colorCard     = rgb(34, 38, 47)
	colorSelected = rgb(48, 53, 64)
	colorOrange   = rgb(255, 89, 43)
	colorOrange2  = rgb(215, 63, 28)
	colorWhite    = rgb(244, 241, 232)
	colorMuted    = rgb(154, 161, 174)
	colorDivider  = rgb(61, 66, 77)
	colorBlack    = rgb(8, 9, 12)
	colorGreen    = rgb(84, 194, 137)
)

func (a *app) render() {
	a.fb.clear(colorBG)
	a.renderHeader()
	a.renderSidebar()
	switch a.view {
	case viewHome:
		a.renderHome()
	case viewAll, viewFavorites, viewSearch, viewPlaylistChannels:
		a.renderList()
	case viewPlaylists:
		a.renderPlaylists()
	case viewSettings:
		a.renderSettings()
	}
	a.renderFooter()
	if a.keyboard {
		a.renderKeyboard()
	}
	if a.overlay != overlayNone {
		a.renderOverlay()
	}
	a.fb.present()
}

func (a *app) renderHeader() {
	a.fb.rect(0, 0, screenWidth, 58, colorPanel)
	a.fb.rect(0, 56, screenWidth, 2, colorOrange)
	a.fb.appIcon(12, 6, 46, 46)
	a.fb.text(68, 17, 2, "POCKETTV", colorWhite)
	a.fb.text(68, 38, 1, "LIVE TELEVISION IN YOUR POCKET", colorMuted)
	status := a.statusText()
	a.fb.text(screenWidth-18-textWidth(status, 1), 24, 1, status, colorMuted)
}

func (a *app) renderSidebar() {
	const width = 170
	a.fb.rect(0, 58, width, 388, colorPanel)
	a.fb.rect(width-2, 58, 2, 388, colorDivider)
	a.fb.text(18, 74, 1, "LIBRARY", colorMuted)
	for i, item := range homeItems {
		y := 96 + i*56
		active := (a.view == viewHome && a.homeSelected == i) || (a.view != viewHome && item.view == a.view) ||
			(a.view == viewPlaylistChannels && item.view == viewPlaylists)
		if active {
			a.fb.rect(8, y-8, 154, 42, colorSelected)
			a.fb.rect(8, y-8, 4, 42, colorOrange)
		}
		ink := colorMuted
		if active {
			ink = colorWhite
		}
		a.fb.text(22, y+4, 1, item.label, ink)
	}
	a.fb.text(18, 414, 1, "VERSION "+version, colorMuted)
}

func (a *app) renderHome() {
	const x = 190
	a.fb.text(x, 79, 2, "YOUR POCKET. YOUR TV.", colorWhite)
	a.fb.text(x, 105, 1, "BROWSE PUBLIC CHANNELS WITHOUT LEAVING THE COUCH.", colorMuted)

	a.fb.rect(x, 136, 424, 116, colorCard)
	a.fb.rect(x, 136, 5, 116, colorOrange)
	a.fb.appIcon(x+20, 153, 82, 82)
	a.fb.text(x+116, 159, 2, "READY TO WATCH", colorWhite)
	if a.catalog == nil {
		a.fb.text(x+116, 190, 1, "INSTALL THE CHANNEL DATABASE IN SETTINGS.", colorOrange)
	} else {
		a.fb.text(x+116, 190, 1, a.statusText()+" AVAILABLE OFFLINE", colorGreen)
	}
	a.fb.text(x+116, 213, 1, "A SELECT  X SEARCH", colorMuted)

	a.renderStatCard(x, 272, 202, "CHANNELS", valueOr(a.meta["channels"], countChannels(a.catalog)))
	a.renderStatCard(x+222, 272, 202, "FAVORITES", integerText(len(a.favorites)))
	a.fb.rect(x, 364, 424, 58, colorCard)
	a.fb.text(x+18, 378, 1, "TIP", colorOrange)
	a.fb.text(x+18, 398, 1, "PRESS Y ON A CHANNEL FOR PLAY AND FAVORITE OPTIONS.", colorWhite)
}

func (a *app) renderStatCard(x, y, w int, label, value string) {
	a.fb.rect(x, y, w, 72, colorCard)
	a.fb.text(x+16, y+13, 1, label, colorMuted)
	a.fb.text(x+16, y+35, 2, value, colorWhite)
}

func (a *app) renderList() {
	const x = 190
	title := "ALL CHANNELS"
	subtitle := integerText(len(a.items)) + " AVAILABLE"
	if a.view == viewFavorites {
		title, subtitle = "FAVORITES", integerText(len(a.items))+" SAVED"
	} else if a.view == viewSearch {
		title, subtitle = "SEARCH: "+truncateText(a.query, 25), integerText(len(a.items))+" RESULTS"
	} else if a.view == viewPlaylistChannels && a.playlistIndex >= 0 && a.playlistIndex < len(a.sources) {
		title, subtitle = truncateText(a.sources[a.playlistIndex].label, 25), integerText(len(a.items))+" CHANNELS"
	}
	a.fb.text(x, 76, 2, title, colorWhite)
	a.fb.text(614-textWidth(subtitle, 1), 82, 1, subtitle, colorMuted)
	a.fb.rect(x, 102, 424, 2, colorDivider)
	if len(a.items) == 0 {
		a.fb.rect(x, 130, 424, 112, colorCard)
		message := "NO CHANNELS TO SHOW."
		if a.view == viewFavorites {
			message = "NO FAVORITES YET. PRESS Y ON A CHANNEL TO ADD ONE."
		}
		if a.view == viewSearch {
			message = "PRESS X TO SEARCH FOR A CHANNEL."
		}
		for i, line := range wrapText(message, 40) {
			a.fb.text(x+22, 157+i*22, 1, line, colorMuted)
		}
		return
	}
	end := a.top + 7
	if end > len(a.items) {
		end = len(a.items)
	}
	for index := a.top; index < end; index++ {
		item := a.items[index]
		y := 112 + (index-a.top)*46
		background := colorCard
		if index == a.selected {
			background = colorSelected
		}
		a.fb.rect(x, y, 424, 40, background)
		if index == a.selected {
			a.fb.rect(x, y, 5, 40, colorOrange)
		}
		a.fb.text(x+15, y+6, 2, truncateText(item.name, 31), colorWhite)
		meta := item.id
		if meta == "" {
			meta = "COMMUNITY STREAM"
		}
		a.fb.text(x+17, y+27, 1, truncateText(meta, 36), colorMuted)
		if a.isFavorite(&item) {
			a.fb.text(581, y+16, 1, "FAV", colorOrange)
		}
	}
	page := integerText(a.selected+1) + " / " + integerText(len(a.items))
	a.fb.text(614-textWidth(page, 1), 430, 1, page, colorMuted)
}

func (a *app) renderPlaylists() {
	const x = 190
	a.fb.text(x, 76, 2, "MY PLAYLISTS", colorWhite)
	a.fb.text(x, 99, 1, "ADD AND BROWSE YOUR OWN M3U SOURCES", colorMuted)
	count := len(a.sources) + 1
	start := 0
	if a.playlistSelected >= 7 {
		start = a.playlistSelected - 6
	}
	end := start + 7
	if end > count {
		end = count
	}
	for index := start; index < end; index++ {
		y := 122 + (index-start)*43
		background := colorCard
		if index == a.playlistSelected {
			background = colorSelected
		}
		a.fb.rect(x, y, 424, 37, background)
		if index == a.playlistSelected {
			a.fb.rect(x, y, 5, 37, colorOrange)
		}
		if index == len(a.sources) {
			a.fb.text(x+16, y+13, 1, "+ ADD PLAYLIST", colorOrange)
			continue
		}
		source := a.sources[index]
		a.fb.text(x+16, y+8, 1, truncateText(source.label, 32), colorWhite)
		a.fb.text(x+16, y+23, 1, truncateText(source.url, 52), colorMuted)
		if a.playlistReady(index) {
			a.fb.text(578, y+13, 1, "READY", colorGreen)
		}
	}
}

func (a *app) renderSettings() {
	const x = 190
	a.fb.text(x, 76, 2, "SETTINGS", colorWhite)
	a.fb.text(x, 98, 1, "PLAYBACK AND DISPLAY", colorMuted)
	labels := []string{"STREAM MODE", "AUTO FALLBACK", "SCREEN ROTATION", "ASPECT", "UPDATE DATABASE", "DATABASE INFO", "BACK"}
	values := []string{
		profileLabel(a.settings["stream_profile"]), onOff(a.settings["auto_fallback"]),
		onOff(a.settings["flip"]), mapValue(a.settings["letterbox"], "1", "FIT", "STRETCH"),
		"", valueOr(a.meta["channels"], "NOT INSTALLED") + " CHANNELS", "",
	}
	for i, label := range labels {
		y := 122 + i*43
		background := colorCard
		if i == a.settingsRow {
			background = colorSelected
		}
		a.fb.rect(x, y, 424, 37, background)
		if i == a.settingsRow {
			a.fb.rect(x, y, 5, 37, colorOrange)
		}
		a.fb.text(x+16, y+15, 1, label, colorWhite)
		if values[i] != "" {
			a.fb.text(600-textWidth(values[i], 1), y+15, 1, values[i], colorMuted)
		}
	}
}

func (a *app) renderFooter() {
	a.fb.rect(0, 446, screenWidth, 34, colorBlack)
	help := "DPAD MOVE   A SELECT   X SEARCH   MENU EXIT"
	if a.view == viewAll || a.view == viewFavorites || a.view == viewSearch || a.view == viewPlaylistChannels {
		help = "A PLAY   Y OPTIONS   X SEARCH   B BACK   MENU EXIT"
	} else if a.view == viewPlaylists {
		help = "A OPEN   Y REFRESH   X ADD   B BACK   MENU EXIT"
	} else if a.view == viewSettings {
		help = "DPAD MOVE   A CHANGE   B BACK   MENU EXIT"
	}
	a.fb.centeredText(screenWidth/2, 459, 1, help, colorMuted)
}

func (a *app) renderKeyboard() {
	a.fb.rect(52, 68, 536, 368, colorBlack)
	a.fb.border(52, 68, 536, 368, 2, colorOrange)
	title := "SEARCH CHANNELS"
	if a.keyboardMode == keyboardPlaylistName {
		title = "PLAYLIST NAME"
	} else if a.keyboardMode == keyboardPlaylistURL {
		title = "PLAYLIST URL"
	}
	a.fb.text(76, 88, 2, title, colorWhite)
	a.fb.rect(76, 120, 488, 46, colorPanel)
	value := a.keyboardValue
	placeholder := "TYPE A CHANNEL NAME"
	if a.keyboardMode == keyboardPlaylistName {
		placeholder = "TYPE A PLAYLIST NAME"
	} else if a.keyboardMode == keyboardPlaylistURL {
		placeholder = "HTTP OR HTTPS M3U URL"
	}
	if value == "" {
		value = placeholder
	}
	ink := colorWhite
	if a.keyboardValue == "" {
		ink = colorMuted
	}
	if a.keyboardMode == keyboardPlaylistURL {
		value = truncateTailText(value, 36)
	} else {
		value = truncateText(value, 36)
	}
	a.fb.text(90, 136, 2, value, ink)
	for row, values := range a.keyboardRows() {
		runes := []rune(values)
		gap := 5
		keyW := (470 - (len(runes)-1)*gap) / len(runes)
		if keyW > 40 {
			keyW = 40
		}
		startX := (screenWidth - (len(runes)*keyW + (len(runes)-1)*gap)) / 2
		y := 188 + row*48
		for col, key := range runes {
			x := startX + col*(keyW+gap)
			background, ink := colorCard, colorWhite
			if row == a.kbRow && col == a.kbCol {
				background, ink = colorOrange, colorBlack
			}
			a.fb.rect(x, y, keyW, 36, background)
			label := string(key)
			if key == ' ' {
				label = "SP"
			}
			a.fb.centeredText(x+keyW/2, y+12, 1, label, ink)
		}
	}
	help := "A TYPE   B DELETE   X CASE   START OK   MENU CANCEL"
	a.fb.centeredText(screenWidth/2, 397, 1, help, colorMuted)
}

func (a *app) renderOverlay() {
	a.fb.rect(132, 116, 376, 246, colorBlack)
	a.fb.border(132, 116, 376, 246, 2, colorOrange)
	a.fb.text(154, 140, 2, truncateText(a.overlayTitle, 28), colorWhite)
	if a.overlayMessage != "" {
		for i, line := range wrapText(a.overlayMessage, 38) {
			if i >= 5 {
				break
			}
			a.fb.text(154, 184+i*22, 1, line, colorMuted)
		}
	}
	if len(a.overlayOptions) > 0 {
		startY := 208
		if a.overlayMessage == "" {
			startY = 180
		}
		for i, option := range a.overlayOptions {
			y := startY + i*46
			background := colorCard
			if i == a.overlaySelected {
				background = colorOrange
			}
			a.fb.rect(154, y, 332, 36, background)
			ink := colorWhite
			if i == a.overlaySelected {
				ink = colorBlack
			}
			a.fb.text(170, y+13, 1, option, ink)
		}
	} else {
		a.fb.centeredText(320, 332, 1, "A / B  OK", colorMuted)
	}
}

func (a *app) renderBusy(title, subtitle string) {
	a.fb.clear(colorBG)
	a.fb.appIcon(280, 126, 80, 80)
	a.fb.centeredText(320, 228, 2, title, colorWhite)
	a.fb.centeredText(320, 262, 1, truncateText(subtitle, 48), colorMuted)
	a.fb.rect(190, 306, 260, 4, colorCard)
	a.fb.rect(190, 306, 172, 4, colorOrange)
	a.fb.present()
}

func wrapText(value string, max int) []string {
	words := strings.Fields(value)
	if len(words) == 0 {
		return nil
	}
	result, line := []string{}, ""
	for _, word := range words {
		candidate := word
		if line != "" {
			candidate = line + " " + word
		}
		if len([]rune(candidate)) > max {
			if line != "" {
				result = append(result, line)
			}
			line = truncateText(word, max)
		} else {
			line = candidate
		}
	}
	if line != "" {
		result = append(result, line)
	}
	return result
}

func truncateTailText(value string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= maxRunes {
		return value
	}
	return "..." + string(runes[len(runes)-maxRunes+3:])
}

func integerText(value int) string { return fmtInt(value) }
func fmtInt(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
func countChannels(c *catalog) string {
	if c == nil {
		return "0"
	}
	return integerText(len(c.channels))
}
func valueOr(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
func mapValue(value, expected, yes, no string) string {
	if value == expected {
		return yes
	}
	return no
}
