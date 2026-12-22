<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img alt="Workstream" src="docs/assets/logo-light.svg" width="300">
  </picture>
</h1>

<p align="center"><strong>One folder per task, across all your repos.</strong></p>

You're halfway through a feature that touches the web app and the API. A bug report comes in. Normally you'd stash, switch branches in both repos, fix the bug, then switch back and hope nothing got mixed up.

With Workstream, each task gets its own folder with every repo it needs, already on the task's branch. Switching tasks means opening a different folder. Your original clones never change, and nothing is stashed.

The same isolation lets AI coding agents work in parallel: give each agent its own workstream, and they never edit the same checkout.

## Quick start

```sh
curl -fsSL https://workstream.astrojose.xyz/install.sh | sh
workstream init
```

Start a task with the repos it touches. Pass paths to your existing clones:

```sh
workstream new checkout ~/code/web ~/code/api
```

This creates `~/.workstreams/streams/checkout/`, containing `web/` and `api/`, both on a new `checkout` branch. Open it in your editor:

```sh
workstream open checkout
```

When the work is merged, remove it. Workstream refuses if any checkout has uncommitted changes:

```sh
workstream rm checkout --delete-branches
```

## Why use it

- **Switch tasks without stashing.** Each task keeps its own checkouts, branches, and uncommitted work.
- **Change several repos together.** A feature across web, API, and shared libraries lives in one folder you can open as one project.
- **Run AI agents side by side.** Each agent works in its own workstream, so agents and people never overwrite each other.
- **Repeat common setups.** Save a set of repos as a template and start the next task with one command.

## How it works

