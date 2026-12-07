# Installation

You need two things: the `burst-core` CLI, which provisions the AWS resources once per account and region, and the library for your language. Install the CLI first.

## Requirements

- An AWS account and credentials the AWS SDK can find: environment variables, a profile in `~/.aws/config` (pass `--profile` or set `AWS_PROFILE`), or IAM Identity Center (`aws sso login`).
- A default region (`AWS_REGION`, the profile's `region`, or `--region`).
- Docker or Podman, for the libraries that build worker images on your machine (aji's `Setup()` and `burst-core image build`). Either one works; burst-core tries `docker` first and falls back to `podman`.

## The burst-core CLI

=== "Install script"

    ```bash
    curl -fsSL https://burst-core.dev/install | sh
    ```

    The script downloads the latest release for your OS (macOS or Linux) and CPU (amd64 or arm64) from GitHub, checks it against the release's `checksums.txt`, and installs `burst-core` into `~/.local/bin`. Set `BURST_INSTALL_DIR` to install elsewhere and `BURST_VERSION=v0.4.2` to pin a release. [Read the script](https://github.com/burst-core/burst-core/blob/main/docs/install) before piping it to a shell if you prefer.

=== "Release archive"

    Download the archive for your platform from the [releases page](https://github.com/burst-core/burst-core/releases): `burst-core_<version>_<os>_<arch>.tar.gz` for macOS and Linux (amd64, arm64), or `.zip` for Windows (amd64). Check it against `checksums.txt`, unpack it, and put `burst-core` on your `PATH`.

    ```bash
    shasum -a 256 -c --ignore-missing checksums.txt
    tar -xzf burst-core_*_darwin_arm64.tar.gz burst-core
    ```

=== "go install"

    ```bash
    go install github.com/scttfrdmn/burst-core/cmd/burst-core@latest
    ```

    Needs Go 1.24 or later. A binary built this way reports its version as `dev`, because the version is set at release build time.

=== "From source"

    ```bash
    git clone https://github.com/burst-core/burst-core
    cd burst-core
    make build        # ./burst-core
    make install      # copies it to ~/.burst/bin; add that to PATH
    ```

Check it:

```bash
burst-core version
```

## Next

1. Run [`burst-core setup`](setup.md) once per AWS account and region.
2. Install the library for your language from the table on the [home page](index.md). The Go library, aji, is in this repository: [aji](aji/index.md).
