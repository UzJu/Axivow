package app

import (
	"path/filepath"
	"sort"
	"sync"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	// probeSessionRefresh bounds how often the session→PID index is rebuilt.
	// Session records are written by hook processes; a few seconds of lag keeps
	// OS probe association cheap without missing long-lived clients.
	probeSessionRefresh = 5 * time.Second
	// probeSessionWindow is the maximum distance between an OS observation and
	// a session record for a weak association. It matches the Kill Switch's
	// SessionPIDMaxAge so both features share one staleness contract.
	probeSessionWindow = agentruntime.SessionPIDMaxAge
	// probeSessionMaxFiles bounds how many session records one reload parses.
	// Records are filtered by mtime first, so only the newest files are read.
	probeSessionMaxFiles = 1024
)

// probeSessionAssoc correlates OS probe evidence with AI sessions using the
// sessionmap client PID plus an observation time window. It is deliberately
// weak: a match is a local observation, not proof that a given tool call caused
// the OS event. Ambiguous or absent matches are reported as unknown instead of
// guessed.
type probeSessionAssoc struct {
	dirs         []string
	refreshAfter time.Duration
	// now is replaced in tests; nil means time.Now.
	now func() time.Time

	mu       sync.Mutex
	loadedAt time.Time
	byPID    map[int][]agentruntime.SessionPID
}

// newProbeSessionAssoc builds the association index from the daemon spool
// directory and every discovered user .axivow directory.
func (a *App) newProbeSessionAssoc() *probeSessionAssoc {
	seen := map[string]bool{}
	var dirs []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	if spool := a.config.EventSpoolPath(); spool != "" {
		add(filepath.Dir(spool))
	}
	for _, home := range a.discoveryHomes() {
		add(filepath.Join(home, ".axivow"))
	}
	sort.Strings(dirs)
	return &probeSessionAssoc{dirs: dirs, refreshAfter: probeSessionRefresh}
}

// lookup returns the single client session record matching pid within the time
// window of at. It returns ok=false with a reason when no record matches or
// when multiple sessions match (never guesses).
func (s *probeSessionAssoc) lookup(pid int, at time.Time) (string, bool, string) {
	sessionID, _, ok, reason := s.lookupWithProduct(pid, at)
	return sessionID, ok, reason
}

// lookupWithProduct returns the single client session record and its product
// matching pid within the time window of at.
func (s *probeSessionAssoc) lookupWithProduct(pid int, at time.Time) (string, string, bool, string) {
	if s == nil || len(s.dirs) == 0 {
		return "", "", false, "没有可读取的会话记录目录"
	}
	if pid <= 0 {
		return "", "", false, "证据不含进程 PID，无法关联会话"
	}
	s.mu.Lock()
	if s.byPID == nil || s.loadedAt.IsZero() || at.Sub(s.loadedAt) >= s.refreshAfter || s.loadedAt.Sub(at) >= s.refreshAfter {
		s.reload()
	}
	records := s.byPID[pid]
	s.mu.Unlock()

	matches := map[string]struct{}{}
	products := map[string]struct{}{}
	for _, rec := range records {
		if rec.EffectivePIDKind() != agentruntime.PIDKindClient {
			// Hook-kind records point at short-lived hook processes; reusing
			// their PID would misattribute unrelated processes.
			continue
		}
		if at.Sub(rec.ObservedAt) > probeSessionWindow || rec.ObservedAt.Sub(at) > probeSessionWindow {
			continue
		}
		matches[rec.SessionID] = struct{}{}
		if prod := rec.EffectiveProduct(); prod != "" {
			products[prod] = struct{}{}
		}
	}
	switch len(matches) {
	case 1:
		var matchedProduct string
		if len(products) == 1 {
			for prod := range products {
				matchedProduct = prod
			}
		}
		for sessionID := range matches {
			return sessionID, matchedProduct, true, ""
		}
	case 0:
		return "", "", false, "时间窗内没有 client PID 匹配的会话记录"
	default:
		return "", "", false, "多个会话记录匹配同一 PID/时间窗，拒绝猜测"
	}
	return "", "", false, "时间窗内没有 client PID 匹配的会话记录"
}

// clock returns the assoc's notion of now, defaulting to time.Now.
func (s *probeSessionAssoc) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// reload rebuilds the PID index from the newest session records only. It stats
// every file and parses at most probeSessionMaxFiles of them, so a user with
// many stale records cannot turn each reload into a full read+JSON pass.
// Caller must hold mu.
func (s *probeSessionAssoc) reload() {
	now := s.clock()
	index := make(map[int][]agentruntime.SessionPID, 16)
	// 关联窗口是 SessionPIDMaxAge；读取窗口放宽到两倍，覆盖时钟偏差并让
	// lookup 自己按 ObservedAt 做最终判断。
	window := 2 * probeSessionWindow
	for _, dir := range s.dirs {
		for _, rec := range agentruntime.ListSessionPIDsWindow(dir, now, window, probeSessionMaxFiles) {
			index[rec.PID] = append(index[rec.PID], rec)
		}
	}
	s.byPID = index
	s.loadedAt = now
}
