# Toolbox container

`docker` here drives the host's daemon (Docker-outside-of-Docker): the daemon resolves every `docker run -v` / `--mount` source on the host, not in this container. Pass the workspace's host path. The shell starts in the workspace mounted at its own host path, `$TOOLBOX_HOST_WORKSPACE`, so a path under it is already the host path: `-v "$PWD/data:/data"`. Under `/workspace`, its other mount (the only one when the host path would shadow a container directory), swap that prefix for `$TOOLBOX_HOST_WORKSPACE`; a directory outside the workspace has no host counterpart. That covers the agent scratchpad, `/tmp` and `$HOME`: a mount of them fails or, worse, comes up empty with no error, and the tool inside then reports a misleading "file not found". Keep worktrees and fixtures you mount under the workspace.

Create parallel worktrees with Worktrunk, `wt switch -c <branch> --no-cd`, in place of an agent's built-in worktree isolation: the worktree lands beside the repository, where `wt list` shows it and `wt step prune` removes it once merged.

Before creating an issue, in any tracker, show the user the final title and body and wait for their approval: a draft they have not seen is not approved.

After a PR or MR merges, sync with `git switch <default-branch> && git pull --ff-only && git fetch --prune && wt step prune`: Worktrunk deletes a branch, and removes its worktree, only when the branch adds nothing to the default branch, squash merges included, and keeps every other branch, including one with commits made after the merge. A branch younger than Worktrunk's `--min-age` waits for a later prune, so a just-created worktree is never taken for merged. `git branch -d` trusts a branch level with its upstream, so it can delete work that never reached the default branch.

In a herdr.app terminal `HC_TERMINAL_ID` is set: you are in the Herdr Core Shell, whatever `HERDR_ENV` says. `hc` drives this Shell's terminals, and `hc-host` reaches the agents herdr.app runs on the host; `hc-host` alone prints its usage.
