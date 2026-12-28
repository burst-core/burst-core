# aji: map a Go function over Fargate workers

The coordinator and worker are the **same program**. Register a top-level
function in `init` so both processes know it by name. Check worker mode
before parsing flags or starting more work. Items and results travel as
JSON; export any struct fields that must make the trip.

## Try it without AWS

From the repository root, run `go test ./aji -run '^ExampleMap_emptyBatch$' -v`.
The [example](example_test.go) checks the function registration and returns
an empty slice without loading a configuration or calling AWS.

## Run a batch

This path creates cloud resources and **can incur AWS charges**. First follow
the [CLI installation](../docs/installation.md) and [setup guide](../docs/setup.md)
and run `burst-core setup` with the required AWS permissions. The coordinator
needs access to the configured S3 bucket, ECR and ECS, and permission to pass
the configured roles. Have Go 1.24+ and Docker or Podman available.

In a Go module, run `go get github.com/scttfrdmn/burst-core/aji`. Save this
as `main.go` and run `go run .` from the module:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/scttfrdmn/burst-core/aji"
)

func square(n int) (int, error) { return n * n, nil }

func init() { aji.Register("square", square) }

func main() {
	ctx := context.Background()
	if aji.IsWorkerMode() {
		os.Exit(aji.RunWorker(ctx))
	}

	if err := aji.Setup(ctx); err != nil {
		log.Fatal(err)
	}
	values, err := aji.Map(ctx, []int{2, 3, 4}, square, aji.WithWorkers(2))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(values) // [4 9 16]
}
```

`Setup` builds and pushes a Linux worker image if needed. Run it before
the first nonempty batch. Use a package build (`go run .`, `go install`
or `go build -o bin/app ./cmd/app`), not a list of source files. If the
module isn't in the working or binary directory, use `aji.WithSourceDir`.
For a prebuilt Linux worker, pass `aji.WithBinaryPath(path)` to `Setup`
and `aji.WithWorkerBinaryPath(path)` to `Map` from a different executable.
Pair `WithSetupArch("arm64")` with `WithArch("arm64")`; the default is amd64.

## Options and results

- `WithWorkers`, `WithCPU` and `WithMemory` override the configured defaults
  (initially 10 workers, 2 vCPUs and 4 GB per worker). `WithSpot(false)`
  explicitly requests on-demand workers even if Spot is enabled in the config.
- `WithMaxCost` sets a USD limit; `WithCostAlert` sets a warning threshold.
  Both inherit the CLI config unless overridden; zero disables that setting.
  `WithTimeout` bounds the wait. Without it, supply a context deadline if needed.
- `Map` returns results in input order. For failed items it reports
  `BurstPartialError`. To handle each outcome separately, use
  `aji.MapTolerant(ctx, items, square)`: check the call error first, then
  each `Result[int].Err` before using its `Value`.
- Check for `BurstSetupError` when preparing the worker, `BurstCostLimitError`
  for a job over budget and `BurstTimeoutError` when the deadline expires.
  See the [API reference](../docs/aji/api.md) for the other options and errors.

## Repeated and detached work

`NewPool` reuses options across `PoolMap` and `PoolMapTolerant` calls.
It doesn't keep workers running between calls. For work that should outlive
the submitting process, create a `Session`, call `Submit` and retain the
session ID. Later, `Attach` and `Collect[int]` retrieve the results while
the manifest is still available. Give collection a deadline: stopped tasks
may no longer be visible to ECS. See [detached sessions](../docs/aji/sessions.md)
for polling and cleanup.
