package aji_test

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/scttfrdmn/burst-core/aji"
)

func square(n int) (int, error) { return n * n, nil }

func init() { aji.Register("square", square) }

// This example is compiled, not run: Setup pushes an image and Map starts workers.
func ExampleMap() {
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
	fmt.Println(values)
}

// An empty batch still checks registration, but does not need Setup or AWS.
func ExampleMap_emptyBatch() {
	values, err := aji.Map(context.Background(), []int{}, square)
	fmt.Println(values, err)
	// Output: [] <nil>
}
