package apiserver

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	roleTestNamespace = "shop"
	// The caller may only read this project.
	roleTestReadOnly = "checkout"
	// The caller may write this one.
	roleTestWritable = "own"
	// The caller has no role in this one.
	roleTestHidden = "payments"
)

type roleTestCase struct {
	srv *PaprikaServer
	ctx context.Context
	cl  client.Client
}

// newRoleTestCase serves objs to alice. The install rules let her write
// everything in the namespace, so only her project roles hold her back.
func newRoleTestCase(t *testing.T, get func(client.Object) error, objs ...client.Object) roleTestCase {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, corev1alpha1.AddToScheme, pipelinesv1alpha1.AddToScheme,
		policyv1alpha1.AddToScheme, rolloutsv1alpha1.AddToScheme,
	} {
		require.NoError(t, add(scheme))
	}
	project := func(name string, actions ...string) client.Object {
		p := &corev1alpha1.AppProject{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: roleTestNamespace}}
		if len(actions) > 0 {
			p.Spec.Roles = []corev1alpha1.AppProjectRole{{Name: "alice", Subjects: []string{"alice"}, Actions: actions}}
		}
		return p
	}
	builder := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(project(roleTestReadOnly, "read"), project(roleTestWritable, "write"), project(roleTestHidden)).
		WithObjects(objs...).
		WithStatusSubresource(&pipelinesv1alpha1.Pipeline{}, &pipelinesv1alpha1.Application{}, &pipelinesv1alpha1.Release{}, &rolloutsv1alpha1.Rollout{})
	if get != nil {
		builder = builder.WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := get(obj); err != nil {
					return err
				}
				return c.Get(ctx, key, obj, opts...)
			},
		})
	}
	cl := builder.Build()
	authorizer, err := auth.BuildAuthorizer(auth.Config{Enabled: true, RBACRules: []auth.RBACRule{{
		Subjects: []string{"alice"}, Actions: []string{"write"}, Resources: []string{"*"}, Namespaces: []string{roleTestNamespace},
	}}}, cl)
	require.NoError(t, err)
	return roleTestCase{
		srv: NewPaprikaServer(cl, nil, WithAuthorizer(authorizer), WithK8sClient(k8sfake.NewClientset()), WithControlPlaneNamespace(roleTestNamespace)),
		ctx: auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"}),
		cl:  cl,
	}
}

func roleTestMeta(name, project, app string) metav1.ObjectMeta {
	labels := map[string]string{projectLabelKey: project}
	if app != "" {
		labels[engine.ApplicationNameLabelKey] = app
	}
	return metav1.ObjectMeta{Name: name, Namespace: roleTestNamespace, Labels: labels}
}

func roleTestPipeline(project string) *pipelinesv1alpha1.Pipeline {
	return &pipelinesv1alpha1.Pipeline{
		ObjectMeta: roleTestMeta("build", project, ""),
		Spec:       pipelinesv1alpha1.PipelineSpec{Steps: []pipelinesv1alpha1.PipelineStep{{Name: "test", Image: "alpine:3.20"}}},
		Status: pipelinesv1alpha1.PipelineStatus{
			Phase:        pipelinesv1alpha1.PipelineRunning,
			StepStatuses: []pipelinesv1alpha1.StepStatus{{Name: "test", Phase: pipelinesv1alpha1.StepPending}},
		},
	}
}

func roleTestApplication(name, project string) *pipelinesv1alpha1.Application {
	return &pipelinesv1alpha1.Application{
		ObjectMeta: roleTestMeta(name, project, name),
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: project},
	}
}

const roleTestPipelineYAML = `
metadata:
  name: build
  namespace: shop
spec:
  steps:
    - name: test
      image: alpine:3.21
`

