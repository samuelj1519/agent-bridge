package hud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	gitCmdTimeout  = 2 * time.Second
	gitMaxFiles    = 200
	gitMaxDiffLine = 300
	gitMaxDiffByte = 64 * 1024
)

var (
	errGitTimeout   = errors.New("git command timed out")
	errGitForbidden = errors.New("file is not in active workspace changes")
)

// SpaceGitFile describes one changed or untracked file in a Git workspace.
type SpaceGitFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// SpaceGitOutput is returned by GET /api/space/git.
type SpaceGitOutput struct {
	IsGit      bool           `json:"is_git"`
	Branch     string         `json:"branch,omitempty"`
	DirtyCount int            `json:"dirty_count,omitempty"`
	Files      []SpaceGitFile `json:"files,omitempty"`
	File       string         `json:"file,omitempty"`
	Status     string         `json:"status,omitempty"`
	Diff       string         `json:"diff,omitempty"`
	Binary     bool           `json:"binary,omitempty"`
	Truncated  bool           `json:"truncated,omitempty"`
}

func runGit(ctx context.Context, dir string, allowExit1 bool, args ...string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, gitCmdTimeout)
	defer cancel()

	fullArgs := append([]string{
		"-C", dir,
		"-c", "core.fsmonitor=false",
		"-c", "core.quotepath=false",
		"-c", "diff.external=",
	}, args...)
	cmd := exec.CommandContext(callCtx, "git", fullArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return nil, errGitTimeout
		}
		var exitErr *exec.ExitError
		if allowExit1 && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return stdout.Bytes(), nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

func inspectSpaceGit(ctx context.Context, rawCwd, rawFile string) (SpaceGitOutput, int, error) {
	cwd := strings.TrimSpace(rawCwd)
	if cwd == "" || !filepath.IsAbs(cwd) {
		return SpaceGitOutput{}, http.StatusBadRequest, errors.New("cwd must be an absolute directory path")
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return SpaceGitOutput{}, http.StatusBadRequest, errors.New("cwd does not exist or is not a directory")
	}
	resolvedCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return SpaceGitOutput{}, http.StatusBadRequest, fmt.Errorf("resolve cwd: %w", err)
	}

	topRaw, err := runGit(ctx, resolvedCwd, false, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, errGitTimeout) {
			return SpaceGitOutput{}, http.StatusGatewayTimeout, err
		}
		// Non-git directory returns 200 { is_git: false } so UI stays cleanly hidden.
		return SpaceGitOutput{IsGit: false}, http.StatusOK, nil
	}
	repoRoot, err := filepath.EvalSymlinks(strings.TrimSpace(string(topRaw)))
	if err != nil {
		return SpaceGitOutput{}, http.StatusBadRequest, fmt.Errorf("resolve repo root: %w", err)
	}
	repoRoot = filepath.Clean(repoRoot)

	statusRaw, err := runGit(ctx, repoRoot, false, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		if errors.Is(err, errGitTimeout) {
			return SpaceGitOutput{}, http.StatusGatewayTimeout, err
		}
		return SpaceGitOutput{}, http.StatusBadRequest, err
	}
	entries := parsePorcelainZ(statusRaw)
	statusByPath := make(map[string]string, len(entries))
	for _, e := range entries {
		statusByPath[e.Path] = e.Status
	}

	_, headErr := runGit(ctx, repoRoot, false, "rev-parse", "--verify", "HEAD")
	hasHEAD := headErr == nil

	if reqFile := strings.TrimSpace(rawFile); reqFile != "" {
		return inspectSpaceGitDiff(ctx, repoRoot, reqFile, statusByPath, hasHEAD)
	}

	branch := "(init)"
	if hasHEAD {
		if brRaw, brErr := runGit(ctx, repoRoot, false, "rev-parse", "--abbrev-ref", "HEAD"); brErr == nil {
			if br := strings.TrimSpace(string(brRaw)); br != "" {
				branch = br
			}
		}
	}

	numstats := make(map[string][2]int)
	if hasHEAD {
		if nsRaw, nsErr := runGit(ctx, repoRoot, false, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", "HEAD"); nsErr == nil {
			mergeNumstatZ(numstats, nsRaw)
		}
	} else {
		if nsRaw, nsErr := runGit(ctx, repoRoot, false, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", "--cached"); nsErr == nil {
			mergeNumstatZ(numstats, nsRaw)
		}
		if nsRaw, nsErr := runGit(ctx, repoRoot, false, "diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv"); nsErr == nil {
			mergeNumstatZ(numstats, nsRaw)
		}
	}

	truncated := len(entries) > gitMaxFiles
	visible := entries
	if truncated {
		visible = entries[:gitMaxFiles]
	}
	files := make([]SpaceGitFile, 0, len(visible))
	for _, e := range visible {
		counts := numstats[e.Path]
		files = append(files, SpaceGitFile{
			Path:    e.Path,
			Status:  e.Status,
			Added:   counts[0],
			Removed: counts[1],
		})
	}
	return SpaceGitOutput{
		IsGit:      true,
		Branch:     branch,
		DirtyCount: len(entries),
		Files:      files,
		Truncated:  truncated,
	}, http.StatusOK, nil
}

