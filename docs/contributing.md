# Contributing

Each library has its own repository, issues and pull requests; burst-core holds the CLI, aji, the shared contract and this site.

- **Bugs and requests:** open an issue in the repository it concerns. For the CLI, aji or the contract: [burst-core/burst-core issues](https://github.com/burst-core/burst-core/issues).
- **Pull requests:** conventional commit messages (`feat:`, `fix:`, `docs:`, `chore:`, `ci:`, with an optional scope such as `fix(aji):`), a CHANGELOG entry under `[Unreleased]`, and `golangci-lint run` and `go test -race ./...` passing.
- **The contract:** [ARCHITECTURE.md](burst-core/architecture.md) is what every library agrees on: S3 keys, manifest and status JSON, error types, cost output and the config file. Changing it is a change to every library at once. Open an issue first, check each library, and coordinate before merging.
- **A new language:** the contract is the specification. Open an issue in burst-core to discuss it.

## Working on this site

The site is built with [MkDocs Material](https://squidfunk.github.io/mkdocs-material/) from `docs/` and `mkdocs.yml` in burst-core. Each library contributes its own `mkdocs.yml` and `docs/`, which the build composes under `burst-core.dev/<library>/`; edit a library's pages in that library's repository.

```bash
python3 -m venv .venv && . .venv/bin/activate
pip install mkdocs-material mkdocs-monorepo-plugin
make docs-serve    # http://127.0.0.1:8000
make docs          # mkdocs build --strict, as CI does
```

`BURST_DOCS_OFFLINE=1` skips the release lookups that fill in the version table.