// Each call changes an object in the project it is given.
var roleTestWrites = map[string]struct {
	object func(project string) client.Object
	call   func(roleTestCase) error
}{
	"retry step": {
		object: func(p string) client.Object {
			pipeline := roleTestPipeline(p)
			pipeline.Status.Phase = pipelinesv1alpha1.PipelineFailed
			pipeline.Status.StepStatuses[0].Phase = pipelinesv1alpha1.StepFailed
			return pipeline
		},
		call: func(c roleTestCase) error {
			_, err := c.srv.RetryStep(c.ctx, connect.NewRequest(&paprikav1.RetryStepRequest{PipelineNamespace: roleTestNamespace, PipelineName: "build", StepName: "test"}))
			return err
		},
	},
	"skip step": {
		object: func(p string) client.Object { return roleTestPipeline(p) },
		call: func(c roleTestCase) error {
			_, err := c.srv.SkipStep(c.ctx, connect.NewRequest(&paprikav1.SkipStepRequest{PipelineNamespace: roleTestNamespace, PipelineName: "build", StepName: "test"}))
			return err
		},
	},
	"cancel pipeline": {
		object: func(p string) client.Object { return roleTestPipeline(p) },
		call: func(c roleTestCase) error {
			_, err := c.srv.CancelPipeline(c.ctx, connect.NewRequest(&paprikav1.CancelPipelineRequest{Namespace: roleTestNamespace, Name: "build"}))
			return err
		},
	},
	"replace a pipeline through a project of one's own": {
		object: func(p string) client.Object { return roleTestPipeline(p) },
		call: func(c roleTestCase) error {
			_, err := c.srv.ApplyPipelineYAML(c.ctx, connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{Namespace: roleTestNamespace, Project: roleTestWritable, Yaml: roleTestPipelineYAML, Confirm: true}))
			return err
		},
	},
	"replace an application through a project of one's own": {
		object: func(p string) client.Object { return roleTestApplication("web", p) },
		call: func(c roleTestCase) error {
			_, err := c.srv.ApplyBundle(c.ctx, connect.NewRequest(&paprikav1.ApplyBundleRequest{Namespace: roleTestNamespace, Name: "web", Project: roleTestWritable, Manifests: sampleManifests()}))
			return err
		},
	},
	"roll back a release whose application is gone": {
		object: func(p string) client.Object {
			return &pipelinesv1alpha1.Release{ObjectMeta: roleTestMeta("web-1", p, "gone")}
		},
		call: func(c roleTestCase) error { return c.rollback() },
	},
	"roll back a release that names no application": {
		object: func(p string) client.Object {
			return &pipelinesv1alpha1.Release{ObjectMeta: roleTestMeta("web-1", p, "")}
		},
		call: func(c roleTestCase) error { return c.rollback() },
	},
	"abort a rollout that names no application": {
		object: func(p string) client.Object {
			return &rolloutsv1alpha1.Rollout{ObjectMeta: roleTestMeta("web", p, "")}
		},
		call: func(c roleTestCase) error { return c.abort() },
	},
}

// version reads the stored version of an object.
func (c roleTestCase) version(t *testing.T, object client.Object) string {
	t.Helper()
	stored, ok := object.DeepCopyObject().(client.Object)
	require.True(t, ok)
	require.NoError(t, c.cl.Get(c.ctx, client.ObjectKeyFromObject(object), stored))
	return stored.GetResourceVersion()
}

func (c roleTestCase) rollback() error {
	_, err := c.srv.RollbackRelease(c.ctx, connect.NewRequest(&paprikav1.RollbackReleaseRequest{Namespace: roleTestNamespace, Name: "web-1"}))
	return err
}

func (c roleTestCase) abort() error {
	_, err := c.srv.AbortRollout(c.ctx, connect.NewRequest(&paprikav1.AbortRolloutRequest{Namespace: roleTestNamespace, Name: "web"}))
	return err
}

func TestWritesNeedAWriteRoleInTheObjectsProject(t *testing.T) {
	t.Parallel()
	for name, write := range roleTestWrites {
		for _, project := range []string{roleTestReadOnly, roleTestHidden} {
			t.Run(name+" in "+project, func(t *testing.T) {
				t.Parallel()
				object := write.object(project)
				c := newRoleTestCase(t, nil, object)
				before := c.version(t, object)

				require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(write.call(c)))

				after := c.version(t, object)
				require.Equal(t, before, after, "a refused call must change nothing")
			})
		}
		t.Run(name+" in "+roleTestWritable, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, write.call(newRoleTestCase(t, nil, write.object(roleTestWritable))))
		})
	}
}

