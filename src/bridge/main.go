package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type apiChannel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IsNSFW bool   `json:"is_nsfw"`
}

type apiStream struct {
	Channel   string `json:"channel"`
	Feed      string `json:"feed"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Referrer  string `json:"referrer"`
	UserAgent string `json:"user_agent"`
	Quality   string `json:"quality"`
	Label     string `json:"label"`
}

type logicalChannel struct {
	Line int
	Name string
	ID   string
	Rank int
}

func qualityRank(q string) int {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return 5000
	}
	if strings.Contains(q, "4k") || strings.Contains(q, "2160") {
		return 2160
	}
	re := regexp.MustCompile(`([0-9]{3,4})`)
	if m := re.FindStringSubmatch(q); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 5000
}

func cleanTSV(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// catalog builds two device-friendly TSV files from iptv-org's official API:
// stream.tsv  = every playable stream, with canonical channel name
// logical.tsv = one row per logical channel, pointing at its lightest stream
//
// This deliberately separates "channel name" from "stream title". iptv-org's
// channels.json name field is the canonical/full channel name, while
// streams.json title describes an individual stream/feed.
func buildCatalog(channelsPath, streamsPath, streamOut, logicalOut string) error {
	cf, err := os.Open(channelsPath)
	if err != nil {
		return err
	}
	defer cf.Close()

	var channels []apiChannel
	if err := json.NewDecoder(cf).Decode(&channels); err != nil {
		return fmt.Errorf("decode channels: %w", err)
	}
	names := make(map[string]string, len(channels))
	for _, c := range channels {
		if c.ID != "" && c.Name != "" {
			names[c.ID] = cleanTSV(c.Name)
		}
	}

	sf, err := os.Open(streamsPath)
	if err != nil {
		return err
	}
	defer sf.Close()

	out, err := os.Create(streamOut)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(out)

	dec := json.NewDecoder(sf)
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		out.Close()
		return fmt.Errorf("streams.json is not an array")
	}

	logical := make(map[string]logicalChannel)
	order := make([]string, 0, 10000)
	lineNo := 0

	for dec.More() {
		var s apiStream
		if err := dec.Decode(&s); err != nil {
			out.Close()
			return fmt.Errorf("decode stream: %w", err)
		}
		s.URL = cleanTSV(s.URL)
		if s.URL == "" {
			continue
		}

		id := cleanTSV(s.Channel)
		name := names[id]
		if name == "" {
			name = cleanTSV(s.Title)
		}
		if name == "" {
			name = id
		}
		if name == "" {
			name = s.URL
		}

		quality := cleanTSV(s.Quality)
		rowName := name
		if quality != "" {
			rowName += " (" + quality + ")"
		}

		lineNo++
		fmt.Fprintf(bw, "%s\t%s\t\t%s\t%s\t%s\t\n",
			s.URL,
			cleanTSV(rowName),
			cleanTSV(s.Referrer),
			cleanTSV(s.UserAgent),
			id,
		)

		key := id
		if key == "" {
			key = "NAME:" + strings.ToLower(name)
		}
		rank := qualityRank(quality)
		if old, ok := logical[key]; !ok {
			logical[key] = logicalChannel{Line: lineNo, Name: name, ID: id, Rank: rank}
			order = append(order, key)
		} else if rank < old.Rank {
			old.Line = lineNo
			old.Rank = rank
			logical[key] = old
		}
	}
	if _, err := dec.Token(); err != nil {
		out.Close()
		return err
	}
	if err := bw.Flush(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}

	entries := make([]logicalChannel, 0, len(order))
	for _, key := range order {
		entries = append(entries, logical[key])
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a := strings.ToLower(entries[i].Name)
		b := strings.ToLower(entries[j].Name)
		if a == b {
			return entries[i].ID < entries[j].ID
		}
		return a < b
	})

	lf, err := os.Create(logicalOut)
	if err != nil {
		return err
	}
	lw := bufio.NewWriter(lf)
	for _, e := range entries {
		fmt.Fprintf(lw, "%d\t%s\t%s\n", e.Line, cleanTSV(e.Name), cleanTSV(e.ID))
	}
	if err := lw.Flush(); err != nil {
		lf.Close()
		return err
	}
	return lf.Close()
}

type target struct {
	URL       string `json:"u"`
	Referer   string `json:"r,omitempty"`
	UserAgent string `json:"a,omitempty"`
	Origin    string `json:"o,omitempty"`
	Profile   string `json:"p,omitempty"`
}

type variant struct {
	InfoIndex int
	URLIndex  int
	Width     int
	Height    int
	Bandwidth int64
	Codecs    string
}

const (
	defaultUA       = "Mozilla/5.0 (Linux; Miyoo Mini Plus) AppleWebKit/537.36 PocketTV/3.1.1"
	maxManifestSize = 512 * 1024
	proxyBufferSize = 32 * 1024
)

var (
	uriAttr      = regexp.MustCompile(`URI=("[^"]*"|'[^']*')`)
	resRE        = regexp.MustCompile(`RESOLUTION=([0-9]+)x([0-9]+)`)
	bwRE         = regexp.MustCompile(`(?:^|,)BANDWIDTH=([0-9]+)`)
	codecsRE     = regexp.MustCompile(`CODECS="([^"]*)"`)
	proxyBuffers = sync.Pool{New: func() any {
		b := make([]byte, proxyBufferSize)
		return &b
	}}
)

