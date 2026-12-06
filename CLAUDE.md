# burst-core

Go CLI and shared AWS backend for the burst family of cloud-bursting
libraries (adder, stet, Fatou.jl, staRburst, ferro, kopi, tacet), plus `aji`,
the family's Go library. `burst-core setup` provisions the AWS resources
(S3, IAM, ECR, ECS/Fargate) that every language library uses.

Owner: Scott Friedman. Apache-2.0. Versions stay 0.x until Scott says
otherwise: no 1.x in tags, CHANGELOG headings, CITATION.cff, docs or defaults.

## Where status lives

On GitHub only: https://github.com/burst-core/burst-core

- Issues: one per unit of work, labelled by type, priority and scope.
- Milestones: phases and releases.
- Board: Scott's user project "burst family", shared with the language libraries.

Record decisions and progress as issue comments. Do not add plan, status,
progress or TODO files to the repo.

## Layout

```
cmd/burst-core/      CLI (cobra): setup, teardown, status, session, image, quota, cost, version
aji/                 Go library: Register, Map/MapTolerant, Pool, Setup, detached sessions, worker mode
pkg/protocol/        Shared types: SessionStatus, Manifest, error types, S3 key schema, session IDs
internal/aws/        Thin AWS SDK v2 clients (S3, IAM, ECR, ECS, VPC, STS, quotas, Cost Explorer)
internal/config/     ~/.burst/config.json load/save/validate and defaults
internal/cost/       Cost estimates and the canonical display formats
internal/docker/     Worker image build + ECR push (docker, falls back to podman)
internal/session/    Session manifests in S3: read, write, list, delete
e2e/                 aji end-to-end tests against real AWS (BURST_E2E=1)
ARCHITECTURE.md      Cross-language wire contract (see below)
```

## Commands

```
make build              # ./burst-core, version from git describe
make test               # go test ./...
make test-integration   # BURST_INTEGRATION_TEST=1; needs AWS or the substrate emulator
make lint               # golangci-lint run (v2 config; CI pins the version)
go vet ./...
go test -race ./...     # what CI runs
BURST_E2E=1 AWS_PROFILE=<profile> go test -v -timeout 20m ./e2e/   # real AWS, costs money
```

CI integration tests run against `substrate` (github.com/scttfrdmn/substrate)
on :4566 via `AWS_ENDPOINT_URL`.

## ARCHITECTURE.md is a contract

ARCHITECTURE.md defines what every burst library must agree on: S3 key schema,
session manifest and status JSON, error types, cost display format, config
file. The language libraries read and write the same objects. A change to it,
or to `pkg/protocol`, is a cross-repo change: open an issue, check each
language library, and coordinate before merging. Do not change wire formats
from this repo alone.

## Conventions

- Conventional commits: `feat:`, `fix:`, `chore:`, `ci:`, `style:`, `docs:`
  (optional scope, e.g. `feat(aji):`).
- CHANGELOG.md follows Keep a Changelog. Add entries under `[Unreleased]` with
  the change; move them to a version section at release time and update the
  compare links at the bottom.
- Lint must be clean (`golangci-lint run`) and `go test -race ./...` green.

## Releasing

1. Bump `const version` in `aji/aji.go` (it is written into session
   manifests as the library version), `version` and `date-released` in
   CITATION.cff, and move CHANGELOG `[Unreleased]` to the new version.
2. `make release TAG=v0.x.y` pushes a signed tag. The Release workflow runs
   goreleaser, which creates the GitHub release and uploads the archives.
3. Do not create the release by hand (`gh release create`) while the workflow
   runs: goreleaser uploads to a draft and publishes it last, and the publish
   fails if the tag already has a release. Edit notes afterwards with
   `gh release edit`.
