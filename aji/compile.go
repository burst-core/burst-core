package aji

import (
	"bufio"
	"context"
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// EnvHash returns a SHA256 hash derived from the binary's path, modification time, and size.
// Used as the ECR image tag to detect when the binary has changed.
func EnvHash(binaryPath string) (string, error) {
	info, err := os.Stat(binaryPath)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", binaryPath, err)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s:%d:%d", binaryPath, info.ModTime().UnixNano(), info.Size())
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// currentBinaryPath returns the absolute path to the currently running executable,
// with symlinks resolved.
func currentBinaryPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("os.Executable: %w", err)
	}
	return filepath.EvalSymlinks(p)
}

// workerRepo is the ECR repository that holds Go worker images.
const workerRepo = "burst-workers-go"

// workerImageTag returns the ECR tag of the worker image for a binary's env
// hash and a CPU architecture: "{envHash}-{arch}", so the amd64 and arm64
// images of a binary coexist in workerRepo.
func workerImageTag(envHash, arch string) string {
	return envHash + "-" + arch
}

// workerImage identifies a worker image: the binary it is built from, that
// binary's env hash, the CPU architecture and the ECR tag.
type workerImage struct {
	binaryPath string // the binary the env hash is computed from
	envHash    string
	arch       string // "amd64" or "arm64"
	tag        string // workerImageTag(envHash, arch)
}

// resolveWorkerImage returns the worker image for binaryPath and arch. An
// empty binaryPath means the running executable and an empty arch means
// amd64. Setup pushes the image under this tag and Map, MapTolerant and
// Submit look it up under it, so all four must resolve it here.
func resolveWorkerImage(binaryPath, arch string) (workerImage, error) {
	if binaryPath == "" {
		p, err := currentBinaryPath()
		if err != nil {
			return workerImage{}, fmt.Errorf("determining binary path: %w", err)
		}
		binaryPath = p
	}
	envHash, err := EnvHash(binaryPath)
	if err != nil {
		return workerImage{}, err
	}
	if arch == "" {
		arch = "amd64"
	}
	return workerImage{
		binaryPath: binaryPath,
		envHash:    envHash,
		arch:       arch,
		tag:        workerImageTag(envHash, arch),
	}, nil
}

// uri returns the image's URI in the ECR registry at ecrBaseURI
// ({account}.dkr.ecr.{region}.amazonaws.com).
func (img workerImage) uri(ecrBaseURI string) string {
	return fmt.Sprintf("%s/%s:%s", ecrBaseURI, workerRepo, img.tag)
}

// imageChecker is the subset of *internalaws.ECRClient used to check that a
// worker image exists. Tests substitute a fake.
type imageChecker interface {
	ImageExists(ctx context.Context, repoName, tag string) (bool, error)
}

// verifyWorkerImage returns BurstSetupError if img is not in ECR. before
// completes the remediation "run aji.Setup() before ...".
func verifyWorkerImage(ctx context.Context, ecrc imageChecker, img workerImage, before string) error {
	exists, err := ecrc.ImageExists(ctx, workerRepo, img.tag)
	if err != nil {
		return fmt.Errorf("checking ECR image: %w", err)
	}
	if !exists {
		return &BurstSetupError{
			Step:        "verify ECR image",
			Cause:       fmt.Sprintf("no image with tag %s in %s", img.tag, workerRepo),
			Remediation: "run aji.Setup() before " + before,
		}
	}
	return nil
}

// workerRegistry is the subset of *internalaws.ECRClient used to build and
// push a worker image. Tests substitute a fake.
type workerRegistry interface {
	imageChecker
	BaseURI() string
	CreateRepository(ctx context.Context, name string) (string, error)
	AuthToken(ctx context.Context) (string, error)
}

// BuildWorkerBinary cross-compiles the Go package at pkgDir for linux/{arch}.
// arch must be "amd64" or "arm64". CGO is disabled.
func BuildWorkerBinary(ctx context.Context, pkgDir, outPath, arch string) error {
	if arch == "" {
		arch = "amd64"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outPath, ".")
	cmd.Dir = pkgDir
	cmd.Env = append(os.Environ(),
		"GOOS=linux",
		"GOARCH="+arch,
		"CGO_ENABLED=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("cross-compiling for linux/%s: %w\n%s", arch, err, out)
	}
	return nil
}

// WorkerDockerfile returns the Dockerfile for the worker image.
// Uses distroless/static to provide CA certificates (required for TLS to AWS APIs)
// while keeping the image small (~4MB) with no shell or package manager.
func WorkerDockerfile() string {
	return `FROM gcr.io/distroless/static:nonroot
COPY worker-linux-amd64 /worker
ENTRYPOINT ["/worker", "--aji-worker"]
`
}

