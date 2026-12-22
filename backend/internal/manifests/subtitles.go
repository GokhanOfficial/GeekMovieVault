package manifests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"geekmovievault/internal/config"
)

const (
	subtitleFetchTimeout = 8 * time.Second
	maxSubtitleListBytes = 2 << 20 // 2 MiB
	maxSubtitleTracks    = 24
)

// SubtitleQuery names one title or episode to fetch subtitles for across
// Stremio subtitle addons.
type SubtitleQuery struct {
	// MediaType is the vault media type ("movie" | "serie" | "anime").
	MediaType string
	// IMDbID is the "tt..." identifier expected by Stremio subtitle addons.
	IMDbID string
	// Season and Episode are positive for series/anime episodes and 0 for films.
	Season  int
	Episode int
}

// SubtitleTrack is one upstream subtitle track returned by a Stremio addon.
//
// URL is strictly server-side (`json:"-"`): subtitle addons such as SubPool
// embed auth tokens inside subtitle URLs, so the browser only ever receives a
// same-origin signed proxy URL under /api/stream/subtitle.
type SubtitleTrack struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	SrcLang string `json:"srclang"`
	Label   string `json:"label"`
	Release string `json:"release"`
	Source  string `json:"source"`
	URL     string `json:"-"`
}

// SubtitleClient fetches subtitle lists from enabled Stremio subtitle manifests
// using the manifest host policy (SSRF + redirect guard).
type SubtitleClient struct {
	http  *http.Client
	urlOK func(string) error
}

// NewSubtitleClient builds a SubtitleClient governed by cfg's manifest host policy.
func NewSubtitleClient(cfg *config.Config, opts ...Option) *SubtitleClient {
	if cfg == nil {
		cfg = &config.Config{}
	}
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	client := o.httpClient
	if client == nil {
		client = &http.Client{}
	}
	sc := &SubtitleClient{
		http:  client,
		urlOK: cfg.ValidateManifestURL,
	}
	sc.http.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return sc.urlOK(req.URL.String())
	}
	return sc
}

// FetchAll queries every given manifest concurrently for subtitles matching q,
// deduplicates by upstream URL, skips broken/404/non-JSON addons gracefully,
// and orders Turkish first, then English, then other languages.
func (c *SubtitleClient) FetchAll(ctx context.Context, entries []Entry, q SubtitleQuery) []SubtitleTrack {
	return c.FetchProgress(ctx, entries, q, 0, nil)
}

// FetchProgress publishes at most one nonempty partial list after soft.
// The return value always includes all finished addons in stable order.
func (c *SubtitleClient) FetchProgress(ctx context.Context, entries []Entry, q SubtitleQuery, soft time.Duration, publish func([]SubtitleTrack)) []SubtitleTrack {
	imdb := strings.TrimSpace(q.IMDbID)
	if imdb == "" || len(entries) == 0 {
		return []SubtitleTrack{}
	}
	stremioType := stremioSubtitleType(q.MediaType)
	resourceID := imdb
	if stremioType == "series" && q.Season > 0 && q.Episode > 0 {
		resourceID = fmt.Sprintf("%s:%d:%d", imdb, q.Season, q.Episode)
	}

	type result struct {
		idx    int
		tracks []SubtitleTrack
	}
	results := make([][]SubtitleTrack, len(entries))
	completed := make(chan result, len(entries))
	pending := 0
	timer := time.NewTimer(soft)
	defer timer.Stop()
	for i, entry := range entries {
		if !entry.Enabled || !entry.HasSubtitles {
			continue
		}
		base, err := BaseURL(entry.URL)
		if err != nil {
			continue
		}
		label := strings.TrimSpace(entry.Label)
		if label == "" {
			label = hostOf(entry.URL)
		}
		pending++
		go func(idx int, baseURL, sourceLabel string) {

			tracks := c.fetchOne(ctx, baseURL, sourceLabel, stremioType, resourceID)
			completed <- result{idx, tracks}
		}(i, base, label)
	}
	expired, nonempty := false, false
	for pending > 0 {
		select {
		case <-timer.C:
			expired = true
		case r := <-completed:
			results[r.idx] = r.tracks
			nonempty = nonempty || len(r.tracks) > 0
			pending--
		case <-ctx.Done():
			return mergeSubtitles(results)
		}
		if pending > 0 && expired && nonempty && publish != nil {
			publish(mergeSubtitles(results))
			publish = nil
		}
	}
	return mergeSubtitles(results)
}
func mergeSubtitles(results [][]SubtitleTrack) []SubtitleTrack {

	seen := make(map[string]bool)
	var all []SubtitleTrack
	for _, r := range results {
		for _, t := range r {
			if seen[t.URL] {
				continue
			}
			seen[t.URL] = true
			all = append(all, t)
		}
	}

	sort.SliceStable(all, func(i, j int) bool {
		ri, rj := subtitleLangRank(all[i].SrcLang), subtitleLangRank(all[j].SrcLang)
		if ri != rj {
			return ri < rj
		}
		return all[i].Source < all[j].Source
	})
	if len(all) > maxSubtitleTracks {
		all = all[:maxSubtitleTracks]
	}
	if all == nil {
		return []SubtitleTrack{}
	}
	return all
}

