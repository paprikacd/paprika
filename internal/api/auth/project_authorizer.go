// +kubebuilder:rbac:groups=core.paprika.io,resources=appprojects,verbs=get;list;watch;create;update

package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	toolscache "k8s.io/client-go/tools/cache"
	crcache "sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

const maxCachedProjectKeys = 1024

type resolvedAppProjectInformer struct {
	informer toolscache.SharedIndexInformer
	ok       bool
}

type ProjectAuthorizer struct {
	client client.Reader

	informerMu       sync.Mutex
	resolvedInformer atomic.Pointer[resolvedAppProjectInformer]

	keyCacheMu sync.Mutex
	keyCache   atomic.Pointer[map[ProjectRef]string]
}

func NewProjectAuthorizer(c client.Reader) *ProjectAuthorizer {
	return &ProjectAuthorizer{client: c}
}

func (a *ProjectAuthorizer) Authorize(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) error {
	if project == "" {
		return nil
	}
	if namespace == "" {
		namespace = "default"
	}
	ap, err := a.appProject(ctx, namespace, project)
	if err != nil {
		if apierrors.IsNotFound(err) && project == "default" {
			return nil
		}
		return err
	}
	if authorizeAppProject(ap, p, action) {
		return nil
	}
	return fmt.Errorf("principal %q cannot %s %s in project %q: %w", p.Subject, action, resource, project, ErrUnauthorized)
}

// AuthorizedProjects filters only the supplied candidates, preserving their
// order and full namespaced identity.
func (a *ProjectAuthorizer) AuthorizedProjects(
	ctx context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	// Resolve the informer once across all candidates to avoid per-candidate
	// type assertions and HasSynced checks on the hot list/query path.
	if shared, ok := a.appProjectInformer(ctx); ok && shared.HasSynced() {
		return a.authorizedProjectsFromIndexer(shared.GetIndexer(), p, action, candidates)
	}
	authorized := make([]ProjectRef, 0, len(candidates))
	for _, candidate := range candidates {
		err := a.Authorize(ctx, p, action, resource, candidate.Namespace, candidate.Name)
		switch {
		case err == nil:
			authorized = append(authorized, candidate)
		case errors.Is(err, ErrUnauthorized), apierrors.IsNotFound(err):
			continue
		default:
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, err)
		}
	}
	return authorized, nil
}

func (a *ProjectAuthorizer) authorizedProjectsFromIndexer(
	indexer toolscache.Indexer,
	p *Principal,
	action Action,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	authorized := make([]ProjectRef, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Name == "" {
			authorized = append(authorized, candidate)
			continue
		}
		ns := candidate.Namespace
		if ns == "" {
			ns = "default"
		}
		ap, found, err := a.lookupAppProjectFromIndexer(indexer, ns, candidate.Name)
		if err != nil {
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, err)
		}
		if !found {
			if candidate.Name == "default" {
				authorized = append(authorized, candidate)
			}
			continue
		}
		if authorizeAppProject(ap, p, action) {
			authorized = append(authorized, candidate)
		}
	}
	return authorized, nil
}

// ProjectAccess captures both read and write authorization for one candidate
// project from a single AppProject lookup.
type ProjectAccess struct {
	Project ProjectRef
	Read    bool
	Write   bool
}

// AuthorizedProjectAccess evaluates read and write access for each candidate
// project using at most one AppProject lookup per candidate, returning only
// projects the caller may read.
func (a *ProjectAuthorizer) AuthorizedProjectAccess(
	ctx context.Context,
	p *Principal,
	candidates []ProjectRef,
) ([]ProjectAccess, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	if shared, ok := a.appProjectInformer(ctx); ok && shared.HasSynced() {
		return a.authorizedProjectAccessFromIndexer(shared.GetIndexer(), p, candidates)
	}
	return a.authorizedProjectAccessFromReader(ctx, p, candidates)
}

