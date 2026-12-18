package git

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// GetWorktreeStatus replicates the get_worktree_status() logic from lts.sh.
func GetWorktreeStatus(wtPath, basisBranch string) (WTStatus, string) {
	st, txt, _ := GetWorktreeDetail(wtPath, basisBranch)
	return st, txt
}

// GetWorktreeDetail is GetWorktreeStatus plus the raw sync numbers, from a
// single `git status --porcelain=v2 --branch` (the expensive call).
func GetWorktreeDetail(wtPath, basisBranch string) (WTStatus, string, SyncInfo) {
	var si SyncInfo
	st, txt := worktreeStatus(wtPath, basisBranch, &si)
	return st, txt, si
}

func worktreeStatus(wtPath, basisBranch string, si *SyncInfo) (WTStatus, string) {
	porcelain, err := RunGit(wtPath, "status", "--porcelain=v2", "--branch")
	if err != nil {
		// Only a directory that is really gone is "missing" (safe to prune)
		if _, serr := os.Stat(wtPath); os.IsNotExist(serr) {
			return StatusMissing, "missing"
		}
		return StatusUnknown, "unreadable by git"
	}

	// One pass over the v2 output: branch headers + one line per change
	var currentBranch, upstream string
	abKnown := false
	var ahead, behind, changedCount int
	for _, line := range strings.Split(porcelain, "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "# branch.head "):
			if h := strings.TrimPrefix(line, "# branch.head "); h != "(detached)" {
				currentBranch = h
			}
		case strings.HasPrefix(line, "# branch.upstream "):
			upstream = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			if _, err := fmt.Sscanf(strings.TrimPrefix(line, "# branch.ab "), "+%d -%d", &ahead, &behind); err == nil {
				abKnown = true
			}
		case strings.HasPrefix(line, "#"):
		default:
			changedCount++
		}
	}
	var localStatus string
	if changedCount > 0 {
		localStatus = fmt.Sprintf("%d changed", changedCount)
	}
	si.Branch, si.ChangedFiles = currentBranch, changedCount

	// Detached HEAD: no branch to sync or merge. What matters is whether
	// HEAD's commits are reachable from any branch; if not, deleting the
	// worktree orphans them.
	if currentBranch == "" {
		if refs, _ := RunGit(wtPath, "for-each-ref", "--contains", "HEAD", "--count=1", "refs/heads", "refs/remotes"); strings.TrimSpace(refs) == "" {
			return StatusUnknown, "detached HEAD with commits on no branch"
		}
		if localStatus != "" {
			return StatusChanged, localStatus + " | detached"
		}
		return StatusClean, "detached"
	}

	var syncStatus string

	// Upstream first (ahead/behind straight from status), then origin/<branch>
	var remoteRef string
	if upstream != "" && abKnown {
		remoteRef = upstream
	} else if refExists(wtPath, "refs/remotes/origin/"+currentBranch) {
		remoteRef = "origin/" + currentBranch
		aheadStr, _ := RunGit(wtPath, "rev-list", "--count", remoteRef+"..HEAD")
		behindStr, _ := RunGit(wtPath, "rev-list", "--count", "HEAD.."+remoteRef)
		ahead, _ = strconv.Atoi(aheadStr)
		behind, _ = strconv.Atoi(behindStr)
	}

	if remoteRef != "" {
		si.Upstream, si.Ahead, si.Behind = remoteRef, ahead, behind
		if ahead > 0 && behind > 0 {
			syncStatus = "diverged"
		} else if ahead > 0 {
			syncStatus = fmt.Sprintf("%d to push", ahead)
		} else if behind > 0 {
			syncStatus = fmt.Sprintf("%d to pull", behind)
		} else {
			syncStatus = "synced"
		}
	} else {
		syncStatus = "no remote"
	}

	// Detect main branch for merge/new detection
	mainBranch := ""
	candidates := []string{basisBranch}
	if basisBranch != "main" {
		candidates = append(candidates, "main")
	}
	if basisBranch != "master" {
		candidates = append(candidates, "master")
	}
	for _, c := range candidates {
		if refExists(wtPath, "refs/heads/"+c) {
			mainBranch = c
			break
		}
	}

	// Check merged/new. The local basis branch decides first (existing
	// semantics); when it says "not merged" the remote-tracking basis
	// (origin/<basis>) gets a turn too, because the local ref is usually
	// stale: PRs merge on GitHub and only `git fetch` brings that in.
	isMerged := false
	isNew := false

	if mainBranch != "" && currentBranch != mainBranch {
		mergedBase := ""
		for _, base := range mergeBases(wtPath, mainBranch) {
			unique, merged := mergedInto(wtPath, base)
			if unique == 0 {
				if syncStatus == "no remote" {
					isNew = true
				} else {
					isMerged = true
				}
			} else {
				isMerged = merged
			}
			if isNew || isMerged {
				mergedBase = base
				break
			}
		}
		// Merged locally isn't enough: commits that exist only on the
		// branch's remote (pushed by someone else, not pulled) are work a
		// cleanup with --remote would destroy.
		if isMerged && remoteRef != "" && behind > 0 {
			if n, _ := strconv.Atoi(strings.TrimSpace(mustGit(wtPath, "rev-list", "--count", remoteRef, "^HEAD", "^"+mergedBase))); n > 0 {
				isMerged = false
			}
		}
	}

	// Build final status
	if isNew {
		if localStatus != "" {
			return StatusNewDirty, localStatus + " | new"
		}
		return StatusNew, "new"
	}
	if isMerged {
		if localStatus != "" {
			return StatusMergedDirty, localStatus + " | merged"
		}
		return StatusMergedCleanable, "merged · cleanable"
	}
	if localStatus != "" {
		return StatusChanged, localStatus + " | " + syncStatus
	}
	if syncStatus == "synced" {
		return StatusClean, "clean"
	}
	if syncStatus == "diverged" {
		return StatusDiverged, syncStatus
	}
	if strings.Contains(syncStatus, "to push") {
		return StatusToPush, syncStatus
	}
	if strings.Contains(syncStatus, "to pull") {
		return StatusToPull, syncStatus
	}
	if syncStatus == "no remote" {
		return StatusNoRemote, syncStatus
	}

	return StatusClean, syncStatus
}

