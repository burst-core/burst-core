# burst-core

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

| Language | Library | Install |
|----------|---------|---------|
| Python | [adder](https://github.com/scttfrdmn/adder) | `pip install adder-burst` |
| TypeScript / Node.js | [stet](https://github.com/scttfrdmn/stet) | `npm install stet` |
| Julia | [Fatou.jl](https://github.com/scttfrdmn/Fatou.jl) | `Pkg.add(url="https://github.com/scttfrdmn/Fatou.jl")` |
| Go | [aji](https://github.com/burst-core/burst-core/tree/main/aji) | `go get github.com/scttfrdmn/burst-core/aji` |
| R | [staRburst](https://github.com/scttfrdmn/staRburst) | `install.packages("staRburst")` |
| Rust | [ferro](https://github.com/scttfrdmn/ferro) | `cargo add ferro` |
| Java / Scala | [kopi](https://github.com/scttfrdmn/kopi) | `implementation 'dev.burstcore:kopi:0.2.0'` |
| .NET / C# | [tacet](https://github.com/scttfrdmn/tacet) | `dotnet add package Tacet` |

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
