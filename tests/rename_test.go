package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type renamePayload struct {
	Renamed   bool   `json:"renamed"`
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	OldBranch string `json:"old_branch"`
	NewBranch string `json:"new_branch"`
	Restacked []struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
	} `json:"restacked"`
}

func decodeRename(t *testing.T, out string) renamePayload {
	t.Helper()
	var p renamePayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("rename JSON is invalid: %v\n%s", err, out)
	}
	return p
}

func layoutDir(home string) string {
	return filepath.Join(home, ".local", "share", "worktrees", "acme", "api")
}

func TestCLIRenameWorktreeKeepsDirectoryAndRestacksChildren(t *testing.T) {
	home := setupHome(t)
	repo := initGitRepo(t, home)
	for _, args := range [][]string{
		{"create", "--wt", "parent", "--from", "main"},
		{"create", "--wt", "child", "--from", "parent"},
	} {
		if out, err := runGGW(t, home, repo, args...); err != nil {
			t.Fatalf("ggw %v failed: %v\n%s", args, err, out)
		}
	}
	parent := filepath.Join(layoutDir(home), "parent")
	child := filepath.Join(layoutDir(home), "child")

	// From a subdirectory, as an agent deep in the tree would run it.
	sub := filepath.Join(parent, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := runGGW(t, home, sub, "--json", "rename", "feat/parent-2")
	if err != nil {
		t.Fatalf("rename failed: %v\n%s", err, out)
	}
	p := decodeRename(t, out)
	if !p.Renamed || p.Kind != "worktree" || p.OldBranch != "parent" || p.NewBranch != "feat/parent-2" || p.Path != canonicalPath(t, parent) {
		t.Fatalf("unexpected payload: %+v", p)
	}
	if len(p.Restacked) != 1 || p.Restacked[0].Branch != "child" || p.Restacked[0].Repo != canonicalPath(t, repo) {
		t.Fatalf("restacked = %+v, want child in the main repository", p.Restacked)
	}

	if got := runGit(t, home, parent, "branch", "--show-current"); got != "feat/parent-2" {
		t.Fatalf("branch = %q, want feat/parent-2", got)
	}
	if _, err := runGitCommand(t, home, repo, "show-ref", "--verify", "refs/heads/parent"); err == nil {
		t.Fatal("the old branch still exists")
	}
	assertPRBase(t, home, parent, "feat/parent-2", "main")
	assertPRBase(t, home, child, "child", "feat/parent-2")

	out, err = runGGW(t, home, repo, "cd", "feat/parent-2")
	if err != nil || strings.TrimSpace(out) != canonicalPath(t, parent) {
		t.Fatalf("ggw cd feat/parent-2 = %q (%v), want %s", out, err, parent)
	}
}

func TestCLIRenameRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, home, repo, ws string)
		inMain bool
		to     string
		want   string
	}{
		{name: "main worktree", inMain: true, to: "other", want: "main worktree"},
		{name: "detached HEAD", to: "other", want: "detached HEAD",
			setup: func(t *testing.T, home, repo, ws string) { runGit(t, home, ws, "checkout", "--detach") }},
		{name: "upstream", to: "other", want: "it tracks origin/feat",
			setup: func(t *testing.T, home, repo, ws string) {
				runGit(t, home, ws, "config", "branch.feat.remote", "origin")
				runGit(t, home, ws, "config", "branch.feat.merge", "refs/heads/feat")
			}},
		{name: "remote copy", to: "other", want: "already published as origin/feat",
			setup: func(t *testing.T, home, repo, ws string) {
				runGit(t, home, repo, "update-ref", "refs/remotes/origin/feat", "HEAD")
			}},
		{name: "same name", to: "feat", want: "already named"},
		{name: "invalid name", to: "bad..name", want: "not a valid branch name"},
		{name: "HEAD", to: "HEAD", want: "not a valid branch name"},
		{name: "local branch taken", to: "taken", want: `a branch named "taken" already exists`,
			setup: func(t *testing.T, home, repo, ws string) { runGit(t, home, repo, "branch", "taken") }},
		{name: "remote branch taken", to: "taken", want: "already exists on the remote: origin/taken",
			setup: func(t *testing.T, home, repo, ws string) {
				runGit(t, home, repo, "update-ref", "refs/remotes/origin/taken", "HEAD")
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupHome(t)
			repo := initGitRepo(t, home)
			if out, err := runGGW(t, home, repo, "create", "--wt", "feat"); err != nil {
				t.Fatalf("create failed: %v\n%s", err, out)
			}
			ws := filepath.Join(layoutDir(home), "feat")
			if tc.setup != nil {
				tc.setup(t, home, repo, ws)
			}
			cwd := ws
			if tc.inMain {
				cwd = repo
			}
			before := runGit(t, home, cwd, "rev-parse", "--abbrev-ref", "HEAD")

			out, err := runGGW(t, home, cwd, "rename", tc.to)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("expected refusal containing %q, got err=%v:\n%s", tc.want, err, out)
			}
			if strings.Contains(out, "Usage:") {
				t.Fatalf("a refusal should not print usage:\n%s", out)
			}
			if after := runGit(t, home, cwd, "rev-parse", "--abbrev-ref", "HEAD"); after != before {
				t.Fatalf("refused rename still changed the branch: %q → %q", before, after)
			}
		})
	}
}