// DeleteRisk describes what deleting a worktree in this status would lose.
// dangerous = true means the deletion destroys work that exists nowhere
// else, so callers must demand an explicit, typed / forced confirmation.
func DeleteRisk(status WTStatus) (warning string, dangerous bool) {
	switch status {
	case StatusChanged:
		return "Uncommitted changes will be LOST", true
	case StatusDiverged:
		return "CRITICAL: Unpushed commits will be permanently lost", true
	case StatusToPush:
		return "Unpushed commits will be LOST", true
	case StatusNoRemote:
		return "Branch was never pushed — ALL work will be LOST", true
	case StatusMergedDirty:
		return "Uncommitted changes will be LOST (branch is merged)", true
	case StatusNewDirty:
		return "Uncommitted changes will be LOST (new branch)", true
	case StatusMissing:
		return "Worktree directory is missing — will clean up git references", false
	case StatusUnknown:
		return "Git can't read this worktree, so its contents can't be checked — everything in the folder will be LOST", true
	default:
		return "", false
	}
}

// HasRemoteBranch reports whether a worktree status implies its branch
// exists on the remote (so deleting / renaming the remote is meaningful).
func HasRemoteBranch(status WTStatus) bool {
	switch status {
	case StatusNew, StatusNewDirty, StatusNoRemote:
		return false
	default:
		return true
	}
}

// Slug returns the stable machine name of a status (CLI JSON output).
func (s WTStatus) Slug() string {
	switch s {
	case StatusClean:
		return "clean"
	case StatusChanged:
		return "changed"
	case StatusMergedCleanable:
		return "merged_cleanable"
	case StatusDiverged:
		return "diverged"
	case StatusToPush:
		return "to_push"
	case StatusToPull:
		return "to_pull"
	case StatusNew:
		return "new"
	case StatusNoRemote:
		return "no_remote"
	case StatusMissing:
		return "missing"
	case StatusMergedDirty:
		return "merged_dirty"
	case StatusNewDirty:
		return "new_dirty"
	case StatusUnknown:
		return "unknown"
	}
	return "unknown"
}

// SyncInfo is the raw sync state of a worktree checkout.
type SyncInfo struct {
	Branch       string `json:"branch"`
	ChangedFiles int    `json:"changed_files"`
	Upstream     string `json:"upstream,omitempty"` // "" = no remote branch
	Ahead        int    `json:"ahead"`
	Behind       int    `json:"behind"`
}

