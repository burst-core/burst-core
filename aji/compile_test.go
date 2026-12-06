package aji

import (
	"context"
	"debug/buildinfo"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

const testModule = "example.com/ajiworker"

// writeTestModule writes a Go module, testModule, with the main package
// cmd/app, and returns its root. If tagged, main.go calls a function that only
// a file with the build tag "ajiextra" defines.
func writeTestModule(t *testing.T, tagged bool) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go toolchain in PATH")
	}
	root := t.TempDir()
	files := map[string]string{
		"go.mod":          "module " + testModule + "\n\ngo 1.24\n",
		"cmd/app/main.go": "package main\n\nfunc main() {}\n",
	}
	if tagged {
		files["cmd/app/main.go"] = "package main\n\nfunc main() { extra() }\n"
		files["cmd/app/extra.go"] = "//go:build ajiextra\n\npackage main\n\nfunc extra() {}\n"
	}
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// testBuildInfo is the build info of testModule's cmd/app.
func testBuildInfo(settings ...debug.BuildSetting) *debug.BuildInfo {
	return &debug.BuildInfo{
		Path:     testModule + "/cmd/app",
		Main:     debug.Module{Path: testModule, Version: "(devel)"},
		Settings: settings,
	}
}

// wantSetupError checks that err is a BurstSetupError at the build step
// whose cause and remediation contain the given strings.
func wantSetupError(t *testing.T, err error, cause, remediation []string) {
	t.Helper()
	var se *BurstSetupError
	if !errors.As(err, &se) {
		t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
	}
	if se.Step != buildWorkerStep {
		t.Errorf("Step = %q, want %q", se.Step, buildWorkerStep)
	}
	for _, s := range cause {
		if !strings.Contains(se.Cause, s) {
			t.Errorf("Cause %q does not contain %q", se.Cause, s)
		}
	}
	for _, s := range remediation {
		if !strings.Contains(se.Remediation, s) {
			t.Errorf("Remediation %q does not contain %q", se.Remediation, s)
		}
	}
}

// TestResolveWorkerSource: Setup builds the running program's main package,
// from its build info, in the first candidate directory where that package
// is the main module's own source (#49).
func TestResolveWorkerSource(t *testing.T) {
	ctx := context.Background()
	root := writeTestModule(t, false)
	exeDir := t.TempDir() // like go run's $TMPDIR/go-build.../exe, or ~/go/bin

	t.Run("module root", func(t *testing.T) {
		src, err := resolveWorkerSource(ctx, testBuildInfo(), []string{root}, "amd64")
		if err != nil {
			t.Fatal(err)
		}
		if src.dir != root || src.pkg != testModule+"/cmd/app" {
			t.Errorf("source = %+v, want %s in %s", src, testModule+"/cmd/app", root)
		}
	})
	t.Run("subdirectory of the module", func(t *testing.T) {
		sub := filepath.Join(root, "cmd")
		src, err := resolveWorkerSource(ctx, testBuildInfo(), []string{sub}, "amd64")
		if err != nil || src.dir != sub {
			t.Fatalf("source = %+v, %v; want dir %s", src, err, sub)
		}
	})
	t.Run("skips a directory without the source", func(t *testing.T) {
		src, err := resolveWorkerSource(ctx, testBuildInfo(), []string{exeDir, root}, "amd64")
		if err != nil || src.dir != root {
			t.Fatalf("source = %+v, %v; want dir %s", src, err, root)
		}
	})
	t.Run("no candidate has the source", func(t *testing.T) {
		_, err := resolveWorkerSource(ctx, testBuildInfo(), []string{exeDir}, "arm64")
		wantSetupError(t, err,
			[]string{testModule + "/cmd/app", exeDir},
			[]string{"aji.WithSourceDir", "aji.WithBinaryPath", "GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o worker " + testModule + "/cmd/app"})
	})
	t.Run("another module", func(t *testing.T) {
		other := t.TempDir()
		if err := os.WriteFile(filepath.Join(other, "go.mod"), []byte("module example.com/other\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := resolveWorkerSource(ctx, testBuildInfo(), []string{other}, "amd64")
		wantSetupError(t, err, []string{other}, []string{"aji.WithSourceDir"})
	})
	t.Run("built from files", func(t *testing.T) {
		bi := &debug.BuildInfo{Path: "command-line-arguments"}
		_, err := resolveWorkerSource(ctx, bi, []string{root}, "amd64")
		wantSetupError(t, err, []string{"go run main.go"}, []string{"go run .", "aji.WithBinaryPath"})
	})
	t.Run("test binary", func(t *testing.T) {
		bi := &debug.BuildInfo{Path: testModule + "/cmd/app.test", Main: debug.Module{Path: testModule}}
		_, err := resolveWorkerSource(ctx, bi, []string{root}, "amd64")
		wantSetupError(t, err, []string{"test binary"}, []string{"go test -c", "aji.WithBinaryPath"})
	})
	t.Run("no build info", func(t *testing.T) {
		_, err := resolveWorkerSource(ctx, nil, []string{root}, "amd64")
		wantSetupError(t, err, []string{"build info"}, []string{"aji.WithBinaryPath"})
	})
	t.Run("no go toolchain", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := resolveWorkerSource(ctx, testBuildInfo(), []string{root}, "amd64")
		wantSetupError(t, err, []string{"go toolchain"}, []string{"aji.WithBinaryPath"})
	})
}

// TestWorkerSourceBuild cross-compiles the package for both architectures,
// with the running binary's build tags.
func TestWorkerSourceBuild(t *testing.T) {
	ctx := context.Background()
	root := writeTestModule(t, true)
	tags := debug.BuildSetting{Key: "-tags", Value: "ajiextra"}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			src, err := resolveWorkerSource(ctx, testBuildInfo(tags), []string{root}, arch)
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "worker")
			if err := src.build(ctx, out, arch); err != nil {
				t.Fatal(err)
			}
			if !isPrebuiltForArch(out, arch) {
				t.Errorf("%s is not a linux/%s binary", out, arch)
			}
		})
	}
	t.Run("without the tag the package does not build", func(t *testing.T) {
		src, err := resolveWorkerSource(ctx, testBuildInfo(), []string{root}, "amd64")
		if err != nil {
			// go list already fails: extra is undefined only at build time,
			// so this is not expected, but it is not what is tested here.
			t.Skipf("resolve: %v", err)
		}
		if err := src.build(ctx, filepath.Join(t.TempDir(), "worker"), "amd64"); err == nil {
			t.Error("built without the tag; the test module does not exercise -tags")
		}
	})
}

