# aji API reference

Package `github.com/scttfrdmn/burst-core/aji`. Signatures are copied from the source; `go doc github.com/scttfrdmn/burst-core/aji` prints the same information.

## Registering functions

### `func Register[T, U any](name string, fn func(T) (U, error))`

Registers `fn` under `name` so workers can run it. Call it before `Setup` or `Map`, usually from `init()`. `T` and `U` must be JSON-serializable. `name` must be unique in the program.

`Map` finds the name from `fn`'s code pointer, so register top-level functions: closures made from the same literal, and method values of the same method, share a pointer and can't be told apart ([#85](https://github.com/burst-core/burst-core/issues/85)).

### `func RegisterSimple[T, U any](name string, fn func(T) U)`

Registers a function that can't fail by wrapping it to return `(U, nil)`. The wrapper is what gets registered, and `Map` can't be given it, so a function registered this way can't currently be mapped ([#85](https://github.com/burst-core/burst-core/issues/85)). Use `Register`.

## Running a map

### `func Map[T, U any](ctx context.Context, items []T, fn func(T) (U, error), opts ...Option) ([]U, error)`

Splits `items` into one chunk per worker, runs `fn` on every item on ECS Fargate, and returns the results in the order of `items`. `fn` must be registered. Empty `items` return an empty slice without reading the config or calling AWS.

| Error | When |
|---|---|
| `*BurstPartialError` | Any item failed, including when all did. A worker that died fails every item in its chunk. |
| `*BurstQuotaError` | The Fargate vCPU quota fits no worker. Nothing is launched. (If it fits some, `Map` prints a warning and uses fewer.) |
| `*BurstCostLimitError` | The estimated hourly cost exceeds `WithMaxCost`. Nothing is launched. |
| `*BurstTimeoutError` | `WithTimeout` expired or `ctx` was done. The session stays in S3. |
| `*BurstSetupError` | No config, or no worker image in ECR for this binary and architecture (run `Setup`), or an image built for the wrong platform. |
| other | Workers, CPU or memory not greater than 0 after merging options and config; AWS errors. |

### `func MapTolerant[T, U any](ctx context.Context, items []T, fn func(T) (U, error), opts ...Option) ([]Result[U], error)`

Like `Map`, but never returns `BurstPartialError`: each item's outcome is in its `Result`. The error return is only for infrastructure failures (AWS errors, quota, timeouts).

### `type Result[U any] struct { Value U; Err error }`

One item's outcome from `MapTolerant`. `Err` is nil on success; `Value` is the zero value when `Err` is set.

## Options

`type Option func(*options)` configures `Map`, `MapTolerant`, `NewPool` and `Session`. An option you pass wins over `~/.burst/config.json`, which wins over the built-in defaults.

| Option | Config key | Default | Meaning |
|---|---|---|---|
| `WithWorkers(n int)` | `default_workers` | 10 | Number of Fargate tasks to launch (one chunk each). Capped by the vCPU quota. |
| `WithCPU(cpu int)` | `default_cpu` | 2 | vCPUs per worker. Must be a Fargate CPU size: 1, 2, 4, 8 or 16. |
| `WithMemory(gb int)` | `default_memory_gb` | 4 | Memory per worker in GB. Must be valid for the CPU size. |
| `WithArch(arch string)` | — | `"amd64"` | `"amd64"` (x86_64) or `"arm64"` (Graviton). Needs a matching `Setup(WithSetupArch(...))` image. |
| `WithSpot(spot bool)` | `spot` | false | Use Fargate Spot. Cheaper; an interrupted worker fails its chunk. |
| `WithTimeout(d time.Duration)` | — | none | Bound how long `Map`, `MapTolerant` and `Collect` wait. |
| `WithMaxCost(usd float64)` | `max_cost_per_job` | none | Refuse to launch if the **estimated hourly** cost of the requested workers exceeds `usd`. It is not a cap on the job's total cost ([#87](https://github.com/burst-core/burst-core/issues/87)). |
| `WithCostAlert(usd float64)` | `cost_alert_threshold` | none | Print a warning if the estimated hourly cost exceeds `usd`. |
| `WithRegion(r string)` | `region` | from setup | Override the region. |
| `WithBackend(b string)` | `backend` | `"fargate"` | Recorded in the session manifest. Workers always run on Fargate today; `"ec2"` has no effect ([#86](https://github.com/burst-core/burst-core/issues/86)). |
| `WithWorkerBinaryPath(p string)` | — | running binary | Binary whose env hash names the image to run. Use it when the image was pushed with `Setup(WithBinaryPath(p))`. |

Because unset options are detected by their zero value, `WithSpot(false)`, `WithMaxCost(0)` and `WithCostAlert(0)` can't override a value set in the config file ([#53](https://github.com/burst-core/burst-core/issues/53)).

## Building the worker image

### `func Setup(ctx context.Context, opts ...SetupOption) error`

Cross-compiles the program for `linux/amd64` (or the `WithSetupArch` architecture), puts it in a distroless image built for that platform, and pushes it to the `burst-workers-go` ECR repository as `{envHash}-{arch}`. Skips the build when that tag already exists for that platform; rebuilds and overwrites a tag that holds an image for another platform. Safe to call on every start. It compiles the package in the running binary's directory, so run a built binary, not `go run` ([#49](https://github.com/burst-core/burst-core/issues/49)).

| SetupOption | Meaning |
|---|---|
| `WithSetupArch(arch string)` | `"amd64"` (default) or `"arm64"`. |
| `WithBinaryPath(p string)` | Use this binary instead of the running one. If it is already a `linux/{arch}` executable it is copied as-is; otherwise its directory is compiled. |

### `func BuildWorkerBinary(ctx context.Context, pkgDir, outPath, arch string) error`

Cross-compiles the Go package in `pkgDir` for `linux/{arch}` with `CGO_ENABLED=0`, writing `outPath`. `arch` is `"amd64"` or `"arm64"`.

### `func EnvHash(binaryPath string) (string, error)`

SHA-256 of the binary's path, modification time and size; the first part of the image tag. It changes whenever the binary is rebuilt.

### `func WorkerDockerfile() string`

The worker image's Dockerfile: `gcr.io/distroless/static:nonroot`, the binary copied to `/worker`, and `ENTRYPOINT ["/worker", "--aji-worker"]`.

## Pools

### `func NewPool(ctx context.Context, opts ...Option) (*Pool, error)`

A `Pool` holds options for several maps and validates the config once, at creation.

### `func PoolMap[T, U any](ctx context.Context, p *Pool, items []T, fn func(T) (U, error)) ([]U, error)`

### `func PoolMapTolerant[T, U any](ctx context.Context, p *Pool, items []T, fn func(T) (U, error)) ([]Result[U], error)`

`Map` and `MapTolerant` with the pool's options. Each call still launches its own workers; workers are not kept warm between calls.

### `func (p *Pool) Shutdown(_ context.Context) error`

Currently does nothing; call it anyway for forward compatibility.

## Detached sessions

See [Detached sessions](sessions.md) for the workflow.

### `func Session(ctx context.Context, opts ...Option) (*DetachedSession, error)`

Creates a session with the given options. Nothing runs until `Submit`.

### `func Submit[T, U any](ctx context.Context, s *DetachedSession, items []T, fn func(T) (U, error)) (string, error)`

Uploads the tasks, launches the workers and returns the session ID. The calling process can exit afterwards. Returns `BurstSetupError` before writing to S3 if the worker image is missing. Empty `items` are an error.

### `func Attach(ctx context.Context, sessionID string) (*DetachedSession, error)`

Reconnects to a session whose manifest is still in S3.

### `func Collect[U any](ctx context.Context, s *DetachedSession) ([]U, error)`

Waits for every task and returns the results in item order, with the same errors as `Map`.

### `func (s *DetachedSession) Status(ctx context.Context) (*protocol.SessionStatus, error)`

The session's current status and task counts, without waiting.

### `func (s *DetachedSession) Cleanup(ctx context.Context) error`

Deletes the session's S3 artifacts.

## Worker mode

### `func IsWorkerMode() bool`

True when the program was started with `--aji-worker` or with `BURST_WORKER=1`. Check it first in `main()`.

### `func RunWorker(ctx context.Context) int`

Downloads this worker's task from S3, runs the registered function on each item, uploads the result and returns an exit code for `os.Exit`. See [Worker mode](worker-mode.md).

## Error types

The error types are aliases of the types in `pkg/protocol`, with the fields every burst library shares. They are returned as pointers; match them with `errors.As(err, &target)` where `target` is, for example, `*aji.BurstPartialError`.

| Type | Fields |
|---|---|
| `BurstPartialError` | `Results []json.RawMessage` (null where an item failed), `Errors []string` (empty where it succeeded), `FailedCount`, `SuccessCount int` |
| `BurstQuotaError` | `RequestedWorkers`, `ActualWorkers int`, `QuotaName string`, `QuotaValue float64` |
| `BurstCostLimitError` | `Limit`, `EstimatedCost float64`, `PartialResults []json.RawMessage` (currently always empty) |
| `BurstTimeoutError` | `SessionID string`, `Status *protocol.SessionStatus` |
| `BurstSetupError` | `Step`, `Cause`, `Remediation string` |

## Wire format helpers

`SerializeTask`, `DeserializeTask`, `SerializeResult`, `DeserializeResult` and `DeserializeItems` encode and decode the task and result files described in the [architecture contract](../burst-core/architecture.md). Programs using `Map` don't need them.
