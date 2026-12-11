package hud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

func runGitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestSpaceGitSecurityAndEdgeCases(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	hub := mcpserver.NewHub(st)
	mux := http.NewServeMux()
	Mount(mux, hub, "hud-secret")
	ts := httptest.NewServer(mcpserver.LocalhostGuard(mux))
	defer ts.Close()

	getGit := func(cwd, file string) (*http.Response, SpaceGitOutput) {
		t.Helper()
		q := url.Values{}
		q.Set("cwd", cwd)
		if file != "" {
			q.Set("file", file)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/space/git?"+q.Encode(), nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Authorization", "Bearer hud-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET /api/space/git: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out SpaceGitOutput
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	// 1. Non-git directory returns 200 { is_git: false } gracefully.
	nonGit := t.TempDir()
	resp, out := getGit(nonGit, "")
	if resp.StatusCode != http.StatusOK || out.IsGit {
		t.Fatalf("non-git = %d %+v; want 200 is_git=false", resp.StatusCode, out)
	}

	// 2. Repo with NO HEAD commit yet (git init + git add) must still work cleanly.
	noHeadRepo := t.TempDir()
	runGitFixture(t, noHeadRepo, "init")
	if err := os.WriteFile(filepath.Join(noHeadRepo, "init.txt"), []byte("hello init\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitFixture(t, noHeadRepo, "add", "init.txt")
	resp, out = getGit(noHeadRepo, "")
	if resp.StatusCode != http.StatusOK || !out.IsGit || out.DirtyCount != 1 {
		t.Fatalf("no-HEAD list = %d %+v; want 200 dirty=1", resp.StatusCode, out)
	}
	resp, out = getGit(noHeadRepo, "init.txt")
	if resp.StatusCode != http.StatusOK || !strings.Contains(out.Diff, "+hello init") {
		t.Fatalf("no-HEAD diff = %d %+v; want +hello init", resp.StatusCode, out)
	}

	// 3. Full repo with modified, deleted, untracked, ..foo, .gitignore'd .env, and symlink escape.
	repo := t.TempDir()
	runGitFixture(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "mod.go"), []byte("package a\n// old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "del.txt"), []byte("goodbye\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "..foo"), []byte("legit double-dot prefix\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitFixture(t, repo, "add", ".gitignore", "mod.go", "del.txt", "..foo")
	runGitFixture(t, repo, "commit", "-m", "init")

	// Modify mod.go, ..foo; delete del.txt; add untracked new.txt + ignored .env + symlink outside repo.
	if err := os.WriteFile(filepath.Join(repo, "mod.go"), []byte("package a\n// new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "..foo"), []byte("updated double-dot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "del.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("brand new line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET_TOKEN=supersecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideSecret := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outsideSecret, []byte("OUTSIDE_SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(repo, "escape_link")); err != nil {
		t.Fatal(err)
	}

	// List must include mod.go, ..foo, del.txt, new.txt, escape_link, and MUST exclude .env.
	resp, out = getGit(repo, "")
	if resp.StatusCode != http.StatusOK || !out.IsGit || out.DirtyCount < 4 {
		t.Fatalf("repo list = %d %+v", resp.StatusCode, out)
	}
	for _, f := range out.Files {
		if f.Path == ".env" {
			t.Fatalf(".gitignore'd .env leaked into list: %+v", out.Files)
		}
	}

	// Modified file diff.
	resp, out = getGit(repo, "mod.go")
	if resp.StatusCode != http.StatusOK || !strings.Contains(out.Diff, "+// new") {
		t.Fatalf("mod.go diff = %d %+v", resp.StatusCode, out)
	}
	// Legitimate "..foo" filename must NOT be rejected as path traversal.
	resp, out = getGit(repo, "..foo")
	if resp.StatusCode != http.StatusOK || !strings.Contains(out.Diff, "+updated double-dot") {
		t.Fatalf("..foo diff = %d %+v", resp.StatusCode, out)
	}
	// Deleted tracked file must succeed without EvalSymlinks ENOENT.
	resp, out = getGit(repo, "del.txt")
	if resp.StatusCode != http.StatusOK || !strings.Contains(out.Diff, "-goodbye") {
		t.Fatalf("del.txt diff = %d %+v", resp.StatusCode, out)
	}
	// Untracked file must handle `git diff --no-index` exit code 1 cleanly.
	resp, out = getGit(repo, "new.txt")
	if resp.StatusCode != http.StatusOK || !strings.Contains(out.Diff, "+brand new line") {
		t.Fatalf("new.txt diff = %d %+v", resp.StatusCode, out)
	}

	// Security blocks: .gitignore'd .env -> 403; ../etc/passwd -> 400; untracked symlink escape -> 403.
	if r, _ := getGit(repo, ".env"); r.StatusCode != http.StatusForbidden {
		t.Fatalf(".env status = %d; want 403", r.StatusCode)
	}
	if r, _ := getGit(repo, "../etc/passwd"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("../etc/passwd status = %d; want 400", r.StatusCode)
	}
	if r, _ := getGit(repo, "escape_link"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("escape_link status = %d; want 403", r.StatusCode)
	}

	// 4. Git timeout maps explicitly to HTTP 504 Gateway Timeout (bypassing writeJSON default 400).
	expiredCtx, expiredCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expiredCancel()
	_, statusCode, err := inspectSpaceGit(expiredCtx, repo, "")
	if statusCode != http.StatusGatewayTimeout || err == nil {
		t.Fatalf("inspectSpaceGit(expired ctx) = status %d, err=%v; want 504", statusCode, err)
	}
}

func TestSpaceFeedPaginationAndToolHooks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	ws := t.TempDir()
	if _, err := st.UpsertSession(ctx, store.Session{
		ID: "s-space", ManagerKind: string(manager.KindHerdr), ManagerEndpoint: "/tmp/h.sock",
		NativeID: "w1:p1", WorkerKind: "codex", Cwd: ws, State: string(manager.StateNeedsApproval),
	}); err != nil {
		t.Fatal(err)
	}

	hub := mcpserver.NewHub(st)

	// 1. Empty space with no events returns empty slice and does not error on empty SQL IN ().
	emptyFeed, err := hub.SpaceFeed(ctx, mcpserver.SpaceFeedInput{Cwd: t.TempDir(), Since: 0, Limit: 10})
	if err != nil || len(emptyFeed.Items) != 0 {
		t.Fatalf("empty SpaceFeed = %+v, err=%v", emptyFeed, err)
	}

	// 2. Tool-only hook MUST NOT clobber needs_approval state.
	for i := 0; i < 5; i++ {
		if _, err := hub.IngestHookEvent(ctx, mcpserver.HookEvent{
			SessionID: "s-space",
			ToolName:  "edit",
			Files:     []string{"main.go"},
			Detail:    "Edit step",
		}); err != nil {
			t.Fatalf("IngestHookEvent tool %d: %v", i, err)
		}
	}
	gotSess, err := st.GetSession(ctx, "s-space")
	if err != nil || gotSess.State != string(manager.StateNeedsApproval) {
		t.Fatalf("tool-only hook clobbered state: got %q, want needs_approval", gotSess.State)
	}

	// 3. Initial load (since=0, limit=2) returns the LATEST 2 events in ascending seq order!
	feed, err := hub.SpaceFeed(ctx, mcpserver.SpaceFeedInput{Cwd: ws, Since: 0, Limit: 2})
	if err != nil || len(feed.Items) != 2 {
		t.Fatalf("SpaceFeed(since=0, limit=2) = %+v, err=%v", feed, err)
	}
	if feed.Items[0].Seq >= feed.Items[1].Seq || feed.Items[1].Seq != feed.MaxSeq {
		t.Fatalf("expected ascending latest 2 items with max_seq=%d, got %+v", feed.MaxSeq, feed.Items)
	}
	if feed.Items[0].Kind != "hook_tool" || feed.Items[0].ToolName != "edit" {
		t.Fatalf("unexpected feed item: %+v", feed.Items[0])
	}

	// 4. Incremental load (since=maxSeq) with no new events preserves max_seq cursor (never resets to 0).
	inc, err := hub.SpaceFeed(ctx, mcpserver.SpaceFeedInput{Cwd: ws, Since: feed.MaxSeq, Limit: 20})
	if err != nil || len(inc.Items) != 0 || inc.MaxSeq != feed.MaxSeq {
		t.Fatalf("incremental SpaceFeed = %+v, err=%v; want empty with max_seq=%d", inc, err, feed.MaxSeq)
	}
}