// buildAndPushWorkerImage cross-compiles img's binary for linux/{img.arch},
// packages it into a scratch Docker image, and pushes it to ECR as img.tag.
// Returns the full ECR image URI. Skips the build if ECR already has the tag.
func buildAndPushWorkerImage(ctx context.Context, ecrc workerRegistry, img workerImage, w io.Writer) (string, error) {
	binaryPath, arch := img.binaryPath, img.arch
	imageURI := img.uri(ecrc.BaseURI())

	exists, err := ecrc.ImageExists(ctx, workerRepo, img.tag)
	if err != nil {
		return "", fmt.Errorf("checking ECR for existing image: %w", err)
	}
	if exists {
		return imageURI, nil
	}

	if _, err := ecrc.CreateRepository(ctx, workerRepo); err != nil {
		return "", fmt.Errorf("creating ECR repository: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "aji-docker-*")
	if err != nil {
		return "", fmt.Errorf("creating temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// If binaryPath already points at a linux/amd64 binary (e.g. from go test -c
	// with GOOS=linux), copy it directly; otherwise cross-compile from source.
	workerBin := filepath.Join(tmpDir, "worker-linux-amd64")
	if isPrebuiltForArch(binaryPath, arch) {
		fmt.Fprintf(w, "[aji] Using pre-built linux/%s binary: %s\n", arch, binaryPath)
		if err := copyFile(binaryPath, workerBin); err != nil {
			return "", fmt.Errorf("copying pre-built binary: %w", err)
		}
	} else {
		pkgDir := filepath.Dir(binaryPath)
		fmt.Fprintf(w, "[aji] Cross-compiling worker binary for linux/%s...\n", arch)
		if err := BuildWorkerBinary(ctx, pkgDir, workerBin, arch); err != nil {
			return "", err
		}
	}
	if err := os.Chmod(workerBin, 0755); err != nil {
		return "", fmt.Errorf("chmod worker binary: %w", err)
	}

	// Write Dockerfile
	dfPath := filepath.Join(tmpDir, "Dockerfile")
	if err := os.WriteFile(dfPath, []byte(WorkerDockerfile()), 0600); err != nil {
		return "", fmt.Errorf("writing Dockerfile: %w", err)
	}

	// Build image
	if err := runDockerCmd(ctx, []string{"build", "-t", imageURI, tmpDir}, nil, w, "[docker] "); err != nil {
		return "", fmt.Errorf("docker build: %w", err)
	}

	// ECR login
	password, err := ecrc.AuthToken(ctx)
	if err != nil {
		return "", fmt.Errorf("ECR auth token: %w", err)
	}
	if err := runDockerCmd(ctx, []string{"login", "--username", "AWS", "--password-stdin", ecrc.BaseURI()},
		strings.NewReader(password), w, "[ecr] "); err != nil {
		return "", fmt.Errorf("docker login: %w", err)
	}

	// Push image
	if err := runDockerCmd(ctx, []string{"push", imageURI}, nil, w, "[ecr] "); err != nil {
		return "", fmt.Errorf("docker push: %w", err)
	}

	fmt.Fprintf(w, "✓ Image pushed: %s\n", imageURI)
	return imageURI, nil
}

// containerCLI returns the container CLI to use: "docker" if it's in PATH and
// reachable, otherwise "podman" if available. Falls back to "docker" so errors
// surface with a clear message at build time.
func containerCLI(ctx context.Context) string {
	// Try docker first (also works when Podman exposes /var/run/docker.sock)
	if _, err := exec.LookPath("docker"); err == nil {
		if exec.CommandContext(ctx, "docker", "info", "--format", "{{.ID}}").Run() == nil {
			return "docker"
		}
	}
	if path, err := exec.LookPath("podman"); err == nil {
		return path
	}
	return "docker"
}

// runDockerCmd runs a docker/podman subcommand, streaming output to w with the given prefix.
func runDockerCmd(ctx context.Context, args []string, stdin io.Reader, w io.Writer, prefix string) error {
	cli := containerCLI(ctx)
	cmd := exec.CommandContext(ctx, cli, args...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{}, 2)
	stream := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			fmt.Fprintf(w, "%s%s\n", prefix, sc.Text())
		}
		done <- struct{}{}
	}
	go stream(stdout)
	go stream(stderr)
	<-done
	<-done
	return cmd.Wait()
}

// isPrebuiltForArch reports whether path is an ELF linux binary for the given arch.
func isPrebuiltForArch(path, arch string) bool {
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if f.OSABI != elf.ELFOSABI_NONE {
		return false
	}
	switch arch {
	case "arm64":
		return f.Machine == elf.EM_AARCH64
	default: // amd64
		return f.Machine == elf.EM_X86_64
	}
}

// copyFile copies src to dst, preserving permissions.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
