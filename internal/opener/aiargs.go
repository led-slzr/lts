package opener

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Per-worktree AI CLI arguments (AI_CLI_ARGS): extra arguments appended to
// AI_CLI_COMMAND whenever that one worktree is opened in AI-CLI mode — from
// the CLI, the TUI, or when its tmux session is first created. Typical use:
// pin a worktree to one AI conversation (e.g. "--resume <session-id>").
//
// The value lives in a single file. For a git worktree that is
// <git-dir>/lts-ai-args (the worktree's private git dir, so it is never
// tracked and disappears with the worktree). A mono-group directory is not
// a git checkout, so it uses <group-dir>/.lts-ai-args instead; opening one
// member falls back to the group's value.

const (
	aiArgsGitFile   = "lts-ai-args"
	aiArgsGroupFile = ".lts-ai-args"
	aiArgsMaxLen    = 4096
)

// ValidateAIArgs rejects values that could not be typed safely as one shell
// command line.
func ValidateAIArgs(args string) error {
	if len(args) > aiArgsMaxLen {
		return fmt.Errorf("AI_CLI_ARGS is too long (%d characters; max %d)", len(args), aiArgsMaxLen)
	}
	for _, r := range args {
		if r == '\n' || r == '\r' || r == 0 || (r < 0x20 && r != '\t') || r == 0x7f {
			return fmt.Errorf("AI_CLI_ARGS must be a single line without control characters")
		}
	}
	return nil
}

// gitDirOf returns the absolute git dir when path is the root of a git
// checkout (main checkout or linked worktree), else "".
func gitDirOf(path string) string {
	out, err := exec.Command("git", "-C", path, "rev-parse", "--show-toplevel", "--absolute-git-dir").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return ""
	}
	if !samePath(lines[0], path) {
		return "" // path is a plain directory inside some other checkout
	}
	return lines[1]
}

func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// AIArgsFile returns where the per-worktree AI args for path are stored.
func AIArgsFile(path string) string {
	if gd := gitDirOf(path); gd != "" {
		return filepath.Join(gd, aiArgsGitFile)
	}
	return filepath.Join(path, aiArgsGroupFile)
}

func readAIArgs(file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(data))
	if ValidateAIArgs(v) != nil {
		return ""
	}
	return v
}

// OwnAIArgs returns the args stored for exactly this path (no fallback).
func OwnAIArgs(path string) string { return readAIArgs(AIArgsFile(path)) }

// WorktreeAIArgs returns the args that apply when path is opened: its own
// value, else — for a mono-group member — the group's value.
func WorktreeAIArgs(path string) string {
	if v := OwnAIArgs(path); v != "" {
		return v
	}
	return readAIArgs(filepath.Join(filepath.Dir(path), aiArgsGroupFile))
}

// SetWorktreeAIArgs stores (or, with an empty value, clears) the args.
func SetWorktreeAIArgs(path, args string) error {
	args = strings.TrimSpace(args)
	if err := ValidateAIArgs(args); err != nil {
		return err
	}
	file := AIArgsFile(path)
	if args == "" {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(file, []byte(args+"\n"), 0o644)
}

// EffectiveAICommand is AI_CLI_COMMAND plus the worktree's extra arguments:
// o.AIArgs when set (a one-off override, even when empty), else the stored
// per-worktree value.
func EffectiveAICommand(path string, o Options) string {
	base := strings.Join(strings.Fields(o.AICliCommand), " ")
	if base == "" {
		return ""
	}
	extra := ""
	if o.AIArgs != nil {
		extra = strings.TrimSpace(*o.AIArgs)
	} else {
		extra = WorktreeAIArgs(path)
	}
	if extra == "" {
		return base
	}
	return base + " " + extra
}

// appleScriptEscape makes s safe inside an AppleScript double-quoted string.
func appleScriptEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `"`, `\"`)
}
