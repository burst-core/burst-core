# aji quickstart

This walks through a complete program. It assumes the [burst-core CLI](../installation.md) is installed, [`burst-core setup`](../setup.md) has run for your account and region, and Docker or Podman is running.

## 1. Register the functions workers run

```go
type Params struct {
	Seed  int64 `json:"seed"`
	Steps int   `json:"steps"`
}

type Summary struct {
	Seed int64   `json:"seed"`
	Mean float64 `json:"mean"`
}

func simulate(p Params) (Summary, error) {
	// ... CPU-heavy work ...
	return Summary{Seed: p.Seed, Mean: mean}, nil
}

func init() {
	aji.Register("simulate", simulate)
}
```

- The function has the shape `func(T) (U, error)`. `T` and `U` must round-trip through `encoding/json`, so use exported fields.
- Register **top-level functions**. `Map` finds a function's registered name by its code pointer, and closures or method values made from the same code share one, so they can't be told apart ([#85](https://github.com/burst-core/burst-core/issues/85)). For the same reason, functions registered with `RegisterSimple` can't be passed to `Map` yet.
- Names must be unique in the program. The worker looks the function up by this name.

## 2. Check for worker mode first

```go
func main() {
	if aji.IsWorkerMode() {
		os.Exit(aji.RunWorker(context.Background()))
	}
	// ... the rest of the program ...
}
```

On Fargate the same binary starts with `--aji-worker`; `IsWorkerMode` sees it (or `BURST_WORKER=1`) and `RunWorker` processes one task and exits. Put the check before anything that has side effects, such as parsing flags, opening files or calling `Map`.

## 3. Build and push the worker image

```go
if err := aji.Setup(ctx); err != nil {
	log.Fatal(err)
}
```

`Setup` cross-compiles your program for `linux/amd64` (static, `CGO_ENABLED=0`), copies it into a distroless image, and pushes it to the `burst-workers-go` ECR repository under the tag `{envHash}-amd64`. The env hash comes from the running binary's path, size and modification time, so every rebuild of your program gets a new image. When the tag already exists for the right platform, `Setup` returns without building, so calling it at startup on every run is cheap.

!!! warning "Run a built binary, not `go run`"
    `Setup` compiles the Go package in the directory that contains the running binary. Build in the package directory and run the result (`go build -o sim . && ./sim`). Under `go run`, `go install` or a binary copied elsewhere, that directory isn't the package and the build fails ([#49](https://github.com/burst-core/burst-core/issues/49)). Alternatively, build a Linux binary yourself and pass it with `aji.WithBinaryPath(path)`, together with `aji.WithWorkerBinaryPath(path)` on `Map`.

For Graviton workers, use `aji.Setup(ctx, aji.WithSetupArch("arm64"))` and `aji.WithArch("arm64")` on `Map`.

## 4. Map

```go
items := make([]Params, 500)
for i := range items {
	items[i] = Params{Seed: int64(i), Steps: 1_000_000}
}

results, err := aji.Map(ctx, items, simulate,
	aji.WithWorkers(20),
	aji.WithCPU(2),
	aji.WithMemory(4),
	aji.WithTimeout(30*time.Minute),
)
```

`Map` splits the items into one chunk per worker, uploads the chunks to S3, launches one Fargate task per chunk, waits, and returns the results in the order of `items`. It prints its progress in the format every burst library uses:

```
🚀 Starting burst cluster with 20 workers
💰 Estimated cost: ~$1.97/hour
📊 Processing 500 items with 20 workers
📦 Created 20 chunks (avg 25 items per chunk)
✓ Submitted 20 tasks
⏳ Progress: 20/20 tasks (2m 10.0s elapsed)
✓ Completed in 2m 10.0s
💰 Actual cost: $0.07
```

The cost lines are estimates from the worker count, CPU, memory and elapsed time at us-east-1 on-demand Fargate prices, whatever the region, architecture or Spot setting. `burst-core cost report` shows billed cost.

Workers take a minute or two to start, so small maps are faster locally.

If your Fargate vCPU quota fits fewer workers than you asked for, `Map` prints a warning and uses fewer; if it fits none, it returns `BurstQuotaError` before launching anything. `burst-core quota check` shows the quota.

## 5. Handle failures

If any item fails, `Map` returns `*aji.BurstPartialError` with every result and every error, by position:

```go
var pe *aji.BurstPartialError
if errors.As(err, &pe) {
	log.Printf("%d ok, %d failed", pe.SuccessCount, pe.FailedCount)
	for i, msg := range pe.Errors {
		if msg != "" {
			log.Printf("item %d: %s", i, msg)
		}
	}
}
```

A panic in your function fails only that item (`panic: <value>`). A worker that dies (out of memory, Spot interruption, image pull failure) fails all items in its chunk with the reason ECS reports, such as `ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)`.

To get per-item results without the error, use `MapTolerant`:

```go
rs, err := aji.MapTolerant(ctx, items, simulate, aji.WithWorkers(20))
if err != nil {
	log.Fatal(err) // AWS or timeout errors only
}
for i, r := range rs {
	if r.Err != nil {
		log.Printf("item %d: %v", i, r.Err)
		continue
	}
	use(r.Value)
}
```

## 6. Bound the wait

`WithTimeout`, or a deadline on `ctx`, makes `Map` return `*aji.BurstTimeoutError` when it expires. The session stays in S3, so its results can still be collected with [`Attach` and `Collect`](sessions.md). There is no default timeout.

## 7. Clean up

Each run leaves its session (manifest, task, status and result files) in your bucket. Delete old ones with `burst-core session cleanup --all --older-than 7d`, and old images with `burst-core image prune`.

## Permissions

The identity that runs your program needs S3 access to the bucket, ECS `RunTask`, `RegisterTaskDefinition`, `ListTasks` and `DescribeTasks`, `iam:PassRole` for the two burst roles, and ECR push and `BatchGetImage` for `Setup`. See [IAM permissions required by caller](../burst-core/architecture.md#iam-permissions-required-by-caller).