// GetSyncInfo reports changed-file count and ahead/behind against the
// upstream (or origin/<branch>), mirroring GetWorktreeStatus's rules.
func GetSyncInfo(wtPath string) SyncInfo {
	var si SyncInfo
	if out, err := RunGit(wtPath, "status", "--porcelain"); err == nil {
		if out = strings.TrimSpace(out); out != "" {
			si.ChangedFiles = len(strings.Split(out, "\n"))
		}
	}
	si.Branch, _ = RunGit(wtPath, "branch", "--show-current")
	if up, err := RunGit(wtPath, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil && up != "" {
		si.Upstream = up
	} else if si.Branch != "" {
		if _, err := RunGit(wtPath, "rev-parse", "--verify", "origin/"+si.Branch); err == nil {
			si.Upstream = "origin/" + si.Branch
		}
	}
	if si.Upstream != "" {
		a, _ := RunGit(wtPath, "rev-list", "--count", si.Upstream+"..HEAD")
		b, _ := RunGit(wtPath, "rev-list", "--count", "HEAD.."+si.Upstream)
		si.Ahead, _ = strconv.Atoi(a)
		si.Behind, _ = strconv.Atoi(b)
	}
	return si
}

// StatusSeverity orders statuses by how much unrecoverable work they hold.
func StatusSeverity(s WTStatus) int {
	switch s {
	case StatusMergedCleanable, StatusClean:
		return 0
	case StatusNew, StatusToPull, StatusMissing:
		return 1
	case StatusMergedDirty, StatusNewDirty, StatusChanged:
		return 3
	case StatusToPush, StatusNoRemote:
		return 4
	case StatusDiverged:
		return 5
	case StatusUnknown:
		return 6
	}
	return 2
}

// AggregateStatus combines member statuses of a mono group: merged ·
// cleanable only when every member is; otherwise the most severe member
// (so one member with unpushed work protects the whole group).
func AggregateStatus(statuses []WTStatus, texts []string) (WTStatus, string) {
	if len(statuses) == 0 {
		return StatusMissing, "missing"
	}
	allCleanable := true
	worst, worstText := -1, ""
	var worstSt WTStatus
	for i, st := range statuses {
		if st != StatusMergedCleanable {
			allCleanable = false
		}
		sev := StatusSeverity(st)
		if st == StatusMergedCleanable {
			sev = -1 // never the representative unless all members are
		}
		if sev > worst {
			worst, worstSt = sev, st
			if i < len(texts) {
				worstText = texts[i]
			}
		}
	}
	if allCleanable {
		return StatusMergedCleanable, "merged · cleanable"
	}
	return worstSt, worstText
}

// mergeBases lists the refs a branch is checked against for merged/new:
// the local basis branch, then origin/<basis> when it exists and points
// somewhere else (same commit = same answer, so it is skipped).
func mergeBases(dir, mainBranch string) []string {
	bases := []string{mainBranch}
	remote := "origin/" + mainBranch
	if !refExists(dir, "refs/remotes/"+remote) {
		return bases
	}
	if out, err := RunGit(dir, "rev-parse", mainBranch, remote); err == nil {
		if shas := strings.Fields(out); len(shas) == 2 && shas[0] == shas[1] {
			return bases
		}
	}
	return append(bases, remote)
}

// mergedInto reports how many commits HEAD has that base lacks, and, when
// that is more than zero, whether their changes are in base anyway: every
// commit cherry-picked / rebase-merged (git cherry), or the branch's whole
// change squash-merged as one commit (squashMergedInto).
func mergedInto(dir, base string) (unique int, merged bool) {
	out, err := RunGit(dir, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return -1, false
	}
	unique, _ = strconv.Atoi(out)
	if unique == 0 {
		return 0, true
	}
	cherryOut, err := RunGit(dir, "cherry", base, "HEAD")
	if err != nil {
		return unique, false
	}
	if !strings.Contains("\n"+cherryOut, "\n+") {
		return unique, true
	}
	// One commit: its patch IS the squash, so git cherry already answered.
	return unique, unique > 1 && squashMergedInto(dir, base)
}

// squashMergedInto reports whether HEAD's whole change since it forked
// from base was applied to base as one commit (a GitHub squash merge). It
// builds a commit of HEAD's tree on the merge-base and asks git cherry
// whether base has an equivalent patch. The probe commit is never
// referenced, and fixed dates/identity make it the same object on every
// call, so repeated status checks don't pile up loose objects.
func squashMergedInto(dir, base string) bool {
	mb, err := RunGit(dir, "merge-base", base, "HEAD")
	if err != nil || mb == "" {
		return false
	}
	trees, err := RunGit(dir, "rev-parse", "HEAD^{tree}", mb+"^{tree}")
	if t := strings.Fields(trees); err != nil || len(t) != 2 || t[0] == t[1] {
		return false // no net change: nothing to have been merged
	}
	cmd := exec.Command("git", "commit-tree", "HEAD^{tree}", "-p", mb, "-m", "lts squash-merge probe")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=lts", "GIT_AUTHOR_EMAIL=lts@localhost", "GIT_AUTHOR_DATE=1700000000 +0000",
		"GIT_COMMITTER_NAME=lts", "GIT_COMMITTER_EMAIL=lts@localhost", "GIT_COMMITTER_DATE=1700000000 +0000")
	probe, err := cmd.Output()
	if err != nil {
		return false
	}
	out, err := RunGit(dir, "cherry", base, strings.TrimSpace(string(probe)), mb)
	return err == nil && strings.HasPrefix(out, "-")
}

func mustGit(dir string, args ...string) string {
	out, _ := RunGit(dir, args...)
	return out
}

// RemoteOnlyCommits counts commits on origin/<branch> that are neither in
// localRef nor in the repo's main branch — work that exists only on the
// remote. Deleting or replacing origin/<branch> would destroy it. Returns
// 0 when the remote branch doesn't exist.
func RemoteOnlyCommits(repoPath, branch, localRef string) int {
	remote := "refs/remotes/origin/" + branch
	if _, err := RunGit(repoPath, "show-ref", "--verify", "--quiet", remote); err != nil {
		return 0
	}
	args := []string{"rev-list", "--count", remote, "^" + localRef}
	if main := detectMainBranch(repoPath, "main"); main != "" {
		args = append(args, "^"+main)
	}
	n, _ := strconv.Atoi(strings.TrimSpace(mustGit(repoPath, args...)))
	return n
}
