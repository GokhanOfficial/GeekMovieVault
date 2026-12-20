// Package remux provides a pure-remux (zero video/audio re-encoding) engine
// powered by ffmpeg/ffprobe for realtime HLS -> MKV/MP4 downloads and
// MP4/MKV -> multi-audio, multi-subtitle HLS playback.
package remux

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultMaxSessions         = 4
	DefaultMaxSessionDiskBytes = 8 << 30
	DefaultIdleTimeout         = 3 * time.Minute
	DefaultMaxLifetime         = 4 * time.Hour
	DefaultStartupTimeout      = 12 * time.Second
	DefaultReapInterval        = 30 * time.Second
	DefaultProbeTimeout        = 10 * time.Second
	DefaultHLSTimeSeconds      = 4

	downloadCopyBufSize = 64 * 1024
	maxStderrCapture    = 8 * 1024
	startupPollInterval = 50 * time.Millisecond
)

var (
	// ErrAtCapacity indicates the manager has reached MaxSessions.
	ErrAtCapacity = errors.New("remux: concurrent session limit reached")
	// ErrStartupTimeout indicates ffmpeg did not produce an initial playlist and segment in time.
	ErrStartupTimeout = errors.New("remux: timed out waiting for initial HLS output")
	// ErrProcessExited indicates ffmpeg exited before producing initial HLS output.
	ErrProcessExited = errors.New("remux: ffmpeg exited before producing initial HLS output")
	// ErrManagerClosed indicates StartOrGet was called after Shutdown.
	ErrManagerClosed = errors.New("remux: session manager is closed")
)

// Config controls the remux session manager and ffmpeg/ffprobe execution.
type Config struct {
	TempDir             string
	FFmpegPath          string
	FFprobePath         string
	MaxSessions         int
	MaxSessionDiskBytes int64
	IdleTimeout         time.Duration
	MaxLifetime         time.Duration
	StartupTimeout      time.Duration
	ReapInterval        time.Duration
	ProbeTimeout        time.Duration
	URLValidator        func(string) error
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.TempDir) == "" {
		if env := strings.TrimSpace(os.Getenv("REMUX_TEMP_DIR")); env != "" {
			c.TempDir = env
		} else {
			c.TempDir = filepath.Join(os.TempDir(), "gmv-remux")
		}
	}
	if strings.TrimSpace(c.FFmpegPath) == "" {
		c.FFmpegPath = "ffmpeg"
	}
	if strings.TrimSpace(c.FFprobePath) == "" {
		c.FFprobePath = "ffprobe"
	}
	if c.MaxSessions <= 0 {
		c.MaxSessions = DefaultMaxSessions
	}
	if c.MaxSessionDiskBytes <= 0 {
		c.MaxSessionDiskBytes, _ = strconv.ParseInt(strings.TrimSpace(os.Getenv("REMUX_MAX_SESSION_DISK_BYTES")), 10, 64)
		if c.MaxSessionDiskBytes <= 0 {
			c.MaxSessionDiskBytes = DefaultMaxSessionDiskBytes
		}
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = DefaultIdleTimeout
	}
	if c.MaxLifetime <= 0 {
		c.MaxLifetime = DefaultMaxLifetime
	}
	if c.StartupTimeout <= 0 {
		c.StartupTimeout = DefaultStartupTimeout
	}
	if c.ReapInterval <= 0 {
		c.ReapInterval = DefaultReapInterval
	}
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = DefaultProbeTimeout
	}
	return c
}

// AudioTrack describes one audio stream discovered by ffprobe.
type AudioTrack struct {
	StreamIndex int
	AudioIndex  int
	Language    string
	Title       string
	Codec       string
	Channels    int
	Default     bool
}

// SubtitleTrack describes one subtitle stream discovered by ffprobe.
type SubtitleTrack struct {
	StreamIndex   int
	SubtitleIndex int
	Language      string
	Title         string
	Codec         string
	IsText        bool
	Default       bool
}

