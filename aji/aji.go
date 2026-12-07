package aji

import (
	"context"
	"fmt"
	"os"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// version is the aji library version, embedded in session manifests.
const version = "0.4.2"

// Result holds a single item's outcome from MapTolerant.
// Err is nil on success; Value is the zero value when Err is non-nil.
type Result[U any] struct {
	Value U
	Err   error
}

// Map distributes items across AWS ECS workers, calling fn on each item.
// fn must be registered before calling Map(): a function passed to Register,
// or the function RegisterSimple returned.
// Results are returned in the same order as items. Empty items return an
// empty slice without reading the config or calling AWS.
//
// If the Fargate vCPU quota fits fewer workers than requested, Map prints a
// warning and runs with fewer.
//
// Errors:
//   - BurstPartialError if any item fails, including when every item fails.
//     A task whose worker failed as a whole (it could not read its task,
//     crashed, or its ECS task stopped) contributes one error per item, at
//     that chunk's positions.
//   - BurstCostLimitError if max_cost is hit before launching workers
//   - BurstQuotaError if the vCPU quota fits no worker at all (ActualWorkers
//     0); nothing is provisioned
//   - BurstTimeoutError if WithTimeout expires or the context is done
//
// Workers, CPU and memory must be greater than 0, and the backend must be
// "fargate", once options and config are merged; otherwise Map returns an
// error before calling AWS.
func Map[T, U any](ctx context.Context, items []T, fn func(T) (U, error), opts ...Option) ([]U, error) {
	if err := validateSerializable(items); err != nil {
		return nil, err
	}
	fnName, err := registeredFnName(fn)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return []U{}, nil
	}
	payloads, err := runJob(ctx, items, fnName, opts, "calling Map()")
	if err != nil {
		return nil, err
	}
	return assembleResults[U](payloads)
}

// MapTolerant distributes items across AWS ECS workers like Map, but never returns
// BurstPartialError. Per-item failures are reported via Result.Err.
// Infrastructure failures (AWS errors, timeouts) are still returned as error.
// A task whose worker failed as a whole reports its error in Result.Err for
// each of its items. Empty items, invalid resources and a quota that fits no
// worker are handled as in Map.
func MapTolerant[T, U any](ctx context.Context, items []T, fn func(T) (U, error), opts ...Option) ([]Result[U], error) {
	if err := validateSerializable(items); err != nil {
		return nil, err
	}
	fnName, err := registeredFnName(fn)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return []Result[U]{}, nil
	}
	payloads, err := runJob(ctx, items, fnName, opts, "calling MapTolerant()")
	if err != nil {
		return nil, err
	}
	return assembleResultsTolerant[U](payloads)
}

// cleanupTaskFiles deletes .task, .result, .status, and .error files for a session.
func cleanupTaskFiles(ctx context.Context, s3c *internalaws.S3Client, bucket, sessionID string, taskCount int) {
	keys := protocol.S3Keys(bucket, sessionID)
	var toDelete []string
	for i := range taskCount {
		taskID := protocol.TaskID(i)
		toDelete = append(toDelete,
			keys.TaskKey(taskID),
			keys.ResultKey(taskID),
			keys.StatusKey(taskID),
			keys.ErrorKey(taskID),
		)
	}
	const batchSize = 1000
	for i := 0; i < len(toDelete); i += batchSize {
		end := i + batchSize
		if end > len(toDelete) {
			end = len(toDelete)
		}
		_ = s3c.DeleteObjects(ctx, bucket, toDelete[i:end])
	}
}

// Pool is a reusable cluster that amortizes worker startup across multiple Map calls.
type Pool struct {
	opts options
	cfg  interface{} // *internalconfig.Config, populated at creation
}

// NewPool creates a Pool with the given options. Validates config at creation
// time, including the backend (see WithBackend).
func NewPool(ctx context.Context, opts ...Option) (*Pool, error) {
	o := &options{}
	for _, opt := range opts {
		opt(o)
	}
	cfg, err := applyConfig(o)
	if err != nil {
		return nil, err
	}
	if err := validateBackend(o.Backend); err != nil {
		return nil, err
	}
	return &Pool{opts: *o, cfg: cfg}, nil
}

// Shutdown releases any resources held by the pool. Currently a no-op since workers
// are stateless, but should be called for forward compatibility.
func (p *Pool) Shutdown(_ context.Context) error { return nil }

// PoolMap[T, U any] runs Map using the pool's pre-configured options.
// Go does not support generic methods, so this is a package-level function.
func PoolMap[T, U any](ctx context.Context, p *Pool, items []T, fn func(T) (U, error)) ([]U, error) {
	return Map(ctx, items, fn, p.mapOptions()...)
}

