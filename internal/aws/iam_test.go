package aws

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

type mockIAM struct {
	getRoleFn                  func(context.Context, *iam.GetRoleInput, ...func(*iam.Options)) (*iam.GetRoleOutput, error)
	createRoleFn               func(context.Context, *iam.CreateRoleInput, ...func(*iam.Options)) (*iam.CreateRoleOutput, error)
	attachRolePolicyFn         func(context.Context, *iam.AttachRolePolicyInput, ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error)
	putRolePolicyFn            func(context.Context, *iam.PutRolePolicyInput, ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error)
	deleteRoleFn               func(context.Context, *iam.DeleteRoleInput, ...func(*iam.Options)) (*iam.DeleteRoleOutput, error)
	detachRolePolicyFn         func(context.Context, *iam.DetachRolePolicyInput, ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error)
	deleteRolePolicyFn         func(context.Context, *iam.DeleteRolePolicyInput, ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error)
	listAttachedRolePoliciesFn func(context.Context, *iam.ListAttachedRolePoliciesInput, ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error)
	listRolePoliciesFn         func(context.Context, *iam.ListRolePoliciesInput, ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error)
}

func (m *mockIAM) GetRole(ctx context.Context, in *iam.GetRoleInput, opts ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	return m.getRoleFn(ctx, in, opts...)
}
func (m *mockIAM) CreateRole(ctx context.Context, in *iam.CreateRoleInput, opts ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	return m.createRoleFn(ctx, in, opts...)
}
func (m *mockIAM) AttachRolePolicy(ctx context.Context, in *iam.AttachRolePolicyInput, opts ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
	if m.attachRolePolicyFn != nil {
		return m.attachRolePolicyFn(ctx, in, opts...)
	}
	return &iam.AttachRolePolicyOutput{}, nil
}
func (m *mockIAM) PutRolePolicy(ctx context.Context, in *iam.PutRolePolicyInput, opts ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	if m.putRolePolicyFn != nil {
		return m.putRolePolicyFn(ctx, in, opts...)
	}
	return &iam.PutRolePolicyOutput{}, nil
}
func (m *mockIAM) DeleteRole(ctx context.Context, in *iam.DeleteRoleInput, opts ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
	if m.deleteRoleFn != nil {
		return m.deleteRoleFn(ctx, in, opts...)
	}
	return &iam.DeleteRoleOutput{}, nil
}
func (m *mockIAM) DetachRolePolicy(ctx context.Context, in *iam.DetachRolePolicyInput, opts ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
	if m.detachRolePolicyFn != nil {
		return m.detachRolePolicyFn(ctx, in, opts...)
	}
	return &iam.DetachRolePolicyOutput{}, nil
}
func (m *mockIAM) DeleteRolePolicy(ctx context.Context, in *iam.DeleteRolePolicyInput, opts ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
	if m.deleteRolePolicyFn != nil {
		return m.deleteRolePolicyFn(ctx, in, opts...)
	}
	return &iam.DeleteRolePolicyOutput{}, nil
}
func (m *mockIAM) ListAttachedRolePolicies(ctx context.Context, in *iam.ListAttachedRolePoliciesInput, opts ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	if m.listAttachedRolePoliciesFn != nil {
		return m.listAttachedRolePoliciesFn(ctx, in, opts...)
	}
	return &iam.ListAttachedRolePoliciesOutput{}, nil
}
func (m *mockIAM) ListRolePolicies(ctx context.Context, in *iam.ListRolePoliciesInput, opts ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	if m.listRolePoliciesFn != nil {
		return m.listRolePoliciesFn(ctx, in, opts...)
	}
	return &iam.ListRolePoliciesOutput{}, nil
}

func TestCreateExecutionRole_alreadyExists(t *testing.T) {
	const arn = "arn:aws:iam::123:role/burst-execution-role"
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return &iam.GetRoleOutput{
				Role: &types.Role{Arn: aws.String(arn)},
			}, nil
		},
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			t.Fatal("CreateRole should not be called if role exists")
			return nil, nil
		},
	}, accountID: "123", region: "us-east-1"}

	got, err := c.CreateExecutionRole(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != arn {
		t.Errorf("got ARN %q, want %q", got, arn)
	}
}

