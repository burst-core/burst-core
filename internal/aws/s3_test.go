package aws

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// mockS3 is a hand-written mock implementing s3API.
type mockS3 struct {
	headBucketFn           func(context.Context, *s3.HeadBucketInput, ...func(*s3.Options)) (*s3.HeadBucketOutput, error)
	createBucketFn         func(context.Context, *s3.CreateBucketInput, ...func(*s3.Options)) (*s3.CreateBucketOutput, error)
	putBucketEncryptionFn  func(context.Context, *s3.PutBucketEncryptionInput, ...func(*s3.Options)) (*s3.PutBucketEncryptionOutput, error)
	putPublicAccessBlockFn func(context.Context, *s3.PutPublicAccessBlockInput, ...func(*s3.Options)) (*s3.PutPublicAccessBlockOutput, error)
	putBucketLifecycleFn   func(context.Context, *s3.PutBucketLifecycleConfigurationInput, ...func(*s3.Options)) (*s3.PutBucketLifecycleConfigurationOutput, error)
	getObjectFn            func(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	putObjectFn            func(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	deleteObjectFn         func(context.Context, *s3.DeleteObjectInput, ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
	deleteObjectsFn        func(context.Context, *s3.DeleteObjectsInput, ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error)
	listObjectsV2Fn        func(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	deleteBucketFn         func(context.Context, *s3.DeleteBucketInput, ...func(*s3.Options)) (*s3.DeleteBucketOutput, error)
}

func (m *mockS3) HeadBucket(ctx context.Context, in *s3.HeadBucketInput, opts ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
	return m.headBucketFn(ctx, in, opts...)
}
func (m *mockS3) CreateBucket(ctx context.Context, in *s3.CreateBucketInput, opts ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
	return m.createBucketFn(ctx, in, opts...)
}
func (m *mockS3) PutBucketEncryption(ctx context.Context, in *s3.PutBucketEncryptionInput, opts ...func(*s3.Options)) (*s3.PutBucketEncryptionOutput, error) {
	if m.putBucketEncryptionFn != nil {
		return m.putBucketEncryptionFn(ctx, in, opts...)
	}
	return &s3.PutBucketEncryptionOutput{}, nil
}
func (m *mockS3) PutPublicAccessBlock(ctx context.Context, in *s3.PutPublicAccessBlockInput, opts ...func(*s3.Options)) (*s3.PutPublicAccessBlockOutput, error) {
	if m.putPublicAccessBlockFn != nil {
		return m.putPublicAccessBlockFn(ctx, in, opts...)
	}
	return &s3.PutPublicAccessBlockOutput{}, nil
}
func (m *mockS3) PutBucketLifecycleConfiguration(ctx context.Context, in *s3.PutBucketLifecycleConfigurationInput, opts ...func(*s3.Options)) (*s3.PutBucketLifecycleConfigurationOutput, error) {
	if m.putBucketLifecycleFn != nil {
		return m.putBucketLifecycleFn(ctx, in, opts...)
	}
	return &s3.PutBucketLifecycleConfigurationOutput{}, nil
}
func (m *mockS3) GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return m.getObjectFn(ctx, in, opts...)
}
func (m *mockS3) PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	return m.putObjectFn(ctx, in, opts...)
}
func (m *mockS3) DeleteObject(ctx context.Context, in *s3.DeleteObjectInput, opts ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	return m.deleteObjectFn(ctx, in, opts...)
}
func (m *mockS3) DeleteObjects(ctx context.Context, in *s3.DeleteObjectsInput, opts ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	if m.deleteObjectsFn != nil {
		return m.deleteObjectsFn(ctx, in, opts...)
	}
	return &s3.DeleteObjectsOutput{}, nil
}
func (m *mockS3) ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	return m.listObjectsV2Fn(ctx, in, opts...)
}
func (m *mockS3) DeleteBucket(ctx context.Context, in *s3.DeleteBucketInput, opts ...func(*s3.Options)) (*s3.DeleteBucketOutput, error) {
	if m.deleteBucketFn != nil {
		return m.deleteBucketFn(ctx, in, opts...)
	}
	return &s3.DeleteBucketOutput{}, nil
}

func TestBucketExists_true(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return &s3.HeadBucketOutput{}, nil
		},
	}, region: "us-east-1"}

	exists, err := c.BucketExists(context.Background(), "my-bucket")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !exists {
		t.Error("expected bucket to exist")
	}
}

