// Package aji provides cloud bursting for Go workloads via AWS ECS.
//
// Unlike other burst family libraries, aji does not serialize functions. Instead,
// the user's own binary IS the worker: register functions with Register(), call
// Setup() once to cross-compile and push to ECR, then call Map() to distribute work.
//
// Quick start:
//
//	func init() {
//	    aji.Register("process", process)
//	}
//
//	func main() {
//	    if aji.IsWorkerMode() {
//	        os.Exit(aji.RunWorker(context.Background()))
//	    }
//	    // ... normal application code
//	}
//
// Map finds a function's registered name from the function value, so
// register top-level functions with Register. A function without an error
// result goes through RegisterSimple, which returns the function to pass to
// Map:
//
//	var greet = aji.RegisterSimple("greet", func(name string) string { return "hello " + name })
package aji

import (
	"context"
	"errors"
	"fmt"
	"time"

	internalconfig "github.com/scttfrdmn/burst-core/internal/config"
)

type options struct {
	Workers    int
	CPU        int
	MemoryGB   int
	Backend    string
	Spot       bool
	MaxCost    float64
	CostAlert  float64
	Region     string
	Timeout    time.Duration
	Arch       string // "amd64" (default) or "arm64" (Graviton — ~20% cheaper)
	BinaryPath string // override binary path for env hash (e.g. pre-built linux binary)

	// spotSet, maxCostSet and costAlertSet say that Spot, MaxCost and
	// CostAlert are set, by WithSpot, WithMaxCost and WithCostAlert or by an
	// earlier applyConfig, so the config does not replace an explicit false
	// or 0.
	spotSet, maxCostSet, costAlertSet bool
}

// Option is a functional option for Map, Pool, and Session.
type Option func(*options)

// WithWorkers sets the number of ECS workers to launch.
func WithWorkers(n int) Option { return func(o *options) { o.Workers = n } }

// WithCPU sets the number of vCPUs per worker (must be a valid Fargate vCPU value).
func WithCPU(cpu int) Option { return func(o *options) { o.CPU = cpu } }

// WithMemory sets the memory in GB per worker.
func WithMemory(gb int) Option { return func(o *options) { o.MemoryGB = gb } }

// WithBackend sets the compute backend. "fargate", the default, is the only
// backend; there is no EC2 backend yet. Map, MapTolerant, Submit, NewPool and
// Session return an error for any other value, such as "ec2", before calling
// AWS, and check "backend" in ~/.burst/config.json the same way.
func WithBackend(b string) Option { return func(o *options) { o.Backend = b } }

// WithSpot enables Fargate Spot for lower cost (with possible interruption).
// WithSpot(false) runs on-demand even if the config sets "spot": true.
func WithSpot(spot bool) Option { return func(o *options) { o.Spot, o.spotSet = spot, true } }

// WithMaxCost sets a maximum cost ceiling in USD. Map returns BurstCostLimitError if exceeded.
// WithMaxCost(0) means no limit, even if the config sets max_cost_per_job.
func WithMaxCost(usd float64) Option {
	return func(o *options) { o.MaxCost, o.maxCostSet = usd, true }
}

// WithCostAlert sets a cost alert threshold in USD. A warning is printed if exceeded.
// WithCostAlert(0) means no alert, even if the config sets cost_alert_threshold.
func WithCostAlert(usd float64) Option {
	return func(o *options) { o.CostAlert, o.costAlertSet = usd, true }
}

// WithRegion overrides the AWS region from ~/.burst/config.json.
func WithRegion(r string) Option { return func(o *options) { o.Region = r } }

// WithTimeout bounds how long Map and MapTolerant run, and how long Collect
// waits for a session created with it. When it expires they return
// BurstTimeoutError; the session stays in S3 and can be reattached. Zero, the
// default, means no timeout.
//
// Workers whose ECS task stops without reporting a result are detected and
// marked failed even without a timeout, but ECS keeps stopped tasks visible for
// only about an hour, so set a timeout (or a ctx deadline) for long Collects.
func WithTimeout(d time.Duration) Option { return func(o *options) { o.Timeout = d } }