func inspectSpaceGitDiff(
	ctx context.Context,
	repoRoot, rawFile string,
	statusByPath map[string]string,
	hasHEAD bool,
) (SpaceGitOutput, int, error) {
	if strings.ContainsRune(rawFile, 0) || filepath.IsAbs(rawFile) {
		return SpaceGitOutput{}, http.StatusBadRequest, errors.New("invalid relative file path")
	}
	cleaned := filepath.Clean(filepath.FromSlash(rawFile))
	if cleaned == "." || cleaned == "" {
		return SpaceGitOutput{}, http.StatusBadRequest, errors.New("invalid relative file path")
	}
	target := filepath.Join(repoRoot, cleaned)
	rel, err := filepath.Rel(repoRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return SpaceGitOutput{}, http.StatusBadRequest, errors.New("file path escapes repository root")
	}
	gitRel := filepath.ToSlash(rel)

	// Allowlist against active non-ignored `git status` entries to block .gitignore secret exfiltration (.env, *.pem).
	fileStatus, allowed := statusByPath[gitRel]
	if !allowed {
		return SpaceGitOutput{}, http.StatusForbidden, errGitForbidden
	}

	linfo, lerr := os.Lstat(target)
	if lerr != nil {
		if !errors.Is(lerr, os.ErrNotExist) {
			return SpaceGitOutput{}, http.StatusBadRequest, lerr
		}
		// Deleted tracked file: verify nearest existing ancestor resolves inside repoRoot.
		if fileStatus == "??" {
			return SpaceGitOutput{}, http.StatusBadRequest, errors.New("untracked file not found")
		}
		if !ancestorWithinRoot(repoRoot, filepath.Dir(target)) {
			return SpaceGitOutput{}, http.StatusBadRequest, errors.New("file ancestor escapes repository root")
		}
	}

	var diffRaw []byte
	if fileStatus == "??" {
		if linfo == nil || !linfo.Mode().IsRegular() {
			return SpaceGitOutput{}, http.StatusForbidden, errors.New("untracked diff only supports regular files")
		}
		resolvedFile, err := filepath.EvalSymlinks(target)
		if err != nil || !pathWithinRoot(repoRoot, resolvedFile) {
			return SpaceGitOutput{}, http.StatusForbidden, errors.New("untracked file escapes repository root")
		}
		diffRaw, err = runGit(ctx, repoRoot, true, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--", "/dev/null", resolvedFile)
		if err != nil {
			if errors.Is(err, errGitTimeout) {
				return SpaceGitOutput{}, http.StatusGatewayTimeout, err
			}
			return SpaceGitOutput{}, http.StatusBadRequest, err
		}
	} else {
		if linfo != nil && linfo.Mode()&os.ModeSymlink == 0 {
			if resolvedFile, rerr := filepath.EvalSymlinks(target); rerr != nil || !pathWithinRoot(repoRoot, resolvedFile) {
				return SpaceGitOutput{}, http.StatusForbidden, errors.New("file escapes repository root")
			}
		}
		if hasHEAD {
			diffRaw, err = runGit(ctx, repoRoot, false, "diff", "--no-ext-diff", "--no-textconv", "HEAD", "--", gitRel)
		} else {
			diffRaw, err = runGit(ctx, repoRoot, false, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--", gitRel)
			if err == nil && len(bytes.TrimSpace(diffRaw)) == 0 {
				diffRaw, err = runGit(ctx, repoRoot, false, "diff", "--no-ext-diff", "--no-textconv", "--", gitRel)
			}
		}
		if err != nil {
			if errors.Is(err, errGitTimeout) {
				return SpaceGitOutput{}, http.StatusGatewayTimeout, err
			}
			return SpaceGitOutput{}, http.StatusBadRequest, err
		}
	}

	if isBinaryDiff(diffRaw) {
		return SpaceGitOutput{
			IsGit:  true,
			File:   gitRel,
			Status: fileStatus,
			Binary: true,
		}, http.StatusOK, nil
	}

	diffText, truncated := capDiffOutput(string(diffRaw), gitMaxDiffLine, gitMaxDiffByte)
	return SpaceGitOutput{
		IsGit:     true,
		File:      gitRel,
		Status:    fileStatus,
		Diff:      diffText,
		Truncated: truncated,
	}, http.StatusOK, nil
}

func pathWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func ancestorWithinRoot(root, dir string) bool {
	cur := filepath.Clean(dir)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return false
			}
			return pathWithinRoot(root, resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

type porcelainEntry struct {
	Path   string
	Status string
}

func parsePorcelainZ(raw []byte) []porcelainEntry {
	tokens := bytes.Split(raw, []byte{0})
	out := make([]porcelainEntry, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		xy := string(tok[:2])
		filePath := string(tok[3:])
		// For renames/copies (`R`/`C`), porcelain -z emits a second NUL-terminated source path.
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++
		}
		if filePath == "" {
			continue
		}
		out = append(out, porcelainEntry{
			Path:   filepath.ToSlash(filePath),
			Status: normalizePorcelainStatus(xy),
		})
	}
	return out
}

func normalizePorcelainStatus(xy string) string {
	if xy == "??" {
		return "??"
	}
	for _, ch := range []byte{xy[1], xy[0]} {
		switch ch {
		case 'R', 'C', 'D', 'A', 'M', 'U':
			return string(ch)
		}
	}
	return "M"
}

func mergeNumstatZ(dst map[string][2]int, raw []byte) {
	tokens := bytes.Split(raw, []byte{0})
	for i := 0; i < len(tokens); i++ {
		tok := string(tokens[i])
		if tok == "" {
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		added, _ := strconv.Atoi(parts[0])
		removed, _ := strconv.Atoi(parts[1])
		p := parts[2]
		// In `-z` numstat, renames have empty third field followed by old\0new\0.
		if p == "" && i+2 < len(tokens) {
			p = string(tokens[i+2])
			i += 2
		}
		p = filepath.ToSlash(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		cur := dst[p]
		cur[0] += added
		cur[1] += removed
		dst[p] = cur
	}
}

func isBinaryDiff(raw []byte) bool {
	if bytes.IndexByte(raw, 0) >= 0 {
		return true
	}
	return bytes.Contains(raw, []byte("\nBinary files ")) || bytes.HasPrefix(raw, []byte("Binary files "))
}

func capDiffOutput(raw string, maxLines, maxBytes int) (string, bool) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxBytes {
		// Truncate on valid UTF-8 rune boundary.
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = out[:cut]
		truncated = true
	}
	return out, truncated
}