func TestBucketExists_false(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
	}, region: "us-east-1"}

	exists, err := c.BucketExists(context.Background(), "missing-bucket")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if exists {
		t.Error("expected bucket to not exist")
	}
}

func TestBucketExists_foreignOwner(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, errForbidden
		},
	}, region: "us-east-1"}

	_, err := c.BucketExists(context.Background(), "someone-elses-bucket")
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Errorf("expected BurstSetupError, got %T: %v", err, err)
	}
}

func TestCreateBucket_alreadyExists(t *testing.T) {
	calls := 0
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			calls++
			return &s3.HeadBucketOutput{}, nil // exists
		},
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			t.Fatal("CreateBucket should not be called if bucket exists")
			return nil, nil
		},
	}, region: "us-east-1"}

	created, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created {
		t.Error("created = true for a bucket that already existed")
	}
	if calls != 1 {
		t.Errorf("expected 1 HeadBucket call, got %d", calls)
	}
}

func TestCreateBucket_usEast1NoConstraint(t *testing.T) {
	var got *s3.CreateBucketInput
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
		createBucketFn: func(_ context.Context, in *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			got = in
			return &s3.CreateBucketOutput{}, nil
		},
	}, region: "us-east-1"}

	if _, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.CreateBucketConfiguration != nil {
		t.Error("us-east-1 must not send CreateBucketConfiguration (LocationConstraint)")
	}
}

func TestCreateBucket_nonUsEast1HasConstraint(t *testing.T) {
	var got *s3.CreateBucketInput
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
		createBucketFn: func(_ context.Context, in *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			got = in
			return &s3.CreateBucketOutput{}, nil
		},
	}, region: "us-west-2"}

	if _, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.CreateBucketConfiguration == nil {
		t.Error("non-us-east-1 must send CreateBucketConfiguration with LocationConstraint")
	}
}

func TestPutObject(t *testing.T) {
	var gotKey string
	var gotBody string
	c := &S3Client{client: &mockS3{
		putObjectFn: func(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
			gotKey = aws.ToString(in.Key)
			b, _ := io.ReadAll(in.Body)
			gotBody = string(b)
			return &s3.PutObjectOutput{}, nil
		},
	}, region: "us-east-1"}

	if err := c.PutObject(context.Background(), "bucket", "key/file.json", []byte(`{"hello":"world"}`)); err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if gotKey != "key/file.json" {
		t.Errorf("key: got %q want %q", gotKey, "key/file.json")
	}
	if !strings.Contains(gotBody, "hello") {
		t.Errorf("body: got %q, want to contain \"hello\"", gotBody)
	}
}

const testAccountID = "123456789012"

// statusErr mimics the SDK's HTTP response errors (awshttp.ResponseError),
// which expose the status code through HTTPStatusCode.
type statusErr struct {
	code int
	msg  string
}

func (e *statusErr) Error() string       { return e.msg }
func (e *statusErr) HTTPStatusCode() int { return e.code }

// errForbidden is what HeadBucket returns for a bucket this account does not
// own: an HTTP 403 with no body.
var errForbidden error = &statusErr{
	code: http.StatusForbidden,
	msg:  "operation error S3: HeadBucket, https response error StatusCode: 403, api error Forbidden: Forbidden",
}

