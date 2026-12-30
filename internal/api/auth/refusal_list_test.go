package auth

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

var reportStart = time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

func refusedAt(last time.Time, edit func(*WouldBeRefusal)) WouldBeRefusal {
	r := WouldBeRefusal{
		Subject: "sam", Permission: PermissionGatesApprove, Namespace: "prod", Project: "shop", Application: "web",
		Count: 1, First: last, Last: last,
	}
	if edit != nil {
		edit(&r)
	}
	return r
}

// refusalStoreOn returns a report that keeps its list in a ConfigMap, as one
// server of several, without the timer.
func refusalStoreOn(t *testing.T, objects RefusalObjects, now *time.Time) *RefusalReport {
	t.Helper()
	store, err := NewConfigMapRefusals(objects, "paprika", "access-report")
	require.NoError(t, err)
	report := NewRefusalReport()
	report.store, report.kept, report.now = store, true, func() time.Time { return *now }
	return report
}

func reportConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "paprika", Name: "access-report"}}
}

func TestReportListsWhoDidWhatWhere(t *testing.T) {
	t.Parallel()
	now := reportStart
	report := NewRefusalReport()
	report.now = func() time.Time { return now }
	authorizer, err := BuildAuthorizer(Config{
		Roles: &RoleConfig{Mode: ModeReport, Refusals: report, Owners: []string{"user:root@example.com"}},
		RBACRules: []RBACRule{
			{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}},
			{Subjects: []string{"ann"}, Role: "admin", Namespaces: []string{"prod"}},
		},
	}, roleReader(t, roleProject("prod", "shop",
		corev1alpha1.AppProjectRole{Name: "sam", Subjects: []string{"sam"}, Role: "owner"},
		corev1alpha1.AppProjectRole{Name: "all", Subjects: []string{"*"}, Actions: []string{"*"}},
	)))
	require.NoError(t, err)
	call := func(ctx context.Context, p *Principal, permission Permission) {
		t.Helper()
		now = now.Add(time.Second)
		ctx = WithApplication(withPermission(ctx, permission), "web")
		require.NoError(t, authorizer.Authorize(ctx, p, ActionWrite, ResourceApplications, "prod", "shop"), "a report refuses nothing")
	}
	root := &Principal{Subject: "1", Email: "root@example.com", EmailVerified: true}
	agent := &Principal{Subject: "1", Email: "root@example.com", EmailVerified: true, Agent: "Claude"}
	call(t.Context(), root, PermissionGatesApprove)
	call(t.Context(), agent, PermissionApplicationsSync)
	call(t.Context(), agent, PermissionGatesApprove)
	call(t.Context(), agent, PermissionGatesApprove)
	call(t.Context(), &Principal{Subject: "pat", Email: "pat@example.com"}, PermissionApplicationsSync)

	teller, ok := authorizer.(RefusalTeller)
	require.True(t, ok)
	list, err := teller.WouldBeRefused(t.Context(), root)
	require.NoError(t, err)
	require.False(t, list.Kept)
	require.Equal(t, []WouldBeRefusal{
		{
			Subject: "pat", Permission: PermissionApplicationsSync, Namespace: "prod", Project: "shop", Application: "web",
			Count: 1, First: reportStart.Add(5 * time.Second), Last: reportStart.Add(5 * time.Second),
		},
		{
			Subject: "1", Email: "root@example.com", Agent: "Claude", AgentLimit: true,
			Permission: PermissionGatesApprove, Namespace: "prod", Project: "shop", Application: "web",
			Count: 2, First: reportStart.Add(3 * time.Second), Last: reportStart.Add(4 * time.Second),
		},
	}, list.Refusals, "an unverified email is left out")

	// It names people, so today's rules, which let everyone do everything,
	// don't open it. Nor does owning one project, running one namespace, or
	// being an owner's agent.
	for _, p := range []*Principal{nil, agent, {Subject: "sam"}, {Subject: "ann"}, {Subject: "2", Email: "root@example.com"}} {
		_, err = teller.WouldBeRefused(t.Context(), p)
		require.ErrorIs(t, err, ErrUnauthorized)
	}
}