// withTimeout returns ctx bounded by o.Timeout, or ctx unchanged when no
// timeout is set. The caller must call the returned cancel function.
func (o *options) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if o.Timeout > 0 {
		return context.WithTimeout(ctx, o.Timeout)
	}
	return ctx, func() {}
}

// WithArch sets the CPU architecture for ECS workers: "amd64" (default, x86_64) or
// "arm64" (Graviton2/3, ~20% cheaper and often faster for compute workloads).
// The worker image is built for the specified architecture.
func WithArch(arch string) Option { return func(o *options) { o.Arch = arch } }

// WithWorkerBinaryPath overrides the binary used to compute the env hash for ECR
// image lookup. Useful when the currently running binary (e.g. a test runner) differs
// from the linux binary that was pushed via Setup(WithBinaryPath(...)).
func WithWorkerBinaryPath(p string) Option { return func(o *options) { o.BinaryPath = p } }

// applyConfig merges ~/.burst/config.json defaults under any explicitly set options.
// Returns the loaded Config for callers that need resource ARNs, bucket names, etc.
func applyConfig(o *options) (*internalconfig.Config, error) {
	cfg, err := internalconfig.Load()
	if err != nil {
		if errors.Is(err, internalconfig.ErrNotFound) {
			return nil, &BurstSetupError{
				Step:        "load config",
				Cause:       "~/.burst/config.json not found",
				Remediation: "run: burst-core setup",
			}
		}
		return nil, fmt.Errorf("loading config: %w", err)
	}
	if o.Workers == 0 {
		o.Workers = cfg.DefaultWorkers
	}
	if o.CPU == 0 {
		o.CPU = cfg.DefaultCPU
	}
	if o.MemoryGB == 0 {
		o.MemoryGB = cfg.DefaultMemoryGB
	}
	if o.Backend == "" {
		o.Backend = cfg.Backend
	}
	// For these, false and 0 are values a caller can choose, so whether the
	// option was set decides, not the zero value.
	if !o.spotSet {
		o.Spot, o.spotSet = cfg.Spot, true
	}
	if !o.maxCostSet {
		o.MaxCost, o.maxCostSet = cfg.MaxCostPerJob, true
	}
	if !o.costAlertSet {
		o.CostAlert, o.costAlertSet = cfg.CostAlertThreshold, true
	}
	if o.Region == "" {
		o.Region = cfg.Region
	}
	return cfg, nil
}

// supportedBackend is the only compute backend aji launches workers on.
const supportedBackend = "fargate"

// validateBackend returns an error unless backend is "fargate", or empty,
// which means the default. RunTask only launches Fargate tasks, so any other
// value would be recorded in the manifest and then ignored.
func validateBackend(backend string) error {
	if backend == "" || backend == supportedBackend {
		return nil
	}
	return fmt.Errorf("aji: backend %q is not supported; %q is the only backend (set it with WithBackend or \"backend\" in ~/.burst/config.json)",
		backend, supportedBackend)
}

// validateResources returns an error unless the backend is supported and the
// worker count, vCPUs and memory per worker are all greater than 0. Call it
// after applyConfig, on the merged options.
func validateResources(o *options) error {
	var errs []error
	if err := validateBackend(o.Backend); err != nil {
		errs = append(errs, err)
	}
	check := func(what string, v int, option, key string) {
		if v <= 0 {
			errs = append(errs, fmt.Errorf("aji: %s must be greater than 0, got %d (set it with %s or %s in ~/.burst/config.json)", what, v, option, key))
		}
	}
	check("workers", o.Workers, "WithWorkers", "default_workers")
	check("CPU per worker", o.CPU, "WithCPU", "default_cpu")
	check("memory per worker (GB)", o.MemoryGB, "WithMemory", "default_memory_gb")
	return errors.Join(errs...)
}
