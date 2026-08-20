package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type appPaths struct {
	appDir     string
	dataDir    string
	runDir     string
	settings   string
	favorites  string
	streams    string
	logical    string
	meta       string
	request    string
	candidates string
	resume     string
	quit       string
	notice     string
	action     string
	log        string
	sources    string
	playlists  string
}

func newAppPaths(appDir string) appPaths {
	runDir := os.Getenv("POCKETTV_RUN_DIR")
	if runDir == "" {
		runDir = "/tmp/pockettv"
	}
	dataDir := filepath.Join(appDir, "data")
	catalogDir := filepath.Join(dataDir, "catalog")
	return appPaths{
		appDir: appDir, dataDir: dataDir, runDir: runDir,
		settings:   filepath.Join(dataDir, "settings.conf"),
		favorites:  filepath.Join(dataDir, "favorites.tsv"),
		streams:    filepath.Join(catalogDir, "global.streams.tsv"),
		logical:    filepath.Join(catalogDir, "global.logical.tsv"),
		meta:       filepath.Join(catalogDir, "meta.conf"),
		request:    filepath.Join(runDir, "play.req"),
		candidates: filepath.Join(runDir, "play.candidates.tsv"),
		resume:     filepath.Join(dataDir, "resume.ctx"),
		quit:       filepath.Join(runDir, "quit"),
		notice:     filepath.Join(runDir, "notice"),
		action:     filepath.Join(runDir, "ui.action"),
		log:        filepath.Join(dataDir, "pockettv.log"),
		sources:    filepath.Join(dataDir, "sources.txt"),
		playlists:  filepath.Join(dataDir, "playlists"),
	}
}