// The interceptor asks before the application is known, then the handler asks
// about the application. That is one call, so the list shows it once.
func TestReportShowsACallOnce(t *testing.T) {
	t.Parallel()
	broad := func(r *WouldBeRefusal) { r.Broad, r.Namespace, r.Project, r.Application = true, "", "", "" }
	list := RefusalList{Refusals: []WouldBeRefusal{refusedAt(reportStart, broad), refusedAt(reportStart.Add(time.Millisecond), nil)}}
	require.Equal(t, []WouldBeRefusal{list.Refusals[1]}, list.withoutEchoes())

	later := RefusalList{Refusals: []WouldBeRefusal{refusedAt(reportStart.Add(time.Hour), broad), refusedAt(reportStart, nil)}}
	require.Len(t, later.withoutEchoes(), 2, "a later call that led to no application is its own")
	elsewhere := RefusalList{Refusals: []WouldBeRefusal{
		refusedAt(reportStart, func(r *WouldBeRefusal) { r.Broad, r.Namespace = true, "dev" }), refusedAt(reportStart, nil),
	}}
	require.Len(t, elsewhere.withoutEchoes(), 2)

	// Without a project in the request, the interceptor guesses the default one.
	report := NewRefusalReport()
	authorizer, err := BuildAuthorizer(Config{Roles: &RoleConfig{Mode: ModeReport, Refusals: report}}, roleReader(t, roleProject("prod", "default",
		corev1alpha1.AppProjectRole{Name: "all", Subjects: []string{"*"}, Actions: []string{"*"}})))
	require.NoError(t, err)
	ctx := withPermission(withFirstCheck(t.Context(), false), PermissionGatesApprove)
	require.NoError(t, authorizer.Authorize(ctx, &Principal{Subject: "sam"}, ActionWrite, ResourcePipelines, "prod", "default"))
	seen, err := report.List(t.Context())
	require.NoError(t, err)
	require.Len(t, seen.Refusals, 1)
	require.Empty(t, seen.Refusals[0].Project)
}

func TestRefusalListDropsWhatIsOldOrTooMuch(t *testing.T) {
	t.Parallel()
	var list RefusalList
	list.add([]WouldBeRefusal{refusedAt(reportStart, nil)}, reportStart)
	list.add(nil, reportStart.Add(refusalsKeptFor))
	require.Len(t, list.Refusals, 1)
	list.add(nil, reportStart.Add(refusalsKeptFor+time.Second))
	require.Empty(t, list.Refusals)
	require.False(t, list.Full)
	require.Equal(t, reportStart, list.Since)

	seen := make([]WouldBeRefusal, 0, refusalsKept+1)
	for i := range refusalsKept + 1 {
		seen = append(seen, refusedAt(reportStart.Add(time.Duration(i)*time.Second), func(r *WouldBeRefusal) { r.Application = strconv.Itoa(i) }))
	}
	list.add(seen, reportStart.Add(time.Hour))
	require.Len(t, list.Refusals, refusalsKept)
	require.True(t, list.Full)
	require.Equal(t, "1", list.Refusals[refusalsKept-1].Application, "the oldest one goes")
}

// Nothing a caller sends can outgrow a ConfigMap, which holds 1 MiB.
func TestRefusalListFitsInAConfigMap(t *testing.T) {
	t.Parallel()
	now := reportStart
	objects := fake.NewClientBuilder().WithObjects(reportConfigMap()).Build()
	report := refusalStoreOn(t, objects, &now)
	long := strings.Repeat("<é", 4000)
	for i := range refusalsKept + 10 {
		name := strconv.Itoa(i) + long
		report.note(&WouldBeRefusal{Subject: name, Email: name, Agent: name, Permission: PermissionGatesApprove, Namespace: name, Project: name, Application: name})
	}
	require.NoError(t, report.Save(t.Context()))
	var cm corev1.ConfigMap
	require.NoError(t, objects.Get(t.Context(), client.ObjectKeyFromObject(reportConfigMap()), &cm))
	require.LessOrEqual(t, len(cm.Data[refusalsKey]), maxStoredRefusals)
	list, err := report.List(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, list.Refusals)
	require.True(t, list.Full)
}