func TestCreateExecutionRole_new(t *testing.T) {
	const arn = "arn:aws:iam::123:role/burst-execution-role"
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return nil, &types.NoSuchEntityException{}
		},
		createRoleFn: func(_ context.Context, in *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			return &iam.CreateRoleOutput{
				Role: &types.Role{Arn: aws.String(arn)},
			}, nil
		},
	}, accountID: "123", region: "us-east-1"}

	got, err := c.CreateExecutionRole(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != arn {
		t.Errorf("got ARN %q, want %q", got, arn)
	}
}

func TestCreateExecutionRole_createFails(t *testing.T) {
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return nil, &types.NoSuchEntityException{}
		},
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			return nil, errors.New("AccessDenied")
		},
	}, accountID: "123", region: "us-east-1"}

	_, err := c.CreateExecutionRole(context.Background())
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Errorf("expected BurstSetupError, got %T: %v", err, err)
	}
}

func TestCreateTaskRole_alreadyExists(t *testing.T) {
	const arn = "arn:aws:iam::123:role/burst-task-role"
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return &iam.GetRoleOutput{Role: &types.Role{Arn: aws.String(arn)}}, nil
		},
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			t.Fatal("CreateRole should not be called")
			return nil, nil
		},
	}, accountID: "123", region: "us-east-1"}

	got, err := c.CreateTaskRole(context.Background(), "burst-us-east-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != arn {
		t.Errorf("got %q, want %q", got, arn)
	}
}

// recordPolicies returns a PutRolePolicy fake that records each call by
// "role/policy" name.
func recordPolicies(got map[string]string) func(context.Context, *iam.PutRolePolicyInput, ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	return func(_ context.Context, in *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
		got[aws.ToString(in.RoleName)+"/"+aws.ToString(in.PolicyName)] = aws.ToString(in.PolicyDocument)
		return &iam.PutRolePolicyOutput{}, nil
	}
}

// existingRole fakes GetRole for a role that already exists.
func existingRole(arn string) func(context.Context, *iam.GetRoleInput, ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	return func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
		return &iam.GetRoleOutput{Role: &types.Role{Arn: aws.String(arn)}}, nil
	}
}

