package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

var safeGitConfig = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.untrackedCache", "false"},
	{"core.pager", "cat"},
	{"core.quotePath", "false"},
	{"core.hooksPath", "/dev/null"},
	{"status.submoduleSummary", "false"},
	{"diff.submodule", "short"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
}

var filterKeyRe = regexp.MustCompile(`(?i)^filter\.([\s\S]*)\.([^.]+)$`)

const gitOutCap = 4 << 20

type cappedWriter struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
	cancel   context.CancelFunc
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
		} else {
			_, _ = w.buf.Write(p[:rem])
			w.overflow = true
			if w.cancel != nil {
				w.cancel()
			}
		}
	} else {
		w.overflow = true
		if w.cancel != nil {
			w.cancel()
		}
	}
	return len(p), nil
}

func runGit(ctx context.Context, cwd string, args []string, okCodes []int, extra [][2]string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	full := append([]string{"--no-pager", "--no-optional-locks"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = cwd
	env := make([]string, 0, len(os.Environ())+32)
	existingCount := 0
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if k == "GIT_EXTERNAL_DIFF" || k == "GIT_CONFIG_COUNT" || k == "GIT_DIR" || k == "GIT_WORK_TREE" || k == "GIT_INDEX_FILE" {
			if k == "GIT_CONFIG_COUNT" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					existingCount = n
				}
			}
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_PAGER=cat",
		"LC_ALL=C",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=veratheon-none",
	)
	pairs := append(append([][2]string{}, safeGitConfig...), extra...)
	for i, kv := range pairs {
		env = append(env,
			fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", existingCount+i, kv[0]),
			fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", existingCount+i, kv[1]),
		)
	}
	env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", existingCount+len(pairs)))
	cmd.Env = env

	stdout := &cappedWriter{limit: gitOutCap, cancel: cancel}
	cmd.Stdout = stdout
	err := cmd.Run()
	if stdout.overflow {
		return stdout.buf.Bytes(), obs.E(obs.TooLarge, "git output truncated", nil)
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			for _, c := range okCodes {
				if ee.ExitCode() == c {
					return stdout.buf.Bytes(), nil
				}
			}
		}
		return nil, err
	}
	return stdout.buf.Bytes(), nil
}

func runGitAllowTruncated(ctx context.Context, cwd string, args []string, okCodes []int, extra [][2]string) ([]byte, error) {
	out, err := runGit(ctx, cwd, args, okCodes, extra)
	if obs.CodeOf(err) == obs.TooLarge {
		return out, nil
	}
	return out, err
}

// guardFilters neutralises any repo-local filter.<driver>.clean/smudge/process
// commands so inspecting an untrusted repository can never execute repo hooks.
func guardFilters(ctx context.Context, root string) ([][2]string, error) {
	out, err := runGit(ctx, root, []string{"config", "--show-scope", "--includes", "-z", "--get-regexp", `^filter\.`}, []int{0, 1}, nil)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	parts := strings.Split(string(out), "\x00")
	if len(parts) == 0 || parts[len(parts)-1] != "" || (len(parts)-1)%2 != 0 {
		return nil, obs.E(obs.Internal, "git config output not understood", nil)
	}
	parts = parts[:len(parts)-1]
	owner := map[string]string{}
	repo := map[string][2]string{}
	for i := 0; i < len(parts); i += 2 {
		scope := parts[i]
		rec := parts[i+1]
		name, val, _ := strings.Cut(rec, "\n")
		m := filterKeyRe.FindStringSubmatch(name)
		if len(m) != 3 {
			continue
		}
		key := strings.ToLower(m[2])
		if key != "clean" && key != "smudge" && key != "process" {
			continue
		}
		id := m[1] + "\x00" + key
		switch scope {
		case "system", "global", "command":
			owner[id] = val
		default:
			repo[id] = [2]string{m[1], key}
		}
	}
	var cfg [][2]string
	off := map[string]bool{}
	for id, dk := range repo {
		if v, ok := owner[id]; ok {
			cfg = append(cfg, [2]string{"filter." + dk[0] + "." + dk[1], v})
			continue
		}
		off[dk[0]] = true
		val := "cat"
		if dk[1] == "process" {
			val = ""
		}
		cfg = append(cfg, [2]string{"filter." + dk[0] + "." + dk[1], val})
	}
	for driver := range off {
		cfg = append(cfg, [2]string{"filter." + driver + ".required", "false"})
	}
	return cfg, nil
}

func repoRoot(ctx context.Context, dir string) string {
	out, err := runGit(ctx, dir, []string{"rev-parse", "--show-toplevel"}, []int{0}, nil)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

type statusEntry struct {
	x, y string
	rel  string
	from string
}

func parseStatus(buf []byte) []statusEntry {
	fields := strings.Split(string(buf), "\x00")
	var out []statusEntry
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		e := statusEntry{x: f[0:1], y: f[1:2], rel: f[3:]}
		if e.x == "R" || e.x == "C" || e.y == "R" || e.y == "C" {
			if i+1 < len(fields) {
				i++
				e.from = fields[i]
			}
		}
		out = append(out, e)
	}
	return out
}