// buildHostBinary builds the test module's cmd/app at exe, standing in for
// the user's program. It is built for darwin/arm64 so that it is never a
// linux binary, which Setup would copy instead of cross-compiling, whatever
// the host is.
func buildHostBinary(t *testing.T, root, exe string) string {
	t.Helper()
	build := exec.CommandContext(context.Background(), "go", "build", "-o", exe, "./cmd/app")
	build.Dir = root
	build.Env = append(os.Environ(), "GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the host binary: %v\n%s", err, out)
	}
	return exe
}

// TestBuildAndPushWorkerImage_goRunBinary reproduces #49: the running
// binary sits in a directory with no Go files, as with go run or go
// install, and Setup runs in the module. Setup used to run go build in the
// binary's directory and fail; now it builds the binary's main package from
// the working directory and pushes a linux binary.
func TestBuildAndPushWorkerImage_goRunBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake docker")
	}
	root := writeTestModule(t, false)
	exe := buildHostBinary(t, root, filepath.Join(t.TempDir(), "exe", "app"))
	if bi, err := buildinfo.ReadFile(exe); err != nil || bi.Path != testModule+"/cmd/app" {
		t.Fatalf("build info of %s: %v, %v", exe, bi, err)
	}

	dockerDir := t.TempDir()
	logPath, ctxPath := fakeContainerCLI(t, dockerDir, "docker", false)
	t.Setenv("PATH", dockerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(root)

	img, err := resolveWorkerImage(exe, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	reg := &fakeRegistry{images: map[string]internalaws.ImageManifest{}, authToken: "secret"}
	var out strings.Builder
	if _, err := buildAndPushWorkerImage(context.Background(), reg, img, "", &out); err != nil {
		t.Fatalf("buildAndPushWorkerImage: %v\n%s", err, out.String())
	}
	if got := readLines(t, logPath); len(got) != 3 || !strings.HasPrefix(got[0], "build --platform linux/arm64 ") {
		t.Errorf("docker commands = %q", got)
	}
	if ctx := readLines(t, ctxPath); !slices.Equal(ctx, []string{"Dockerfile", workerBinaryName}) {
		t.Errorf("build context = %v", ctx)
	}
	if !strings.Contains(out.String(), "Cross-compiling "+testModule+"/cmd/app for linux/arm64") {
		t.Errorf("output does not say what it builds:\n%s", out.String())
	}
}

// TestBuildAndPushWorkerImage_noSource: a binary whose source is nowhere to
// be found, as for a deployed binary, gives a BurstSetupError that suggests
// WithSourceDir and WithBinaryPath before anything is built or pushed.
func TestBuildAndPushWorkerImage_noSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake docker")
	}
	root := writeTestModule(t, false)
	exe := buildHostBinary(t, root, filepath.Join(t.TempDir(), "bin", "app"))
	dockerDir := t.TempDir()
	logPath, _ := fakeContainerCLI(t, dockerDir, "docker", false)
	t.Setenv("PATH", dockerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(t.TempDir())

	img, err := resolveWorkerImage(exe, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	reg := &fakeRegistry{images: map[string]internalaws.ImageManifest{}, authToken: "secret"}
	_, err = buildAndPushWorkerImage(context.Background(), reg, img, "", &strings.Builder{})
	wantSetupError(t, err, []string{testModule + "/cmd/app"}, []string{"aji.WithSourceDir", "aji.WithBinaryPath"})
	if got := readLines(t, logPath); got != nil {
		t.Errorf("docker ran %q", got)
	}

	// WithSourceDir points Setup at the source.
	if _, err := buildAndPushWorkerImage(context.Background(), reg, img, root, &strings.Builder{}); err != nil {
		t.Fatalf("with the source dir: %v", err)
	}
}