func (a *ProjectAuthorizer) authorizedProjectAccessFromIndexer(
	indexer toolscache.Indexer,
	p *Principal,
	candidates []ProjectRef,
) ([]ProjectAccess, error) {
	results := make([]ProjectAccess, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Name == "" {
			results = append(results, ProjectAccess{Project: candidate, Read: true, Write: true})
			continue
		}
		ns := candidate.Namespace
		if ns == "" {
			ns = "default"
		}
		ap, found, err := a.lookupAppProjectFromIndexer(indexer, ns, candidate.Name)
		if err != nil {
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, err)
		}
		if !found {
			if candidate.Name == "default" {
				results = append(results, ProjectAccess{Project: candidate, Read: true, Write: true})
			}
			continue
		}
		if !authorizeAppProject(ap, p, ActionRead) {
			continue
		}
		results = append(results, ProjectAccess{
			Project: candidate,
			Read:    true,
			Write:   authorizeAppProject(ap, p, ActionWrite),
		})
	}
	return results, nil
}

func (a *ProjectAuthorizer) authorizedProjectAccessFromReader(
	ctx context.Context,
	p *Principal,
	candidates []ProjectRef,
) ([]ProjectAccess, error) {
	results := make([]ProjectAccess, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Name == "" {
			results = append(results, ProjectAccess{Project: candidate, Read: true, Write: true})
			continue
		}
		ns := candidate.Namespace
		if ns == "" {
			ns = "default"
		}
		ap, err := a.appProject(ctx, ns, candidate.Name)
		if err != nil {
			if apierrors.IsNotFound(err) {
				if candidate.Name == "default" {
					results = append(results, ProjectAccess{Project: candidate, Read: true, Write: true})
				}
				continue
			}
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, err)
		}
		if !authorizeAppProject(ap, p, ActionRead) {
			continue
		}
		results = append(results, ProjectAccess{
			Project: candidate,
			Read:    true,
			Write:   authorizeAppProject(ap, p, ActionWrite),
		})
	}
	return results, nil
}

func authorizeAppProject(ap *corev1alpha1.AppProject, p *Principal, action Action) bool {
	for i := range ap.Spec.Roles {
		role := &ap.Spec.Roles[i]
		if !actionAllowed(role.Actions, action) {
			continue
		}
		if subjectMatches(role.Subjects, p) {
			return true
		}
	}
	return false
}

// informerSource is the subset of crcache.Cache that exposes typed
// informers. The API server's informer-backed reader satisfies it; a plain
// client.Reader does not.
type informerSource interface {
	GetInformer(context.Context, client.Object, ...crcache.InformerGetOption) (crcache.Informer, error)
}

var _ informerSource = crcache.Cache(nil)

// appProject returns the AppProject for namespace/name. When the reader is
// informer-backed the object comes straight from the informer store —
// skipping the deep copy every client.Get performs — which matters because
// this lookup runs once per candidate per authorized request (and once per
// capability grant on fleet-scoped calls). The returned object is then the
// store's SHARED instance: it is only ever read, never mutated.
func (a *ProjectAuthorizer) appProject(ctx context.Context, namespace, name string) (*corev1alpha1.AppProject, error) {
	if shared, ok := a.appProjectInformer(ctx); ok && shared.HasSynced() {
		ap, found, err := a.lookupAppProjectFromIndexer(shared.GetIndexer(), namespace, name)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, apierrors.NewNotFound(
				corev1alpha1.GroupVersion.WithResource("appprojects").GroupResource(), name)
		}
		return ap, nil
	}
	var ap corev1alpha1.AppProject
	if err := a.client.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &ap); err != nil {
		return nil, fmt.Errorf("get appproject %s/%s: %w", namespace, name, err)
	}
	return &ap, nil
}

// appProjects returns the AppProjects in namespace, or all of them when it is
// empty. The objects are only ever read; see appProject.
func (a *ProjectAuthorizer) appProjects(ctx context.Context, namespace string) ([]*corev1alpha1.AppProject, error) {
	if shared, ok := a.appProjectInformer(ctx); ok && shared.HasSynced() {
		var projects []*corev1alpha1.AppProject
		for _, obj := range shared.GetStore().List() {
			if ap, ok := obj.(*corev1alpha1.AppProject); ok && (namespace == "" || ap.Namespace == namespace) {
				projects = append(projects, ap)
			}
		}
		return projects, nil
	}
	var list corev1alpha1.AppProjectList
	if err := a.client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list appprojects in %q: %w", namespace, err)
	}
	projects := make([]*corev1alpha1.AppProject, len(list.Items))
	for i := range list.Items {
		projects[i] = &list.Items[i]
	}
	return projects, nil
}

