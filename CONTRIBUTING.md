# Contributing to Workstream

Thanks for helping improve Workstream. Bug reports and focused pull requests are welcome.

## Set up

You need Git and Go 1.23 or later on macOS or Linux.

```sh
go build ./cmd/workstream
go vet ./...
go test ./...
```

The tests build the CLI and drive it against throwaway local Git repositories, including nested submodules. They never touch your real config or streams. For a manual end-to-end check, follow [Verify on a disposable repository](README.md#verify-on-a-disposable-repository).

## Repository layout

| Path | Contents |
| --- | --- |
| `cmd/workstream` | Entry point and subprocess tests for the CLI |
| `internal/cli` | Commands, flags, JSON envelope, and exit codes |
| `internal/stream`, `internal/base`, `internal/lease` | Stream, base, and lease behavior |
| `internal/gitx` | Git invocation and status parsing |
| `skills/workstream/SKILL.md` | Agent contract shipped in the plugin |
| `plugin.json`, `.claude-plugin/`, `.codex-plugin/`, `.agents/` | Plugin and marketplace manifests |
| `docs/brand`, `docs/assets` | Brand tokens, hiatelier designs, and rendered logo assets |

Keep the version, name, and description identical across `plugin.json`, `.claude-plugin/plugin.json`, and `.codex-plugin/plugin.json`.

## Changes

- Treat the JSON envelope (`ok`, `command`, `data`, `error`) and the exit codes in the README as public contracts. Changing them is a breaking change.
- If a change affects how agents should use the CLI, update `skills/workstream/SKILL.md` too.
- Add or extend a test in `cmd/workstream/main_test.go` for new command behavior.
- Run `gofmt`, `go vet ./...`, and `go test ./...` before opening a pull request.

## Commits and pull requests

Use [Conventional Commits](https://www.conventionalcommits.org/) with a scope when it helps, for example `feat(cli): add version command` or `fix(stream): keep dirty submodules`. Keep each pull request to one concern. Describe the behavior change and how you verified it.

## Brand assets

`docs/brand/brand.json` holds the palette, type, and logo tokens. The PNG icons are rendered from `docs/brand/designs/*.json` with hiatelier. Only maintainers need it, to re-render the PNGs. Run it from `docs/brand`. Output paths resolve from the design file, for example `hiatelier render designs/app-icon-light.json -o ../../assets/app-icon-light.png`. The SVG logos in `docs/assets` are the source of truth. Edit them directly.

## Releasing

Push a `v*` tag from `main`, for example `git tag -a v0.3.0 -m v0.3.0 && git push origin v0.3.0`. The [release workflow](.github/workflows/release.yml) runs the tests, publishes the GitHub release with `install.sh`, and updates the cask in [astrojose/homebrew-tap](https://github.com/astrojose/homebrew-tap) using the `HOMEBREW_TAP_DEPLOY_KEY` secret.