func (p appPaths) ensure() error {
	if err := os.MkdirAll(p.dataDir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(p.runDir, 0755); err != nil {
		return err
	}
	return os.MkdirAll(p.playlists, 0755)
}

func (p appPaths) playlistCache(index int) string {
	return filepath.Join(p.playlists, strconv.Itoa(index)+".tsv")
}

func (p appPaths) playlistMarker(index int) string {
	return filepath.Join(p.playlists, strconv.Itoa(index)+".url")
}

type settings map[string]string

func defaultSettings() settings {
	return settings{
		"flip": "1", "letterbox": "1", "stream_profile": "auto",
		"auto_fallback": "1", "low_power_filter": "0", "cache_minutes": "360",
	}
}

func loadSettings(path string) settings {
	result := defaultSettings()
	for _, line := range readLines(path) {
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) != "" {
			result[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return result
}

func saveSettings(path string, values settings) error {
	keys := []string{"flip", "letterbox", "low_power_filter", "cache_minutes", "stream_profile", "auto_fallback"}
	var b strings.Builder
	for _, key := range keys {
		if value, ok := values[key]; ok {
			fmt.Fprintf(&b, "%s=%s\n", key, value)
		}
	}
	return atomicWrite(path, []byte(b.String()), 0644)
}

type stream struct {
	line                                             int
	url, name, group, referer, userAgent, id, origin string
}

func (s stream) tsv() string {
	values := []string{s.url, s.name, s.group, s.referer, s.userAgent, s.id, s.origin}
	for i := range values {
		values[i] = cleanField(values[i])
	}
	return strings.Join(values, "\t")
}

type channel struct {
	streamLine int
	name       string
	id         string
}

type catalog struct {
	channels       []channel
	streams        []stream
	streamRowsByID map[string][]int
	channelByID    map[string]int
	channelByLine  map[int]int
	channelByURL   map[string]int
}

func loadCatalog(paths appPaths) (*catalog, error) {
	streams, err := loadStreams(paths.streams)
	if err != nil {
		return nil, err
	}
	channels, err := loadChannels(paths.logical)
	if err != nil {
		return nil, err
	}
	if len(streams) == 0 || len(channels) == 0 {
		return nil, errors.New("channel database is empty")
	}
	return buildCatalog(streams, channels), nil
}

func buildCatalog(streams []stream, channels []channel) *catalog {
	c := &catalog{
		channels: channels, streams: streams,
		streamRowsByID: make(map[string][]int), channelByID: make(map[string]int),
		channelByLine: make(map[int]int), channelByURL: make(map[string]int),
	}
	for i := range c.streams {
		s := &c.streams[i]
		if s.id != "" {
			c.streamRowsByID[s.id] = append(c.streamRowsByID[s.id], i)
		}
	}
	for i := range c.channels {
		ch := &c.channels[i]
		c.channelByLine[ch.streamLine] = i
		if ch.id != "" {
			if _, exists := c.channelByID[ch.id]; !exists {
				c.channelByID[ch.id] = i
			}
		}
		if s := c.streamForChannel(ch); s != nil && s.url != "" {
			c.channelByURL[s.url] = i
		}
	}
	return c
}

// loadCustomCatalog builds the same logical one-row-per-channel view used by
// the global catalog from a parsed M3U TSV. Custom favorites deliberately use
// exact URL identity (blank channel id) so unrelated playlists cannot collide.
func loadCustomCatalog(path string) (*catalog, error) {
	streams, err := loadStreams(path)
	if err != nil {
		return nil, err
	}
	if len(streams) == 0 {
		return nil, errors.New("custom playlist is empty")
	}
	type choice struct {
		streamLine int
		name       string
		rank       int
	}
	best := make(map[string]choice)
	for i := range streams {
		s := &streams[i]
		name := streamDisplayName(*s)
		key := "ID:" + s.id
		if s.id == "" {
			key = "NAME:" + normalizeSearch(name)
		}
		candidate := choice{streamLine: s.line, name: name, rank: resolutionRank(s.name)}
		if current, ok := best[key]; !ok || candidate.rank < current.rank {
			best[key] = candidate
		}
	}
	channels := make([]channel, 0, len(best))
	for _, selected := range best {
		channels = append(channels, channel{streamLine: selected.streamLine, name: selected.name})
	}
	sort.SliceStable(channels, func(i, j int) bool {
		return normalizeSearch(channels[i].name) < normalizeSearch(channels[j].name)
	})
	return buildCatalog(streams, channels), nil
}

func streamDisplayName(s stream) string {
	name := strings.TrimSpace(s.name)
	if name == "" {
		name = strings.TrimSpace(s.id)
	}
	if name == "" {
		name = strings.TrimSpace(s.url)
	}
	for _, suffix := range []string{"(360p)", "(480p)", "(576p)", "(720p)", "(900p)", "(1080p)", "(1440p)", "(2160p)", "(4K)"} {
		name = strings.ReplaceAll(name, " "+suffix, "")
	}
	return strings.TrimSpace(name)
}

func fallbackCatalogForFavorite(fav favorite) (*catalog, *channel) {
	s := stream{line: 1, url: fav.url, name: fav.name, id: fav.id}
	ch := channel{streamLine: 1, name: fav.name, id: fav.id}
	c := buildCatalog([]stream{s}, []channel{ch})
	return c, &c.channels[0]
}

func loadStreams(path string) ([]stream, error) {
	lines, err := scanLines(path)
	if err != nil {
		return nil, err
	}
	result := make([]stream, 0, len(lines))
	for i, line := range lines {
		parts := splitTSV(line, 7)
		if strings.TrimSpace(parts[0]) == "" {
			continue
		}
		result = append(result, stream{line: i + 1, url: parts[0], name: parts[1], group: parts[2], referer: parts[3], userAgent: parts[4], id: parts[5], origin: parts[6]})
	}
	return result, nil
}

func loadChannels(path string) ([]channel, error) {
	lines, err := scanLines(path)
	if err != nil {
		return nil, err
	}
	result := make([]channel, 0, len(lines))
	for _, line := range lines {
		parts := splitTSV(line, 3)
		streamLine, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || streamLine < 1 || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		result = append(result, channel{streamLine: streamLine, name: strings.TrimSpace(parts[1]), id: strings.TrimSpace(parts[2])})
	}
	return result, nil
}

func (c *catalog) streamForChannel(ch *channel) *stream {
	if ch == nil {
		return nil
	}
	// Stream files are normally dense and line-addressed. Fall back to a scan
	// for defensive compatibility with a hand-edited catalog.
	if i := ch.streamLine - 1; i >= 0 && i < len(c.streams) && c.streams[i].line == ch.streamLine {
		return &c.streams[i]
	}
	for i := range c.streams {
		if c.streams[i].line == ch.streamLine {
			return &c.streams[i]
		}
	}
	return nil
}

func (c *catalog) buildCandidates(ch *channel) []stream {
	selected := c.streamForChannel(ch)
	if selected == nil {
		return nil
	}
	result := []stream{*selected}
	if selected.id == "" {
		return result
	}
	rows := append([]int(nil), c.streamRowsByID[selected.id]...)
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := c.streams[rows[i]], c.streams[rows[j]]
		ra, rb := resolutionRank(a.name), resolutionRank(b.name)
		if ra == rb {
			return a.line < b.line
		}
		return ra < rb
	})
	for _, row := range rows {
		s := c.streams[row]
		if s.line == selected.line {
			continue
		}
		result = append(result, s)
		if len(result) == 3 {
			break
		}
	}
	return result
}

func resolutionRank(name string) int {
	for _, entry := range []struct {
		marker string
		rank   int
	}{
		{"(360p)", 360}, {"(480p)", 480}, {"(576p)", 576}, {"(720p)", 720},
		{"(900p)", 900}, {"(1080p)", 1080}, {"(1440p)", 1440}, {"(2160p)", 2160}, {"(4K)", 2160},
	} {
		if strings.Contains(strings.ToUpper(name), strings.ToUpper(entry.marker)) {
			return entry.rank
		}
	}
	return 5000
}

func (c *catalog) search(query string, limit int) []*channel {
	needle := normalizeSearch(query)
	if needle == "" {
		return nil
	}
	result := make([]*channel, 0, 32)
	for i := range c.channels {
		if strings.Contains(normalizeSearch(c.channels[i].name), needle) {
			result = append(result, &c.channels[i])
			if limit > 0 && len(result) >= limit {
				break
			}
		}
	}
	return result
}

type favorite struct{ id, name, url string }

type playlistSource struct{ label, url string }

func loadPlaylistSources(path string) []playlistSource {
	result := []playlistSource{}
	seen := make(map[string]bool)
	for _, line := range readLines(path) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		label, address, ok := strings.Cut(line, "|")
		label, address = cleanField(label), strings.TrimSpace(address)
		if !ok || label == "" || address == "" || seen[address] {
			continue
		}
		seen[address] = true
		result = append(result, playlistSource{label: label, url: address})
	}
	return result
}