Workstream uses [Git worktrees](https://git-scm.com/docs/git-worktree): extra checkouts that share one clone's history. Creating one is fast and doesn't copy the repository.

| Term | Meaning |
| --- | --- |
| **Workstream** | A folder for one task, holding one checkout per repo, all on the task's branch. |
| **Repo** (a *base* in commands) | Your existing clone. Workstream creates checkouts from it and never changes its working tree. |
| **Template** | A saved list of repos, so `workstream new <task> -t <template>` sets up the same repos again. |
| **Owner** (a *lease* in commands) | Optional. Records who is working in a workstream, such as `human:alex` or `agent:codex-1`, so others don't act on it by mistake. |

## Everyday commands

| Command | What it does |
| --- | --- |
| `workstream new <task> [repo...]` | Create a workstream, optionally with repos (paths or registered names) |
| `workstream add <repo> -s <task>` | Add another repo to a workstream |
| `workstream open [task]` | Open a workstream in your editor |
| `workstream list` | List workstreams with owner and Git status |
| `workstream status [task]` | Show each repo's branch, ahead/behind, and changes |
| `workstream path <task>` | Print a workstream's path, for `cd "$(workstream path checkout)"` |
| `workstream rm <task>` | Remove a workstream after checking for uncommitted changes |

Commands that take `[task]` use the workstream containing the current directory when you leave it out.

`open` uses `--with <command>`, then `$WORKSTREAM_EDITOR`, `$VISUAL`, or `$EDITOR`, and falls back to the system opener. For example, `export WORKSTREAM_EDITOR=code` opens VS Code with every repo in the workstream visible.

## Register repos and save templates

Passing paths works for one-off tasks. For repos you use often, register them once under a short name:

```sh
workstream base add web ~/code/web --default-branch main
workstream base add api ~/code/api --default-branch main --submodules
workstream new checkout web api
```

`base ensure` registers a repo from its URL. It reuses an existing clone, or clones into `~/.workstreams/bases/` when there isn't one:

```sh
workstream base ensure api --repo git@github.com:example/api.git
```

Save a workstream's repos as a template, then reuse it:

```sh
workstream template save platform --stream checkout --description "Web and API"
workstream new payments -t platform
```

New branches start from the registered default branch, or from the clone's current branch when you pass a path. Workstream fetches `origin` first and starts from the remote copy of that branch when there is one. Fetch failures are reported as warnings. Pass `--no-fetch` to use local refs and `--branch` to choose another branch name. On `add`, `--base-branch` starts from another ref.

## Finish a task

`rm` checks every checkout, including initialized submodules, for tracked and untracked changes before it removes anything. `--delete-branches` deletes the branches Workstream created once they're merged, and reports any it keeps. `--force` removes the workstream even with uncommitted changes, and with `--delete-branches` also deletes unmerged branches.

## Use it with AI agents

### Owners

Give each agent its own owner ID. Commands that change a workstream refuse to act for a different owner:

```sh
workstream new checkout web api --lease agent:codex-1
workstream claim checkout --by agent:codex-1 --note "Implement checkout"
workstream list --owner agent:codex-1
workstream release checkout --by agent:codex-1
```

`claim`, `add`, `release`, and `rm` use `default_owner` from your config when `--by` is omitted. `init` sets it from your local account. `--force` overrides another owner's claim.

### JSON output

Pass `--json` to any command to get one object with `ok`, `command`, `data`, and `error`. `--verbose` sends Git diagnostics to stderr. Exit codes are stable:

| Exit | Error code |
| --- | --- |
| 0 | Success |
| 1 | `GIT_ERROR` or `INTERNAL_ERROR` |
| 2 | `INVALID_INPUT` |
| 3 | `NOT_FOUND` |
| 4 | `ALREADY_EXISTS` |
| 5 | `LEASE_CONFLICT` |
| 6 | `DIRTY_WORKTREE` |

### Agent plugin

The plugin teaches Codex, Claude Code, and other compatible agents to use Workstream through the [Workstream skill](skills/workstream/SKILL.md). Install the CLI on the agent's machine first.

```sh
# Codex
codex plugin marketplace add astrojose/workstream
codex plugin add workstream@workstream

# Claude Code
claude plugin marketplace add astrojose/workstream
claude plugin install workstream@workstream
```

Open a fresh session and ask: “Use Workstream to list my workstreams and who owns each.” In Claude Code you can also run `/workstream:workstream`. Other Agent Plugins hosts find the skill through the [portable manifest](plugin.json).

When the skill prepares a workstream for another session, it writes an `AGENTS.md` at the workstream root that points to each checkout. Open a new agent session there and have it claim the workstream with its own owner ID.

## Raycast

[Workstream for Raycast](https://www.raycast.com/joseph_emmanuel/workstream-agent-workspaces) lists your workstreams, opens them in your editor or an agent, and shows their status in the menu bar.

## Install options

Workstream needs Git and runs on macOS and Linux.

| Method | Command |
| --- | --- |
| Install script | `curl -fsSL https://workstream.astrojose.xyz/install.sh \| sh` |
| Homebrew (macOS) | `brew install --cask astrojose/tap/workstream` |
| Go 1.23+ | `go install github.com/astrojose/workstream/cmd/workstream@latest` |

The install script checks the download against the release checksums and installs to `~/.local/bin`. Set `WORKSTREAM_VERSION=v0.2.0` to pin a release or `WORKSTREAM_INSTALL_DIR` to change the directory. Run it again to upgrade. Prebuilt archives are on the [releases page](https://github.com/astrojose/workstream/releases). `workstream version` shows the installed build.

### Where files live

- Config and templates: `~/.config/workstream`, or `$XDG_CONFIG_HOME/workstream`. Use `--config <file>` for a separate config.
- Workstreams: `~/.workstreams/streams`. Clones made by `base ensure`: `~/.workstreams/bases`. Set `WORKSTREAM_HOME` to move both, or set `streams_dir` and `bases_dir` in the config.
- Each workstream has a `workstream.toml` manifest, plus a `.lease` file while someone owns it.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, tests, a manual end-to-end check, and releases.

## License

Workstream is released under the [MIT License](LICENSE).
