package remux

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Session represents one active MP4/MKV -> HLS remux workspace.
type Session struct {
	ID          string
	CacheKey    string
	ProviderKey string
	Dir         string
	CreatedAt   time.Time

	mu            sync.RWMutex
	subtitles     []SubtitleOutput
	singleVariant bool
	duration      float64
	lastAccess    atomic.Int64

	stopping    bool // guarded by Manager.mu; still counts against capacity
	cleanupOnce sync.Once
	cancel      context.CancelFunc
	done        chan struct{}
	exitErr     error
	ready       chan struct{}
	readyErr    error
}

// Touch updates the session's last-access timestamp.
func (s *Session) Touch() {
	s.lastAccess.Store(time.Now().UnixNano())
}

// LastAccess returns when the session was last accessed.
func (s *Session) LastAccess() time.Time {
	return time.Unix(0, s.lastAccess.Load())
}

// Subtitles returns a copy of the session's extracted text subtitles.
func (s *Session) Subtitles() []SubtitleOutput {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.subtitles) == 0 {
		return nil
	}
	out := make([]SubtitleOutput, len(s.subtitles))
	copy(out, s.subtitles)
	return out
}

// Duration returns the probed media duration in seconds (0 if unknown).
func (s *Session) Duration() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.duration
}

// Manager coordinates active MP4/MKV -> HLS remux sessions and temp disk cleanup.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	sessions map[string]*Session
	byKey    map[string]*Session
	closed   bool

	stopOnce sync.Once
	stopCh   chan struct{}
	reaperWG sync.WaitGroup
}

// NewManager creates a remux session manager, prepares its temp directory,
// sweeps orphaned session directories from prior runs, and starts the idle reaper.
func NewManager(cfg Config) *Manager {
	cfg = cfg.withDefaults()
	if err := os.MkdirAll(cfg.TempDir, 0o750); err != nil {
		slog.Warn("remux: failed to create temp dir", "dir", cfg.TempDir, "err", err)
	} else {
		sweepStaleSessionDirs(cfg.TempDir)
	}

	m := &Manager{
		cfg:      cfg,
		sessions: make(map[string]*Session),
		byKey:    make(map[string]*Session),
		stopCh:   make(chan struct{}),
	}

	m.reaperWG.Add(1)
	go m.reaperLoop()
	return m
}

// StreamDownload runs a realtime MKV/fMP4 remux download using this manager's
// configured ffmpeg/ffprobe paths and probe timeout.
func (m *Manager) StreamDownload(ctx context.Context, w io.Writer, inputURL string, headers map[string]string, format string) (int64, error) {
	return streamDownloadWithConfig(ctx, m.cfg, w, inputURL, headers, format)
}

// StartOrGet deduplicates active sessions by cacheKey or launches a new ffmpeg
// remux process and waits up to StartupTimeout for master.m3u8 + initial segment.
func (m *Manager) StartOrGet(ctx context.Context, cacheKey, providerKey, inputURL string, headers map[string]string) (*Session, error) {
	var now time.Time
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		now = time.Now()
		if m.closed {
			m.mu.Unlock()
			return nil, ErrManagerClosed
		}

		if cacheKey != "" {
			if existing, ok := m.byKey[cacheKey]; ok {
				select {
				case <-existing.done:
					// The close publishes exitErr. A clean EOF leaves a playable VOD.
					if existing.exitErr != nil {
						m.markStoppingLocked(existing)
						m.mu.Unlock()
						m.removeAndCleanup(existing)
						continue
					}
				default:
				}
				if now.Sub(existing.CreatedAt) < m.cfg.MaxLifetime {
					existing.Touch()
					m.mu.Unlock()
					select {
					case <-existing.ready:
						if existing.readyErr == nil {
							existing.Touch()
							return existing, nil
						}
						return nil, existing.readyErr
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
			}
		}

		// Opportunistically reap any idle/expired sessions before enforcing capacity.
		if len(m.sessions) < m.cfg.MaxSessions {
			break
		}
		stale := m.markExpiredLocked(now)
		m.mu.Unlock()
		if len(stale) == 0 {
			return nil, ErrAtCapacity
		}
		for _, s := range stale {
			m.removeAndCleanup(s)
		}
		// Re-check deduplication too: another starter could have taken the key.

	}
	sessionID, err := generateSessionID()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("remux: generate session id: %w", err)
	}

	sessDir := filepath.Join(m.cfg.TempDir, sessionID)
	if err := os.MkdirAll(sessDir, 0o750); err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("remux: create session dir: %w", err)
	}

	sessCtx, cancel := context.WithTimeout(context.Background(), m.cfg.MaxLifetime)
	sess := &Session{
		cancel:      cancel,
		ID:          sessionID,
		CacheKey:    cacheKey,
		ProviderKey: providerKey,
		Dir:         sessDir,
		CreatedAt:   now,
		done:        make(chan struct{}),
		ready:       make(chan struct{}),
	}
	sess.Touch()

	m.sessions[sessionID] = sess
	if cacheKey != "" {
		m.byKey[cacheKey] = sess
	}
	m.mu.Unlock()

	startErr := m.launchSession(ctx, sessCtx, sess, inputURL, headers)
	m.mu.Lock()
	if startErr == nil && sess.stopping {
		startErr = context.Canceled
	}
	sess.readyErr = startErr
	if startErr == nil {
		sess.Touch()
	}
	close(sess.ready)
	m.mu.Unlock()
	if startErr != nil {
		m.removeAndCleanup(sess)
		return nil, startErr
	}

	return sess, nil
}

