package git

import (
	"path/filepath"
	"strings"
	"testing"
)

// squashFixture makes a repo with worktree feat/a holding two pushed
// commits, plus a second clone ("github") that can merge it into main the
// way GitHub does. The worktree's repo only fetches, so its local main
// stays stale, as it does in real use.
func squashFixture(t *testing.T) (wt, other string) {
	t.Helper()
	scriptDir, _ := hibernateFixture(t, "core")
	core := filepath.Join(scriptDir, "core")
	wt = filepath.Join(scriptDir, "core-lts", "feat-a")
	gitRun(t, core, "worktree", "add", "-b", "feat/a", wt)
	writeFileT(t, filepath.Join(wt, "a.txt"), "one\n")
	gitRun(t, wt, "add", ".")
	gitRun(t, wt, "commit", "-m", "a1")
	writeFileT(t, filepath.Join(wt, "a.txt"), "one\ntwo\n")
	writeFileT(t, filepath.Join(wt, "b.txt"), "b\n")
	gitRun(t, wt, "add", ".")
	gitRun(t, wt, "commit", "-m", "a2")
	gitRun(t, wt, "push", "-u", "origin", "feat/a")

	origin := strings.TrimSpace(gitRun(t, core, "remote", "get-url", "origin"))
	other = filepath.Join(t.TempDir(), "github")
	gitRun(t, filepath.Dir(other), "clone", origin, other)
	// main moves on independently before the PR lands
	writeFileT(t, filepath.Join(other, "unrelated.txt"), "x\n")
	gitRun(t, other, "add", ".")
	gitRun(t, other, "commit", "-m", "unrelated")
	return wt, other
}

func landOnMain(t *testing.T, other, mode string) {
	t.Helper()
	switch mode {
	case "squash":
		gitRun(t, other, "merge", "--squash", "origin/feat/a")
		gitRun(t, other, "commit", "-m", "feat a (#1)")
	case "merge":
		gitRun(t, other, "merge", "--no-ff", "-m", "Merge pull request #1", "origin/feat/a")
	}
	// later work on main touching the same file must not hide the squash
	writeFileT(t, filepath.Join(other, "a.txt"), "one\ntwo\nthree\n")
	gitRun(t, other, "add", ".")
	gitRun(t, other, "commit", "-m", "follow-up")
	gitRun(t, other, "push", "origin", "main")
}

func TestSquashMergedBranchIsMerged(t *testing.T) {
	wt, other := squashFixture(t)
	landOnMain(t, other, "squash")
	gitRun(t, wt, "fetch", "origin")
	if st, txt := GetWorktreeStatus(wt, "main"); st != StatusMergedCleanable {
		t.Fatalf("squash-merged branch reported %s (%s), want merged_cleanable", st.Slug(), txt)
	}
}

func TestSquashMergedThenExtraCommitIsNotMerged(t *testing.T) {
	wt, other := squashFixture(t)
	landOnMain(t, other, "squash")
	gitRun(t, wt, "fetch", "origin")
	writeFileT(t, filepath.Join(wt, "c.txt"), "more work\n")
	gitRun(t, wt, "add", ".")
	gitRun(t, wt, "commit", "-m", "after the squash")
	gitRun(t, wt, "push")
	if st, txt := GetWorktreeStatus(wt, "main"); st == StatusMergedCleanable || st == StatusMergedDirty {
		t.Fatalf("branch with a commit after its squash merge reported %s (%s)", st.Slug(), txt)
	}
}

func TestMergeCommitMergedBranchIsMerged(t *testing.T) {
	wt, other := squashFixture(t)
	landOnMain(t, other, "merge")
	gitRun(t, wt, "fetch", "origin")
	if st, txt := GetWorktreeStatus(wt, "main"); st != StatusMergedCleanable {
		t.Fatalf("merge-commit-merged branch reported %s (%s), want merged_cleanable", st.Slug(), txt)
	}
}

// The real-world case: one commit, squash-merged on GitHub, local main stale.
func TestSingleCommitSquashAgainstStaleLocalMain(t *testing.T) {
	scriptDir, core := hibernateFixture(t, "core")
	wt := filepath.Join(scriptDir, "core-lts", "feat-b")
	gitRun(t, core, "worktree", "add", "-b", "feat/b", wt)
	writeFileT(t, filepath.Join(wt, "b.txt"), "b\n")
	gitRun(t, wt, "add", ".")
	gitRun(t, wt, "commit", "-m", "b")
	gitRun(t, wt, "push", "-u", "origin", "feat/b")
	origin := strings.TrimSpace(gitRun(t, core, "remote", "get-url", "origin"))
	other := filepath.Join(t.TempDir(), "github")
	gitRun(t, filepath.Dir(other), "clone", origin, other)
	gitRun(t, other, "merge", "--squash", "origin/feat/b")
	gitRun(t, other, "commit", "-m", "b (#2)")
	gitRun(t, other, "push", "origin", "main")
	gitRun(t, wt, "fetch", "origin")
	if st, txt := GetWorktreeStatus(wt, "main"); st != StatusMergedCleanable {
		t.Fatalf("squash-merged branch vs stale local main reported %s (%s)", st.Slug(), txt)
	}
}

// Unchanged semantics: a pushed branch with unmerged work is not merged,
// and a branch with no commits and no remote is new, not merged.
func TestUnmergedAndNewBranchesUnchanged(t *testing.T) {
	wt, other := squashFixture(t)
	gitRun(t, other, "push", "origin", "main") // only the unrelated commit
	gitRun(t, wt, "fetch", "origin")
	if st, txt := GetWorktreeStatus(wt, "main"); st != StatusClean {
		t.Fatalf("unmerged pushed branch reported %s (%s), want clean", st.Slug(), txt)
	}

	scriptDir, core := hibernateFixture(t, "core")
	fresh := filepath.Join(scriptDir, "core-lts", "feat-new")
	gitRun(t, core, "worktree", "add", "-b", "feat/new", fresh)
	if st, txt := GetWorktreeStatus(fresh, "main"); st != StatusNew {
		t.Fatalf("fresh branch reported %s (%s), want new", st.Slug(), txt)
	}
}