func savePlaylistSources(path string, sources []playlistSource) error {
	var b strings.Builder
	for _, source := range sources {
		fmt.Fprintf(&b, "%s|%s\n", strings.ReplaceAll(cleanField(source.label), "|", "-"), cleanField(source.url))
	}
	return atomicWrite(path, []byte(b.String()), 0644)
}

func loadFavorites(path string) []favorite {
	result := []favorite{}
	seen := make(map[string]bool)
	for _, line := range readLines(path) {
		parts := splitTSV(line, 3)
		if parts[1] == "" || parts[2] == "" {
			continue
		}
		key := "U:" + parts[2]
		if parts[0] != "" {
			key = "I:" + parts[0]
		}
		if !seen[key] {
			seen[key] = true
			result = append(result, favorite{id: parts[0], name: parts[1], url: parts[2]})
		}
	}
	return result
}

func saveFavorites(path string, favorites []favorite) error {
	var b strings.Builder
	for _, fav := range favorites {
		fmt.Fprintf(&b, "%s\t%s\t%s\n", cleanField(fav.id), cleanField(fav.name), cleanField(fav.url))
	}
	return atomicWrite(path, []byte(b.String()), 0644)
}

func favoriteIndexForChannel(favorites []favorite, ch *channel, representative *stream) int {
	if ch == nil {
		return -1
	}
	for i, fav := range favorites {
		if ch.id != "" && fav.id == ch.id {
			return i
		}
		if ch.id == "" && representative != nil && fav.id == "" && fav.url == representative.url {
			return i
		}
	}
	return -1
}

func (c *catalog) resolveFavorite(fav favorite) *channel {
	if fav.id != "" {
		if i, ok := c.channelByID[fav.id]; ok {
			return &c.channels[i]
		}
	}
	if i, ok := c.channelByURL[fav.url]; ok {
		return &c.channels[i]
	}
	// Records without an id deliberately use exact URL identity. This keeps a
	// favorite from a custom playlist from being silently replaced by an
	// unrelated global channel that merely has the same display name.
	if fav.id == "" {
		return nil
	}
	normalized := normalizeSearch(fav.name)
	for i := range c.channels {
		if normalizeSearch(c.channels[i].name) == normalized {
			return &c.channels[i]
		}
	}
	return nil
}

func writePlayback(paths appPaths, c *catalog, ch *channel, view, query string) error {
	candidates := c.buildCandidates(ch)
	if len(candidates) == 0 {
		return errors.New("no stream candidates")
	}
	var rows strings.Builder
	for _, candidate := range candidates {
		rows.WriteString(candidate.tsv())
		rows.WriteByte('\n')
	}
	if err := atomicWrite(paths.candidates, []byte(rows.String()), 0644); err != nil {
		return err
	}
	resume := "mode=" + cleanConfig(view) + "\n"
	if query != "" {
		resume += "value=" + cleanConfig(query) + "\n"
	}
	if err := atomicWrite(paths.resume, []byte(resume), 0644); err != nil {
		return err
	}
	return atomicWrite(paths.request, []byte(cleanField(ch.name)+"\n"), 0644)
}

func readMeta(path string) map[string]string {
	result := make(map[string]string)
	for _, line := range readLines(path) {
		if key, value, ok := strings.Cut(line, "="); ok {
			result[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return result
}

func readLines(path string) []string {
	lines, _ := scanLines(path)
	return lines
}

func scanLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	result := []string{}
	for scanner.Scan() {
		result = append(result, strings.TrimSuffix(scanner.Text(), "\r"))
	}
	return result, scanner.Err()
}

func splitTSV(line string, columns int) []string {
	parts := strings.SplitN(strings.TrimSuffix(line, "\r"), "\t", columns)
	for len(parts) < columns {
		parts = append(parts, "")
	}
	return parts
}

var searchReplacer = strings.NewReplacer(
	"Ç", "C", "Ğ", "G", "İ", "I", "I", "I", "Ö", "O", "Ş", "S", "Ü", "U",
	"Â", "A", "Á", "A", "À", "A", "Ä", "A", "Ã", "A", "Å", "A",
	"É", "E", "È", "E", "Ê", "E", "Ë", "E", "Í", "I", "Ì", "I", "Î", "I", "Ï", "I",
	"Ó", "O", "Ò", "O", "Ô", "O", "Õ", "O", "Ú", "U", "Ù", "U", "Û", "U", "Ñ", "N",
)

func normalizeSearch(value string) string {
	return strings.Join(strings.Fields(searchReplacer.Replace(strings.ToUpper(strings.TrimSpace(value)))), " ")
}

func cleanField(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(value))
}

func cleanConfig(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(value))
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