// The API server and the Observe gateway write to one list, and neither loses
// what the other saw, across a restart too.
func TestServersShareOneRefusalList(t *testing.T) {
	t.Parallel()
	now := reportStart
	objects := fake.NewClientBuilder().WithObjects(reportConfigMap()).Build()
	api, gateway := refusalStoreOn(t, objects, &now), refusalStoreOn(t, objects, &now)
	require.NoError(t, api.Save(t.Context()))
	now = now.Add(time.Minute)
	for range 2 {
		r := refusedAt(now, nil)
		api.note(&r)
	}
	r := refusedAt(now, func(r *WouldBeRefusal) { r.Permission, r.Application = PermissionProvidersManage, "" })
	gateway.note(&r)
	require.NoError(t, gateway.Save(t.Context()))

	restarted := refusalStoreOn(t, objects, &now)
	list, err := api.List(t.Context())
	require.NoError(t, err)
	require.True(t, list.Kept)
	require.Equal(t, reportStart, list.Since, "the list is as old as the report, not as its first entry")
	require.Len(t, list.Refusals, 2)

	now = now.Add(time.Hour)
	again := refusedAt(now, nil)
	restarted.note(&again)
	list, err = restarted.List(t.Context())
	require.NoError(t, err)
	require.Len(t, list.Refusals, 2)
	require.Equal(t, int64(3), list.Refusals[0].Count)
	require.Equal(t, reportStart.Add(time.Minute), list.Refusals[0].First)
	require.Equal(t, now, list.Refusals[0].Last)
}

// failingObjects refuses the first updates it is asked for.
type failingObjects struct {
	client.Client
	errs []error
}

func (f *failingObjects) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return err
	}
	return f.Client.Update(ctx, obj, opts...)
}

func TestReportLosesNothingWhenASaveFails(t *testing.T) {
	t.Parallel()
	now := reportStart
	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "access-report", errors.New("changed"))
	objects := &failingObjects{Client: fake.NewClientBuilder().WithObjects(reportConfigMap()).Build(), errs: []error{conflict, errors.New("down")}}
	report := refusalStoreOn(t, objects, &now)
	first := refusedAt(now, nil)
	report.note(&first)
	require.ErrorContains(t, report.Save(t.Context()), "down", "a conflict is tried again, anything else is not")
	_, err := refusalStoreOn(t, &failingObjects{Client: fake.NewClientBuilder().Build()}, &now).List(t.Context())
	require.Error(t, err, "a list that can't be read is not an empty one")

	now = now.Add(time.Minute)
	second := refusedAt(now, nil)
	report.note(&second)
	list, err := report.List(t.Context())
	require.NoError(t, err)
	require.Len(t, list.Refusals, 1)
	require.Equal(t, int64(2), list.Refusals[0].Count)
	require.Equal(t, reportStart, list.Refusals[0].First)
}

func TestReportIsSavedAtShutdown(t *testing.T) {
	t.Parallel()
	objects := fake.NewClientBuilder().WithObjects(reportConfigMap()).Build()
	store, err := NewConfigMapRefusals(objects, "paprika", "access-report")
	require.NoError(t, err)
	report := NewRefusalReport()
	stop := report.KeepIn(t.Context(), store)
	require.Eventually(t, func() bool {
		list, readErr := store.Read(t.Context())
		return readErr == nil && !list.Since.IsZero()
	}, 5*time.Second, 5*time.Millisecond, "the list starts at once, so that an empty one says since when")
	last := refusedAt(time.Now(), nil)
	report.note(&last)
	stop()
	list, err := store.Read(t.Context())
	require.NoError(t, err)
	require.Len(t, list.Refusals, 1)

	for _, bad := range [][2]string{{"", "access-report"}, {"paprika", ""}} {
		_, err = NewConfigMapRefusals(objects, bad[0], bad[1])
		require.Error(t, err)
	}
}
