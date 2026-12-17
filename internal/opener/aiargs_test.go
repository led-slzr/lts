package opener

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestValidateAIArgs(t *testing.T) {
	for _, ok := range []string{"", "--resume abc", `--name "my task" 'quoted'`, "a\tb"} {
		if err := ValidateAIArgs(ok); err != nil {
			t.Errorf("ValidateAIArgs(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"a\nb", "a\rb", "a\x00b", "a\x1bb", strings.Repeat("x", aiArgsMaxLen+1)} {
		if err := ValidateAIArgs(bad); err == nil {
			t.Errorf("ValidateAIArgs(%q) = nil, want error", bad)
		}
	}
}

func TestWorktreeAIArgsStoredInGitDir(t *testing.T) {
	repo := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "feat-x")
	cmd := exec.Command("git", "worktree", "add", "-q", "-b", "feat/x", wt)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	if got := WorktreeAIArgs(wt); got != "" {
		t.Fatalf("fresh worktree has args %q", got)
	}
	if err := SetWorktreeAIArgs(wt, "  --resume abc  "); err != nil {
		t.Fatal(err)
	}
	if got := WorktreeAIArgs(wt); got != "--resume abc" {
		t.Fatalf("got %q", got)
	}
	file := AIArgsFile(wt)
	if strings.HasPrefix(file, wt) {
		t.Errorf("args file %s is inside the working tree", file)
	}
	// The main checkout is a different worktree: nothing leaks across
	if got := WorktreeAIArgs(repo); got != "" {
		t.Errorf("main checkout sees %q", got)
	}
	out, _ := exec.Command("git", "-C", wt, "status", "--porcelain").Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("worktree is dirty after saving args: %s", out)
	}
	if err := SetWorktreeAIArgs(wt, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("clearing should remove %s", file)
	}
	if err := SetWorktreeAIArgs(wt, "a\nb"); err == nil {
		t.Error("newline accepted")
	}
}

func TestMonoGroupAIArgsFallBackToGroup(t *testing.T) {
	group := t.TempDir() // a plain directory, like a mono group
	member := filepath.Join(group, "api")
	repo := gitRepo(t)
	cmd := exec.Command("git", "worktree", "add", "-q", "-b", "feat/y", member)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	if err := SetWorktreeAIArgs(group, "--resume group"); err != nil {
		t.Fatal(err)
	}
	if got := AIArgsFile(group); got != filepath.Join(group, aiArgsGroupFile) {
		t.Errorf("group file = %s", got)
	}
	if got := WorktreeAIArgs(member); got != "--resume group" {
		t.Errorf("member falls back to %q", got)
	}
	if got := OwnAIArgs(member); got != "" {
		t.Errorf("member own args = %q", got)
	}
	if err := SetWorktreeAIArgs(member, "--resume member"); err != nil {
		t.Fatal(err)
	}
	if got := WorktreeAIArgs(member); got != "--resume member" {
		t.Errorf("member own value should win, got %q", got)
	}
}

func TestEffectiveAICommand(t *testing.T) {
	dir := t.TempDir()
	if err := SetWorktreeAIArgs(dir, "--resume stored"); err != nil {
		t.Fatal(err)
	}
	empty, flag := "", `--session-id 1 "fix it"`
	cases := []struct {
		name string
		o    Options
		want string
	}{
		{"stored", Options{AICliCommand: "claude"}, "claude --resume stored"},
		{"normalizes the configured command", Options{AICliCommand: "  claude   --foo "}, "claude --foo --resume stored"},
		{"flag wins", Options{AICliCommand: "claude", AIArgs: &flag}, `claude --session-id 1 "fix it"`},
		{"empty flag ignores stored", Options{AICliCommand: "claude", AIArgs: &empty}, "claude"},
		{"no AI CLI", Options{AICliCommand: "", AIArgs: &flag}, ""},
	}
	for _, c := range cases {
		if got := EffectiveAICommand(dir, c.o); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := EffectiveAICommand(t.TempDir(), Options{AICliCommand: "claude"}); got != "claude" {
		t.Errorf("no stored args: got %q", got)
	}
}

func TestAppleScriptEscape(t *testing.T) {
	got := appleScriptEscape(`claude "fix \ it"`)
	want := `claude \"fix \\ it\"`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
