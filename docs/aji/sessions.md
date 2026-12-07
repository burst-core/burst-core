# Detached sessions

`Map` waits for its workers. A detached session doesn't have to: you submit the work, the program can exit, and the same or another process collects the results later. The workers keep running in AWS either way.

## Submit

```go
s, err := aji.Session(ctx, aji.WithWorkers(50), aji.WithTimeout(2*time.Hour))
if err != nil {
	log.Fatal(err)
}
id, err := aji.Submit(ctx, s, items, simulate)
if err != nil {
	log.Fatal(err)
}
fmt.Println("submitted", id) // e.g. go-20261206-e1c3f567
```

`Submit` checks that the worker image exists, uploads the tasks, writes the session manifest, launches the workers and returns. It uses the session's options; `WithWorkerBinaryPath` and `WithArch` pick the image as they do for `Map`. Session IDs have the form `{lang}-{yyyymmdd}-{8 hex}`; aji's start with `go-`.

## Check on it

From Go:

```go
s, err := aji.Attach(ctx, id)
st, err := s.Status(ctx)
fmt.Printf("%s: %d/%d tasks, %d failed\n", st.Status, st.TasksComplete, st.TasksTotal, st.TasksFailed)
```

Or from the shell, for sessions from any burst library:

```bash
burst-core session list
burst-core session status go-20261206-e1c3f567
```

## Collect

```go
s, err := aji.Attach(ctx, id)
if err != nil {
	log.Fatal(err)
}
results, err := aji.Collect[Summary](ctx, s)
```

`Collect` waits until every task has finished and returns the results in item order. It returns `*BurstPartialError` if any item failed, like `Map`. `Collect` is a package-level function because Go doesn't allow generic methods; give it the result type explicitly.

!!! note "Collect soon, or set a timeout"
    `Collect` detects workers that died without reporting by asking ECS, which keeps stopped tasks visible for only about an hour. Collect long after that, and a chunk whose worker died is never marked failed; `Collect` then waits until `ctx` is done or the session's `WithTimeout` expires (`BurstTimeoutError`). Give long collects a deadline.

## Clean up

```go
if err := s.Cleanup(ctx); err != nil {
	log.Print(err)
}
```

`Cleanup` deletes the session's S3 objects. `burst-core session cleanup <id>` does the same from the shell, and `burst-core session cleanup --all --older-than 7d` clears old ones in bulk.