func encodeTarget(t target) string {
	b, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeTarget(s string) (target, error) {
	var t target
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return t, err
	}
	err = json.Unmarshal(b, &t)
	return t, err
}

func localURL(t target, port string) string {
	return "http://127.0.0.1:" + port + "/p/" + encodeTarget(t)
}

func resolved(base *url.URL, raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	return base.ResolveReference(u).String()
}

func rewriteURIAttrs(line string, finalURL *url.URL, parent target, port string) string {
	return uriAttr.ReplaceAllStringFunc(line, func(m string) string {
		q := strings.TrimPrefix(m, "URI=")
		if len(q) < 2 {
			return m
		}
		quote := q[:1]
		raw := q[1 : len(q)-1]
		child := parent
		child.URL = resolved(finalURL, raw)
		return "URI=" + quote + localURL(child, port) + quote
	})
}

func rewriteLine(line string, finalURL *url.URL, parent target, port string) string {
	trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "#") {
		if strings.Contains(line, "URI=") {
			return rewriteURIAttrs(line, finalURL, parent, port)
		}
		return line
	}
	child := parent
	child.URL = resolved(finalURL, trimmed)
	return localURL(child, port)
}

func parseVariant(info string, infoIdx, urlIdx int) variant {
	v := variant{InfoIndex: infoIdx, URLIndex: urlIdx}
	if m := resRE.FindStringSubmatch(info); len(m) == 3 {
		v.Width, _ = strconv.Atoi(m[1])
		v.Height, _ = strconv.Atoi(m[2])
	}
	if m := bwRE.FindStringSubmatch(info); len(m) == 2 {
		v.Bandwidth, _ = strconv.ParseInt(m[1], 10, 64)
	}
	if m := codecsRE.FindStringSubmatch(info); len(m) == 2 {
		v.Codecs = strings.ToLower(m[1])
	}
	return v
}

func variantsFromLines(lines []string) []variant {
	out := make([]variant, 0, 8)
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "#EXT-X-STREAM-INF:") {
			continue
		}
		j := i + 1
		for j < len(lines) {
			n := strings.TrimSpace(lines[j])
			if n == "" {
				j++
				continue
			}
			if strings.HasPrefix(n, "#") {
				// A valid STREAM-INF is followed by a URI. If another tag
				// appears first, leave it alone rather than guessing.
				break
			}
			out = append(out, parseVariant(t, i, j))
			break
		}
	}
	return out
}

