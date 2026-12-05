# Workstream

Workstream groups linked Git worktrees from multiple local repositories in one directory. Templates capture which repositories to check out, and leases coordinate who is working in a stream. Git on `PATH` is required. The CLI runs on macOS and Linux, and builds with Go 1.23 or later.

## Install

```sh
go install ./cmd/workstream
workstream init
```

Workstream uses `$XDG_CONFIG_HOME/workstream` or `~/.config/workstream`. Set `--config /path/to/config.toml` to use a separate config and its sibling `templates/` directory. Streams default to `~/work/streams`. Each stream contains a `workstream.toml` manifest and a `.lease` file while claimed.

## Create a stream

```sh
workstream base add web ~/work/bases/web --default-branch main
workstream base add api ~/work/bases/api --default-branch main --submodules
workstream new feature-auth
workstream add web --stream feature-auth
workstream add api --stream feature-auth
workstream template save platform --stream feature-auth --description "Web and API"
workstream status feature-auth
```

Use the template for another task with `workstream new feature-payments -t platform`. Each worktree starts on the stream's branch by default. For new branches, Workstream prefers the recorded base branch on `origin` when available. It fetches `origin` by default and surfaces fetch failures as warnings. Pass `--no-fetch` to use local refs. A template entry can select either a registered `base` or a direct `path`. When the starting ref is `HEAD`, the manifest records the base’s current branch or detached commit.

`status`, `add`, `release`, and `template save` can infer the target stream from the current directory. `workstream path <name>` prints the absolute path for shell use. Git status comes from the current checkout, including its live branch and recursively inspected submodules. Existing Git submodule URL overrides in the base still apply. Ahead and behind counts use the branch upstream when available, then the recorded base ref.

## Leases and cleanup

```sh
workstream claim feature-payments --by agent:example --note "Implement checkout"
workstream list --owner agent:example
workstream release feature-payments --by agent:example
workstream rm feature-payments --delete-branches
```

`claim`, `add`, `release`, and `rm` use `default_owner` when `--by` is omitted. `init` sets that owner using the local account. An agent should pass its own identifier for each lease-sensitive operation. `--force` bypasses a conflicting lease. On `rm`, it also permits discarding dirty worktrees.

`rm` checks every checkout for tracked and untracked changes, including initialized submodules, before it removes any. Removing a stream deletes its directory and any ignored files or loose files at its root. `--delete-branches` removes merged branches originally created by Workstream. It reports any unmerged branches it retains. With `--force --delete-branches`, those Workstream-created branches can be deleted even when unmerged.

## JSON and agent use

Pass `--json` to get one object with `ok`, `command`, `data`, and `error`. For example, `workstream status feature-auth --json` returns the stream's absolute path, lease, and live per-repo status. For subcommands such as `base list`, `command` contains the full command path. `--verbose` sends Git diagnostics to stderr.

| Exit | Error code |
| --- | --- |
| 0 | Success |
| 1 | `GIT_ERROR` or `INTERNAL_ERROR` |
| 2 | `INVALID_INPUT` |
| 3 | `NOT_FOUND` |
| 4 | `ALREADY_EXISTS` |
| 5 | `LEASE_CONFLICT` |
| 6 | `DIRTY_WORKTREE` |

## Install the agent plugin

The Workstream plugin contains the [Workstream skill](skills/workstream/SKILL.md). Follow the [CLI setup](#install) on the agent host and make sure `workstream` is on the agent session's `PATH`. The skill uses your local Workstream configuration, templates, and leases.

Register the [GitHub marketplace](https://github.com/astrojose/workstream) once its files are available on the repository's default branch. Use Git credentials with read access if the repository is private.

### Codex

```sh
codex plugin marketplace add astrojose/workstream
codex plugin add workstream@workstream
```

### Claude Code

```sh
claude plugin marketplace add astrojose/workstream
claude plugin install workstream@workstream
```

Open a fresh session and ask “Use Workstream to list my streams and show who owns each lease.” In Claude Code, you can also invoke `/workstream:workstream`. Compatible Agent Plugins hosts discover the same skill through the [portable manifest](plugin.json).

To test from a local checkout, run the marketplace registration command with the checkout's absolute path in place of `astrojose/workstream`. The plugin ID remains `workstream@workstream`.

## Verify on a disposable repository

```sh
demo="$(mktemp -d)"
go build -o "$demo/workstream" ./cmd/workstream
git init -b main "$demo/base"
git -C "$demo/base" -c user.name=Demo -c user.email=demo@example.com commit --allow-empty -m "initial"
printf 'streams_dir = "%s/streams"\ndefault_owner = "human:demo"\n' "$demo" > "$demo/config.toml"
ws_demo() { "$demo/workstream" --config "$demo/config.toml" "$@"; }

ws_demo init
ws_demo base add demo "$demo/base" --default-branch main
ws_demo new verify --lease agent:demo
ws_demo add demo -s verify --by agent:demo --no-fetch
ws_demo status verify --json
```

The status should report branch `verify`, owner `agent:demo`, and zero dirty and untracked files. Run the following commands to check the lease and dirty-worktree protections.

```sh
ws_demo release verify --json
touch "$demo/streams/verify/demo/local.txt"
ws_demo rm verify --by agent:demo --json
```

The release should exit 5 with `LEASE_CONFLICT`. The removal should exit 6 with `DIRTY_WORKTREE` and leave the file in place. Once you've checked both, remove the demo worktree and verify only the original checkout remains.

```sh
rm "$demo/streams/verify/demo/local.txt"
ws_demo release verify --by agent:demo
ws_demo rm verify --delete-branches
git -C "$demo/base" worktree list
unset -f ws_demo
```

Run `go test ./...` for unit tests and subprocess tests with local Git repositories, including nested submodules.