// appProjectInformer resolves the AppProject SharedIndexInformer once and
// reuses it lock-free — GetInformer itself allocates (GVK resolution, options)
// on every call, and this lookup runs dozens of times per authorized request. A
// GetInformer error leaves the resolution unset so the next call retries;
// a non-shared informer resolves permanently to !ok.
func (a *ProjectAuthorizer) appProjectInformer(ctx context.Context) (toolscache.SharedIndexInformer, bool) {
	if resolved := a.resolvedInformer.Load(); resolved != nil {
		return resolved.informer, resolved.ok
	}
	source, ok := a.client.(informerSource)
	if !ok {
		a.resolvedInformer.Store(&resolvedAppProjectInformer{ok: false})
		return nil, false
	}
	a.informerMu.Lock()
	defer a.informerMu.Unlock()
	if resolved := a.resolvedInformer.Load(); resolved != nil {
		return resolved.informer, resolved.ok
	}
	informer, err := source.GetInformer(ctx, &corev1alpha1.AppProject{})
	if err != nil {
		return nil, false
	}
	shared, ok := informer.(toolscache.SharedIndexInformer)
	res := &resolvedAppProjectInformer{informer: shared, ok: ok}
	a.resolvedInformer.Store(res)
	return res.informer, res.ok
}

func (a *ProjectAuthorizer) indexerKey(namespace, name string) string {
	ref := ProjectRef{Namespace: namespace, Name: name}
	if m := a.keyCache.Load(); m != nil {
		if k, ok := (*m)[ref]; ok {
			return k
		}
		if len(*m) >= maxCachedProjectKeys {
			return namespace + "/" + name
		}
	}
	key := namespace + "/" + name
	a.keyCacheMu.Lock()
	cur := a.keyCache.Load()
	if cur != nil {
		if existing, ok := (*cur)[ref]; ok {
			a.keyCacheMu.Unlock()
			return existing
		}
		if len(*cur) >= maxCachedProjectKeys {
			a.keyCacheMu.Unlock()
			return key
		}
	}
	next := make(map[ProjectRef]string, 16)
	if cur != nil {
		next = make(map[ProjectRef]string, len(*cur)+1)
		maps.Copy(next, *cur)
	}
	next[ref] = key
	a.keyCache.Store(&next)
	a.keyCacheMu.Unlock()
	return key
}

func (a *ProjectAuthorizer) lookupAppProjectFromIndexer(indexer toolscache.Indexer, namespace, name string) (*corev1alpha1.AppProject, bool, error) {
	return lookupAppProjectByKey(indexer, a.indexerKey(namespace, name), namespace, name)
}

func appProjectFromIndexer(indexer toolscache.Indexer, namespace, name string) (*corev1alpha1.AppProject, error) {
	ap, found, err := lookupAppProjectByKey(indexer, client.ObjectKey{Namespace: namespace, Name: name}.String(), namespace, name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, apierrors.NewNotFound(
			corev1alpha1.GroupVersion.WithResource("appprojects").GroupResource(), name)
	}
	return ap, nil
}

func lookupAppProjectByKey(indexer toolscache.Indexer, key, namespace, name string) (*corev1alpha1.AppProject, bool, error) {
	obj, exists, err := indexer.GetByKey(key)
	if err != nil {
		return nil, false, fmt.Errorf("get appproject %s/%s: %w", namespace, name, err)
	}
	if !exists {
		return nil, false, nil
	}
	ap, ok := obj.(*corev1alpha1.AppProject)
	if !ok {
		return nil, false, fmt.Errorf("appproject informer returned %T", obj)
	}
	return ap, true, nil
}

// actionAllowed reports whether the supplied role actions permit action.
func actionAllowed(actions []string, action Action) bool {
	for _, a := range actions {
		if a == "*" || a == string(action) {
			return true
		}
		if a == "admin" {
			return true
		}
		if a == "write" && action == ActionRead {
			return true
		}
	}
	return false
}

// subjectMatches reports whether the principal matches one of the role subjects.
// Subjects are opaque strings; conventions such as "serviceaccount:<ns>:<name>"
// must match the principal subject produced by the configured authenticator.
func subjectMatches(subjects []string, p *Principal) bool {
	for _, s := range subjects {
		if s == "*" {
			return true
		}
		if s == p.Subject {
			return true
		}
		if strings.HasPrefix(s, "group:") {
			if p.IsInGroup(strings.TrimPrefix(s, "group:")) {
				return true
			}
		}
	}
	return false
}
