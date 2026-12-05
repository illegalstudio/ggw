package worktree

import (
	"reflect"
	"testing"
)

func TestParsePRBaseDependents(t *testing.T) {
	out := "branch.child.gh-merge-base feat/parent\n" +
		"branch.feat/child.v2.gh-merge-base feat/parent\n" +
		"branch.other.gh-merge-base main\n" +
		"branch.prefix.gh-merge-base feat/parent-2\n"

	got := parsePRBaseDependents(out, "feat/parent")
	want := []string{"child", "feat/child.v2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dependents = %q, want %q", got, want)
	}
	if got := parsePRBaseDependents("", "main"); got != nil {
		t.Fatalf("empty config yields %q, want none", got)
	}
}
