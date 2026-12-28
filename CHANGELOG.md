# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- [aji package quickstart](aji/README.md) with Go examples for a worker and an offline empty batch ([#59](https://github.com/burst-core/burst-core/issues/59)).
- `docs/install`, the script behind `curl -fsSL https://burst-core.dev/install | sh` ([#82](https://github.com/burst-core/burst-core/issues/82)). It installs the latest release, or `BURST_VERSION`, for macOS or Linux on amd64 or arm64 into `$HOME/.local/bin`, or `BURST_INSTALL_DIR`. It finds the latest release from the `releases/latest` redirect, without an API call, and refuses to install an archive whose SHA-256 doesn't match the release's `checksums.txt`. On other platforms it points to the releases page.
- The burst-core.dev site ([#81](https://github.com/burst-core/burst-core/issues/81)), built with MkDocs Material from `mkdocs.yml`, `docs/`, `overrides/` and `hooks/`. It has a family landing page, installation, setup and teardown guides, a CLI reference, aji pages, and ARCHITECTURE.md and this changelog, included at build time rather than copied. Each library's own `mkdocs.yml` and `docs/` will be composed under `burst-core.dev/<library>/` with `mkdocs-monorepo-plugin`; until a library has them, its entry links to its repository. `.github/workflows/docs.yml` builds pull requests with `mkdocs build --strict` and deploys `main` to the `gh-pages` branch on every push, daily, on manual dispatch and on a `subproject-updated` repository dispatch.
- Every page, including the 404 page, carries the `go-import` and `go-source` meta tags for `burst-core.dev/burst-core`, so the vanity import path resolves once the module moves to it (#37). The tags come first in `<head>`, ahead of Material's inline scripts: `go get` reads the head with a lenient XML parser that gives up at the first `<<` in a script if it hasn't found a go-import tag yet. A build hook, `hooks/goimport.py`, fails `mkdocs build` if they end up after a script again.
- `make docs` (`mkdocs build --strict`) and `make docs-serve`
- aji: `WithSourceDir(dir)`, a `SetupOption` that names a directory of the main package's module for `Setup` to cross-compile in ([#49](https://github.com/burst-core/burst-core/issues/49))

### Changed
- The repository moved to [github.com/burst-core/burst-core](https://github.com/burst-core/burst-core) ([#37](https://github.com/burst-core/burst-core/issues/37)). GitHub redirects the old URLs. The Go module path is still `github.com/scttfrdmn/burst-core` and keeps resolving through the redirect; it changes to `burst-core.dev/burst-core` in a later release. Releases are now published to the new repository (`.goreleaser.yaml` `release.github.owner`), and README, CITATION.cff and CHANGELOG links point at it.
- README: a Docs badge, and the library table lists only install commands that work today. Only staRburst is on its registry; the README had `pip install adder-burst`, `npm install stet`, `install.packages("staRburst")`, `cargo add ferro` (an unrelated crate), and kopi and tacet registry coordinates that don't resolve.

### Fixed
- aji: functions registered with `RegisterSimple` can be mapped, and closures and method values no longer share a registry entry ([#85](https://github.com/burst-core/burst-core/issues/85)):
  - `RegisterSimple` returns the registered function, wrapped as `func(T) (U, error)`; pass that to `Map`, `MapTolerant`, `Submit`, `PoolMap` or `PoolMapTolerant`. Each returned function is found by its value, so `RegisterSimple` functions with the same types no longer all map to the last one registered.
  - `Register` panics if its function shares its code pointer with a different function registered under another name. Closures created from one function literal, and method values of one method, share one; `Map` used to send the last name registered, so the workers ran the wrong function. Top-level functions are unaffected, including one function registered under several names (`Map` uses the last).
  - Registering a name again with another function unregisters the old one, which used to keep mapping to the name and run the new function. `Register` and `RegisterSimple` panic on a nil function.
- aji: `WithBackend("ec2")` and `"backend": "ec2"` in `~/.burst/config.json` were accepted and recorded in the session manifest, but workers always ran on Fargate ([#86](https://github.com/burst-core/burst-core/issues/86)). `Map`, `MapTolerant` and `Submit` now return an error for any backend other than `"fargate"` before calling AWS, e.g. `aji: backend "ec2" is not supported; "fargate" is the only backend (set it with WithBackend or "backend" in ~/.burst/config.json)`. `NewPool` and `Session` return it at creation. The `WithBackend` godoc no longer offers `"ec2"`.
- `burst-core setup` no longer discards the user's settings when it rewrites `~/.burst/config.json` ([#63](https://github.com/burst-core/burst-core/issues/63)). It used to rebuild the file from the defaults on every run, so re-running setup (after an upgrade, or to repair a resource) silently reset `max_cost_per_job`, the cost guard behind `BurstCostLimitError`, along with `default_cpu`, `default_memory_gb`, `default_workers`, `cost_alert_threshold`, `backend` and `spot`. Setup now replaces only the fields it provisions (`region`, `s3_bucket`, `ecs_cluster`, `ecr_base_uri`, `execution_role_arn`, `task_role_arn`), keeps everything else, also when the region changes, and says so. Keys that burst-core has no field for, such as another library's settings, are written back unchanged after the known fields. With `--bucket`, an unreadable config is still replaced with the defaults, and setup now prints that it is doing so.
- aji: small correctness fixes ([#53](https://github.com/burst-core/burst-core/issues/53)):
  - `WithSpot(false)`, `WithMaxCost(0)` and `WithCostAlert(0)` override `spot`, `max_cost_per_job` and `cost_alert_threshold` in `~/.burst/config.json`. An explicit false or 0 used to look unset, so the config won, and a limit set in the config could not be turned off for one call.
  - `PoolMap` and `PoolMapTolerant` run with all of the pool's options. They used to drop `WithArch` and `WithWorkerBinaryPath`, so they looked up the amd64 image of the running binary, and a pool's `WithMaxCost(0)` or `WithCostAlert(0)`.
  - The final session manifest of `Map` and `MapTolerant` has status `partial` when some items failed and `failed` when all did, instead of always `complete`. It also records `tasks_complete`, `tasks_failed` and `elapsed_seconds`.
  - The elapsed time and actual cost count from just before the workers are launched, not from after the launch. The cost is for the tasks launched, one per chunk, not for all the workers allowed when there are fewer items than workers. Per-task ECS run times are still not used (#32).
  - A Fargate vCPU quota that Service Quotas reports as exactly 0 is a real 0, so `Map`, `MapTolerant` and `Submit` return `BurstQuotaError`. It used to count as unknown. A quota with no value, or one that can't be read, is still unknown.
  - When `WithTimeout` or the context expires after the session manifest is written (while uploading tasks, launching workers or downloading results), `Map` and `MapTolerant` return `BurstTimeoutError` for the session, as they already did while polling. They used to return a wrapped `context.DeadlineExceeded`.
  - Worker launch no longer has wave logic. With `fargate_quota_vcpu` set in the config, `Submit` launched in waves and blocked until the first wave finished, although the caller may exit once `Submit` returns. Now, like `Map`, it fits the workers to the Fargate vCPU quota, printing the same warning or returning `BurstQuotaError` before writing anything, and launches every task at once. aji no longer reads `fargate_quota_vcpu`.
- aji: `Setup` works under `go run .`, `go install` and `go build -o bin/app ./cmd/app` ([#49](https://github.com/burst-core/burst-core/issues/49)):
  - **Before:** `Setup` ran `go build .` in the running binary's directory, which only works when the binary sits next to its source. Anywhere else it failed with a raw `go build` error, or built some other main package that happened to be in that directory.
  - **Now:** `Setup` reads the main package's import path from the binary's build info and runs `go build <package>` with `GOOS=linux`, `CGO_ENABLED=0` and the binary's `-tags`. It builds in the working directory, or else in the binary's directory (the case that already worked), once `go list` confirms that the package resolves there to the main module's local source. The new `WithSourceDir` option names another directory.
  - **When there is nothing to build from**, `Setup` returns a `BurstSetupError` that suggests `WithSourceDir`, or `WithBinaryPath` together with the `GOOS=linux go build` (or `go test -c`) command to run. That covers a binary with no source at hand, one built with `go run main.go`, a test binary, and a missing go toolchain.
  - The worker binary is now built before the ECR repository is created.

## [0.4.2] - 2026-12-06

### Added
- `LICENSE` (Apache License 2.0), `CITATION.cff` and `CLAUDE.md`
- README: command list and development section

### Changed
- README: kopi install coordinate is now `dev.burstcore:kopi`
- `aji.Setup()` and `burst-core image build`: the `docker info` reachability probe now runs with the caller's context, so it is cancelled with it
- `internal/aws.ErrCEPermissionDenied` message now starts lowercase (`access denied to Cost Explorer: ...`), per Go error-string convention
- golangci-lint config migrated to the v2 format; the Lint workflow uses golangci-lint-action v9 with golangci-lint pinned to v2.15.0
- goreleaser config: deprecated `archives.builds` and `format_overrides.format` replaced by `ids` and `formats`; the `go mod tidy` before-hook is now `go mod tidy -diff`, which fails the release instead of rewriting go.mod/go.sum
- Workflows use the Node 24 majors of `actions/checkout`, `actions/setup-go` and `goreleaser/goreleaser-action`; goreleaser is pinned to `~> v2`
- `burst-core setup`: the default S3 bucket is now `burst-{account}-{region}` (e.g. `burst-123456789012-us-east-1`). The old default, `burst-{region}`, could be owned by only one AWS account in the world, so setup failed for everyone else unless they passed `--bucket`. Setup and teardown pick the bucket in this order: `--bucket`; the `s3_bucket` of an existing `~/.burst/config.json` for the same region (setup prints when it reuses it); the new default. **Migration:** existing setups keep their bucket through the config, new setups get the new name, and `--bucket` still overrides both. The language libraries read `s3_bucket` from the config, so they need no change.
- ARCHITECTURE.md: S3 paths are written `s3://{bucket}/...`, where `{bucket}` is the config's `s3_bucket`; clients must read it from the config and never derive it from the account or region

### Fixed
- aji's `version` constant, written to session manifests as the library version, had stayed at 0.1.0; it now tracks the release (0.4.2)
- All golangci-lint v2 findings (gofmt, noctx, staticcheck QF1003/ST1005, unused)
- `burst-core setup` fails with a `BurstSetupError` that suggests `--bucket <unique-name>` when the bucket name belongs to another AWS account: `BucketAlreadyExists` from `CreateBucket` is handled, and an existing bucket, including one reused from config, is checked with `HeadBucket` and `ExpectedBucketOwner` before setup uses it. `teardown` makes the same check before it empties a bucket.
- Re-running `burst-core setup` with a different bucket left `burst-task-role`'s inline S3 policy scoped to the old bucket, so workers got AccessDenied. Setup now puts the inline policies (`burst-s3-access`, `burst-ecr-pull`) on every run, whether or not the roles already exist.
- S3 403 detection checks the HTTP status code rather than looking for "403" in the error text, which request IDs and account-ID bucket names can contain
- aji `Map`, `MapTolerant` and `Collect` no longer poll forever when a worker dies ([#39](https://github.com/burst-core/burst-core/issues/39)):
  - `WithTimeout` now applies to `Map` and `MapTolerant`, and to `Collect` on a session created with it; when it expires they return `BurstTimeoutError`. There is still no default timeout.
  - A panic in a registered function fails only that item, with the error `panic: <value>`; the stack trace goes to stderr (CloudWatch Logs). A panic elsewhere in the worker marks the task `failed`.
  - Every worker failure after the task is marked `running` now writes `.error` and status `failed`, including result serialization, result upload and final status write failures.
  - Every 15 seconds the client asks ECS about tasks that have not finished, finding them by the session's task definition family (`burst-{session-id}`). A worker whose ECS task stopped without a terminal status (OOM kill, image pull failure, crash, Spot interruption) gets `.error` (e.g. `ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)`) and status `failed` written on its behalf, so `Status()`, the CLI and `Collect` agree. ECS keeps stopped tasks visible for about an hour, and the family must still be registered; a `Collect` later than that, or after the task definition was deregistered, falls back to the timeout.
  - Worker tasks are launched with `startedBy` set to the session ID and tagged `burst-session-id` and `burst-task-id`, so they can be identified in the ECS console and CLI.
  - **Callers now need `ecs:ListTasks` and `ecs:DescribeTasks`.** Without them aji prints one warning and waits on the status files and the timeout.
- aji: a task that failed as a whole (status `failed`, `.error`, no `.result`) no longer turns `Map` into an opaque download error or makes `MapTolerant` return nothing ([#40](https://github.com/burst-core/burst-core/issues/40)). Each of its items gets the task's error at its original position: `Map` and `Collect` return `BurstPartialError` (also when every item failed) and `MapTolerant` returns per-item `Result.Err`
- aji: `Map` and `MapTolerant` no longer panic with an integer divide by zero ([#41](https://github.com/burst-core/burst-core/issues/41)):
  - Empty `items` return an empty slice (`[]U{}` or `[]Result[U]{}`) and a nil error without reading the config or calling AWS. `Submit` with no items returns an error saying there is nothing to submit.
  - If the Fargate vCPU quota is below one worker's CPU, `Map` and `MapTolerant` return `BurstQuotaError` (`ActualWorkers` 0, with the quota's name and code) before provisioning anything. A quota that fits some of the workers still prints a warning and runs with fewer.
  - `Map`, `MapTolerant` and `Submit` return an error unless workers, CPU and memory are greater than 0 once options and `~/.burst/config.json` are merged
- aji: detached sessions work again ([#38](https://github.com/burst-core/burst-core/issues/38)). `Submit` looked up the worker image under the bare env hash, but `Setup` pushes `{envHash}-{arch}`, so `Submit` always failed with `BurstSetupError`. `Setup`, `Map`, `MapTolerant` and `Submit` now resolve the binary, env hash, architecture and tag in one place. `Submit` also:
  - honours `WithArch` and `WithWorkerBinaryPath`, and registers the task definition for the requested architecture (it was always x86_64)
  - checks the image before writing anything to S3, so a missing image no longer leaves a session manifest stuck at `initializing`
- Worker tasks most likely failed to start (`ResourceInitializationError`) on accounts where the `/burst/workers` log group did not exist yet. The task definition's `awslogs-create-group` needs `logs:CreateLogGroup`, which `burst-execution-role` did not have, and nothing else created the group ([#43](https://github.com/burst-core/burst-core/issues/43)):
  - `burst-core setup` creates `/burst/workers` if it is missing. If the group has no retention policy, setup sets 30 days, so worker logs no longer pile up forever. A retention you set yourself is kept.
  - `burst-execution-role` gets a new inline policy, `burst-logs`, which allows `logs:CreateLogGroup` on `arn:aws:logs:*:{account}:log-group:/burst/workers*`, so workers can recreate the group if it is deleted. Like the other inline policies, setup puts it on every run, so existing roles pick it up.
  - `burst-core teardown --force` deletes the log group; a missing group counts as success.
  - `burst-core status` shows the log group and its retention, and `--json` adds `worker_log_group` and `worker_log_retention_days`.
  - **The identity running setup now also needs `logs:CreateLogGroup`, `logs:PutRetentionPolicy` and `logs:DescribeLogGroups`. Status needs `logs:DescribeLogGroups`, and teardown needs `logs:DeleteLogGroup`.**
- Fargate Spot vCPU quota code was `L-7F6USBRE`, which doesn't exist, so every Spot quota lookup failed and aji silently capped Spot jobs with the on-demand quota; it is now `L-36FBB829` ([#75](https://github.com/burst-core/burst-core/issues/75))
- `burst-core setup` no longer exits with code 4 at the Fargate quota step when Service Quotas has no value for the quota (`NoSuchResourceException` or a nil value), which stopped setup before it wrote the config; it reports "unknown (quota API unavailable)" as intended. `status` and `quota check` likewise report the quota as unknown instead of as an error. `ErrQuotaNotFound` is returned wrapped, and the CLI compared it with `==`; it now uses `errors.Is` ([#62](https://github.com/burst-core/burst-core/issues/62))
- Worker images are built for the platform of the tasks that run them, not for the host ([#77](https://github.com/burst-core/burst-core/issues/77)). On Apple Silicon, `aji.Setup()` and `burst-core image build` built linux/arm64 images, so the `{envHash}-amd64` image held an amd64 binary in an arm64-only image index, and X86_64 Fargate tasks stopped with `CannotPullContainerError: ... does not contain descriptor matching platform 'linux/amd64'`.
  - `aji.Setup()` builds with `--platform linux/{arch}`: amd64, or arm64 with `WithSetupArch("arm64")`. The image only copies a static binary into distroless, so this needs no emulation. The binary in the build context is now named `worker` for both architectures instead of `worker-linux-amd64`; in the image it is still `/worker`.
  - `aji.Setup()` no longer trusts an existing tag on its own. It reads the image's manifest from ECR (`BatchGetImage`). If the tag holds an image index or manifest list with no `linux/{arch}` entry (attestation manifests don't count), Setup prints a line saying so, rebuilds the image and overwrites the tag. This repairs images pushed by earlier versions. A single-platform manifest does not record its platform, so Setup trusts it.
  - `Map`, `MapTolerant` and `Submit` make the same check before they launch anything. A wrong-platform image now fails at once with `BurstSetupError` ("run aji.Setup() again to rebuild it for linux/amd64") instead of as tasks that cannot pull the image about two minutes later.
  - `burst-core image build` has `--arch amd64|arm64` (default `amd64`) and passes `--platform linux/{arch}` to docker or podman; `internal/docker.BuildOptions` has a matching `Arch` field. **Building amd64 images on an arm64 host runs the Dockerfile's `RUN` steps under emulation**, which Docker Desktop and Podman machine include; it works but is slower. The tag is still the env hash alone: an image already under the tag is reused whatever its platform, so each architecture needs its own `--env-hash`. A language library that runs arm64 tasks must now pass `--arch arm64`; before, it got the host's platform.
  - **aji callers now need `ecr:BatchGetImage` on `burst-workers-go`.** The image check used `ecr:DescribeImages` before.
  - The e2e test `TestAjiMapPartialError` checks the failed and succeeded counts and each item's error or result. It passed in a run where every item failed.

### Removed
- `SPEC.md` (pre-implementation spec, out of date), `REFACTOR.md` (a plan for staRburst) and a stray `mnt/` spec dump
- Unused e2e helper `mapWithWorkerBinary`

## [0.4.1] - 2026-06-07

First tag to include the aji library: 0.4.0 was never tagged, so its changes
(below) first shipped here.

### Added
- `burst-core image build`: build a worker image and push it to ECR from `--dockerfile` (its parent directory is the build context) or `--build-dir`, with `--lang`, `--env-hash` and repeatable `--build-arg`
- `internal/docker`: `BuildOptions.BuildContext` and `BuildOptions.DockerfilePath` for directory-based builds
- Podman fallback: image builds use `podman` when `docker` is not reachable
- `aji.MapTolerant`, `aji.PoolMapTolerant`, `aji.Result[U]`: per-item results and errors instead of `BurstPartialError`
- `aji.WithArch`, `aji.WithSetupArch`: Graviton (arm64) workers; worker image tags are `<env-hash>-<arch>` so amd64 and arm64 images coexist
- `aji.WithWorkerBinaryPath`: override the binary used for the env hash (e.g. a pre-built linux test binary)
- `aji.Setup()` uses a pre-built linux binary passed with `WithBinaryPath` as-is instead of cross-compiling
- ECS task definitions send worker logs to CloudWatch Logs (`/burst/workers`, stream prefix `burst`)
- `e2e/`: aji end-to-end tests against real AWS (`BURST_E2E=1`)
- README: links to the language libraries

### Changed
- aji worker image is based on `gcr.io/distroless/static:nonroot` instead of `scratch`, for CA certificates (TLS to AWS APIs)
- S3 client uses path-style addressing, avoiding redirects when the client and bucket regions differ
- Integration tests run against the `substrate` AWS emulator instead of live AWS credentials

### Fixed
- Ineffectual assignment in `burst-core status`; gofmt and goimports formatting across the tree

## [0.4.0] - 2026-03-26

Never tagged; these changes first shipped in [0.4.1].

### Added
- `aji` Go cloud bursting library (`github.com/scttfrdmn/burst-core/aji`)
- **Worker-as-binary pattern**: user's own binary IS the worker; registered functions dispatched by name
- `aji.Register[T,U]`, `aji.RegisterSimple[T,U]`: typed function registry with pointer-based reverse lookup
- `aji.Map[T,U]`: generic top-level map function with full 7-step worker lifecycle
- `aji.Setup()`: cross-compiles caller's binary for linux/amd64, builds scratch Docker image, pushes to ECR; idempotent
- `aji.IsWorkerMode()`, `aji.RunWorker()`: worker mode detection and dispatch from user's `main()`
- `aji.Pool`, `aji.PoolMap[T,U]`: reusable cluster (package-level generic due to Go limitations)
- `aji.Session()`, `aji.Submit[T,U]`, `aji.Collect[U]`, `aji.Attach()`: detached session model
- `aji/executor.go`: wave-based ECS task launch, S3 polling loop, concurrent result download
- `aji/serialize.go`: JSON task/result payloads
- `aji/compile.go`: SHA256 env hash from binary mtime+size, cross-compilation, scratch Dockerfile
- `aji/worker.go`: reflection-based function dispatch inside ECS container
- `internal/aws/ecs.go`: `RunTaskOptions.ContainerEnvOverrides` for per-task environment variable injection

## [0.3.0] - 2026-03-26

### Added
- `burst-core session list/status/cleanup`: session management CLI subcommands with `--force`, `--all`, `--older-than` flags
- `burst-core image list/prune`: ECR image management CLI subcommands
- `burst-core quota check`: Fargate vCPU quota display with Service Quotas console link
- `burst-core cost report [--days N]`: AWS Cost Explorer daily cost breakdown; graceful `ErrCEPermissionDenied` handling
- `internal/session`: `ReadManifest`, `WriteManifest`, `ListSessions` (sorted newest-first), `DeleteSession`; accepts a `S3Client` interface for testability
- `internal/docker`: `BuildAndPush` — idempotent Docker build + ECR push with `[docker]`/`[ecr]` prefixed streaming output; `ECRClient` interface for testability
- `internal/aws/ce`: `CostExplorerClient.GetBurstCosts` with `ErrCEPermissionDenied` sentinel
- `internal/aws`: `ECRClient.ListImages`, `ECRClient.DeleteImages`, `ECRClient.ImageDetail`

## [0.2.0] - 2026-03-26

### Added
- `burst-core setup`: idempotent 7-step AWS provisioning (S3, IAM, ECS, Fargate quota check, config write)
- `burst-core teardown --force`: full resource cleanup with per-step error reporting (ECR, ECS task definitions, ECS cluster, IAM roles, S3 bucket, config file)
- `burst-core status`: verify all provisioned resources with formatted output; `--json` flag for structured output
- `burst-core version`: print binary version (injected at build time via ldflags)
- Global flags: `--region`, `--profile`, `--json`, `--bucket`
- `internal/aws/sts`: `STSClient.GetCallerIdentity` for credential validation and account ID extraction
- `internal/aws`: `ECRClient.DeleteRepository`, `ECRClient.ListBurstRepositories`, `ECRClient.ImageCount`
- `internal/aws`: `ECSClient.DeleteCluster`, `ECSClient.ClusterStatus`, `ECSClient.ListTaskDefinitionFamilies`, `ECSClient.DeregisterAllRevisions`
- `internal/aws`: `IAMClient.RoleExists`, `IAMClient.DeleteRole` (detaches all policies before deletion)
- `internal/aws`: `S3Client.EmptyAndDeleteBucket` (paginated deletion then bucket removal)
- `internal/config`: exported `ConfigPath()` function

## [0.1.0] - 2026-03-26

### Added
- `pkg/protocol`: canonical `SessionStatus` and `Manifest` structs shared by all burst family libraries
- `pkg/protocol`: 5 error types — `BurstPartialError`, `BurstQuotaError`, `BurstCostLimitError`, `BurstTimeoutError`, `BurstSetupError`
- `pkg/protocol`: S3 key schema helpers (`S3Keys`, `SessionKeys`), session ID generation, task ID formatting
- `internal/config`: `Config` struct with `Load`, `Save` (0600 permissions), `Validate`; sensible defaults
- `internal/aws`: `S3Client` — idempotent bucket creation with SSE-S3 encryption, public access block, lifecycle rules
- `internal/aws`: `IAMClient` — idempotent `burst-execution-role` and `burst-task-role` provisioning
- `internal/aws`: `ECRClient` — idempotent repository creation, image existence check, auth token
- `internal/aws`: `ECSClient` — cluster/task-definition/run-task/describe-tasks/stop-task operations
- `internal/aws`: `VPCClient` — default VPC subnet and security group lookup
- `internal/aws`: `QuotaClient` — Fargate on-demand and Spot vCPU quota lookup
- `internal/cost`: `EstimateCost`, `EstimateCostPerHour`, and all canonical display format functions matching ARCHITECTURE.md exactly

[Unreleased]: https://github.com/burst-core/burst-core/compare/v0.4.2...HEAD
[0.4.2]: https://github.com/burst-core/burst-core/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/burst-core/burst-core/compare/v0.3.0...v0.4.1
[0.4.0]: https://github.com/burst-core/burst-core/compare/v0.3.0...4b4ccd675859c7f78d09c6197a6cc92e5f742719
[0.3.0]: https://github.com/burst-core/burst-core/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/burst-core/burst-core/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/burst-core/burst-core/releases/tag/v0.1.0
