package worktree

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// ValidateBranchName reports whether name can be given to a new local branch.
//
// check-ref-format alone is not enough: it accepts "HEAD" and names starting
// with "-", both of which git branch refuses, the second because it would read
// as an option.
func ValidateBranchName(repoPath, name string) error {
	invalid := fmt.Errorf("%q is not a valid branch name", name)
	if name == "" || name == "HEAD" || strings.HasPrefix(name, "-") {
		return invalid
	}
	if exec.Command("git", "-C", repoPath, "check-ref-format", "refs/heads/"+name).Run() != nil {
		return invalid
	}
	return nil
}

// Upstream describes the upstream configured for branch, such as
// "origin/feature/x", or returns "" when there is none. A half-configured
// upstream still counts: either key is enough for git push to act on it.
func Upstream(repoPath, branch string) string {
	remote := configValue(repoPath, "branch."+branch+".remote")
	merge := strings.TrimPrefix(configValue(repoPath, "branch."+branch+".merge"), "refs/heads/")
	switch {
	case remote == "" && merge == "":
		return ""
	case remote == "":
		return merge
	case merge == "":
		return remote
	default:
		return remote + "/" + merge
	}
}

func configValue(repoPath, key string) string {
	out, err := exec.Command("git", "-C", repoPath, "config", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// RemoteCopies returns the remote-tracking refs that hold a branch of the
// same name, such as "origin/feature/x", one per remote that has it.
func RemoteCopies(repoPath, branch string) ([]string, error) {
	out, err := exec.Command("git", "-C", repoPath, "remote").Output()
	if err != nil {
		return nil, gitError("git remote", err)
	}
	var copies []string
	for _, remote := range nonEmptyLines(string(out)) {
		ref := "refs/remotes/" + remote + "/" + branch
		if exec.Command("git", "-C", repoPath, "show-ref", "--verify", "--quiet", ref).Run() == nil {
			copies = append(copies, remote+"/"+branch)
		}
	}
	return copies, nil
}

// RenameBranch renames a local branch. git moves its reflog and its config
// section (upstream, saved PR base) along with it, and updates HEAD in every
// worktree that has it checked out.
func RenameBranch(repoPath, oldName, newName string) error {
	cmd := exec.Command("git", "-C", repoPath, "branch", "-m", "--", oldName, newName)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git branch -m %s %s failed: %w: %s", oldName, newName, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
