package workspace

import (
	"fmt"
	"strings"

	"github.com/illegalstudio/ggw/internal/cow"
	"github.com/illegalstudio/ggw/internal/worktree"
)

// Stacked is a branch whose saved PR base is the branch being renamed, and the
// repository whose config holds that setting.
type Stacked struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
}

// RenameResult reports what Rename changed.
type RenameResult struct {
	// Renamed reports whether the branch itself was renamed. An error returned
	// with Renamed set means only the follow-up bookkeeping failed, and the
	// error says what is left to fix.
	Renamed bool
	// Restacked lists the branches whose PR base now names the new branch.
	Restacked []Stacked
}

// Rename gives the branch checked out in ws a new name.
//
// The workspace directory stays where it is: a shell or an agent working in it
// holds that path, and moving it would leave them in a place that no longer
// exists by that name. Workspaces are looked up by branch, so the new name
// finds it right away.
//
// git branch -m already carries the branch's own settings along. What it
// leaves behind are the references to it by name that ggw wrote: the PR base of
// every branch stacked on it, and a copy-on-write workspace's marker. Rename
// updates those too.
//
// Every check runs before anything changes. Once the branch is renamed, a
// failure in the bookkeeping is reported with the command that finishes it,
// instead of undoing a rename that has already succeeded.
func Rename(ctx *Context, list []Workspace, ws Workspace, newName string) (RenameResult, error) {
	var res RenameResult
	oldName := ws.Branch

	if err := checkRename(ctx, list, ws, newName); err != nil {
		return res, err
	}
	stacked, err := stackedOn(ctx, list, oldName)
	if err != nil {
		return res, err
	}

	if err := worktree.RenameBranch(ws.Path, oldName, newName); err != nil {
		return res, err
	}
	res.Renamed = true

	var failures []string
	if ws.Kind == KindCoW {
		if err := cow.SetBranch(ws.Path, newName); err != nil {
			failures = append(failures, fmt.Sprintf("the workspace marker still names %q (used for diagnostics only): %v", oldName, err))
		}
	}
	for _, s := range stacked {
		if err := worktree.SetPRBase(s.Repo, s.Branch, newName); err != nil {
			failures = append(failures, fmt.Sprintf("%v; finish it with:\n    git -C %s config %s %s",
				err, shellQuote(s.Repo), shellQuote("branch."+s.Branch+".gh-merge-base"), shellQuote(newName)))
			continue
		}
		res.Restacked = append(res.Restacked, s)
	}
	if len(failures) > 0 {
		return res, fmt.Errorf("branch %q was renamed to %q, but:\n  %s", oldName, newName, strings.Join(failures, "\n  "))
	}
	return res, nil
}

// checkRename refuses every rename that would leave the branch known by its
// old name somewhere ggw cannot update, or that would take a name already in
// use.
func checkRename(ctx *Context, list []Workspace, ws Workspace, newName string) error {
	oldName := ws.Branch
	if newName == oldName {
		return fmt.Errorf("the branch is already named %q", newName)
	}
	if err := worktree.ValidateBranchName(ws.Path, newName); err != nil {
		return err
	}

	// A published branch lives on under its old name: on the remote, and in
	// any pull request opened from it. Renaming the local copy only splits it.
	if up := worktree.Upstream(ws.Path, oldName); up != "" {
		return fmt.Errorf("refusing to rename %q: it tracks %s, so it is already published; an open pull request would stay on the old name", oldName, up)
	}
	published, err := worktree.RemoteCopies(ws.Path, oldName)
	if err != nil {
		return err
	}
	if len(published) > 0 {
		return fmt.Errorf("refusing to rename %q: it is already published as %s; an open pull request would stay on the old name", oldName, strings.Join(published, ", "))
	}

	// Copies of the branch outside this workspace would keep the old name.
	// git forbids two worktrees on one branch, but copy-on-write workspaces
	// are independent repositories and can share one.
	for _, w := range list {
		if w.Path != ws.Path && w.Branch == oldName {
			return fmt.Errorf("refusing to rename %q: the workspace at %s is on it too, and would keep the old name", oldName, w.Path)
		}
	}
	if ws.Kind == KindCoW && ctx.MainPath != "" && worktree.BranchExistsLocal(ctx.MainPath, oldName) {
		return fmt.Errorf("refusing to rename %q: the repository this workspace was snapshotted from (%s) has a branch of that name too, and would keep it", oldName, ctx.MainPath)
	}

	// The new name must be free everywhere the branch can meet it again. A
	// copy-on-write branch goes back to its source repository, so that one is
	// checked as well; a worktree shares its refs with the main repository.
	repos := []string{ws.Path}
	if ws.Kind == KindCoW && ctx.MainPath != "" {
		repos = append(repos, ctx.MainPath)
	}
	for _, repo := range repos {
		if worktree.BranchExistsLocal(repo, newName) {
			if repo == ws.Path {
				return fmt.Errorf("a branch named %q already exists", newName)
			}
			return fmt.Errorf("a branch named %q already exists in %s", newName, repo)
		}
		taken, err := worktree.RemoteCopies(repo, newName)
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			return fmt.Errorf("a branch named %q already exists on the remote: %s", newName, strings.Join(taken, ", "))
		}
	}
	for _, w := range list {
		if w.Branch == newName {
			return fmt.Errorf("the workspace at %s is already on a branch named %q", w.Path, newName)
		}
	}
	return nil
}

// stackedOn finds the branches whose saved PR base is branch, in every
// repository of the family.
//
// The main repository's config holds the setting for all of its branches, and
// its linked worktrees share it. A copy-on-write workspace keeps its own config,
// but only the branch it has checked out is its own: the rest of its branches,
// and their settings, are copies the snapshot inherited from the source.
func stackedOn(ctx *Context, list []Workspace, branch string) ([]Stacked, error) {
	var out []Stacked
	if ctx.MainPath != "" {
		names, err := worktree.PRBaseDependents(ctx.MainPath, branch)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			out = append(out, Stacked{Repo: ctx.MainPath, Branch: name})
		}
	}
	for _, w := range list {
		if w.Kind != KindCoW || w.Branch == "" {
			continue
		}
		names, err := worktree.PRBaseDependents(w.Path, branch)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if name == w.Branch {
				out = append(out, Stacked{Repo: w.Path, Branch: name})
			}
		}
	}
	return out, nil
}
