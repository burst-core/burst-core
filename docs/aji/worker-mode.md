# Worker mode

The aji worker is your own program. There is no separate worker package and no serialized code: the image contains your binary, and ECS starts it with `--aji-worker`.

## The image

`Setup` builds it from this Dockerfile:

```dockerfile
FROM gcr.io/distroless/static:nonroot
COPY worker /worker
ENTRYPOINT ["/worker", "--aji-worker"]
```

The binary is compiled with `CGO_ENABLED=0` for `linux/amd64` or `linux/arm64`, so it runs on distroless `static`, which has CA certificates for TLS to AWS but no shell or package manager. The image is about 4 MB plus your binary. Because the build only copies a static binary, building an image for another architecture needs no emulation.

The tag is `{envHash}-{arch}` in the `burst-workers-go` ECR repository. `EnvHash` changes every time the binary is rebuilt, so a new build always gets a new image; `burst-core image prune` removes old ones.

Programs that use cgo can't be built this way. Build a static Linux binary yourself and pass it with `WithBinaryPath`.

## What a worker does

When `IsWorkerMode()` is true, `RunWorker`:

1. Reads `BURST_SESSION_ID`, `BURST_TASK_ID`, `BURST_FUNCTION_NAME`, `BURST_S3_BUCKET` and `BURST_REGION` from the environment ECS sets.
2. Downloads its task file, `sessions/{session-id}/tasks/{task-id}.task`, and writes status `running`.
3. Looks up the registered function by name and calls it on each item in the chunk, one at a time.
4. Uploads `{task-id}.result` with one result or error per item, then writes status `done`, or `partial` if some items failed.
5. Returns the exit code for `os.Exit`.

A panic in your function fails only that item, with the error `panic: <value>`; the stack trace goes to stderr. Any failure after the task is marked `running` (a result that won't serialize, an upload error, a panic outside your function) writes `{task-id}.error` and status `failed` before the worker exits.

Worker stdout and stderr go to CloudWatch Logs in `/burst/workers`, 30-day retention.

## Writing worker-safe programs

- Check `IsWorkerMode()` first in `main()`, before flags, config files or anything else with side effects. Workers have no arguments besides `--aji-worker` and none of your local files.
- Register every function in `init()` or before the check, so the worker has the same registry as the client.
- Keep `T` and `U` JSON-friendly: exported fields, no channels or funcs. Large data should go to S3 yourself, with the key in `T`.
- Items in a chunk run sequentially in one process. Use goroutines inside your function if one item can use several vCPUs.
