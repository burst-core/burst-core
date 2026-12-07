# burst-core

Cloud bursting for every language: run a parallel map on AWS Fargate, in your own AWS account, by changing one line.

The burst family is a set of language-native libraries that share one AWS backend. Each one gives its language's familiar parallel-map primitive (`ProcessPoolExecutor.map()`, `pmap()`, `Promise.all()`, `future_map()`, a goroutine pool) a cloud version that runs the work on ECS Fargate workers. `burst-core`, the Go CLI in this repository, provisions the AWS resources they all use and defines the wire contract they all follow.

| Library | Language | Install | Latest |
|---|---|---|---|
| [aji](aji/index.md) | Go | `go get github.com/scttfrdmn/burst-core/aji` | [[version:aji]] |
| [adder](https://github.com/scttfrdmn/adder) | Python | `pip install git+https://github.com/scttfrdmn/adder` | [[version:adder]] |
| [stet](https://github.com/scttfrdmn/stet) | TypeScript / Node.js | from source | [[version:stet]] |
| [Fatou.jl](https://github.com/scttfrdmn/Fatou.jl) | Julia | `Pkg.add(url="https://github.com/scttfrdmn/Fatou.jl")` | [[version:fatou]] |
| [staRburst](https://starburst.ing) | R | `install.packages("starburst")` | [[version:starburst]] |
| [ferro](https://github.com/scttfrdmn/ferro) | Rust | `cargo add --git https://github.com/scttfrdmn/ferro ferro` | [[version:ferro]] |
| [kopi](https://github.com/scttfrdmn/kopi) | Java / Scala | from source | [[version:kopi]] |
| [tacet](https://github.com/scttfrdmn/tacet) | .NET / C# | from source | [[version:tacet]] |

staRburst is on CRAN. The other libraries are not on their package registries yet, so the install lines above install from GitHub or from a clone; each library's docs give the details.

## What is this for

**Practically:** a laptop-sized loop that takes hours (a parameter sweep, a simulation ensemble, per-file processing) runs on as many Fargate workers as your account's vCPU quota allows, without a cluster to run. You keep your code and your language's idioms. The library snapshots your environment, builds a worker image once, splits the items into chunks, runs them on Fargate, and hands the results back in order.

**Architecturally:** every library reads the same `~/.burst/config.json`, writes the same S3 objects (`sessions/{id}/tasks/{task-id}.{task,result,status,error}`), reports cost in the same format, and raises the same error types. Because of that, `burst-core session list` shows sessions from every library, and every library can be checked against one written contract: [Architecture](burst-core/architecture.md).

## Who is this for

- Researchers and engineers with embarrassingly parallel work who want it to run faster without learning Kubernetes, Batch or Slurm.
- Teams that need the work to run in their own AWS account, under their own IAM, budget and data controls.
- Library authors who want to add cloud bursting to a language that doesn't have it yet: the contract is the spec.

## Get started

```bash
curl -fsSL https://burst-core.dev/install | sh   # the burst-core CLI
burst-core setup                                  # S3, IAM, ECS, logs, config
```

Then use the library for your language. In Go:

```go
results, err := aji.Map(ctx, items, process, aji.WithWorkers(50))
```

[Installation](installation.md) covers other ways to get the CLI, and [Setup](setup.md) covers what `setup` creates and the IAM permissions it needs.

## Status

The CLI and all eight libraries are on 0.x releases: usable, with the API and wire contract still allowed to change. Work is tracked on GitHub: [milestones](https://github.com/burst-core/burst-core/milestones), [issues](https://github.com/burst-core/burst-core/issues), and the per-library repositories.

Read more:

- [Why burst-core](why.md): the model and what it is not
- [burst-core CLI](burst-core/index.md): every command
- [Architecture](burst-core/architecture.md): the cross-language contract