func TestCLIRenameRefusesTheDefaultBranch(t *testing.T) {
	home := setupHome(t)
	repo := initGitRepo(t, home)
	runGit(t, home, repo, "switch", "-c", "elsewhere")
	if out, err := runGGW(t, home, repo, "create", "--wt", "main"); err != nil {
		t.Fatalf("create failed: %v\n%s", err, out)
	}
	ws := filepath.Join(layoutDir(home), "main")

	out, err := runGGW(t, home, ws, "rename", "trunk")
	if err == nil || !strings.Contains(out, "default branch") {
		t.Fatalf("expected default-branch refusal, got err=%v:\n%s", err, out)
	}
	if got := runGit(t, home, ws, "branch", "--show-current"); got != "main" {
		t.Fatalf("branch = %q, want main", got)
	}
}

func TestCLIRenameCoWUpdatesMarkerAndEveryStackedChild(t *testing.T) {
	home, repo := setupCoWRepo(t)
	parent := createCowParent(t, home, repo, "parent")
	runGit(t, home, parent, "commit", "--allow-empty", "-m", "parent feature")
	for _, args := range [][]string{
		{"create", "--wt", "child-wt", "--from", "parent"},
		{"create", "--cow", "child-cow", "--from", "parent"},
	} {
		if out, err := runGGW(t, home, parent, args...); err != nil {
			t.Fatalf("ggw %v failed: %v\n%s", args, err, out)
		}
	}
	childWt := filepath.Join(layoutDir(home), "child-wt")
	childCoW := filepath.Join(layoutDir(home), "child-cow")
	before := readMarker(t, parent)

	out, err := runGGW(t, home, parent, "--json", "rename", "parent-2")
	if err != nil {
		t.Fatalf("rename failed: %v\n%s", err, out)
	}
	p := decodeRename(t, out)
	if !p.Renamed || p.Kind != "cow" {
		t.Fatalf("unexpected payload: %+v", p)
	}
	// child-cow inherited a copy of child-wt's setting from the source; only
	// each repository's own branch counts, so each child is reported once.
	restacked := map[string]string{}
	for _, s := range p.Restacked {
		restacked[s.Branch] = s.Repo
	}
	if len(p.Restacked) != 2 || restacked["child-wt"] != canonicalPath(t, repo) || restacked["child-cow"] != canonicalPath(t, childCoW) {
		t.Fatalf("restacked = %+v, want child-wt in the main repository and child-cow in its own workspace", p.Restacked)
	}

	if got := runGit(t, home, parent, "branch", "--show-current"); got != "parent-2" {
		t.Fatalf("branch = %q, want parent-2", got)
	}
	assertPRBase(t, home, childWt, "child-wt", "parent-2")
	assertPRBase(t, home, childCoW, "child-cow", "parent-2")

	after := readMarker(t, parent)
	if after["branch"] != "parent-2" {
		t.Fatalf("marker branch = %v, want parent-2", after["branch"])
	}
	for _, key := range []string{"created_at", "source_repo", "backend", "org", "repo"} {
		if after[key] != before[key] {
			t.Fatalf("marker %s changed from %v to %v", key, before[key], after[key])
		}
	}
}

func TestCLIRenameCoWRefusesBranchesItDoesNotOwnAlone(t *testing.T) {
	t.Run("branch also in the source repository", func(t *testing.T) {
		home, repo := setupCoWRepo(t)
		runGit(t, home, repo, "branch", "shared")
		ws := createCowParent(t, home, repo, "shared")

		out, err := runGGW(t, home, ws, "rename", "renamed")
		if err == nil || !strings.Contains(out, "snapshotted from") {
			t.Fatalf("expected refusal, got err=%v:\n%s", err, out)
		}
	})

	t.Run("branch also in a sibling workspace", func(t *testing.T) {
		home, repo := setupCoWRepo(t)
		ws := createCowParent(t, home, repo, "feat")
		if out, err := runGGW(t, home, repo, "create", "--cow", "feat", "--as", "feat-copy"); err != nil {
			t.Fatalf("create copy failed: %v\n%s", err, out)
		}

		out, err := runGGW(t, home, ws, "rename", "renamed")
		if err == nil || !strings.Contains(out, "is on it too") {
			t.Fatalf("expected refusal, got err=%v:\n%s", err, out)
		}
	})

	t.Run("new name used by a sibling workspace", func(t *testing.T) {
		home, repo := setupCoWRepo(t)
		ws := createCowParent(t, home, repo, "feat")
		createCowParent(t, home, repo, "other")

		out, err := runGGW(t, home, ws, "rename", "other")
		if err == nil || !strings.Contains(out, `already on a branch named "other"`) {
			t.Fatalf("expected refusal, got err=%v:\n%s", err, out)
		}
	})
}

func readMarker(t *testing.T, ws string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ws, ".git", "ggw.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("marker is invalid: %v\n%s", err, data)
	}
	return m
}