// Changes returns git status for the repository containing cwd.
func (s *Service) Changes(ctx context.Context, cwd string) (map[string]any, error) {
	root := repoRoot(ctx, cwd)
	if root == "" {
		return map[string]any{"repo": nil, "cwd": cwd, "display": s.Display(cwd)}, nil
	}
	cfg, err := guardFilters(ctx, root)
	if err != nil {
		return nil, httpErr(http.StatusInternalServerError, "Could not inspect repository", nil)
	}
	stBuf, err := runGitAllowTruncated(ctx, root, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty"}, []int{0}, cfg)
	if err != nil {
		return nil, httpErr(http.StatusInternalServerError, "Could not read git status", nil)
	}
	branchBuf, _ := runGit(ctx, root, []string{"symbolic-ref", "--short", "-q", "HEAD"}, []int{0, 1}, nil)
	all := parseStatus(stBuf)
	truncated := len(all) > changesCap
	if truncated {
		all = all[:changesCap]
	}
	relBase := cwd
	if resolved, rerr := filepath.EvalSymlinks(cwd); rerr == nil {
		relBase = resolved
	}
	items := make([]map[string]any, len(all))
	for i, e := range all {
		abs := filepath.Join(root, e.rel)
		rel, err := filepath.Rel(relBase, abs)
		if err != nil || rel == "" {
			rel = filepath.Base(abs)
		}
		row := map[string]any{"path": abs, "rel": rel, "x": e.x, "y": e.y}
		if e.from != "" {
			row["from"] = filepath.Join(root, e.from)
		}
		items[i] = row
	}
	return map[string]any{
		"repo":        root,
		"repoDisplay": s.Display(root),
		"branch":      strings.TrimSpace(string(branchBuf)),
		"cwd":         cwd,
		"display":     s.Display(cwd),
		"files":       items,
		"truncated":   truncated,
	}, nil
}

// Diff returns the unified diff of abs against HEAD (or /dev/null if untracked).
func (s *Service) Diff(ctx context.Context, abs string) (map[string]any, error) {
	dir := filepath.Dir(abs)
	probeDir := dir
	for {
		if st, err := os.Stat(probeDir); err == nil && st.IsDir() {
			break
		}
		parent := filepath.Dir(probeDir)
		if parent == probeDir {
			break
		}
		probeDir = parent
	}
	root := repoRoot(ctx, probeDir)
	if root == "" {
		return nil, httpErr(http.StatusNotFound, "Not in a git repository", nil)
	}
	canonAbs := abs
	if resolvedDir, rerr := filepath.EvalSymlinks(dir); rerr == nil {
		canonAbs = filepath.Join(resolvedDir, filepath.Base(abs))
	} else if resolvedProbe, rerr := filepath.EvalSymlinks(probeDir); rerr == nil {
		if relTail, relErr := filepath.Rel(probeDir, abs); relErr == nil {
			canonAbs = filepath.Join(resolvedProbe, relTail)
		}
	}
	rel, err := filepath.Rel(root, canonAbs)
	if err != nil {
		return nil, httpErr(http.StatusBadRequest, "Bad path", nil)
	}
	st, statErr := os.Stat(abs)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fsErr(statErr, "file")
	}
	if statErr == nil && !st.Mode().IsRegular() {
		return nil, httpErr(http.StatusBadRequest, "Not a regular file", nil)
	}
	cfg, err := guardFilters(ctx, root)
	if err != nil {
		return nil, httpErr(http.StatusInternalServerError, "Could not inspect repository", nil)
	}
	common := []string{"--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--ignore-submodules=dirty"}
	_, trackErr := runGit(ctx, root, []string{"ls-files", "--error-unmatch", "--", rel}, []int{0}, nil)
	tracked := trackErr == nil
	var out []byte
	if tracked {
		_, headErr := runGit(ctx, root, []string{"rev-parse", "--verify", "-q", "HEAD"}, []int{0}, nil)
		baseArg := "HEAD"
		if headErr != nil {
			baseArg = "--cached"
		}
		args := append([]string{"diff"}, common...)
		args = append(args, baseArg, "--", rel)
		out, err = runGitAllowTruncated(ctx, root, args, []int{0}, cfg)
	} else {
		if statErr != nil {
			return nil, httpErr(http.StatusNotFound, "No such file", nil)
		}
		args := append([]string{"diff"}, common...)
		args = append(args, "--no-index", "--", "/dev/null", rel)
		out, err = runGitAllowTruncated(ctx, root, args, []int{0, 1}, cfg)
	}
	if err != nil {
		return nil, httpErr(http.StatusInternalServerError, "Could not compute diff", nil)
	}
	truncated := len(out) > diffCap
	if truncated {
		out = out[:diffCap]
	}
	return map[string]any{
		"path":      abs,
		"display":   s.Display(abs),
		"tracked":   tracked,
		"diff":      string(out),
		"truncated": truncated,
	}, nil
}
