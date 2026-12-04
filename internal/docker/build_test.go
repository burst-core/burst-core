package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type mockECR struct {
	imageExistsFn      func(ctx context.Context, repoName, tag string) (bool, error)
	createRepositoryFn func(ctx context.Context, name string) (string, error)
	authTokenFn        func(ctx context.Context) (string, error)
}

func (m *mockECR) ImageExists(ctx context.Context, repoName, tag string) (bool, error) {
	return m.imageExistsFn(ctx, repoName, tag)
}
func (m *mockECR) CreateRepository(ctx context.Context, name string) (string, error) {
	if m.createRepositoryFn != nil {
		return m.createRepositoryFn(ctx, name)
	}
	return "uri", nil
}
func (m *mockECR) AuthToken(ctx context.Context) (string, error) {
	if m.authTokenFn != nil {
		return m.authTokenFn(ctx)
	}
	return "token", nil
}

func TestBuildAndPush_skipsIfExists(t *testing.T) {
	called := false
	ecrc := &mockECR{
		imageExistsFn: func(_ context.Context, _, _ string) (bool, error) {
			return true, nil
		},
		createRepositoryFn: func(_ context.Context, _ string) (string, error) {
			called = true
			return "", errors.New("should not be called")
		},
	}

	opts := BuildOptions{
		Dockerfile: "FROM scratch",
		Lang:       "go",
		EnvHash:    "abc123",
		ECRBaseURI: "123.dkr.ecr.us-east-1.amazonaws.com",
		Region:     "us-east-1",
	}

	var w bytes.Buffer
	uri, err := BuildAndPush(context.Background(), ecrc, opts, &w)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "123.dkr.ecr.us-east-1.amazonaws.com/burst-workers-go:abc123"
	if uri != want {
		t.Errorf("uri: got %q, want %q", uri, want)
	}
	if called {
		t.Error("CreateRepository should not have been called when image already exists")
	}
}

func TestBuildOptions_URIComposition(t *testing.T) {
	tests := []struct {
		lang     string
		hash     string
		base     string
		wantURI  string
		wantRepo string
	}{
		{"python", "sha256:abc", "123.dkr.ecr.us-east-1.amazonaws.com",
			"123.dkr.ecr.us-east-1.amazonaws.com/burst-workers-python:sha256:abc",
			"burst-workers-python"},
		{"go", "deadbeef", "456.dkr.ecr.eu-west-1.amazonaws.com",
			"456.dkr.ecr.eu-west-1.amazonaws.com/burst-workers-go:deadbeef",
			"burst-workers-go"},
	}
	for _, tt := range tests {
		opts := BuildOptions{Lang: tt.lang, EnvHash: tt.hash, ECRBaseURI: tt.base}
		if got := opts.ImageURI(); got != tt.wantURI {
			t.Errorf("ImageURI(%s): got %q, want %q", tt.lang, got, tt.wantURI)
		}
		if got := opts.RepoName(); got != tt.wantRepo {
			t.Errorf("RepoName(%s): got %q, want %q", tt.lang, got, tt.wantRepo)
		}
	}
}

// fakeExe writes an executable shell script named name into dir that exits
// with the given code.
func fakeExe(t *testing.T, dir, name string, code int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	script := fmt.Sprintf("#!/bin/sh\nexit %d\n", code)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestContainerCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell-script fakes")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		ctx        context.Context
		dockerExit int // -1: no docker on PATH
		podman     bool
		want       string // "podman" means the podman path
	}{
		{"docker reachable", context.Background(), 0, true, "docker"},
		{"docker unreachable, podman present", context.Background(), 1, true, "podman"},
		{"docker unreachable, no podman", context.Background(), 1, false, "docker"},
		{"neither installed", context.Background(), -1, false, "docker"},
		{"canceled context skips docker probe", canceled, 0, true, "podman"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.dockerExit >= 0 {
				fakeExe(t, dir, "docker", tt.dockerExit)
			}
			want := tt.want
			if tt.podman {
				p := fakeExe(t, dir, "podman", 0)
				if want == "podman" {
					want = p
				}
			}
			t.Setenv("PATH", dir)
			if got := containerCLI(tt.ctx); got != want {
				t.Errorf("containerCLI() = %q, want %q", got, want)
			}
		})
	}
}

func TestBuildAndPush_buildsLogsInAndPushes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake docker")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "docker.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$1\" >> %q\nexit 0\n", logPath)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	ecrc := &mockECR{
		imageExistsFn: func(_ context.Context, _, _ string) (bool, error) { return false, nil },
	}
	opts := BuildOptions{
		Dockerfile: "FROM scratch\n",
		Lang:       "python",
		EnvHash:    "abc123",
		ECRBaseURI: "123.dkr.ecr.us-east-1.amazonaws.com",
	}
	uri, err := BuildAndPush(context.Background(), ecrc, opts, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("BuildAndPush: %v", err)
	}
	if uri != opts.ImageURI() {
		t.Errorf("uri = %q, want %q", uri, opts.ImageURI())
	}

	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	// Each step probes "docker info" first, then runs the subcommand.
	if want := "info\nbuild\ninfo\nlogin\ninfo\npush\n"; string(log) != want {
		t.Errorf("docker subcommands = %q, want %q", log, want)
	}
}