// PoolMapTolerant[T, U any] runs MapTolerant using the pool's pre-configured options.
// Per-item failures are reported via Result.Err rather than returning BurstPartialError.
func PoolMapTolerant[T, U any](ctx context.Context, p *Pool, items []T, fn func(T) (U, error)) ([]Result[U], error) {
	return MapTolerant[T, U](ctx, items, fn, p.mapOptions()...)
}

// mapOptions returns the options for a Map run by the pool: all of the
// pool's options, as merged with the config at creation, including WithArch,
// WithWorkerBinaryPath and an explicit WithSpot(false), WithMaxCost(0) or
// WithCostAlert(0). Map applies the pool's WithTimeout.
func (p *Pool) mapOptions() []Option {
	o := p.opts
	return []Option{func(dst *options) { *dst = o }}
}

// Session creates a DetachedSession with the given options. The session is not yet
// submitted — call Submit[T,U](ctx, s, items, fn) to begin work. It returns an
// error for an unsupported backend (see WithBackend).
func Session(ctx context.Context, opts ...Option) (*DetachedSession, error) {
	o := &options{}
	for _, opt := range opts {
		opt(o)
	}
	cfg, err := applyConfig(o)
	if err != nil {
		return nil, err
	}
	if err := validateBackend(o.Backend); err != nil {
		return nil, err
	}
	return &DetachedSession{
		bucket: cfg.S3Bucket,
		region: o.Region,
		opts:   *o,
	}, nil
}

// SetupOption configures Setup behavior.
type SetupOption func(*setupOptions)

type setupOptions struct {
	BinaryPath string // explicit binary path; overrides cross-compilation
	Arch       string // "amd64" (default) or "arm64" (Graviton)
	SourceDir  string // a directory of the main package's module, to build in
}

// WithBinaryPath provides an explicit pre-built linux binary instead of
// cross-compiling the current package.
func WithBinaryPath(p string) SetupOption {
	return func(o *setupOptions) { o.BinaryPath = p }
}

// WithSourceDir names a directory of the main package's module (the one
// with its go.mod, or any directory below it) for Setup to cross-compile
// in, when neither the working directory nor the binary's directory is in
// that module.
func WithSourceDir(dir string) SetupOption {
	return func(o *setupOptions) { o.SourceDir = dir }
}

// WithSetupArch sets the CPU architecture for the worker image.
// "amd64" (default, x86_64) or "arm64" (Graviton2/3, ~20% cheaper).
func WithSetupArch(arch string) SetupOption {
	return func(o *setupOptions) { o.Arch = arch }
}

// Setup cross-compiles the current binary for linux/amd64 (or the
// WithSetupArch architecture), packages it into a minimal distroless image
// built for that platform, and pushes it to ECR as {envHash}-{arch}.
// Idempotent: it skips the build if ECR already has that tag for that
// platform. An image under the tag that was built for another platform, as
// earlier versions did on Apple Silicon, is rebuilt and the tag overwritten.
//
// The binary is the running executable, or WithBinaryPath. If it already is a
// linux binary for the architecture, Setup uses it as it is. Otherwise Setup
// rebuilds its main package, whose import path it reads from the binary's
// build info, with GOOS=linux, CGO_ENABLED=0 and the binary's build tags. The
// build runs in the working directory, or else in the binary's directory,
// whichever is in that package's module; WithSourceDir names another. So
// these work, run from anywhere in the module:
//
//   - go run . (not go run main.go)
//   - go install, or go build -o bin/app ./cmd/app
//   - a binary built in its package directory, which also works from elsewhere
//
// A binary whose source is not at hand, such as one deployed to /usr/local/bin
// or into a container, one built from a list of files, a test binary, or a
// machine without the go toolchain gives BurstSetupError. Build a linux binary
// yourself (GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o worker ./cmd/app,
// or go test -c for tests) and pass it with WithBinaryPath; a Map from a
// different binary must then name it with WithWorkerBinaryPath to find the
// image.
//
// Must be called once before using Map() in production. Safe to call multiple times.
func Setup(ctx context.Context, opts ...SetupOption) error {
	so := &setupOptions{}
	for _, opt := range opts {
		opt(so)
	}

	o := &options{}
	cfg, err := applyConfig(o)
	if err != nil {
		return err
	}

	img, err := resolveWorkerImage(so.BinaryPath, so.Arch)
	if err != nil {
		return err
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.Region))
	if err != nil {
		return fmt.Errorf("loading AWS config: %w", err)
	}
	accountID := extractAccountID(cfg.ECRBaseURI)
	ecrc := internalaws.NewECRClient(awsCfg, accountID)

	imageURI, err := buildAndPushWorkerImage(ctx, ecrc, img, so.SourceDir, os.Stderr)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "✓ aji setup complete (image: %s)\n", imageURI)
	return nil
}
