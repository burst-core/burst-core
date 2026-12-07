# aji

Cloud bursting for Go: run a map over a slice on AWS Fargate workers, with the same function you would hand to a goroutine pool.

aji lives in the burst-core repository (`aji/`). Unlike the other burst libraries it doesn't serialize functions: **your own binary is the worker.** You register functions by name, `Setup()` cross-compiles your program for Linux and pushes it to ECR as a small distroless image, and `Map()` sends items to copies of it running on Fargate. Items and results travel as JSON.

## Install

```bash
go get github.com/scttfrdmn/burst-core/aji
```

Needs Go 1.24 or later, the [burst-core CLI](../installation.md) with [`burst-core setup`](../setup.md) run once, and Docker or Podman for `Setup()`.

The import path becomes `burst-core.dev/burst-core/aji` in a later release ([#37](https://github.com/burst-core/burst-core/issues/37)); the current path keeps working until then.

## Quick example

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
	if aji.IsWorkerMode() {
		os.Exit(aji.RunWorker(context.Background()))
	}

	ctx := context.Background()
	if err := aji.Setup(ctx); err != nil { // builds and pushes the worker image once
		log.Fatal(err)
	}

	items := make([]int, 1000)
	for i := range items {
		items[i] = i
	}
	results, err := aji.Map(ctx, items, square, aji.WithWorkers(20))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results[:5]) // [0 1 4 9 16]
}
```

Build and run it from the package directory (`go build -o squares . && ./squares`); see [Quickstart](quickstart.md) for why `go run` doesn't work yet.

## How it fits

aji is the Go client of burst-core. It reads `~/.burst/config.json`, writes the session manifest and task files to your S3 bucket, launches one Fargate task per chunk, and polls the status files, following the [architecture contract](../burst-core/architecture.md) every burst library follows. While waiting it also asks ECS whether workers are still alive, so a worker killed by OOM or a Spot interruption fails its chunk instead of hanging the call.

| Page | What's there |
|---|---|
| [Quickstart](quickstart.md) | The full workflow, from `Register` to handling partial failures |
| [API reference](api.md) | Every exported function, option and error type |
| [Detached sessions](sessions.md) | Submit now, collect later, from another process |
| [Worker mode](worker-mode.md) | What runs inside the container, and how the image is built |

`go doc github.com/scttfrdmn/burst-core/aji` prints the same reference from the source.

Part of the [burst family](../index.md).