func (m *Manager) launchSession(ctx, sessCtx context.Context, sess *Session, inputURL string, headers map[string]string) error {
	if ctx.Err() != nil {
		close(sess.done)
		return ctx.Err()
	}

	var probe ProbeResult
	probeCtx, cancelProbe := context.WithTimeout(sessCtx, m.cfg.ProbeTimeout)
	stop := context.AfterFunc(ctx, cancelProbe)
	p, err := ProbeWithBinary(probeCtx, m.cfg.FFprobePath, inputURL, headers)
	stop()
	cancelProbe()
	if sessCtx.Err() != nil {
		close(sess.done)
		return sessCtx.Err()
	}
	if ctx.Err() != nil {
		close(sess.done)
		return ctx.Err()
	}
	if err != nil {
		slog.Warn("remux: ffprobe failed during HLS start, using fallback stream map", "session", sess.ID, "err", err)
	} else {
		probe = p
	}

	args, subs := BuildHLSArgs(inputURL, headers, sess.Dir, probe)
	sess.mu.Lock()
	sess.subtitles = subs
	sess.singleVariant = len(probe.AudioTracks) <= 1
	sess.duration = probe.Duration
	sess.mu.Unlock()

	cmd := newProcessGroupCmd(sessCtx, m.cfg.FFmpegPath, args...)
	stderr := &limitedBuffer{limit: maxStderrCapture}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		close(sess.done)
		return fmt.Errorf("remux: start ffmpeg: %w", err)
	}

	go func() {
		defer close(sess.done)
		sess.exitErr = cmd.Wait()
	}()

	// Wait up to StartupTimeout for master.m3u8 and at least one media segment.
	deadline := time.NewTimer(m.cfg.StartupTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(startupPollInterval)
	defer ticker.Stop()

	for {
		if hasInitialHLSOutput(sess.Dir) {
			return nil
		}
		select {
		case <-sess.done:
			if hasInitialHLSOutput(sess.Dir) {
				return nil
			}
			return fmt.Errorf("%w: %v (%s)", ErrProcessExited, sess.exitErr, strings.TrimSpace(stderr.String()))
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			if hasInitialHLSOutput(sess.Dir) {
				return nil
			}
			return fmt.Errorf("%w (%s)", ErrStartupTimeout, strings.TrimSpace(stderr.String()))
		case <-ticker.C:
		}
	}
}

// GetSession looks up an active session by ID and touches its last-access time.
func (m *Manager) GetSession(sessionID string) (*Session, bool) {
	if !IsValidSessionID(sessionID) {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[sessionID]
	if !ok || sess.stopping {
		return nil, false
	}
	sess.Touch()
	return sess, true
}

// ReadFile validates sessionID and filename, updates lastAccess, and returns
// the absolute path on disk, MIME content type, and provider key.
func (m *Manager) ReadFile(sessionID, filename string) (absPath, contentType, providerKey string, ok bool) {
	if !IsValidSessionID(sessionID) || !IsValidAssetFilename(filename) {
		return "", "", "", false
	}

	sess, exists := m.GetSession(sessionID)
	if !exists {
		return "", "", "", false
	}
	diskName := filename
	// BuildHLSArgs writes a single variant directly to master.m3u8.
	if filename == "media.m3u8" {
		sess.mu.RLock()
		if sess.singleVariant {
			diskName = "master.m3u8"
		}
		sess.mu.RUnlock()
	}

	cleanDir := filepath.Clean(sess.Dir)
	joined := filepath.Join(cleanDir, diskName)
	if filepath.Dir(joined) != cleanDir {
		return "", "", "", false
	}

	info, err := os.Lstat(joined)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", "", false
	}

	return joined, contentTypeForAsset(filename), sess.ProviderKey, true
}

