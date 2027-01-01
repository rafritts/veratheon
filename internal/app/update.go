package app

import (
	"context"
	"net/http"
	"os/exec"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/updater"
)

// RestartRequestedError is returned by ListenAndServe when an in-app self-update
// completed and wants the main goroutine to exec the updated binary after Close().
type RestartRequestedError struct {
	TargetBin string
	Launchd   bool
}

func (e *RestartRequestedError) Error() string {
	return "restart requested: " + e.TargetBin
}

const updateCheckCacheTTL = 15 * time.Minute

type updateState struct {
	mu         sync.Mutex
	cached     *updater.CheckResult
	cachedAt   time.Time
	updating   bool
	restarting bool
	lastErr    string
	restartCh  chan RestartRequestedError

	// Test hooks (nil in production).
	checkFn   func(context.Context, updater.CheckOptions) (*updater.CheckResult, error)
	installFn func(context.Context, updater.InstallOptions) (*updater.InstallResult, error)
	onRestart func(string)
}

func (s *Server) currentVersion() string {
	if s.cfg.Build.Version != "" {
		return s.cfg.Build.Version
	}
	return s.cfg.Build.ID
}

func (s *Server) handleHostUpdate(w http.ResponseWriter, r *http.Request, access string) {
	switch r.Method {
	case http.MethodGet:
		force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
		res, err := s.checkForUpdate(r.Context(), force)
		s.upd.mu.Lock()
		updating := s.upd.updating
		restarting := s.upd.restarting
		lastErr := s.upd.lastErr
		s.upd.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":      err.Error(),
				"current":    s.currentVersion(),
				"build":      s.cfg.Build.ID,
				"updating":   updating,
				"restarting": restarting,
			})
			return
		}
		canUpdate := res.CanUpdate
		reason := res.Reason
		if access == "peer" {
			canUpdate = false
			reason = "Open this host directly or via veratheon.com to update it."
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"current":         res.Current,
			"build":           s.cfg.Build.ID,
			"latest":          res.Latest,
			"updateAvailable": res.UpdateAvailable,
			"releaseUrl":      res.ReleaseURL,
			"asset":           res.Asset,
			"checkedAt":       res.CheckedAt,
			"canUpdate":       canUpdate,
			"reason":          reason,
			"updating":        updating,
			"restarting":      restarting,
			"lastError":       lastErr,
		})

	case http.MethodPost:
		if access == "peer" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Peers cannot update this host"})
			return
		}
		var body struct {
			Version string `json:"version"`
			Force   bool   `json:"force"`
		}
		if err := readJSONBody(r, 16*1024, &body); err != nil {
			writeBodyErr(w, err, "")
			return
		}

		s.upd.mu.Lock()
		if s.upd.updating || s.upd.restarting {
			s.upd.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": "An update is already in progress on this host"})
			return
		}
		s.upd.updating = true
		s.upd.lastErr = ""
		installFn := s.upd.installFn
		s.upd.mu.Unlock()

		if installFn == nil {
			installFn = updater.Install
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		res, err := installFn(ctx, updater.InstallOptions{
			CurrentVersion: s.currentVersion(),
			TargetVersion:  body.Version,
			Force:          body.Force,
		})
		cancel()

		if err != nil {
			s.upd.mu.Lock()
			s.upd.updating = false
			s.upd.lastErr = err.Error()
			s.upd.mu.Unlock()
			s.logf("update failed: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}

		if !res.Installed {
			s.upd.mu.Lock()
			s.upd.updating = false
			s.upd.cached = nil
			s.upd.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":        true,
				"installed": false,
				"from":      res.FromVersion,
				"to":        res.ToVersion,
			})
			return
		}

		s.upd.mu.Lock()
		s.upd.updating = false
		s.upd.restarting = true
		s.upd.cached = nil
		s.upd.mu.Unlock()

		shortSum := res.Checksum
		if len(shortSum) > 12 {
			shortSum = shortSum[:12]
		}
		s.logf("updated veratheon %s -> %s (sha256:%s), restarting", res.FromVersion, res.ToVersion, shortSum)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"installed":       true,
			"from":            res.FromVersion,
			"to":              res.ToVersion,
			"checksum":        res.Checksum,
			"verifiedVersion": res.VerifiedVersion,
			"restarting":      true,
		})
		go s.restartAfterUpdate(res.TargetBin)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
	}
}

func (s *Server) checkForUpdate(ctx context.Context, force bool) (*updater.CheckResult, error) {
	s.upd.mu.Lock()
	if !force && s.upd.cached != nil && time.Since(s.upd.cachedAt) < updateCheckCacheTTL {
		cp := *s.upd.cached
		s.upd.mu.Unlock()
		return &cp, nil
	}
	checkFn := s.upd.checkFn
	s.upd.mu.Unlock()

	if checkFn == nil {
		checkFn = updater.Check
	}
	res, err := checkFn(ctx, updater.CheckOptions{CurrentVersion: s.currentVersion()})
	if err != nil {
		return nil, err
	}
	s.upd.mu.Lock()
	cp := *res
	s.upd.cached = &cp
	s.upd.cachedAt = time.Now()
	s.upd.mu.Unlock()
	return res, nil
}

func (s *Server) restartAfterUpdate(targetBin string) {
	s.upd.mu.Lock()
	hook := s.upd.onRestart
	s.upd.mu.Unlock()
	if hook != nil {
		hook(targetBin)
		return
	}
	time.Sleep(350 * time.Millisecond)

	switch detectServiceKind() {
	case "systemd":
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, "systemctl", "--user", "restart", "--no-block", "veratheon.service")
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		cancel()
		if err == nil {
			return
		}
		s.logf("systemd restart failed (%v); falling back to in-place exec", err)
	case "launchd":
		// launchd plist sets KeepAlive=true, so a clean main-goroutine exit after
		// s.Close() and lock release respawns the newly installed binary.
		s.requestRestart(RestartRequestedError{TargetBin: targetBin, Launchd: true})
		return
	}

	// Signal ListenAndServe on the main goroutine so s.Close() and server.lock release
	// finish before syscall.Exec replaces the process.
	s.requestRestart(RestartRequestedError{TargetBin: targetBin})
}

func (s *Server) requestRestart(req RestartRequestedError) {
	if s.upd.restartCh == nil {
		return
	}
	select {
	case s.upd.restartCh <- req:
	default:
	}
}
