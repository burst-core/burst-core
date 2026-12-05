package aji

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeBinary writes a stand-in worker binary and returns its path. Distinct
// contents give distinct env hashes.
func writeBinary(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustEnvHash(t *testing.T, p string) string {
	t.Helper()
	h, err := EnvHash(p)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestResolveWorkerImage(t *testing.T) {
	bin := writeBinary(t, "worker", "linux worker binary")
	binHash := mustEnvHash(t, bin)
	self, err := currentBinaryPath()
	if err != nil {
		t.Fatal(err)
	}
	selfHash := mustEnvHash(t, self)

	tests := []struct {
		name               string
		binaryPath, arch   string
		wantPath, wantHash string
		wantArch, wantTag  string
	}{
		{"defaults to the running binary and amd64", "", "", self, selfHash, "amd64", selfHash + "-amd64"},
		{"arm64", "", "arm64", self, selfHash, "arm64", selfHash + "-arm64"},
		{"binary path override is hashed", bin, "", bin, binHash, "amd64", binHash + "-amd64"},
		{"binary path override with arm64", bin, "arm64", bin, binHash, "arm64", binHash + "-arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img, err := resolveWorkerImage(tt.binaryPath, tt.arch)
			if err != nil {
				t.Fatalf("resolveWorkerImage: %v", err)
			}
			want := workerImage{binaryPath: tt.wantPath, envHash: tt.wantHash, arch: tt.wantArch, tag: tt.wantTag}
			if img != want {
				t.Errorf("resolveWorkerImage(%q, %q) = %+v, want %+v", tt.binaryPath, tt.arch, img, want)
			}
		})
	}
	if binHash == selfHash {
		t.Fatal("test binary and running binary have the same env hash")
	}
}

func TestResolveWorkerImage_missingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-binary")
	if _, err := resolveWorkerImage(missing, ""); err == nil {
		t.Fatal("expected an error for a missing binary")
	}
}

func TestWorkerImageURI(t *testing.T) {
	img := workerImage{tag: "abc123-arm64"}
	const want = "123456789012.dkr.ecr.us-east-1.amazonaws.com/burst-workers-go:abc123-arm64"
	if got := img.uri("123456789012.dkr.ecr.us-east-1.amazonaws.com"); got != want {
		t.Errorf("uri = %q, want %q", got, want)
	}
}

// fakeRegistry is an in-memory ECR. It records the image tags asked about.
type fakeRegistry struct {
	tags      map[string]bool // tags present in workerRepo
	existsErr error
	asked     []string // "repo:tag" per ImageExists call
	created   []string // repositories passed to CreateRepository
}

func (f *fakeRegistry) ImageExists(_ context.Context, repoName, tag string) (bool, error) {
	f.asked = append(f.asked, repoName+":"+tag)
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return repoName == workerRepo && f.tags[tag], nil
}

func (f *fakeRegistry) BaseURI() string { return "123456789012.dkr.ecr.us-east-1.amazonaws.com" }

func (f *fakeRegistry) CreateRepository(_ context.Context, name string) (string, error) {
	f.created = append(f.created, name)
	return f.BaseURI() + "/" + name, nil
}

func (f *fakeRegistry) AuthToken(context.Context) (string, error) {
	return "", errors.New("fakeRegistry: no docker in unit tests")
}

func TestVerifyWorkerImage(t *testing.T) {
	img := workerImage{envHash: "abc123", arch: "arm64", tag: "abc123-arm64"}

	t.Run("present", func(t *testing.T) {
		ecr := &fakeRegistry{tags: map[string]bool{"abc123-arm64": true}}
		if err := verifyWorkerImage(context.Background(), ecr, img, "calling Map()"); err != nil {
			t.Fatalf("verifyWorkerImage: %v", err)
		}
		if want := []string{"burst-workers-go:abc123-arm64"}; !slices.Equal(ecr.asked, want) {
			t.Errorf("ImageExists calls = %v, want %v", ecr.asked, want)
		}
	})

	t.Run("missing", func(t *testing.T) {
		// Only the amd64 image of the same binary is present.
		ecr := &fakeRegistry{tags: map[string]bool{"abc123-amd64": true}}
		err := verifyWorkerImage(context.Background(), ecr, img, "submitting work")
		var se *BurstSetupError
		if !errors.As(err, &se) {
			t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
		}
		if !strings.Contains(se.Cause, "abc123-arm64") {
			t.Errorf("Cause %q does not name the tag", se.Cause)
		}
		if se.Remediation != "run aji.Setup() before submitting work" {
			t.Errorf("Remediation = %q", se.Remediation)
		}
	})

	t.Run("ECR error", func(t *testing.T) {
		boom := errors.New("throttled")
		ecr := &fakeRegistry{existsErr: boom}
		err := verifyWorkerImage(context.Background(), ecr, img, "calling Map()")
		if !errors.Is(err, boom) {
			t.Fatalf("expected the ECR error to be wrapped, got %v", err)
		}
		var se *BurstSetupError
		if errors.As(err, &se) {
			t.Error("an ECR error must not be reported as a missing image")
		}
	})
}

// TestSetupAndVerifyAgreeOnTag checks that the tag Setup pushes, through
// buildAndPushWorkerImage, is the tag Map, MapTolerant and Submit look up.
func TestSetupAndVerifyAgreeOnTag(t *testing.T) {
	bin := writeBinary(t, "worker", "linux worker binary")
	for _, arch := range []string{"", "amd64", "arm64"} {
		t.Run("arch="+arch, func(t *testing.T) {
			img, err := resolveWorkerImage(bin, arch)
			if err != nil {
				t.Fatal(err)
			}
			// The image is already pushed, so Setup stops after the lookup.
			reg := &fakeRegistry{tags: map[string]bool{img.tag: true}}
			uri, err := buildAndPushWorkerImage(context.Background(), reg, img, &strings.Builder{})
			if err != nil {
				t.Fatalf("buildAndPushWorkerImage: %v", err)
			}
			if err := verifyWorkerImage(context.Background(), reg, img, "calling Map()"); err != nil {
				t.Fatalf("verifyWorkerImage: %v", err)
			}
			if len(reg.asked) != 2 || reg.asked[0] != reg.asked[1] {
				t.Fatalf("Setup and the lookup asked ECR for %v, want the same tag twice", reg.asked)
			}
			if !strings.HasSuffix(uri, ":"+img.tag) || uri != img.uri(reg.BaseURI()) {
				t.Errorf("Setup image URI = %q, want tag %q", uri, img.tag)
			}
			if len(reg.created) != 0 {
				t.Errorf("Setup created repositories %v for an image that exists", reg.created)
			}
		})
	}
}