// HLSSubtitleInput describes a built-in WebVTT subtitle rendition discovered
// from an HLS master playlist (#EXT-X-MEDIA:TYPE=SUBTITLES) so ffmpeg can embed
// it into MKV/MP4 downloads even when ffmpeg's HLS demuxer ignores subtitle
// renditions.
type HLSSubtitleInput struct {
	URL      string
	Language string
	Title    string
	Default  bool
}

// ProbeResult summarizes the streams of a media source.
type ProbeResult struct {
	BitRate              int64
	MajorBrand           string
	FormatName           string
	IsHLS                bool
	HasVideo             bool
	BestVideoIndex       int
	BestVideoStreamIndex int
	VideoWidth           int
	VideoHeight          int
	VideoCodec           string
	Duration             float64
	AudioTracks          []AudioTrack
	SubtitleTracks       []SubtitleTrack
	ExternalHLSSubtitles []HLSSubtitleInput
}

// SubtitleOutput describes a WebVTT subtitle file extracted alongside HLS.
type SubtitleOutput struct {
	Index            int
	SubtitleIndex    int
	Language         string
	Name             string
	VTTFilename      string
	PlaylistFilename string
	Default          bool
}

// IsTextSubtitleCodec reports whether codec is a text subtitle format that can
// be muxed into mov_text (MP4) or converted to WebVTT (HLS) without OCR.
// Bitmap formats such as hdmv_pgs_subtitle and dvd_subtitle return false.
func IsTextSubtitleCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text":
		return true
	default:
		return false
	}
}

// --- Validation & helpers ---

// IsValidSessionID reports whether id is a strict alphanumeric session ID.
func IsValidSessionID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isDigit := c >= '0' && c <= '9'
		isLower := c >= 'a' && c <= 'z'
		isUpper := c >= 'A' && c <= 'Z'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