func isHEVC(v variant) bool {
	c := v.Codecs
	return strings.Contains(c, "hvc1") || strings.Contains(c, "hev1") || strings.Contains(c, "hevc")
}

func preferNonHEVC(vs []variant) []variant {
	non := make([]variant, 0, len(vs))
	for _, v := range vs {
		if !isHEVC(v) {
			non = append(non, v)
		}
	}
	if len(non) > 0 {
		return non
	}
	return vs
}

func lowerThanOrEqual(v variant, h int) bool {
	return v.Height > 0 && v.Height <= h
}

func chooseVariant(vs []variant, profile string) (variant, bool) {
	if len(vs) == 0 {
		return variant{}, false
	}
	pool := preferNonHEVC(vs)
	profile = strings.ToLower(profile)
	if profile == "" {
		profile = "auto"
	}

	// Unknown dimensions are still usable, but dimensional variants are much
	// easier to rank for a 640x480 software-decoded handheld.
	chooseLowest := func(list []variant) variant {
		best := list[0]
		score := func(v variant) int64 {
			h := v.Height
			if h == 0 {
				h = 10000
			}
			bw := v.Bandwidth
			if bw == 0 {
				bw = 1<<31 - 1
			}
			return int64(h)*1_000_000_000 + bw
		}
		bs := score(best)
		for _, v := range list[1:] {
			s := score(v)
			if s < bs {
				best, bs = v, s
			}
		}
		return best
	}

	chooseBestUnder := func(list []variant, maxH int) (variant, bool) {
		var best variant
		ok := false
		for _, v := range list {
			if !lowerThanOrEqual(v, maxH) {
				continue
			}
			if !ok || v.Height > best.Height || (v.Height == best.Height && v.Bandwidth > 0 && (best.Bandwidth == 0 || v.Bandwidth < best.Bandwidth)) {
				best, ok = v, true
			}
		}
		return best, ok
	}

	switch profile {
	case "safe":
		return chooseLowest(pool), true
	case "quality":
		if v, ok := chooseBestUnder(pool, 720); ok {
			return v, true
		}
		return chooseLowest(pool), true
	case "original":
		return variant{}, false // caller keeps the whole master playlist
	default: // auto: prefer a panel-friendly 480p-or-lower AVC variant.
		if v, ok := chooseBestUnder(pool, 480); ok {
			return v, true
		}
		return chooseLowest(pool), true
	}
}

func rewriteManifest(body []byte, finalURL *url.URL, parent target, port string) []byte {
	raw := strings.ReplaceAll(string(body), "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	vars := variantsFromLines(lines)

	if len(vars) > 0 && strings.ToLower(parent.Profile) != "original" {
		if chosen, ok := chooseVariant(vars, parent.Profile); ok {
			skip := make(map[int]bool, len(vars)*2)
			for _, v := range vars {
				skip[v.InfoIndex] = true
				skip[v.URLIndex] = true
			}
			var out strings.Builder
			for i, line := range lines {
				if i == chosen.InfoIndex {
					out.WriteString(rewriteLine(line, finalURL, parent, port))
					out.WriteByte('\n')
					continue
				}
				if i == chosen.URLIndex {
					out.WriteString(rewriteLine(line, finalURL, parent, port))
					out.WriteByte('\n')
					continue
				}
				if skip[i] {
					continue
				}
				out.WriteString(rewriteLine(line, finalURL, parent, port))
				out.WriteByte('\n')
			}
			log.Printf("HLS profile=%s selected %dx%d bw=%d codecs=%s", parent.Profile, chosen.Width, chosen.Height, chosen.Bandwidth, chosen.Codecs)
			return []byte(out.String())
		}
	}

	var out strings.Builder
	for _, line := range lines {
		out.WriteString(rewriteLine(line, finalURL, parent, port))
		out.WriteByte('\n')
	}
	return []byte(out.String())
}

func isManifest(contentType string, prefix []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "mpegurl") || strings.Contains(ct, "m3u") {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(string(prefix)), "#EXTM3U")
}