func (c *SubtitleClient) fetchOne(ctx context.Context, baseURL, sourceLabel, stremioType, resourceID string) []SubtitleTrack {
	fctx, cancel := context.WithTimeout(ctx, subtitleFetchTimeout)
	defer cancel()

	// Do NOT path-escape the colon in tt123:1:1 — Stremio subtitle addons expect
	// /subtitles/series/tt0903747:1:1.json (or %3A); literal colon is universally
	// supported and keeps the path canonical.
	endpoint := fmt.Sprintf("%s/subtitles/%s/%s.json", strings.TrimRight(baseURL, "/"), stremioType, resourceID)
	if err := c.urlOK(endpoint); err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubtitleListBytes+1))
	if err != nil || len(body) > maxSubtitleListBytes {
		return nil
	}

	var doc struct {
		Subtitles []struct {
			ID      string `json:"id"`
			URL     string `json:"url"`
			Lang    string `json:"lang"`
			Label   string `json:"label"`
			Release string `json:"release"`
		} `json:"subtitles"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil
	}

	perLangCount := make(map[string]int)
	out := make([]SubtitleTrack, 0, len(doc.Subtitles))
	for _, s := range doc.Subtitles {
		rawURL := strings.TrimSpace(s.URL)
		if rawURL == "" {
			continue
		}
		if isQuotaLimitedSubtitle(s.ID, s.Label) {
			continue
		}
		if err := c.urlOK(rawURL); err != nil {
			continue
		}
		srclang, langLabel := normalizeSubtitleLang(s.Lang)
		perLangCount[srclang]++
		label := formatSubtitleLabel(langLabel, perLangCount[srclang], sourceLabel, s.ID, s.Label)
		out = append(out, SubtitleTrack{
			ID:      strings.TrimSpace(s.ID),
			Lang:    strings.TrimSpace(s.Lang),
			SrcLang: srclang,
			Label:   label,
			Release: subtitleRelease(s.Release, s.Label, s.ID),
			Source:  sourceLabel,
			URL:     rawURL,
		})
	}
	return out
}

// isQuotaLimitedSubtitle reports whether an upstream subtitle entry consumes a
// limited daily download quota (e.g. SubPool's "[OpenSubtitles] Uses 1 download"
// tracks). Those entries are excluded so daily download credits are never burned.
func isQuotaLimitedSubtitle(id, label string) bool {
	combined := strings.ToLower(id + " " + label)
	for _, marker := range []string{
		"uses 1 download",
		"uses a download",
		"uses download",
		"daily limit",
		"download limit",
		"quota",
	} {
		if strings.Contains(combined, marker) {
			return true
		}
	}
	return false
}

// formatSubtitleLabel builds a human-readable track label. When an addon like
// SubPool supplies rich provider/release metadata in label/id (e.g.
// "[AltyazıDB] ✓ Free | Release.Name"), that detail is kept concisely; otherwise
// it falls back to "Türkçe #N · Source".
func formatSubtitleLabel(langLabel string, index int, sourceLabel, rawID, rawLabel string) string {
	detail := extractSubtitleDetail(rawLabel)
	if detail == "" && strings.Contains(rawID, "[") && strings.Contains(rawID, "]") {
		detail = extractSubtitleDetail(rawID)
	}
	if detail != "" {
		return fmt.Sprintf("%s · %s", langLabel, detail)
	}
	label := langLabel
	if index > 1 {
		label = fmt.Sprintf("%s #%d", langLabel, index)
	}
	if sourceLabel != "" {
		label = fmt.Sprintf("%s · %s", label, sourceLabel)
	}
	return label
}

func extractSubtitleDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip quota/free badges and collapse whitespace/separators.
	for _, noise := range []string{"✓ Free", "✓Free", "Free ·", "· Free"} {
		s = strings.ReplaceAll(s, noise, "")
	}
	s = strings.ReplaceAll(s, "|", "·")
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	cleaned := strings.Join(fields, " ")
	cleaned = strings.ReplaceAll(cleaned, "· ·", "·")
	cleaned = strings.Trim(cleaned, " ·-")
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) > 64 {
		cleaned = string(runes[:61]) + "..."
	}
	return cleaned
}

func stremioSubtitleType(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "serie", "series", "anime", "tv":
		return "series"
	default:
		return "movie"
	}
}

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func subtitleLangRank(srclang string) int {
	switch strings.ToLower(srclang) {
	case "tr":
		return 0
	case "en":
		return 1
	default:
		return 2
	}
}

// normalizeSubtitleLang maps Stremio ISO-639-2/1 language tags (e.g. "tur",
// "eng", "tr", "en", "turkish") to a BCP-47 srclang code and a Turkish display
// label.
func normalizeSubtitleLang(raw string) (srclang string, label string) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "tr", "tur", "turkish", "türkçe":
		return "tr", "Türkçe"
	case "en", "eng", "english", "ingilizce":
		return "en", "İngilizce"
	case "de", "deu", "ger", "german":
		return "de", "Almanca"
	case "fr", "fra", "fre", "french":
		return "fr", "Fransızca"
	case "es", "spa", "spanish":
		return "es", "İspanyolca"
	case "it", "ita", "italian":
		return "it", "İtalyanca"
	case "pt", "por", "portuguese", "pob":
		return "pt", "Portekizce"
	case "ru", "rus", "russian":
		return "ru", "Rusça"
	case "ja", "jpn", "japanese":
		return "ja", "Japonca"
	case "ko", "kor", "korean":
		return "ko", "Korece"
	case "ar", "ara", "arabic":
		return "ar", "Arapça"
	case "":
		return "und", "Altyazı"
	default:
		code := lower
		if len(code) > 8 {
			code = code[:8]
		}
		return code, strings.ToUpper(code)
	}
}

// srtTimestampRe matches SubRip cue timing lines ("00:01:23,456 --> 00:01:25,789").
var srtTimestampRe = regexp.MustCompile(`^(\d{1,2}:\d{2}:\d{2}),(\d{3})(\s*-->\s*)(\d{1,2}:\d{2}:\d{2}),(\d{3})(.*)$`)
var vttTimestampRe = regexp.MustCompile(`^\d{1,2}:\d{2}(?::\d{2})?\.\d{3}\s*-->\s*\d{1,2}:\d{2}(?::\d{2})?\.\d{3}`)
var assOverrideTagRe = regexp.MustCompile(`\{\\[^}]*\}`)
var subFormattingTagRe = regexp.MustCompile(`(?i)</?(?:font|b|i|u|s|c|span|div|br)(?:\s[^>]*)?>`)
var assDialogueRe = regexp.MustCompile(`^Dialogue:\s*[^,]*,(\d+:\d{2}:\d{2}\.\d{1,3}),(\d+:\d{2}:\d{2}\.\d{1,3}),[^,]*,[^,]*,[^,]*,[^,]*,[^,]*,[^,]*,(.*)$`)

// cleanCueText strips ASS/SSA override blocks ({\c&H...}, {\k42}, {\an8}, ...)
// and HTML formatting tags (<font ...>, <i>, etc.) that HTML5/ArtPlayer with
// escape=true would otherwise render literally on screen.
func cleanCueText(line string) string {
	cleaned := assOverrideTagRe.ReplaceAllString(line, "")
	cleaned = strings.ReplaceAll(cleaned, `\N`, "\n")
	cleaned = strings.ReplaceAll(cleaned, `\n`, "\n")
	cleaned = strings.ReplaceAll(cleaned, `\h`, " ")
	cleaned = subFormattingTagRe.ReplaceAllString(cleaned, "")
	return cleaned
}

func normalizeASSTimestamp(ts string) string {
	parts := strings.SplitN(strings.TrimSpace(ts), ".", 2)
	if len(parts) != 2 {
		return padHour(ts) + ".000"
	}
	frac := parts[1]
	for len(frac) < 3 {
		frac += "0"
	}
	if len(frac) > 3 {
		frac = frac[:3]
	}
	return padHour(parts[0]) + "." + frac
}

func convertASSToWebVTT(text string) []byte {
	var b strings.Builder
	b.Grow(len(text))
	b.WriteString("WEBVTT\n\n")
	for _, rawLine := range strings.Split(text, "\n") {
		m := assDialogueRe.FindStringSubmatch(strings.TrimSpace(rawLine))
		if m == nil {
			continue
		}
		cue := strings.TrimSpace(cleanCueText(m[3]))
		if cue == "" {
			continue
		}
		b.WriteString(normalizeASSTimestamp(m[1]))
		b.WriteString(" --> ")
		b.WriteString(normalizeASSTimestamp(m[2]))
		b.WriteByte('\n')
		b.WriteString(cue)
		b.WriteString("\n\n")
	}
	return []byte(b.String())
}

// SRTToWebVTT converts a SubRip (.srt), ASS/SSA (.ass), or WebVTT (.vtt)
// subtitle document to clean UTF-8 WebVTT suitable for an HTML5 <track> or
// ArtPlayer overlay, stripping raw ASS override tags and HTML font tags.
//
// Turkish .srt files in the wild are frequently encoded in Windows-1254 (CP1254)
// rather than UTF-8; invalid UTF-8 input is decoded through Windows-1254 so
// Turkish characters (ğ, ş, ı, İ, ö, ü, ç) render cleanly.
func SRTToWebVTT(raw []byte) []byte {
	// Strip UTF-8 BOM if present.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var text string
	if utf8.Valid(raw) {
		text = string(raw)
	} else {
		text = decodeWindows1254(raw)
	}

	// Normalise line endings to LF.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	trimmed := strings.TrimLeft(text, " \t\n")
	if strings.HasPrefix(trimmed, "[Script Info]") || strings.Contains(trimmed, "\nDialogue:") {
		return convertASSToWebVTT(trimmed)
	}

	var b strings.Builder
	b.Grow(len(text) + 16)
	isVTT := strings.HasPrefix(trimmed, "WEBVTT")
	if !isVTT {
		b.WriteString("WEBVTT\n\n")
	}

	src := text
	if isVTT {
		src = trimmed
	}
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if isVTT && i == 0 {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		trimmedLine := strings.TrimSpace(line)
		if m := srtTimestampRe.FindStringSubmatch(trimmedLine); m != nil {
			b.WriteString(padHour(m[1]))
			b.WriteByte('.')
			b.WriteString(m[2])
			b.WriteString(m[3])
			b.WriteString(padHour(m[4]))
			b.WriteByte('.')
			b.WriteString(m[5])
			b.WriteString(m[6])
			b.WriteByte('\n')
			continue
		}
		if vttTimestampRe.MatchString(trimmedLine) {
			b.WriteString(line)
			b.WriteByte('\n')
			continue
		}
		b.WriteString(cleanCueText(line))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func padHour(ts string) string {
	if len(ts) == 7 && ts[1] == ':' {
		return "0" + ts
	}
	return ts
}

// windows1254High maps bytes 0x80..0xFF to Unicode code points for CP1254 (Turkish).
var windows1254High = [128]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0xFFFD, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0xFFFD, 0x0178,
	0x00A0, 0x00A1, 0x00A2, 0x00A3, 0x00A4, 0x00A5, 0x00A6, 0x00A7,
	0x00A8, 0x00A9, 0x00AA, 0x00AB, 0x00AC, 0x00AD, 0x00AE, 0x00AF,
	0x00B0, 0x00B1, 0x00B2, 0x00B3, 0x00B4, 0x00B5, 0x00B6, 0x00B7,
	0x00B8, 0x00B9, 0x00BA, 0x00BB, 0x00BC, 0x00BD, 0x00BE, 0x00BF,
	0x00C0, 0x00C1, 0x00C2, 0x00C3, 0x00C4, 0x00C5, 0x00C6, 0x00C7,
	0x00C8, 0x00C9, 0x00CA, 0x00CB, 0x00CC, 0x00CD, 0x00CE, 0x00CF,
	0x011E, 0x00D1, 0x00D2, 0x00D3, 0x00D4, 0x00D5, 0x00D6, 0x00D7,
	0x00D8, 0x00D9, 0x00DA, 0x00DB, 0x00DC, 0x0130, 0x015E, 0x00DF,
	0x00E0, 0x00E1, 0x00E2, 0x00E3, 0x00E4, 0x00E5, 0x00E6, 0x00E7,
	0x00E8, 0x00E9, 0x00EA, 0x00EB, 0x00EC, 0x00ED, 0x00EE, 0x00EF,
	0x011F, 0x00F1, 0x00F2, 0x00F3, 0x00F4, 0x00F5, 0x00F6, 0x00F7,
	0x00F8, 0x00F9, 0x00FA, 0x00FB, 0x00FC, 0x0131, 0x015F, 0x00FF,
}

func decodeWindows1254(raw []byte) string {
	var b strings.Builder
	b.Grow(len(raw) * 2)
	for _, ch := range raw {
		if ch < 0x80 {
			b.WriteByte(ch)
		} else {
			b.WriteRune(windows1254High[ch-0x80])
		}
	}
	return b.String()
}

// Keep the release independent of the shortened display label. Some addons
// put the provider badge and release in the ID instead of the label.
func subtitleRelease(release, label, id string) string {
	name := strings.TrimSpace(release)
	if name == "" {
		name = strings.TrimSpace(label)
		if name == "" && strings.HasPrefix(id, "[") {
			name = id
		}
		if _, detail, ok := strings.Cut(name, "|"); ok {
			name = detail
		} else if strings.HasPrefix(name, "[") {
			_, name, _ = strings.Cut(name, "]")
		}
		name = strings.TrimSpace(name)
		name = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(name, "✓ Free"), "✓Free"))
	}
	runes := []rune(name)
	return string(runes[:min(len(runes), 255)])
}
