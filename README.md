# burst-core

[![Docs](https://img.shields.io/badge/docs-burst--core.dev-blue)](https://burst-core.dev/)

AWS cloud bursting — Go CLI and shared backend for the [burst family](https://burst-core.dev).

## Installation

```bash
curl -fsSL https://burst-core.dev/install | sh
```

Or download a binary from the [releases page](https://github.com/burst-core/burst-core/releases).

## Quick Start

```bash
burst-core setup
```

## Commands

| Command | Purpose |
|---------|---------|
| `burst-core setup` | Provision S3, IAM, ECS, the worker log group and config (idempotent) |
| `burst-core teardown --force` | Remove everything `setup` created |
| `burst-core status` | Check the provisioned resources |
| `burst-core session list` / `status <id>` / `cleanup` | List, inspect and delete sessions |
| `burst-core image build` / `list` / `prune` | Build and push worker images; manage them in ECR |
| `burst-core quota check` | Show Fargate vCPU quotas |
| `burst-core cost report [--days N]` | Daily AWS cost for burst-core resources |
| `burst-core version` | Print the version |

Global flags: `--region`, `--profile`, `--bucket`, `--json`. Run `burst-core <command> --help` for details.

## Language Libraries

Only staRburst is on its package registry so far; the others install from GitHub or a clone. Each library's page on [burst-core.dev](https://burst-core.dev/) has the details.

| Language | Library | Install |
|----------|---------|---------|
| Python | [adder](https://github.com/scttfrdmn/adder) | `pip install git+https://github.com/scttfrdmn/adder` |
| TypeScript / Node.js | [stet](https://github.com/scttfrdmn/stet) | from source (not on npm yet) |
| Julia | [Fatou.jl](https://github.com/scttfrdmn/Fatou.jl) | `Pkg.add(url="https://github.com/scttfrdmn/Fatou.jl")` |
| Go | [aji](https://github.com/burst-core/burst-core/tree/main/aji) | `go get github.com/scttfrdmn/burst-core/aji` |
| R | [staRburst](https://starburst.ing) | `install.packages("starburst")` |
| Rust | [ferro](https://github.com/scttfrdmn/ferro) | `cargo add --git https://github.com/scttfrdmn/ferro ferro` |
| Java / Scala | [kopi](https://github.com/scttfrdmn/kopi) | from source (not on Maven Central yet) |
| .NET / C# | [tacet](https://github.com/scttfrdmn/tacet) | from source (not on NuGet yet) |

## Documentation

See [burst-core.dev](https://burst-core.dev) for full documentation.
[ARCHITECTURE.md](ARCHITECTURE.md) is the wire contract shared by all burst libraries.

## Development

Requires Go 1.24+ and [golangci-lint](https://golangci-lint.run) v2.

```bash
make build              # build ./burst-core
make test               # unit tests
make test-integration   # integration tests (AWS or the substrate emulator)
make lint               # golangci-lint run
make build-all          # snapshot cross-build with goreleaser
```

## License

Apache 2.0. See [LICENSE](LICENSE).