func proxyHandler(client *http.Client, port string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		enc := strings.TrimPrefix(r.URL.Path, "/p/")
		t, err := decodeTarget(enc)
		if err != nil {
			http.Error(w, "bad target", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(t.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "unsupported URL", http.StatusBadRequest)
			return
		}

		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, t.URL, nil)
		if err != nil {
			http.Error(w, "request error", http.StatusInternalServerError)
			return
		}
		ua := t.UserAgent
		if ua == "" {
			ua = defaultUA
		}
		req.Header.Set("User-Agent", ua)
		if t.Referer != "" {
			req.Header.Set("Referer", t.Referer)
		}
		if t.Origin != "" {
			req.Header.Set("Origin", t.Origin)
		}
		for _, h := range []string{"Range", "Accept", "If-None-Match", "If-Modified-Since"} {
			if v := r.Header.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}

		resp, err := client.Do(req)
		if err != nil {
			if err == context.Canceled || r.Context().Err() != nil {
				return
			}
			http.Error(w, "upstream: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		br := bufio.NewReaderSize(resp.Body, proxyBufferSize)
		prefix, _ := br.Peek(7)
		ct := resp.Header.Get("Content-Type")

		if isManifest(ct, prefix) {
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				http.Error(w, fmt.Sprintf("upstream HTTP %d", resp.StatusCode), resp.StatusCode)
				return
			}
			all, err := io.ReadAll(io.LimitReader(br, maxManifestSize+1))
			if err != nil {
				http.Error(w, "manifest read", http.StatusBadGateway)
				return
			}
			if len(all) > maxManifestSize {
				log.Printf("manifest rejected size>%d url=%s", maxManifestSize, t.URL)
				http.Error(w, "manifest too large", http.StatusBadGateway)
				return
			}
			rewritten := rewriteManifest(all, resp.Request.URL, t, port)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(rewritten)
			return
		}

		for _, h := range []string{"Content-Type", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag", "Content-Length"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		bufp := proxyBuffers.Get().(*[]byte)
		_, _ = io.CopyBuffer(w, br, *bufp)
		proxyBuffers.Put(bufp)
	}
}

func main() {
	port := flag.String("port", "39099", "local listen port")
	flag.Parse()

	if flag.NArg() > 0 && flag.Arg(0) == "catalog" {
		if flag.NArg() != 5 {
			fmt.Fprintln(os.Stderr, "usage: pockettv-bridge catalog channels.json streams.json streams.tsv logical.tsv")
			os.Exit(2)
		}
		if err := buildCatalog(flag.Arg(1), flag.Arg(2), flag.Arg(3), flag.Arg(4)); err != nil {
			fmt.Fprintln(os.Stderr, "catalog:", err)
			os.Exit(1)
		}
		return
	}

	if flag.NArg() > 0 && flag.Arg(0) == "url" {
		if flag.NArg() < 2 {
			os.Exit(2)
		}
		t := target{URL: flag.Arg(1), Profile: "auto"}
		if flag.NArg() >= 3 {
			t.Referer = flag.Arg(2)
		}
		if flag.NArg() >= 4 {
			t.UserAgent = flag.Arg(3)
		}
		if flag.NArg() >= 5 {
			t.Origin = flag.Arg(4)
		}
		if flag.NArg() >= 6 && flag.Arg(5) != "" {
			t.Profile = flag.Arg(5)
		}
		fmt.Print(localURL(t, *port))
		return
	}

	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, // RTC may be wrong on boot.
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		MaxConnsPerHost:       4,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Transport: tr, Jar: jar, Timeout: 0}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/p/", proxyHandler(client, *port))

	srv := &http.Server{
		Addr:              "127.0.0.1:" + *port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	log.SetOutput(os.Stderr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