// ActiveCount returns the number of currently tracked sessions.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// HLS outputs are flat. Scan outside the manager lock so filesystem
// latency cannot block signed segment reads or unrelated startups.
func exceedsDiskCap(dir string, limit int64) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			limit -= info.Size()
			if limit < 0 {
				return true
			}
		}
	}
	return false
}

// ReapIdle also terminates active sessions over the per-session disk limit.
func (m *Manager) ReapIdle() int {
	m.mu.Lock()
	stale := m.markExpiredLocked(time.Now())
	var active []*Session
	for _, s := range m.sessions {
		if !s.stopping {
			active = append(active, s)
		}
	}
	m.mu.Unlock()
	for _, s := range active {
		if exceedsDiskCap(s.Dir, m.cfg.MaxSessionDiskBytes) {
			m.mu.Lock()
			if m.sessions[s.ID] == s && !s.stopping {
				m.markStoppingLocked(s)
				stale = append(stale, s)
			}
			m.mu.Unlock()
		}
	}

	for _, s := range stale {
		m.removeAndCleanup(s)
	}
	return len(stale)
}

// Shutdown stops the background reaper, kills all running ffmpeg sessions, and
// removes every temporary session directory. Safe to call multiple times.
func (m *Manager) Shutdown() {
	m.stopOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		close(m.stopCh)
		all := make([]*Session, 0, len(m.sessions))
		for _, s := range m.sessions {
			s.stopping = true
			all = append(all, s)
			if s.cancel != nil {
				s.cancel()
			}
		}
		m.byKey = make(map[string]*Session)
		m.mu.Unlock()

		m.reaperWG.Wait()
		for _, s := range all {
			m.removeAndCleanup(s)
		}
	})
}

func (m *Manager) reaperLoop() {
	defer m.reaperWG.Done()
	ticker := time.NewTicker(m.cfg.ReapInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.ReapIdle()
		}
	}
}

// Mark sessions unavailable for reuse, retaining their slots until cleanup. A session that
// is still starting is not idle: nobody can touch it before it is ready, and its own
// timeouts bound the start.
func (m *Manager) markExpiredLocked(now time.Time) []*Session {
	var stale []*Session
	for _, s := range m.sessions {
		if s.stopping {
			continue
		}
		starting := false
		select {
		case <-s.ready:
		default:
			starting = true
		}
		idleExceeded := !starting && now.Sub(s.LastAccess()) > m.cfg.IdleTimeout
		lifeExceeded := now.Sub(s.CreatedAt) > m.cfg.MaxLifetime
		if idleExceeded || lifeExceeded {
			stale = append(stale, s)
			m.markStoppingLocked(s)
		}
	}
	return stale
}

func (m *Manager) markStoppingLocked(sess *Session) {
	sess.stopping = true
	if sess.CacheKey != "" && m.byKey[sess.CacheKey] == sess {
		delete(m.byKey, sess.CacheKey)
	}
}
func (m *Manager) removeAndCleanup(sess *Session) {
	m.mu.Lock()
	m.markStoppingLocked(sess)
	m.mu.Unlock()

	sess.cleanupOnce.Do(func() { cleanupSession(sess) })
	m.mu.Lock()
	if m.sessions[sess.ID] == sess {
		delete(m.sessions, sess.ID)
	}
	m.mu.Unlock()
}

func cleanupSession(sess *Session) {
	if sess == nil {
		return
	}
	if sess.cancel != nil {
		sess.cancel()
	}
	if sess.done != nil {
		<-sess.done
	}
	if sess.Dir != "" {
		if err := os.RemoveAll(sess.Dir); err != nil {
			slog.Warn("remux: failed to remove session dir", "session", sess.ID, "err", err)
		}
	}
}
