---
name: workstream
description: Manage isolated multi-repo workstreams (worktrees + submodules) using the `workstream` (`ws`) CLI. Use when working across multiple repositories, starting parallel tasks, or checking workspace ownership.
---

# Workstream Agent Contract

1. **Never edit canonical base clones directly.** Make changes in the workstream checkouts reported by the CLI.
2. **Always pass `--json`** when invoking `workstream` so outputs are structured and unambiguous.
3. **Discover existing state first:**
   - Run `workstream list --json` to see active workstreams and leases.
   - Run `workstream template list --json` to see available multi-repo templates.
4. **Create or claim before editing:**
   - New task: `workstream new <stream-name> -t <template> --lease agent:<your-name> --json`
   - Existing idle stream: `workstream claim <stream-name> --by agent:<your-name> --json`
   - Use a distinct lease owner for each concurrent session. Pass the same owner to `add --by`, `release --by`, and `rm --by`.
   - Never `--force` claim a stream leased by another owner unless the user explicitly instructs you to.
5. **Inspect repo paths & status:**
   - Run `workstream status <stream-name> --json` to get exact absolute paths for every repo and check submodule/dirty state.
6. **Clean handoff:**
   - When your task is complete, release your lease (`workstream release <stream-name> --by agent:<your-name> --json`) or, if instructed to discard, run `workstream rm <stream-name> --by agent:<your-name> --json`.