// Re-running setup with a different bucket must re-scope the task role's S3
// policy, even though the role already exists.
func TestCreateTaskRole_alreadyExistsPutsS3Policy(t *testing.T) {
	policies := map[string]string{}
	c := &IAMClient{client: &mockIAM{
		getRoleFn: existingRole("arn:aws:iam::123:role/burst-task-role"),
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			t.Fatal("CreateRole should not be called")
			return nil, nil
		},
		putRolePolicyFn: recordPolicies(policies),
	}, accountID: "123", region: "us-east-1"}

	if _, err := c.CreateTaskRole(context.Background(), "burst-123-us-east-1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	doc, ok := policies["burst-task-role/burst-s3-access"]
	if !ok {
		t.Fatalf("burst-s3-access not put on the existing role; got %v", policies)
	}
	for _, want := range []string{`arn:aws:s3:::burst-123-us-east-1"`, `arn:aws:s3:::burst-123-us-east-1/*"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("policy %s does not contain %s", doc, want)
		}
	}
}

func TestCreateTaskRole_newPutsS3Policy(t *testing.T) {
	policies := map[string]string{}
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return nil, &types.NoSuchEntityException{}
		},
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			return &iam.CreateRoleOutput{Role: &types.Role{Arn: aws.String("arn:aws:iam::123:role/burst-task-role")}}, nil
		},
		putRolePolicyFn: recordPolicies(policies),
	}, accountID: "123", region: "us-east-1"}

	if _, err := c.CreateTaskRole(context.Background(), "my-bucket"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if doc := policies["burst-task-role/burst-s3-access"]; !strings.Contains(doc, "arn:aws:s3:::my-bucket") {
		t.Errorf("burst-s3-access policy = %q, want it scoped to my-bucket", doc)
	}
}

func TestCreateTaskRole_putPolicyFails(t *testing.T) {
	c := &IAMClient{client: &mockIAM{
		getRoleFn: existingRole("arn:aws:iam::123:role/burst-task-role"),
		putRolePolicyFn: func(_ context.Context, _ *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
			return nil, errors.New("AccessDenied")
		},
	}, accountID: "123", region: "us-east-1"}

	_, err := c.CreateTaskRole(context.Background(), "my-bucket")
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Errorf("expected BurstSetupError, got %T: %v", err, err)
	}
}

func TestCreateExecutionRole_alreadyExistsPutsECRPolicy(t *testing.T) {
	policies := map[string]string{}
	c := &IAMClient{client: &mockIAM{
		getRoleFn: existingRole("arn:aws:iam::123:role/burst-execution-role"),
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			t.Fatal("CreateRole should not be called")
			return nil, nil
		},
		attachRolePolicyFn: func(_ context.Context, _ *iam.AttachRolePolicyInput, _ ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
			t.Fatal("AttachRolePolicy should only be called when the role is created")
			return nil, nil
		},
		putRolePolicyFn: recordPolicies(policies),
	}, accountID: "123", region: "us-west-2"}

	if _, err := c.CreateExecutionRole(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	doc, ok := policies["burst-execution-role/burst-ecr-pull"]
	if !ok {
		t.Fatalf("burst-ecr-pull not put on the existing role; got %v", policies)
	}
	if want := "arn:aws:ecr:us-west-2:123:repository/burst-workers-*"; !strings.Contains(doc, want) {
		t.Errorf("policy %s does not contain %s", doc, want)
	}
}

func TestCreateExecutionRole_newAttachesAndPuts(t *testing.T) {
	policies := map[string]string{}
	var attached string
	c := &IAMClient{client: &mockIAM{
		getRoleFn: func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return nil, &types.NoSuchEntityException{}
		},
		createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
			return &iam.CreateRoleOutput{Role: &types.Role{Arn: aws.String("arn:aws:iam::123:role/burst-execution-role")}}, nil
		},
		attachRolePolicyFn: func(_ context.Context, in *iam.AttachRolePolicyInput, _ ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
			attached = aws.ToString(in.PolicyArn)
			return &iam.AttachRolePolicyOutput{}, nil
		},
		putRolePolicyFn: recordPolicies(policies),
	}, accountID: "123", region: "us-east-1"}

	if _, err := c.CreateExecutionRole(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasSuffix(attached, "/AmazonECSTaskExecutionRolePolicy") {
		t.Errorf("attached policy = %q, want AmazonECSTaskExecutionRolePolicy", attached)
	}
	if _, ok := policies["burst-execution-role/burst-ecr-pull"]; !ok {
		t.Errorf("burst-ecr-pull not put on the new role; got %v", policies)
	}
}

// policyStatement is one statement of an IAM policy document.
type policyStatement struct {
	Effect   string
	Action   any
	Resource any
}

func parsePolicy(t *testing.T, doc string) []policyStatement {
	t.Helper()
	var p struct {
		Version   string
		Statement []policyStatement
	}
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatalf("policy is not valid JSON: %v\n%s", err, doc)
	}
	if p.Version != "2012-10-17" {
		t.Errorf("policy Version = %q, want 2012-10-17", p.Version)
	}
	return p.Statement
}

// The awslogs driver's awslogs-create-group needs logs:CreateLogGroup, which
// AmazonECSTaskExecutionRolePolicy lacks (#43). burst-logs grants exactly that,
// on the worker log group in this account, in any region; it is put on new
// and existing roles alike.
func TestCreateExecutionRole_putsLogsPolicy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		getRole func(context.Context, *iam.GetRoleInput, ...func(*iam.Options)) (*iam.GetRoleOutput, error)
	}{
		{"existing role", existingRole("arn:aws:iam::123456789012:role/burst-execution-role")},
		{"new role", func(_ context.Context, _ *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
			return nil, &types.NoSuchEntityException{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policies := map[string]string{}
			c := &IAMClient{client: &mockIAM{
				getRoleFn: tc.getRole,
				createRoleFn: func(_ context.Context, _ *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
					return &iam.CreateRoleOutput{Role: &types.Role{Arn: aws.String("arn:aws:iam::123456789012:role/burst-execution-role")}}, nil
				},
				putRolePolicyFn: recordPolicies(policies),
			}, accountID: "123456789012", region: "eu-west-1"}

			if _, err := c.CreateExecutionRole(context.Background()); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			doc, ok := policies["burst-execution-role/burst-logs"]
			if !ok {
				t.Fatalf("burst-logs not put on the execution role; got %v", policies)
			}
			stmts := parsePolicy(t, doc)
			if len(stmts) != 1 {
				t.Fatalf("burst-logs has %d statements, want 1: %s", len(stmts), doc)
			}
			s := stmts[0]
			if s.Effect != "Allow" {
				t.Errorf("Effect = %q, want Allow", s.Effect)
			}
			if s.Action != "logs:CreateLogGroup" {
				t.Errorf("Action = %v, want logs:CreateLogGroup only", s.Action)
			}
			if want := "arn:aws:logs:*:123456789012:log-group:/burst/workers*"; s.Resource != want {
				t.Errorf("Resource = %v, want %s", s.Resource, want)
			}
			if _, ok := policies["burst-execution-role/burst-ecr-pull"]; !ok {
				t.Errorf("burst-ecr-pull no longer put; got %v", policies)
			}
		})
	}
}

func TestCreateExecutionRole_putLogsPolicyFails(t *testing.T) {
	c := &IAMClient{client: &mockIAM{
		getRoleFn: existingRole("arn:aws:iam::123:role/burst-execution-role"),
		putRolePolicyFn: func(_ context.Context, in *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
			if aws.ToString(in.PolicyName) == "burst-logs" {
				return nil, errors.New("AccessDenied")
			}
			return &iam.PutRolePolicyOutput{}, nil
		},
	}, accountID: "123", region: "us-east-1"}

	_, err := c.CreateExecutionRole(context.Background())
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
	}
	if !strings.Contains(setupErr.Step, "CloudWatch Logs") {
		t.Errorf("Step = %q, want it to name the CloudWatch Logs policy", setupErr.Step)
	}
}

// Teardown deletes the execution role with DeleteRole, which must remove every
// inline policy setup puts (including burst-logs) and detach the managed
// policy before deleting the role: IAM refuses to delete a role that still
// has policies.
func TestDeleteRole_removesPoliciesFirst(t *testing.T) {
	var calls []string
	c := &IAMClient{client: &mockIAM{
		getRoleFn: existingRole("arn:aws:iam::123:role/burst-execution-role"),
		listAttachedRolePoliciesFn: func(_ context.Context, _ *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
			return &iam.ListAttachedRolePoliciesOutput{AttachedPolicies: []types.AttachedPolicy{
				{PolicyArn: aws.String("arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy")},
			}}, nil
		},
		listRolePoliciesFn: func(_ context.Context, _ *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
			return &iam.ListRolePoliciesOutput{PolicyNames: []string{"burst-ecr-pull", "burst-logs"}}, nil
		},
		detachRolePolicyFn: func(_ context.Context, in *iam.DetachRolePolicyInput, _ ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
			calls = append(calls, "detach "+aws.ToString(in.PolicyArn))
			return &iam.DetachRolePolicyOutput{}, nil
		},
		deleteRolePolicyFn: func(_ context.Context, in *iam.DeleteRolePolicyInput, _ ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
			calls = append(calls, "delete-policy "+aws.ToString(in.PolicyName))
			return &iam.DeleteRolePolicyOutput{}, nil
		},
		deleteRoleFn: func(_ context.Context, in *iam.DeleteRoleInput, _ ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
			calls = append(calls, "delete-role "+aws.ToString(in.RoleName))
			return &iam.DeleteRoleOutput{}, nil
		},
	}, accountID: "123", region: "us-east-1"}

	if err := c.DeleteRole(context.Background(), "burst-execution-role"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		"detach arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy",
		"delete-policy burst-ecr-pull",
		"delete-policy burst-logs",
		"delete-role burst-execution-role",
	}
	if got := strings.Join(calls, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}
