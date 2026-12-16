package cli

import (
	"fmt"
	"io"
	"strings"

	"lts-revamp/internal/opener"
)

// Per-worktree settings (config get/set -w <target>). There is one today:
// AI_CLI_ARGS, the extra AI CLI arguments for a single worktree.

const worktreeKeyAIArgs = "AI_CLI_ARGS"

func worktreeKeyNames() []string { return []string{worktreeKeyAIArgs} }

func checkWorktreeKey(key string) (string, error) {
	k := strings.ToUpper(strings.TrimSpace(key))
	if k != worktreeKeyAIArgs {
		return "", notFoundErr("unknown per-worktree setting %q", key).
			withSuggestions(suggest(k, worktreeKeyNames(), 3)).
			withHint("per-worktree settings: %s", strings.Join(worktreeKeyNames(), ", "))
	}
	return k, nil
}

func (a *app) configGetWorktree(target, key string) error {
	k, err := checkWorktreeKey(key)
	if err != nil {
		return err
	}
	env, err := a.loadEnv(envOpts{discover: true})
	if err != nil {
		return err
	}
	t, err := env.resolveTarget(target, nil)
	if err != nil {
		return err
	}
	val := opener.OwnAIArgs(t.WT.Path)
	src := "default"
	if val != "" {
		src = "worktree"
	}
	a.out.Result(map[string]any{"scope": "worktree", "id": t.ID(), "key": k, "value": val, "source": src, "file": opener.AIArgsFile(t.WT.Path)},
		func(w io.Writer) { fmt.Fprintln(w, val) })
	return nil
}

func (a *app) configSetWorktree(target, key, value string, dryRun bool) error {
	k, err := checkWorktreeKey(key)
	if err != nil {
		return err
	}
	env, err := a.loadEnv(envOpts{discover: true})
	if err != nil {
		return err
	}
	t, err := env.resolveTarget(target, nil)
	if err != nil {
		return err
	}
	value = strings.TrimSpace(value)
	if err := opener.ValidateAIArgs(value); err != nil {
		return usageErr("%s", err.Error())
	}
	prev := opener.OwnAIArgs(t.WT.Path)
	if !dryRun {
		if err := opener.SetWorktreeAIArgs(t.WT.Path, value); err != nil {
			return newErr(ExitError, CodeError, "could not save %s for %s: %s", k, t.ID(), err.Error())
		}
	}
	res := map[string]any{"scope": "worktree", "id": t.ID(), "key": k, "value": value, "previous": prev, "file": opener.AIArgsFile(t.WT.Path), "dry_run": dryRun}
	a.out.Result(res, func(w io.Writer) {
		verb := "set"
		if dryRun {
			verb = "would set"
		}
		fmt.Fprintf(w, "%s %s.%s = %s (was %s)\n", verb, t.ID(), k, displayVal(value), displayVal(prev))
	})
	return nil
}