// headBucketOwnedBy fakes HeadBucket for a bucket that owner owns: S3 answers
// 403 when ExpectedBucketOwner names any other account.
func headBucketOwnedBy(t *testing.T, owner string) func(context.Context, *s3.HeadBucketInput, ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
	t.Helper()
	return func(_ context.Context, in *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
		if in.ExpectedBucketOwner == nil {
			t.Error("HeadBucket sent without ExpectedBucketOwner")
			return &s3.HeadBucketOutput{}, nil
		}
		if aws.ToString(in.ExpectedBucketOwner) != owner {
			return nil, errForbidden
		}
		return &s3.HeadBucketOutput{}, nil
	}
}

func TestBucketExistsOwnedBy_owned(t *testing.T) {
	c := &S3Client{client: &mockS3{headBucketFn: headBucketOwnedBy(t, testAccountID)}, region: "us-east-1"}

	exists, err := c.BucketExistsOwnedBy(context.Background(), "my-bucket", testAccountID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !exists {
		t.Error("expected bucket to exist")
	}
}

func TestBucketExistsOwnedBy_notOwned(t *testing.T) {
	c := &S3Client{client: &mockS3{headBucketFn: headBucketOwnedBy(t, "999999999999")}, region: "us-east-1"}

	exists, err := c.BucketExistsOwnedBy(context.Background(), "squatted-bucket", testAccountID)
	if exists {
		t.Error("exists = true for a bucket owned by another account")
	}
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
	}
	if !strings.Contains(setupErr.Cause, testAccountID) || !strings.Contains(setupErr.Cause, "squatted-bucket") {
		t.Errorf("Cause should name the bucket and the expected owner: %q", setupErr.Cause)
	}
	if !strings.Contains(setupErr.Remediation, "--bucket") {
		t.Errorf("Remediation should suggest --bucket: %q", setupErr.Remediation)
	}
}

func TestBucketExistsOwnedBy_notExists(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
	}, region: "us-east-1"}

	exists, err := c.BucketExistsOwnedBy(context.Background(), "missing-bucket", testAccountID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if exists {
		t.Error("expected bucket to not exist")
	}
}

// A non-403 failure is passed through, even if its text happens to contain
// "403" (request IDs, and bucket names that include an account ID, can).
func TestBucketExistsOwnedBy_otherErrorIsNotOwnership(t *testing.T) {
	serverErr := &statusErr{code: http.StatusInternalServerError, msg: "StatusCode: 500, RequestID: 4403ABC, api error InternalError"}
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, serverErr
		},
	}, region: "us-east-1"}

	_, err := c.BucketExistsOwnedBy(context.Background(), "burst-140312345678-us-east-1", testAccountID)
	if !errors.Is(err, serverErr) {
		t.Errorf("got %v, want the HeadBucket error passed through", err)
	}
}

func TestBucketExistsOwnedBy_emptyAccount(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			t.Fatal("HeadBucket should not be called without an account ID")
			return nil, nil
		},
	}, region: "us-east-1"}

	if _, err := c.BucketExistsOwnedBy(context.Background(), "my-bucket", ""); err == nil {
		t.Error("expected an error for an empty account ID")
	}
}

func TestCreateBucket_existingOwnedByAnotherAccount(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: headBucketOwnedBy(t, "999999999999"),
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			t.Fatal("CreateBucket should not be called for a bucket another account owns")
			return nil, nil
		},
	}, region: "us-east-1"}

	_, err := c.CreateBucket(context.Background(), "squatted-bucket", testAccountID)
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
	}
}

func TestCreateBucket_existingOwnedChecksOwner(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: headBucketOwnedBy(t, testAccountID),
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			t.Fatal("CreateBucket should not be called for an existing bucket")
			return nil, nil
		},
	}, region: "us-east-1"}

	created, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created {
		t.Error("created = true for an existing bucket")
	}
}

