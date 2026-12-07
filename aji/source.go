package aji

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// buildWorkerStep is the BurstSetupError.Step of worker binary build failures.
const buildWorkerStep = "build worker binary"

// workerSource is the Go source Setup cross-compiles the worker from: the
// main package of the binary the image is for, built in a directory of the
// module that package belongs to.
type workerSource struct {
	dir  string // where go build runs: a directory in the main module
	pkg  string // the main package's import path
	tags string // the binary's -tags, so the worker compiles the same files
}

// build cross-compiles the source for linux/{arch} into outPath, with CGO
// disabled.
func (s workerSource) build(ctx context.Context, outPath, arch string) error {
	args := []string{"build", "-o", outPath}
	if s.tags != "" {
		args = append(args, "-tags", s.tags)
	}
	cmd := exec.CommandContext(ctx, "go", append(args, s.pkg)...)
	cmd.Dir = s.dir
	cmd.Env = crossEnv(arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return &BurstSetupError{
			Step:        buildWorkerStep,
			Cause:       fmt.Sprintf("go build %s for linux/%s in %s: %v\n%s", s.pkg, arch, s.dir, err, out),
			Remediation: "fix the build error, or " + prebuiltRemediation(s.pkg, arch),
		}
	}
	return nil
}

// crossEnv is the environment for go commands that target linux/{arch}.
func crossEnv(arch string) []string {
	return append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
}

// prebuiltRemediation tells the user how to build the worker binary for pkg
// themselves and hand it to Setup.
func prebuiltRemediation(pkg, arch string) string {
	return fmt.Sprintf("build it yourself (GOOS=linux GOARCH=%s CGO_ENABLED=0 go build -o worker %s) "+
		"and pass aji.WithBinaryPath(\"worker\")", arch, pkg)
}

// buildFromSource cross-compiles the main package of the Go binary at
// binaryPath for linux/{arch} into outPath. The package path comes from the
// binary's build info, so it does not matter where the binary is: go run and
// go install leave it in a directory without source. The build runs in
// sourceDir (WithSourceDir) or, if that is empty, in the working directory
// or else the binary's directory, whichever holds the package's module.
func buildFromSource(ctx context.Context, binaryPath, sourceDir, outPath, arch string, w io.Writer) error {
	bi, err := buildinfo.ReadFile(binaryPath)
	if err != nil {
		bi = nil // resolveWorkerSource reports it
	}
	dirs := []string{sourceDir}
	if sourceDir == "" {
		dirs = nil
		if cwd, err := os.Getwd(); err == nil {
			dirs = append(dirs, cwd)
		}
		if d := filepath.Dir(binaryPath); len(dirs) == 0 || d != dirs[0] {
			dirs = append(dirs, d)
		}
	}
	src, err := resolveWorkerSource(ctx, bi, dirs, arch)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "[aji] Cross-compiling %s for linux/%s (in %s)...\n", src.pkg, arch, src.dir)
	return src.build(ctx, outPath, arch)
}

// resolveWorkerSource returns the source of the main package that bi, a
// binary's build info, describes: its import path, built in the first of
// dirs where go list resolves it to the main module's own source, rather
// than to a copy in the module cache or to a different module. bi nil means
// the binary has no build info.
//
// A binary built from a list of files (go run main.go) or a test binary has
// no package to rebuild, and without a go toolchain nothing can be built;
// those, and no directory holding the source, give BurstSetupError with the
// options that get around it.
func resolveWorkerSource(ctx context.Context, bi *debug.BuildInfo, dirs []string, arch string) (workerSource, error) {
	fail := func(cause, remediation string) (workerSource, error) {
		return workerSource{}, &BurstSetupError{Step: buildWorkerStep, Cause: cause, Remediation: remediation}
	}
	const pkgPlaceholder = "./path/to/your/main/package"
	switch {
	case bi == nil || bi.Path == "":
		return fail("the binary has no Go module build info, so Setup cannot tell which package to build",
			prebuiltRemediation(pkgPlaceholder, arch))
	case bi.Path == "command-line-arguments":
		return fail("the binary was built from a list of .go files (go run main.go), so it has no package path to rebuild",
			"run it as a package (go run . or go build), or "+prebuiltRemediation(pkgPlaceholder, arch))
	case strings.HasSuffix(bi.Path, ".test"):
		pkg := strings.TrimSuffix(bi.Path, ".test")
		return fail(fmt.Sprintf("the binary is the test binary of %s, which go build cannot rebuild", pkg),
			fmt.Sprintf("build a linux test binary (GOOS=linux GOARCH=%s CGO_ENABLED=0 go test -c -o worker %s) "+
				"and pass aji.WithBinaryPath(\"worker\")", arch, pkg))
	}
	if _, err := exec.LookPath("go"); err != nil {
		return fail(fmt.Sprintf("Setup needs a go toolchain to cross-compile %s, and go is not in PATH", bi.Path),
			"install Go, or "+prebuiltRemediation(bi.Path, arch))
	}

	src := workerSource{pkg: bi.Path}
	for _, s := range bi.Settings {
		if s.Key == "-tags" {
			src.tags = s.Value
		}
	}
	var tried []string
	for _, dir := range dirs {
		reason := checkSource(ctx, dir, src, bi.Main.Path, arch)
		if reason == "" {
			src.dir = dir
			return src, nil
		}
		tried = append(tried, fmt.Sprintf("%s: %s", dir, reason))
	}
	return fail(fmt.Sprintf("cannot find the source of %s (module %s) to cross-compile it; tried %s",
		bi.Path, bi.Main.Path, strings.Join(tried, "; ")),
		fmt.Sprintf("run Setup from a directory in module %s, pass aji.WithSourceDir(<a directory in it>), or %s",
			bi.Main.Path, prebuiltRemediation(bi.Path, arch)))
}

// checkSource returns "" if, in dir, src.pkg is a main package of module
// mainModule's local source, as go build there would compile it for
// linux/{arch}, and otherwise why not.
func checkSource(ctx context.Context, dir string, src workerSource, mainModule, arch string) string {
	args := []string{"list", "-f", "{{.Name}}|{{with .Module}}{{.Path}}|{{.Main}}{{end}}"}
	if src.tags != "" {
		args = append(args, "-tags", src.tags)
	}
	cmd := exec.CommandContext(ctx, "go", append(args, src.pkg)...)
	cmd.Dir = dir
	cmd.Env = crossEnv(arch)
	out, err := cmd.Output()
	if err != nil {
		var detail string
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			detail = strings.TrimSpace(string(ee.Stderr))
		}
		if detail == "" {
			detail = err.Error()
		}
		return "go list failed: " + firstLine(detail)
	}
	name, rest, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
	module, isMain, _ := strings.Cut(rest, "|")
	switch {
	case name != "main":
		return fmt.Sprintf("%s is package %s, not main", src.pkg, name)
	case module != mainModule:
		return fmt.Sprintf("%s belongs to module %q, not %s", src.pkg, module, mainModule)
	case isMain != "true":
		return fmt.Sprintf("%s comes from the module cache, not from local source", mainModule)
	}
	return ""
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
