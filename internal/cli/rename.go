package cli

import (
	"fmt"
	"os"

	"github.com/illegalstudio/ggw/internal/ui"
	"github.com/illegalstudio/ggw/internal/workspace"

	"github.com/spf13/cobra"
)

var renameCmd = &cobra.Command{
	Use:               "rename <new-branch>",
	Short:             "Rename the branch of the current workspace",
	GroupID:           GroupWorktree,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: cobra.NoFileCompletions,
	Long: `Rename the branch of the workspace you are standing in, like git branch -m,
and keep the PR bases ggw saved for stacked branches pointing at it.

The workspace directory keeps its name, so a shell or an agent working in it
is not disturbed. ggw cd finds the workspace under the new branch name right
away.

ggw refuses, before changing anything, to rename:
  - the branch of the main worktree, a detached HEAD, or the default branch;
  - a published branch, one with an upstream or with a copy on a remote: an
    open pull request would stay on the old name;
  - a branch that another workspace, or the repository a copy-on-write
    workspace was snapshotted from, also has under that name;
  - to a name that is invalid or already used locally, on a remote, or by
    another workspace.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Every error from here on is a refusal, not a usage mistake.
		cmd.SilenceUsage = true
		newName := args[0]

		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		ctx, err := workspace.Resolve(cwd)
		if err != nil {
			return err
		}
		list, err := workspace.List(ctx)
		if err != nil {
			return err
		}

		var ws *workspace.Workspace
		for i := range list {
			if list[i].Path == ctx.RepoPath {
				ws = &list[i]
				break
			}
		}
		switch {
		case ws == nil:
			return fmt.Errorf("cannot find the workspace at %s", ctx.RepoPath)
		case ws.Main:
			return fmt.Errorf("ggw rename works from inside a workspace, and this is the main worktree; rename its branch with git branch -m")
		case ws.Branch == "":
			return fmt.Errorf("this workspace is on a detached HEAD: there is no branch to rename")
		case isProtectedMainBranch(ctx, list, ws.Branch):
			return fmt.Errorf("refusing to rename %q, the repository's default branch; start a new branch with git switch -c instead", ws.Branch)
		}

		oldName := ws.Branch
		res, err := workspace.Rename(ctx, list, *ws, newName)
		payload := map[string]any{
			"renamed":    res.Renamed,
			"kind":       string(ws.Kind),
			"path":       ws.Path,
			"old_branch": oldName,
			"new_branch": newName,
			"restacked":  nonNil(res.Restacked),
		}
		if err != nil {
			if !res.Renamed {
				return err
			}
			payload["error"] = err.Error()
			return renameIncompleteError{err: err, payload: payload}
		}

		if done, err := maybeJSON(payload); done {
			return err
		}

		fmt.Printf("%s Branch renamed: %s → %s\n",
			ui.Success.Render("✓"),
			ui.Branch.Render(oldName),
			ui.Branch.Render(newName),
		)
		for _, s := range res.Restacked {
			fmt.Printf("%s PR base of %s updated to %s\n",
				ui.Success.Render("✓"),
				ui.Branch.Render(s.Branch),
				ui.Branch.Render(newName),
			)
		}
		fmt.Printf("  %s\n", ui.Muted.Render("directory unchanged: "+displayPath(ws.Path)))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(renameCmd)
}

// renameIncompleteError reports a rename whose branch changed but whose
// bookkeeping did not all follow. Under --json it carries the full result, so a
// caller learns the branch already has its new name.
type renameIncompleteError struct {
	err     error
	payload map[string]any
}

func (e renameIncompleteError) Error() string    { return e.err.Error() }
func (e renameIncompleteError) Unwrap() error    { return e.err }
func (e renameIncompleteError) JSONPayload() any { return e.payload }

// nonNil keeps an empty list as [] in JSON output rather than null.
func nonNil(s []workspace.Stacked) []workspace.Stacked {
	if s == nil {
		return []workspace.Stacked{}
	}
	return s
}