func TestCreateBucket_nameTakenByAnotherAccount(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			return nil, &types.BucketAlreadyExists{}
		},
		putBucketEncryptionFn: func(_ context.Context, _ *s3.PutBucketEncryptionInput, _ ...func(*s3.Options)) (*s3.PutBucketEncryptionOutput, error) {
			t.Fatal("must not configure a bucket another account owns")
			return nil, nil
		},
	}, region: "us-east-1"}

	_, err := c.CreateBucket(context.Background(), "burst-us-east-1", testAccountID)
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
	}
	if !strings.Contains(setupErr.Remediation, "--bucket <unique-name>") {
		t.Errorf("Remediation should suggest --bucket <unique-name>: %q", setupErr.Remediation)
	}
}

func TestCreateBucket_alreadyOwnedByYouRace(t *testing.T) {
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			return nil, &types.BucketAlreadyOwnedByYou{}
		},
	}, region: "us-east-1"}

	created, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID)
	if err != nil {
		t.Fatalf("BucketAlreadyOwnedByYou should be success, got %v", err)
	}
	if created {
		t.Error("created = true when another process created the bucket")
	}
}

func TestCreateBucket_newIsConfigured(t *testing.T) {
	var encrypted, blocked, lifecycle bool
	c := &S3Client{client: &mockS3{
		headBucketFn: func(_ context.Context, _ *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
			return nil, &types.NotFound{}
		},
		createBucketFn: func(_ context.Context, _ *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
			return &s3.CreateBucketOutput{}, nil
		},
		putBucketEncryptionFn: func(_ context.Context, _ *s3.PutBucketEncryptionInput, _ ...func(*s3.Options)) (*s3.PutBucketEncryptionOutput, error) {
			encrypted = true
			return &s3.PutBucketEncryptionOutput{}, nil
		},
		putPublicAccessBlockFn: func(_ context.Context, _ *s3.PutPublicAccessBlockInput, _ ...func(*s3.Options)) (*s3.PutPublicAccessBlockOutput, error) {
			blocked = true
			return &s3.PutPublicAccessBlockOutput{}, nil
		},
		putBucketLifecycleFn: func(_ context.Context, _ *s3.PutBucketLifecycleConfigurationInput, _ ...func(*s3.Options)) (*s3.PutBucketLifecycleConfigurationOutput, error) {
			lifecycle = true
			return &s3.PutBucketLifecycleConfigurationOutput{}, nil
		},
	}, region: "us-east-1"}

	created, err := c.CreateBucket(context.Background(), "my-bucket", testAccountID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !created {
		t.Error("created = false for a new bucket")
	}
	if !encrypted || !blocked || !lifecycle {
		t.Errorf("new bucket not fully configured: encryption=%v publicAccessBlock=%v lifecycle=%v", encrypted, blocked, lifecycle)
	}
}

// TestBucketExistsOwnedBy_sdk runs the ownership check through the real SDK
// client against a local HTTP server standing in for S3. It checks that the
// x-amz-expected-bucket-owner header is sent and that the SDK's own 403 and
// 404 errors are classified correctly. No AWS calls are made.
func TestBucketExistsOwnedBy_sdk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		owner := r.Header.Get("X-Amz-Expected-Bucket-Owner")
		switch r.URL.Path {
		case "/mine":
			if owner != testAccountID {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/theirs":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewS3Client(aws.Config{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(srv.URL),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	})
	ctx := context.Background()

	exists, err := c.BucketExistsOwnedBy(ctx, "mine", testAccountID)
	if err != nil || !exists {
		t.Errorf("owned bucket: exists=%v err=%v, want true, nil", exists, err)
	}

	exists, err = c.BucketExistsOwnedBy(ctx, "missing", testAccountID)
	if err != nil || exists {
		t.Errorf("missing bucket: exists=%v err=%v, want false, nil", exists, err)
	}

	_, err = c.BucketExistsOwnedBy(ctx, "theirs", testAccountID)
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Errorf("foreign bucket: got %T: %v, want BurstSetupError", err, err)
	}
}
