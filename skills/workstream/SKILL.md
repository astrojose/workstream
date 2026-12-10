---
name: workstream
description: Manage isolated multi-repo workstreams (worktrees + submodules) using the `workstream` CLI. Use when working across multiple repositories, starting parallel tasks, or checking workspace ownership.
---

# Workstream Agent Contract

1. **Never edit canonical base clones directly.** Make changes in the workstream checkouts reported by the CLI.
2. **Always pass `--json`** when invoking `workstream` so outputs are structured and unambiguous.
3. **Discover existing state first:**
   - Run `workstream version --json` to confirm the CLI is on `PATH`. If it fails, ask the user to install or update Workstream.
   - Run `workstream list --json` to see active workstreams and leases.
   - Run `workstream template list --json` to see available multi-repo templates.
   - Run `workstream base list --json` to see registered bases.
4. **Prepare bases from explicit inputs:**
   - Resolve repositories from the task's repository URLs or existing named base registrations. Ask for the repository URL if its identity is unclear.
   - Run `workstream base ensure <alias> --repo <url> --json`. Add `--path <clone>` when the developer supplies a specific existing clone and `--default-branch <branch>` when the task specifies a starting branch.
   - Use the registered alias with `workstream add` or the selected template. If `ensure` reports a conflict, surface it and ask which source to use. Leave data paths to Workstream's configuration.
5. **Create or claim before editing:**
   - New task: `workstream new <stream-name> -t <template> --lease agent:<your-name> --json`
   - Without a template, pass the ensured aliases to `new`: `workstream new <stream-name> <alias>... --lease agent:<your-name> --json`. Add more later with `workstream add <alias> --stream <stream-name> --by agent:<your-name> --json`.
   - Existing idle stream: `workstream claim <stream-name> --by agent:<your-name> --json`
   - Use a distinct lease owner for each concurrent session. Pass the same owner to `add --by`, `release --by`, and `rm --by`.
   - Never `--force` claim a stream leased by another owner unless the user explicitly instructs you to.
6. **Inspect repo paths and status:**
   - Run `workstream status <stream-name> --json` to get exact absolute paths for every repo and check submodule/dirty state.
7. **Prepare the handoff:**
   - When preparing a stream for execution, create `AGENTS.md` in the stream root if it is absent. Use one bullet per checkout with a relative path from `status` and its task responsibility when known. Point to existing `SCOPE.md`, `PLAN.md`, or `HANDOFF.md` and ask the execution agent to read each repository's local guidance. Keep accepted scope and planning details in their existing documents.
   - Recommend a fresh session rooted at the path reported by `workstream path <stream-name> --json`. The new session reads the root routing and handoff files, then claims the stream with its own owner ID. Continuing in the same session is also supported.
   - Release the lease at handoff or completion with `workstream release <stream-name> --by agent:<your-name> --json`. If instructed to discard the stream, run `workstream rm <stream-name> --by agent:<your-name> --json`.