// An application that can't be read leaves the question open, so the write
// stops there instead of falling back to a weaker check.
func TestWritesStopWhenTheApplicationCannotBeRead(t *testing.T) {
	t.Parallel()
	unavailable := errors.New("etcd is down")
	failApplications := func(obj client.Object) error {
		if _, ok := obj.(*pipelinesv1alpha1.Application); ok {
			return unavailable
		}
		return nil
	}
	c := newRoleTestCase(t, failApplications,
		&pipelinesv1alpha1.Release{ObjectMeta: roleTestMeta("web-1", roleTestWritable, "web")},
		&rolloutsv1alpha1.Rollout{ObjectMeta: roleTestMeta("web", roleTestWritable, "web")},
	)
	require.ErrorIs(t, c.rollback(), unavailable)
	require.ErrorIs(t, c.abort(), unavailable)
}

func TestApplicationSetsAndNotificationsFollowProjectRoles(t *testing.T) {
	t.Parallel()
	c := newRoleTestCase(t, nil,
		&pipelinesv1alpha1.ApplicationSet{ObjectMeta: roleTestMeta("seen", roleTestReadOnly, "")},
		&pipelinesv1alpha1.ApplicationSet{ObjectMeta: roleTestMeta("unseen", roleTestHidden, "")},
		&pipelinesv1alpha1.NotificationConfig{ObjectMeta: roleTestMeta("seen", roleTestReadOnly, "")},
		&pipelinesv1alpha1.NotificationConfig{ObjectMeta: roleTestMeta("unseen", roleTestHidden, "")},
	)
	getSet := func(name string) error {
		_, err := c.srv.GetApplicationSet(c.ctx, connect.NewRequest(&paprikav1.GetApplicationSetRequest{Namespace: roleTestNamespace, Name: name}))
		return err
	}
	require.NoError(t, getSet("seen"))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(getSet("unseen")))

	list, err := c.srv.ListNotificationConfigs(c.ctx, connect.NewRequest(&paprikav1.ListNotificationConfigsRequest{}))
	require.NoError(t, err)
	require.Len(t, list.Msg.NotificationConfigs, 1)
	require.Equal(t, "seen", list.Msg.NotificationConfigs[0].Name)
}

func TestBreakerResetIsCheckedWhereTheBreakerIs(t *testing.T) {
	t.Parallel()
	c := newRoleTestCase(t, nil)
	srv := NewStreamServer(c.srv)
	breakers := srv.ensureStreamEngine().WaveBreakers()
	elsewhere := breakers.ManualTrip("bank", "ledger", "", "bad canary", nil)
	here := breakers.ManualTrip(roleTestNamespace, "web", "", "bad canary", nil)
	reset := func(id string) error {
		_, err := srv.OverrideWaveBreaker(c.ctx, connect.NewRequest(&streamv1.OverrideWaveBreakerRequest{Namespace: roleTestNamespace, BreakerId: id}))
		return err
	}
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(reset(elsewhere.ID)))
	require.NoError(t, reset(here.ID))
}

// applicationRecorder allows everything and notes what each check was about.
type applicationRecorder struct {
	auth.AllowAllAuthorizer
	applications []string
}

func (r *applicationRecorder) Authorize(ctx context.Context, _ *auth.Principal, _ auth.Action, _ auth.Resource, _, _ string) error {
	r.applications = append(r.applications, auth.ApplicationFromContext(ctx))
	return nil
}

// A role can be given for some applications only, so a check says which one.
func TestChecksNameTheApplication(t *testing.T) {
	t.Parallel()
	c := newRoleTestCase(t, nil,
		roleTestApplication("web", roleTestWritable),
		&pipelinesv1alpha1.Release{ObjectMeta: roleTestMeta("web-1", roleTestWritable, "web")},
		&rolloutsv1alpha1.Rollout{ObjectMeta: roleTestMeta("web", roleTestWritable, "gone")},
	)
	recorder := &applicationRecorder{}
	c.srv.authorizer = recorder
	require.NoError(t, c.rollback())
	require.Contains(t, recorder.applications, "web")
	recorder.applications = nil
	require.NoError(t, c.abort())
	require.Equal(t, []string{"gone"}, recorder.applications)
}