// IsValidAssetFilename reports whether filename is a safe basename for an HLS
// playlist, media segment, or WebVTT subtitle file inside a session directory.
func IsValidAssetFilename(filename string) bool {
	if filename == "" || len(filename) > 128 {
		return false
	}
	if strings.Contains(filename, "..") || strings.ContainsAny(filename, `/\`) {
		return false
	}
	if filepath.Base(filename) != filename || path.Base(filename) != filename {
		return false
	}
	for i := 0; i < len(filename); i++ {
		c := filename[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	switch strings.ToLower(path.Ext(filename)) {
	case ".m3u8", ".ts", ".m4s", ".vtt":
		return true
	default:
		return false
	}
}

func contentTypeForAsset(filename string) string {
	switch strings.ToLower(path.Ext(filename)) {
	case ".m3u8":
		return "application/vnd.apple.mpegurl; charset=utf-8"
	case ".ts":
		return "video/mp2t"
	case ".m4s":
		return "video/iso.segment"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func hasInitialHLSOutput(dir string) bool {
	masterInfo, err := os.Stat(filepath.Join(dir, "master.m3u8"))
	if err != nil || masterInfo.Size() == 0 {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(path.Ext(entry.Name()))
		if ext == ".ts" || ext == ".m4s" {
			if info, err := entry.Info(); err == nil && info.Size() > 0 {
				return true
			}
		}
	}
	return false
}

func sweepStaleSessionDirs(tempDir string) {
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if !IsValidSessionID(entry.Name()) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(tempDir, entry.Name()))
	}
}

func generateSessionID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func httpInputArgs(headers map[string]string) []string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var userAgent string
	var hdrBuf strings.Builder

	for _, k := range keys {
		cleanKey := stripCRLF(strings.TrimSpace(k))
		cleanVal := stripCRLF(strings.TrimSpace(headers[k]))
		if cleanKey == "" || cleanVal == "" {
			continue
		}
		if strings.EqualFold(cleanKey, "User-Agent") {
			userAgent = cleanVal
			continue
		}
		hdrBuf.WriteString(cleanKey)
		hdrBuf.WriteString(": ")
		hdrBuf.WriteString(cleanVal)
		hdrBuf.WriteString("\r\n")
	}

	var args []string
	if userAgent != "" {
		args = append(args, "-user_agent", userAgent)
	}
	if hdrBuf.Len() > 0 {
		args = append(args, "-headers", hdrBuf.String())
	}
	return args
}

func newProcessGroupCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the entire process group so child processes never linger.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func stripCRLF(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

func tagFold(tags map[string]string, key string) string {
	for k, v := range tags {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func parseBitrate(raw string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func normalizeLang(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "und"
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteByte(c)
		}
	}
	norm := b.String()
	switch norm {
	case "", "und", "unk", "unknown", "none", "null", "na", "n-a", "zxx":
		return "und"
	}
	return norm
}

var langDisplayNames = map[string]string{
	"tr":  "Turkish",
	"tur": "Turkish",
	"en":  "English",
	"eng": "English",
	"de":  "German",
	"deu": "German",
	"ger": "German",
	"fr":  "French",
	"fra": "French",
	"fre": "French",
	"es":  "Spanish",
	"spa": "Spanish",
	"it":  "Italian",
	"ita": "Italian",
	"ru":  "Russian",
	"rus": "Russian",
	"ja":  "Japanese",
	"jpn": "Japanese",
	"ko":  "Korean",
	"kor": "Korean",
	"ar":  "Arabic",
	"ara": "Arabic",
	"pt":  "Portuguese",
	"por": "Portuguese",
	"zh":  "Chinese",
	"zho": "Chinese",
	"chi": "Chinese",
}

func displayTrackName(title, lang string, num int, fallbackPrefix string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	if name, ok := langDisplayNames[strings.ToLower(lang)]; ok {
		return name
	}
	if lang != "" && lang != "und" {
		return strings.ToUpper(lang)
	}
	return fmt.Sprintf("%s_%d", fallbackPrefix, num)
}

// sanitizeVarStreamToken keeps a token safe for ffmpeg's -var_stream_map,
// where spaces, commas, colons and quotes act as syntax delimiters.
func sanitizeVarStreamToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.' || r == '/':
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// sanitizeQuotedHLSAttr cleans a value placed inside double quotes in an HLS tag.
func sanitizeQuotedHLSAttr(s string) string {
	s = stripCRLF(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, `"`, `'`)
	return s
}

var iso6392Map = map[string]string{
	"tr": "tur", "tur": "tur",
	"en": "eng", "eng": "eng",
	"de": "deu", "deu": "deu", "ger": "deu",
	"fr": "fra", "fra": "fra", "fre": "fra",
	"es": "spa", "spa": "spa",
	"it": "ita", "ita": "ita",
	"ru": "rus", "rus": "rus",
	"ja": "jpn", "jpn": "jpn",
	"ko": "kor", "kor": "kor",
	"ar": "ara", "ara": "ara",
	"pt": "por", "por": "por",
	"zh": "zho", "zho": "zho", "chi": "zho",
	"nl": "nld", "nld": "nld",
	"pl": "pol", "pol": "pol",
	"sv": "swe", "swe": "swe",
}

func iso6392Lang(raw string) string {
	norm := normalizeLang(raw)
	if norm == "" || norm == "und" {
		return ""
	}
	if idx := strings.IndexByte(norm, '-'); idx > 0 {
		norm = norm[:idx]
	}
	if code, ok := iso6392Map[norm]; ok {
		return code
	}
	if len(norm) == 3 {
		return norm
	}
	return ""
}

func looksLikeHLSURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.Contains(strings.ToLower(raw), ".m3u8")
	}
	p := strings.ToLower(u.Path)
	return strings.HasSuffix(p, ".m3u8") || strings.HasSuffix(p, ".m3u")
}

const (
	maxHLSManifestFetchBytes = 512 * 1024
	maxHLSDiscoveredSubs     = 16
)

// limitedBuffer keeps up to limit bytes written to it so noisy stderr never
// grows memory unboundedly.
type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buf.Len() < l.limit {
		rem := l.limit - l.buf.Len()
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}
