package fleet

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	paprikametrics "github.com/benebsworth/paprika/internal/metrics"
)

const rebuildFailureReason = "fleet snapshot rebuild failed"

// Rebuilder serializes owned delta publication and coordinates full rebuilds
// with an ordered ledger. Kubernetes objects are always re-read from the store
// by key before projection.
type Rebuilder struct {
	index                   *Index
	store                   ProjectionStore
	optionalSourceProjector OptionalSourceProjector
	configurationErr        error

	mu         sync.Mutex
	rebuilding bool
	ledger     []ResourceDelta
	deps       projectionDependencies

	snapshotEditorsCreated uint64
}

type projectionDependencies struct {
	stageOwners   map[types.NamespacedName]types.NamespacedName
	releaseOwners map[types.NamespacedName]types.NamespacedName
	rolloutOwners map[types.NamespacedName]types.NamespacedName

	stagesByApplication  map[types.NamespacedName]map[types.NamespacedName]struct{}
	releaseByApplication map[types.NamespacedName]types.NamespacedName
	rolloutByApplication map[types.NamespacedName]types.NamespacedName
}

func newProjectionDependencies() projectionDependencies {
	return projectionDependencies{
		stageOwners:   make(map[types.NamespacedName]types.NamespacedName),
		releaseOwners: make(map[types.NamespacedName]types.NamespacedName),
		rolloutOwners: make(map[types.NamespacedName]types.NamespacedName),

		stagesByApplication:  make(map[types.NamespacedName]map[types.NamespacedName]struct{}),
		releaseByApplication: make(map[types.NamespacedName]types.NamespacedName),
		rolloutByApplication: make(map[types.NamespacedName]types.NamespacedName),
	}
}

func (d *projectionDependencies) rebuildReverse() {
	d.stagesByApplication = make(map[types.NamespacedName]map[types.NamespacedName]struct{})
	d.releaseByApplication = make(map[types.NamespacedName]types.NamespacedName)
	d.rolloutByApplication = make(map[types.NamespacedName]types.NamespacedName)
	for child, owner := range d.stageOwners {
		children := d.stagesByApplication[owner]
		if children == nil {
			children = make(map[types.NamespacedName]struct{})
			d.stagesByApplication[owner] = children
		}
		children[child] = struct{}{}
	}
	for child, owner := range d.releaseOwners {
		d.releaseByApplication[owner] = child
	}
	for child, owner := range d.rolloutOwners {
		d.rolloutByApplication[owner] = child
	}
}

type dependencyEditor struct {
	next projectionDependencies

	stageOwnersCloned          bool
	releaseOwnersCloned        bool
	rolloutOwnersCloned        bool
	stagesByApplicationCloned  bool
	releaseByApplicationCloned bool
	rolloutByApplicationCloned bool
	touchedStageApplications   map[types.NamespacedName]struct{}
}

func newDependencyEditor(base projectionDependencies) *dependencyEditor {
	return &dependencyEditor{
		next:                     base,
		touchedStageApplications: make(map[types.NamespacedName]struct{}),
	}
}

func (e *dependencyEditor) setStage(child, owner types.NamespacedName) {
	oldOwner := e.next.stageOwners[child]
	if oldOwner == owner {
		return
	}
	e.ensureStageOwners()
	if owner == (types.NamespacedName{}) {
		delete(e.next.stageOwners, child)
	} else {
		e.next.stageOwners[child] = owner
	}
	if oldOwner != (types.NamespacedName{}) {
		children := e.mutableStageChildren(oldOwner)
		delete(children, child)
		if len(children) == 0 {
			delete(e.next.stagesByApplication, oldOwner)
		}
	}
	if owner != (types.NamespacedName{}) {
		children := e.mutableStageChildren(owner)
		children[child] = struct{}{}
		e.next.stagesByApplication[owner] = children
	}
}

func (e *dependencyEditor) replaceStages(
	owner types.NamespacedName,
	desired map[types.NamespacedName]struct{},
) {
	actual := e.next.stagesByApplication[owner]
	for child := range actual {
		if _, retained := desired[child]; !retained {
			e.setStage(child, types.NamespacedName{})
		}
	}
	for child := range desired {
		if _, present := actual[child]; !present {
			e.setStage(child, owner)
		}
	}
}

func (e *dependencyEditor) setReleaseForApplication(
	owner, child types.NamespacedName,
) {
	setScalarDependency(
		&e.next.releaseOwners,
		&e.releaseOwnersCloned,
		&e.next.releaseByApplication,
		&e.releaseByApplicationCloned,
		owner,
		child,
	)
}

func (e *dependencyEditor) setRolloutForApplication(
	owner, child types.NamespacedName,
) {
	setScalarDependency(
		&e.next.rolloutOwners,
		&e.rolloutOwnersCloned,
		&e.next.rolloutByApplication,
		&e.rolloutByApplicationCloned,
		owner,
		child,
	)
}

//nolint:gocritic // map header pointers provide lazy top-level COW replacement.
func setScalarDependency(
	forward *map[types.NamespacedName]types.NamespacedName,
	forwardCloned *bool,
	reverse *map[types.NamespacedName]types.NamespacedName,
	reverseCloned *bool,
	owner, desiredChild types.NamespacedName,
) {
	currentChild := (*reverse)[owner]
	if currentChild == desiredChild {
		return
	}
	if !*forwardCloned {
		*forward = cloneMap(*forward)
		*forwardCloned = true
	}
	if !*reverseCloned {
		*reverse = cloneMap(*reverse)
		*reverseCloned = true
	}
	if currentChild != (types.NamespacedName{}) {
		delete(*forward, currentChild)
	}
	if desiredChild == (types.NamespacedName{}) {
		delete(*reverse, owner)
		return
	}
	if previousOwner := (*forward)[desiredChild]; previousOwner != (types.NamespacedName{}) && previousOwner != owner {
		delete(*reverse, previousOwner)
	}
	(*forward)[desiredChild] = owner
	(*reverse)[owner] = desiredChild
}

func (e *dependencyEditor) ensureStageOwners() {
	if e.stageOwnersCloned {
		return
	}
	e.next.stageOwners = cloneMap(e.next.stageOwners)
	e.stageOwnersCloned = true
}

func (e *dependencyEditor) mutableStageChildren(
	owner types.NamespacedName,
) map[types.NamespacedName]struct{} {
	if !e.stagesByApplicationCloned {
		e.next.stagesByApplication = cloneMap(e.next.stagesByApplication)
		e.stagesByApplicationCloned = true
	}
	children := e.next.stagesByApplication[owner]
	if _, touched := e.touchedStageApplications[owner]; !touched {
		children = cloneMap(children)
		e.touchedStageApplications[owner] = struct{}{}
	}
	if children == nil {
		children = make(map[types.NamespacedName]struct{})
	}
	e.next.stagesByApplication[owner] = children
	return children
}

// NewRebuilder binds a cache-only store to an atomic fleet index.
func NewRebuilder(
	index *Index,
	store ProjectionStore,
	projectors ...OptionalSourceProjector,
) *Rebuilder {
	rebuilder := &Rebuilder{index: index, store: store, deps: newProjectionDependencies()}
	switch len(projectors) {
	case 0:
	case 1:
		rebuilder.optionalSourceProjector = projectors[0]
		_, rebuilder.configurationErr = optionalSourcePrototype(projectors[0])
	default:
		rebuilder.configurationErr = errors.New("exactly one optional source projector may be registered")
	}
	if rebuilder.configurationErr == nil && rebuilder.optionalSourceProjector != nil {
		if _, ok := store.(OptionalSourceStore); !ok {
			rebuilder.configurationErr = errors.New("optional source store is not configured")
		}
	}
	return rebuilder
}

// OptionalSourcePrototype returns a fresh object for informer registration.
// Mutating the returned object cannot corrupt projector-owned state.
func (r *Rebuilder) OptionalSourcePrototype() client.Object {
	if r == nil || r.configurationErr != nil {
		return nil
	}
	prototype, err := optionalSourcePrototype(r.optionalSourceProjector)
	if err != nil {
		return nil
	}
	return prototype
}

// Rebuild constructs a complete replacement off-lock, replays every ledgered
// key in order, and performs one final owned publication under the same mutex
// used to enqueue deltas.
//
//nolint:cyclop,funlen // rebuild/ledger failure, telemetry, and handoff states are intentionally explicit.
func (r *Rebuilder) Rebuild(ctx context.Context) (result ProjectionResult, err error) {
	started := time.Now()
	ctx, telemetrySpan := startFleetIndexBuildSpan(ctx)
	telemetryFields, telemetryInstalled := fleetSnapshotSpanFields(rebuilderSnapshot(r))
	degraded := false
	defer func() {
		recordFleetBuildTelemetry(
			ctx, started, telemetrySpan, telemetryFields, telemetryInstalled, result, err, degraded,
		)
	}()

	if r == nil || r.index == nil || r.store == nil {
		return ProjectionResult{}, errors.New("fleet rebuild is not configured")
	}
	if r.configurationErr != nil {
		return ProjectionResult{}, fmt.Errorf("fleet optional source projection is not configured: %w", r.configurationErr)
	}

	r.mu.Lock()
	if r.rebuilding {
		r.mu.Unlock()
		return ProjectionResult{}, errors.New("fleet rebuild is already running")
	}
	r.rebuilding = true
	r.mu.Unlock()

	builder, dependencies, result, err := r.buildReplacement(ctx)
	if err != nil {
		degraded = true
		r.failRebuild()
		return ProjectionResult{}, err
	}

	replayed := 0
	for {
		r.mu.Lock()
		pending := append([]ResourceDelta(nil), r.ledger[replayed:]...)
		r.mu.Unlock()

		if len(pending) > 0 {
			var replayResult ProjectionResult
			var replayOwned ownedSnapshot
			replayOwned, dependencies, replayResult, err = r.applyDeltasToSnapshot(ctx, builder, dependencies, pending)
			if err != nil {
				degraded = true
				r.failRebuild()
				return ProjectionResult{}, err
			}
			builder = replayOwned.snapshot
			result.ProjectionErrorCount += replayResult.ProjectionErrorCount
		}
		replayed += len(pending)
		fullyOwned, validationErr := sealFullyValidatedSnapshot(builder)
		if validationErr != nil {
			degraded = true
			r.failRebuild()
			return ProjectionResult{}, errors.New("fleet rebuild produced an invalid snapshot")
		}

		r.mu.Lock()
		if len(r.ledger) != replayed {
			r.mu.Unlock()
			continue
		}

		generation := uint64(1)
		if current := r.index.snapshot.Load(); current != nil {
			generation = current.Generation + 1
		}
		fullyOwned.snapshot.Generation = generation
		if installErr := r.index.installOwned(fullyOwned); installErr != nil {
			degraded = true
			r.storeDegradedHealth()
			r.rebuilding = false
			r.mu.Unlock()
			return ProjectionResult{}, errors.New("fleet rebuild produced an invalid snapshot")
		}
		telemetryFields, telemetryInstalled = fleetSnapshotSpanFields(fullyOwned.snapshot)
		if healthErr := r.index.SetHealth(HealthState{Ready: true}); healthErr != nil {
			degraded = true
			r.storeDegradedHealth()
			r.rebuilding = false
			r.mu.Unlock()
			return ProjectionResult{}, errors.New("fleet rebuild could not mark the index ready")
		}
		r.deps = dependencies
		r.ledger = r.ledger[replayed:]
		r.rebuilding = false
		r.mu.Unlock()

		result.Changed = true
		return result, nil
	}
}

// ApplyDelta is the single-event compatibility wrapper around ApplyDeltas.
func (r *Rebuilder) ApplyDelta(ctx context.Context, delta ResourceDelta) (ProjectionResult, error) {
	return r.ApplyDeltas(ctx, []ResourceDelta{delta})
}

// ApplyDeltas records or applies an ordered delta batch with one snapshot
// editor, seal, and at most one publication. Fatal errors discard all snapshot
// and dependency edits from the batch. It never changes readiness health.
//
//nolint:cyclop // validation, queueing, no-op, and publication are distinct outcomes.
func (r *Rebuilder) ApplyDeltas(ctx context.Context, deltas []ResourceDelta) (result ProjectionResult, err error) {
	if r == nil || r.index == nil || r.store == nil {
		return ProjectionResult{}, errors.New("fleet delta projection is not configured")
	}
	if r.configurationErr != nil {
		return ProjectionResult{}, fmt.Errorf("fleet optional source projection is not configured: %w", r.configurationErr)
	}
	if len(deltas) == 0 {
		return ProjectionResult{}, nil
	}
	started := time.Now()
	ctx, telemetrySpan := startFleetIndexUpdateSpan(ctx)
	telemetryFields, telemetryInstalled := fleetSnapshotSpanFields(rebuilderSnapshot(r))
	defer func() {
		recordFleetUpdateTelemetry(
			ctx, started, telemetrySpan, telemetryFields, telemetryInstalled, result, err, len(deltas),
		)
	}()

	normalized := make([]ResourceDelta, len(deltas))
	for i := range deltas {
		if !validResourceKind(deltas[i].Kind) || deltas[i].Key.Name == "" {
			return ProjectionResult{}, errors.New("fleet delta metadata is invalid")
		}
		if deltas[i].Kind == ResourceOptionalSource && r.optionalSourceProjector == nil {
			return ProjectionResult{}, errors.New("optional source projector is not configured")
		}
		normalized[i] = normalizeDelta(deltas[i])
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	base := r.index.snapshot.Load()
	telemetryFields, telemetryInstalled = fleetSnapshotSpanFields(base)
	if r.rebuilding || base == nil {
		r.ledger = append(r.ledger, normalized...)
		return ProjectionResult{}, nil
	}

	next, dependencies, result, err := r.applyDeltasToSnapshot(ctx, base, r.deps, normalized)
	if err != nil {
		return ProjectionResult{}, err
	}
	if !result.Changed {
		r.deps = dependencies
		return result, nil
	}
	next.snapshot.Generation = base.Generation + 1
	if err := r.index.installOwned(next); err != nil {
		return ProjectionResult{}, errors.New("fleet delta produced an invalid snapshot")
	}
	telemetryFields, telemetryInstalled = fleetSnapshotSpanFields(next.snapshot)
	r.deps = dependencies
	return result, nil
}

func recordFleetBuildTelemetry(
	ctx context.Context,
	started time.Time,
	span fleetTelemetrySpan,
	fields fleetSpanFields,
	installed bool,
	result ProjectionResult,
	err error,
	degraded bool,
) {
	fields.ProjectionErrorCount = result.ProjectionErrorCount
	outcome := fleetTelemetrySuccess
	metricOutcome := paprikametrics.FleetOutcomeSuccess
	if err != nil {
		outcome = fleetTelemetryError
		metricOutcome = paprikametrics.FleetOutcomeError
		if degraded {
			outcome = fleetTelemetryDegraded
			metricOutcome = paprikametrics.FleetOutcomeDegraded
			if installed {
				fields.CacheOutcome = fleetCacheStale
			} else {
				fields.CacheOutcome = fleetCacheMiss
			}
		}
	}
	span.End(outcome, fields)
	paprikametrics.RecordFleetIndexBuild(ctx, time.Since(started), metricOutcome)
	if err != nil {
		paprikametrics.RecordFleetRebuildFailure(ctx, paprikametrics.FleetOperationBuild, metricOutcome)
	}
	if err == nil && installed {
		paprikametrics.RecordFleetIndexState(
			boundedTelemetryCount(fields.ItemCount),
			boundedTelemetryCount(fields.Generation),
		)
	}
}

func recordFleetUpdateTelemetry(
	ctx context.Context,
	started time.Time,
	span fleetTelemetrySpan,
	fields fleetSpanFields,
	installed bool,
	result ProjectionResult,
	err error,
	deltaCount int,
) {
	fields.DeltaCount = uint64(max(deltaCount, 0)) // #nosec G115 -- a bounded slice length is nonnegative.
	fields.ProjectionErrorCount = result.ProjectionErrorCount
	outcome := fleetTelemetrySuccess
	metricOutcome := paprikametrics.FleetOutcomeSuccess
	if err != nil {
		outcome = fleetTelemetryError
		metricOutcome = paprikametrics.FleetOutcomeError
	}
	span.End(outcome, fields)
	paprikametrics.RecordFleetIndexUpdate(ctx, time.Since(started), metricOutcome)
	if err == nil && installed {
		paprikametrics.RecordFleetIndexState(
			boundedTelemetryCount(fields.ItemCount),
			boundedTelemetryCount(fields.Generation),
		)
	}
}

func rebuilderSnapshot(rebuilder *Rebuilder) *Snapshot {
	if rebuilder == nil || rebuilder.index == nil {
		return nil
	}
	return rebuilder.index.snapshot.Load()
}

func (r *Rebuilder) failRebuild() {
	r.mu.Lock()
	r.storeDegradedHealth()
	r.rebuilding = false
	r.mu.Unlock()
}

func (r *Rebuilder) storeDegradedHealth() {
	r.index.setHealth(HealthState{Degraded: true, Reason: rebuildFailureReason})
}

//nolint:cyclop // required typed cache lists each have an explicit sanitized failure path.
func (r *Rebuilder) buildReplacement(
	ctx context.Context,
) (*Snapshot, projectionDependencies, ProjectionResult, error) {
	applications, err := r.store.ListApplications(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "applications")
	}
	stages, err := r.store.ListStages(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "stages")
	}
	releases, err := r.store.ListReleases(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "releases")
	}
	rollouts, err := r.store.ListRollouts(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "rollouts")
	}
	projects, err := r.store.ListAppProjects(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "app projects")
	}
	repositories, err := r.store.ListRepositories(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "repositories")
	}
	clusters, err := r.store.ListClusters(ctx)
	if err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "clusters")
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, fmt.Errorf("fleet rebuild canceled: %w", contextErr)
	}
	var optionalSources []client.Object
	if r.optionalSourceProjector != nil {
		prototype, prototypeErr := optionalSourcePrototype(r.optionalSourceProjector)
		if prototypeErr != nil {
			return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source prototype is invalid")
		}
		optionalStore, ok := r.store.(OptionalSourceStore)
		if !ok {
			return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source store is not configured")
		}
		optionalSources, err = optionalStore.ListOptionalSources(ctx, prototype)
		if err != nil {
			return nil, projectionDependencies{}, ProjectionResult{}, safeStoreError(ctx, "optional sources")
		}
	}

	return buildProjectionSnapshot(
		applications, stages, releases, rollouts, projects, repositories, clusters,
		r.optionalSourceProjector, optionalSources,
	)
}

func safeStoreError(ctx context.Context, resource string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fleet projection canceled: %w", err)
	}
	return errors.New("fleet projection store failed while reading " + resource)
}

//nolint:cyclop,funlen,gocognit,gocyclo,nestif // association chains are fail-closed and deliberately spelled out.
func buildProjectionSnapshot(
	applications []*pipelinesv1alpha1.Application,
	stages []*pipelinesv1alpha1.Stage,
	releases []*pipelinesv1alpha1.Release,
	rollouts []*rolloutsv1alpha1.Rollout,
	projects []*corev1alpha1.AppProject,
	repositories []*corev1alpha1.Repository,
	clusters []*clustersv1alpha1.Cluster,
	optionalProjector OptionalSourceProjector,
	optionalObjects []client.Object,
) (*Snapshot, projectionDependencies, ProjectionResult, error) {
	builder := NewSnapshot(0)
	dependencies := newProjectionDependencies()
	result := ProjectionResult{}

	appByKey := make(map[types.NamespacedName]*pipelinesv1alpha1.Application, len(applications))
	for _, app := range applications {
		if app == nil || app.Name == "" {
			result.ProjectionErrorCount++
			continue
		}
		key := objectKey(app)
		if _, duplicate := appByKey[key]; duplicate {
			delete(appByKey, key)
			result.ProjectionErrorCount++
			continue
		}
		appByKey[key] = app
	}

	projectByKey := make(map[types.NamespacedName]*corev1alpha1.AppProject, len(projects))
	for _, project := range projects {
		if project == nil || project.Name == "" {
			result.ProjectionErrorCount++
			continue
		}
		projectByKey[objectKey(project)] = project
	}
	for _, key := range sortedObjectKeys(projectByKey) {
		builder.Projects[key] = ProjectSummary{Identity: key}
	}

	seenRepositories := make(map[RepositoryKey]struct{}, len(repositories))
	for _, repository := range repositories {
		if repository == nil || repository.Name == "" {
			result.ProjectionErrorCount++
			continue
		}
		summary := projectRepositorySummary(repository)
		if _, duplicate := seenRepositories[summary.Identity]; duplicate {
			delete(builder.Repositories, summary.Identity)
			result.ProjectionErrorCount++
			continue
		}
		seenRepositories[summary.Identity] = struct{}{}
		builder.Repositories[summary.Identity] = summary
	}
	seenClusters := make(map[ClusterKey]struct{}, len(clusters))
	for _, cluster := range clusters {
		if cluster == nil || cluster.Name == "" {
			result.ProjectionErrorCount++
			continue
		}
		summary := projectClusterSummary(cluster)
		if _, duplicate := seenClusters[summary.Identity]; duplicate {
			delete(builder.Clusters, summary.Identity)
			result.ProjectionErrorCount++
			continue
		}
		seenClusters[summary.Identity] = struct{}{}
		builder.Clusters[summary.Identity] = summary
	}
	if optionalProjector != nil {
		for _, object := range optionalObjects {
			if object == nil || object.GetName() == "" {
				return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source list contains an invalid object")
			}
			objectCopy, copied := copyOptionalSourceObject(object)
			if !copied {
				return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source list contains an invalid object")
			}
			summary, summaryErr := optionalProjector.Summarize(objectCopy)
			if summaryErr != nil || !validSourceSummary(objectKey(object), summary) {
				return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source summary is invalid")
			}
			if _, duplicate := builder.Sources[summary.Identity]; duplicate {
				return nil, projectionDependencies{}, ProjectionResult{}, errors.New("optional source list contains a duplicate identity")
			}
			builder.Sources[summary.Identity] = summary
		}
	}

	stagesByApp := make(map[types.NamespacedName][]*pipelinesv1alpha1.Stage)
	for _, stage := range stages {
		ownerKey, ok := applicationOwnerKey(stage)
		if !ok {
			result.ProjectionErrorCount++
			continue
		}
		app := appByKey[ownerKey]
		if app == nil || !validStageAssociation(stage, app) {
			result.ProjectionErrorCount++
			continue
		}
		stagesByApp[ownerKey] = append(stagesByApp[ownerKey], stage)
		dependencies.stageOwners[objectKey(stage)] = ownerKey
	}

	releaseByKey := make(map[types.NamespacedName]*pipelinesv1alpha1.Release, len(releases))
	for _, release := range releases {
		if release != nil && release.Name != "" {
			releaseByKey[objectKey(release)] = release
		}
	}
	rolloutByKey := make(map[types.NamespacedName]*rolloutsv1alpha1.Rollout, len(rollouts))
	for _, rollout := range rollouts {
		if rollout != nil && rollout.Name != "" {
			rolloutByKey[objectKey(rollout)] = rollout
		}
	}

	for _, appKey := range sortedObjectKeys(appByKey) {
		app := appByKey[appKey]
		input := projectionInput{
			application:             app,
			project:                 projectByKey[declaredProject(app)],
			stages:                  stagesByApp[appKey],
			repositories:            builder.Repositories,
			clusters:                builder.Clusters,
			sources:                 builder.Sources,
			optionalSourceProjector: optionalProjector,
		}
		if app.Status.ReleaseRef != "" {
			releaseKey := types.NamespacedName{Namespace: app.Namespace, Name: app.Status.ReleaseRef}
			if release := releaseByKey[releaseKey]; release != nil {
				input.releases = []*pipelinesv1alpha1.Release{release}
				if validReleaseAssociation(release, app) {
					dependencies.releaseOwners[releaseKey] = appKey
					if release.Status.RolloutRef != "" {
						rolloutKey := types.NamespacedName{Namespace: release.Namespace, Name: release.Status.RolloutRef}
						if rollout := rolloutByKey[rolloutKey]; rollout != nil {
							input.rollouts = []*rolloutsv1alpha1.Rollout{rollout}
							if validRolloutAssociation(rollout, app, release) {
								dependencies.rolloutOwners[rolloutKey] = appKey
							}
						}
					}
				}
			}
		}
		summary, projected := projectApplication(&input)
		result.ProjectionErrorCount += projected.ProjectionErrorCount
		addApplicationMutable(builder, &summary)
	}
	builder.rebuildSearchIndex()
	if err := validateSnapshot(builder); err != nil {
		return nil, projectionDependencies{}, ProjectionResult{}, errors.New("fleet full projection is invalid")
	}
	dependencies.rebuildReverse()
	return builder, dependencies, result, nil
}

func (r *Rebuilder) applyDeltasToSnapshot(
	ctx context.Context,
	base *Snapshot,
	dependencies projectionDependencies,
	deltas []ResourceDelta,
) (ownedSnapshot, projectionDependencies, ProjectionResult, error) {
	editor := newSnapshotEditor(base)
	r.snapshotEditorsCreated++
	dependencyChanges := newDependencyEditor(dependencies)
	result := ProjectionResult{}
	for _, delta := range deltas {
		deltaResult, err := r.applyDeltaToEditor(ctx, editor, dependencyChanges, delta)
		if err != nil {
			return ownedSnapshot{snapshot: base}, dependencies, ProjectionResult{}, err
		}
		result.ProjectionErrorCount += deltaResult.ProjectionErrorCount
	}
	result.Changed = editor.changed
	if !editor.changed {
		return ownedSnapshot{snapshot: base}, dependencyChanges.next, result, nil
	}
	owned, err := editor.seal(base.Generation)
	if err != nil {
		return ownedSnapshot{snapshot: base}, dependencies, ProjectionResult{}, errors.New("fleet delta editor produced an invalid snapshot")
	}
	return owned, dependencyChanges.next, result, nil
}

//nolint:cyclop,funlen,gocognit,gocyclo // each resource kind has an explicit fail-closed delta path.
func (r *Rebuilder) applyDeltaToEditor(
	ctx context.Context,
	editor *snapshotEditor,
	dependencies *dependencyEditor,
	delta ResourceDelta,
) (ProjectionResult, error) {
	delta = normalizeDelta(delta)
	result := ProjectionResult{}

	switch delta.Kind {
	case ResourceApplication:
		projected, err := r.reprojectApplicationDelta(ctx, editor, dependencies, delta.Key)
		if err != nil {
			return ProjectionResult{}, err
		}
		result.ProjectionErrorCount += projected
	case ResourceStage:
		stage, found, err := r.store.GetStage(ctx, delta.Key)
		if err != nil {
			return ProjectionResult{}, safeStoreError(ctx, "stage")
		}
		oldOwner := dependencies.next.stageOwners[delta.Key]
		affected := append([]types.NamespacedName(nil), delta.AffectedApplications...)
		if found {
			newOwner, valid, validationErr := r.validateStageOwner(ctx, stage)
			if validationErr != nil {
				return ProjectionResult{}, validationErr
			}
			if !valid {
				return ProjectionResult{ProjectionErrorCount: 1}, nil
			}
			dependencies.setStage(delta.Key, newOwner)
			affected = append(affected, oldOwner, newOwner)
		} else {
			dependencies.setStage(delta.Key, types.NamespacedName{})
			affected = append(affected, oldOwner)
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, normalizeKeys(affected))
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	case ResourceRelease:
		affected, associationError, err := r.updateReleaseDependency(ctx, dependencies, delta)
		if err != nil {
			return ProjectionResult{}, err
		}
		if associationError {
			return ProjectionResult{ProjectionErrorCount: 1}, nil
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	case ResourceRollout:
		affected, associationError, err := r.updateRolloutDependency(ctx, dependencies, delta)
		if err != nil {
			return ProjectionResult{}, err
		}
		if associationError {
			return ProjectionResult{ProjectionErrorCount: 1}, nil
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	case ResourceAppProject:
		affected := sortedIDs(editor.next.ByProject[delta.Key])
		project, found, err := r.store.GetAppProject(ctx, delta.Key)
		if err != nil {
			return ProjectionResult{}, safeStoreError(ctx, "app project")
		}
		if found {
			editor.upsertProject(ProjectSummary{Identity: objectKey(project)})
		} else {
			editor.deleteProject(delta.Key)
		}
		if r.optionalSourceProjector != nil {
			projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
			if reprojectErr != nil {
				return ProjectionResult{}, reprojectErr
			}
			result.ProjectionErrorCount += projected
		}
	case ResourceRepository:
		affected := sortedIDs(editor.next.ByRepository[delta.Key])
		repository, found, err := r.store.GetRepository(ctx, delta.Key)
		if err != nil {
			return ProjectionResult{}, safeStoreError(ctx, "repository")
		}
		if found {
			summary := projectRepositorySummary(repository)
			if summary.Identity != delta.Key {
				return ProjectionResult{}, errors.New("repository projection identity is invalid")
			}
			editor.upsertRepository(summary)
		} else {
			editor.deleteRepository(delta.Key)
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	case ResourceCluster:
		affected := sortedIDs(editor.next.ByCluster[delta.Key])
		cluster, found, err := r.store.GetCluster(ctx, delta.Key)
		if err != nil {
			return ProjectionResult{}, safeStoreError(ctx, "cluster")
		}
		if found {
			summary := projectClusterSummary(cluster)
			if summary.Identity != delta.Key {
				return ProjectionResult{}, errors.New("cluster projection identity is invalid")
			}
			editor.upsertCluster(summary)
		} else {
			editor.deleteCluster(delta.Key)
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	case ResourceOptionalSource:
		if r.optionalSourceProjector == nil {
			return ProjectionResult{}, errors.New("optional source projector is not configured")
		}
		affected := sortedIDs(editor.next.BySource[delta.Key])
		prototype, prototypeErr := optionalSourcePrototype(r.optionalSourceProjector)
		if prototypeErr != nil {
			return ProjectionResult{}, errors.New("optional source prototype is invalid")
		}
		optionalStore, ok := r.store.(OptionalSourceStore)
		if !ok {
			return ProjectionResult{}, errors.New("optional source store is not configured")
		}
		object, found, err := optionalStore.GetOptionalSource(ctx, prototype, delta.Key)
		if err != nil {
			return ProjectionResult{}, safeStoreError(ctx, "optional source")
		}
		if found {
			objectCopy, copied := copyOptionalSourceObject(object)
			if !copied {
				return ProjectionResult{}, errors.New("optional source object is invalid")
			}
			summary, summaryErr := r.optionalSourceProjector.Summarize(objectCopy)
			if summaryErr != nil || !validSourceSummary(delta.Key, summary) {
				return ProjectionResult{}, errors.New("optional source summary is invalid")
			}
			editor.upsertSource(summary)
		} else {
			editor.deleteSource(delta.Key)
		}
		projected, reprojectErr := r.reprojectApplicationKeys(ctx, editor, dependencies, affected)
		if reprojectErr != nil {
			return ProjectionResult{}, reprojectErr
		}
		result.ProjectionErrorCount += projected
	}
	return result, nil
}

func (r *Rebuilder) reprojectApplicationDelta(
	ctx context.Context,
	editor *snapshotEditor,
	dependencies *dependencyEditor,
	key types.NamespacedName,
) (uint64, error) {
	app, found, err := r.store.GetApplication(ctx, key)
	if err != nil {
		return 0, safeStoreError(ctx, "application")
	}
	if !found {
		dependencies.replaceStages(key, nil)
		dependencies.setReleaseForApplication(key, types.NamespacedName{})
		dependencies.setRolloutForApplication(key, types.NamespacedName{})
		editor.deleteApplication(key)
		return 0, nil
	}
	if objectKey(app) != key {
		return 1, nil
	}

	projectionErrors, err := r.reconcileApplicationDependencies(ctx, dependencies, app)
	if err != nil {
		return 0, err
	}
	input, err := r.loadProjectionInput(ctx, app, dependencies.next, editor.next)
	if err != nil {
		return 0, err
	}
	summary, result := projectApplication(&input)
	projectionErrors += result.ProjectionErrorCount
	editor.upsertApplication(&summary)
	return projectionErrors, nil
}

//nolint:cyclop // stage, release, and rollout dependency chains require distinct cache reads.
func (r *Rebuilder) reconcileApplicationDependencies(
	ctx context.Context,
	dependencies *dependencyEditor,
	app *pipelinesv1alpha1.Application,
) (uint64, error) {
	appKey := objectKey(app)
	ownedStages := dependencies.next.stagesByApplication[appKey]
	stageKeys := make([]types.NamespacedName, 0, len(ownedStages)+len(app.Status.StageRefs))
	for stageKey := range ownedStages {
		stageKeys = append(stageKeys, stageKey)
	}
	for _, stageName := range app.Status.StageRefs {
		if stageName != "" {
			stageKeys = append(stageKeys, types.NamespacedName{Namespace: app.Namespace, Name: stageName})
		}
	}
	desiredStages := make(map[types.NamespacedName]struct{})
	var projectionErrors uint64
	for _, stageKey := range normalizeKeys(stageKeys) {
		stage, found, err := r.store.GetStage(ctx, stageKey)
		if err != nil {
			return 0, safeStoreError(ctx, "stage")
		}
		if !found {
			continue
		}
		if !validStageAssociation(stage, app) {
			projectionErrors++
			continue
		}
		desiredStages[stageKey] = struct{}{}
	}
	dependencies.replaceStages(appKey, desiredStages)

	if app.Status.ReleaseRef == "" {
		dependencies.setReleaseForApplication(appKey, types.NamespacedName{})
		dependencies.setRolloutForApplication(appKey, types.NamespacedName{})
		return projectionErrors, nil
	}
	releaseKey := types.NamespacedName{Namespace: app.Namespace, Name: app.Status.ReleaseRef}
	release, found, err := r.store.GetRelease(ctx, releaseKey)
	if err != nil {
		return 0, safeStoreError(ctx, "release")
	}
	if !found || !validReleaseAssociation(release, app) {
		dependencies.setReleaseForApplication(appKey, types.NamespacedName{})
		dependencies.setRolloutForApplication(appKey, types.NamespacedName{})
		return projectionErrors, nil
	}
	dependencies.setReleaseForApplication(appKey, releaseKey)
	if release.Status.RolloutRef == "" {
		dependencies.setRolloutForApplication(appKey, types.NamespacedName{})
		return projectionErrors, nil
	}
	rolloutKey := types.NamespacedName{Namespace: release.Namespace, Name: release.Status.RolloutRef}
	rollout, rolloutFound, rolloutErr := r.store.GetRollout(ctx, rolloutKey)
	if rolloutErr != nil {
		return 0, safeStoreError(ctx, "rollout")
	}
	if rolloutFound && validRolloutAssociation(rollout, app, release) {
		dependencies.setRolloutForApplication(appKey, rolloutKey)
	} else {
		dependencies.setRolloutForApplication(appKey, types.NamespacedName{})
	}
	return projectionErrors, nil
}

func (r *Rebuilder) validateStageOwner(
	ctx context.Context,
	stage *pipelinesv1alpha1.Stage,
) (types.NamespacedName, bool, error) {
	ownerKey, ok := applicationOwnerKey(stage)
	if !ok {
		return types.NamespacedName{}, false, nil
	}
	app, found, err := r.store.GetApplication(ctx, ownerKey)
	if err != nil {
		return types.NamespacedName{}, false, safeStoreError(ctx, "application")
	}
	if !found || !validStageAssociation(stage, app) {
		return types.NamespacedName{}, false, nil
	}
	return ownerKey, true, nil
}

//nolint:cyclop // release validation reconciles both Application and Rollout owner chains.
func (r *Rebuilder) updateReleaseDependency(
	ctx context.Context,
	dependencies *dependencyEditor,
	delta ResourceDelta,
) ([]types.NamespacedName, bool, error) {
	oldOwner := dependencies.next.releaseOwners[delta.Key]
	affected := append([]types.NamespacedName(nil), delta.AffectedApplications...)
	affected = append(affected, oldOwner)
	release, found, err := r.store.GetRelease(ctx, delta.Key)
	if err != nil {
		return nil, false, safeStoreError(ctx, "release")
	}
	if !found {
		if oldOwner != (types.NamespacedName{}) {
			dependencies.setReleaseForApplication(oldOwner, types.NamespacedName{})
			dependencies.setRolloutForApplication(oldOwner, types.NamespacedName{})
		}
		return normalizeKeys(affected), false, nil
	}

	ownerKey, metadataValid := applicationOwnerKey(release)
	if !metadataValid {
		if oldOwner != (types.NamespacedName{}) || r.anyApplicationReferencesRelease(ctx, delta.AffectedApplications, delta.Key) {
			return nil, true, nil
		}
		return normalizeKeys(affected), false, nil
	}
	app, appFound, appErr := r.store.GetApplication(ctx, ownerKey)
	if appErr != nil {
		return nil, false, safeStoreError(ctx, "application")
	}
	if !appFound || !validApplicationOwnership(release, app) {
		return nil, true, nil
	}
	affected = append(affected, ownerKey)
	if app.Status.ReleaseRef != release.Name {
		if oldOwner != (types.NamespacedName{}) {
			dependencies.setReleaseForApplication(oldOwner, types.NamespacedName{})
			dependencies.setRolloutForApplication(oldOwner, types.NamespacedName{})
		}
		return normalizeKeys(affected), false, nil
	}
	if oldOwner != (types.NamespacedName{}) && oldOwner != ownerKey {
		dependencies.setRolloutForApplication(oldOwner, types.NamespacedName{})
	}
	dependencies.setReleaseForApplication(ownerKey, delta.Key)
	if err := r.reconcileReleaseRolloutDependency(ctx, dependencies, app, release); err != nil {
		return nil, false, err
	}
	return normalizeKeys(affected), false, nil
}

func (r *Rebuilder) reconcileReleaseRolloutDependency(
	ctx context.Context,
	dependencies *dependencyEditor,
	app *pipelinesv1alpha1.Application,
	release *pipelinesv1alpha1.Release,
) error {
	desired := types.NamespacedName{}
	if release.Status.RolloutRef != "" {
		rolloutKey := types.NamespacedName{Namespace: release.Namespace, Name: release.Status.RolloutRef}
		rollout, found, err := r.store.GetRollout(ctx, rolloutKey)
		if err != nil {
			return safeStoreError(ctx, "rollout")
		}
		if found && validRolloutAssociation(rollout, app, release) {
			desired = rolloutKey
		}
	}
	dependencies.setRolloutForApplication(objectKey(app), desired)
	return nil
}

//nolint:cyclop // rollout validation intentionally walks the complete owner chain.
func (r *Rebuilder) updateRolloutDependency(
	ctx context.Context,
	dependencies *dependencyEditor,
	delta ResourceDelta,
) ([]types.NamespacedName, bool, error) {
	oldOwner := dependencies.next.rolloutOwners[delta.Key]
	affected := append([]types.NamespacedName(nil), delta.AffectedApplications...)
	affected = append(affected, oldOwner)
	rollout, found, err := r.store.GetRollout(ctx, delta.Key)
	if err != nil {
		return nil, false, safeStoreError(ctx, "rollout")
	}
	if !found {
		if oldOwner != (types.NamespacedName{}) {
			dependencies.setRolloutForApplication(oldOwner, types.NamespacedName{})
		}
		return normalizeKeys(affected), false, nil
	}

	releaseKey, metadataValid := releaseOwnerKey(rollout)
	if !metadataValid {
		if oldOwner != (types.NamespacedName{}) {
			return nil, true, nil
		}
		return normalizeKeys(affected), false, nil
	}
	release, releaseFound, releaseErr := r.store.GetRelease(ctx, releaseKey)
	if releaseErr != nil {
		return nil, false, safeStoreError(ctx, "release")
	}
	if !releaseFound {
		return nil, true, nil
	}
	appKey, appMetadataValid := applicationOwnerKey(release)
	if !appMetadataValid {
		return nil, true, nil
	}
	app, appFound, appErr := r.store.GetApplication(ctx, appKey)
	if appErr != nil {
		return nil, false, safeStoreError(ctx, "application")
	}
	if !appFound || !validReleaseAssociation(release, app) {
		return nil, true, nil
	}
	affected = append(affected, appKey)
	if release.Status.RolloutRef != rollout.Name {
		if oldOwner != (types.NamespacedName{}) {
			dependencies.setRolloutForApplication(oldOwner, types.NamespacedName{})
		}
		return normalizeKeys(affected), false, nil
	}
	if !validRolloutAssociation(rollout, app, release) {
		return nil, true, nil
	}
	dependencies.setRolloutForApplication(appKey, delta.Key)
	return normalizeKeys(affected), false, nil
}

func (r *Rebuilder) anyApplicationReferencesRelease(
	ctx context.Context,
	keys []types.NamespacedName,
	releaseKey types.NamespacedName,
) bool {
	for _, key := range keys {
		app, found, err := r.store.GetApplication(ctx, key)
		if err == nil && found && app.Namespace == releaseKey.Namespace && app.Status.ReleaseRef == releaseKey.Name {
			return true
		}
	}
	return false
}

func (r *Rebuilder) reprojectApplicationKeys(
	ctx context.Context,
	editor *snapshotEditor,
	dependencies *dependencyEditor,
	keys []types.NamespacedName,
) (uint64, error) {
	var projectionErrors uint64
	for _, key := range normalizeKeys(keys) {
		app, found, err := r.store.GetApplication(ctx, key)
		if err != nil {
			return 0, safeStoreError(ctx, "application")
		}
		if !found {
			dependencies.replaceStages(key, nil)
			dependencies.setReleaseForApplication(key, types.NamespacedName{})
			dependencies.setRolloutForApplication(key, types.NamespacedName{})
			editor.deleteApplication(key)
			continue
		}
		input, inputErr := r.loadProjectionInput(ctx, app, dependencies.next, editor.next)
		if inputErr != nil {
			return 0, inputErr
		}
		summary, result := projectApplication(&input)
		projectionErrors += result.ProjectionErrorCount
		editor.upsertApplication(&summary)
	}
	return projectionErrors, nil
}

//nolint:cyclop // each optional current child is point-read and validated independently.
func (r *Rebuilder) loadProjectionInput(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	dependencies projectionDependencies,
	snapshot *Snapshot,
) (projectionInput, error) {
	appKey := objectKey(app)
	input := projectionInput{
		application:             app,
		repositories:            snapshot.Repositories,
		clusters:                snapshot.Clusters,
		sources:                 snapshot.Sources,
		optionalSourceProjector: r.optionalSourceProjector,
	}
	stageChildren := dependencies.stagesByApplication[appKey]
	stageKeys := make([]types.NamespacedName, 0, len(stageChildren))
	for stageKey := range stageChildren {
		stageKeys = append(stageKeys, stageKey)
	}
	sortNamespacedNames(stageKeys)
	for _, stageKey := range stageKeys {
		stage, found, err := r.store.GetStage(ctx, stageKey)
		if err != nil {
			return projectionInput{}, safeStoreError(ctx, "stage")
		}
		if !found {
			continue
		}
		input.stages = append(input.stages, stage)
	}
	if r.optionalSourceProjector != nil {
		projectKey := declaredProject(app)
		project, found, err := r.store.GetAppProject(ctx, projectKey)
		if err != nil {
			return projectionInput{}, safeStoreError(ctx, "app project")
		}
		if found {
			input.project = project
		}
	}
	if app.Status.ReleaseRef == "" {
		return input, nil
	}
	releaseKey := types.NamespacedName{Namespace: app.Namespace, Name: app.Status.ReleaseRef}
	release, found, err := r.store.GetRelease(ctx, releaseKey)
	if err != nil {
		return projectionInput{}, safeStoreError(ctx, "release")
	}
	if !found {
		return input, nil
	}
	input.releases = []*pipelinesv1alpha1.Release{release}
	if release.Status.RolloutRef == "" {
		return input, nil
	}
	rolloutKey := types.NamespacedName{Namespace: release.Namespace, Name: release.Status.RolloutRef}
	rollout, rolloutFound, rolloutErr := r.store.GetRollout(ctx, rolloutKey)
	if rolloutErr != nil {
		return projectionInput{}, safeStoreError(ctx, "rollout")
	}
	if rolloutFound {
		input.rollouts = []*rolloutsv1alpha1.Rollout{rollout}
	}
	return input, nil
}

func validApplicationOwnership(object metav1.Object, app *pipelinesv1alpha1.Application) bool {
	return object.GetNamespace() == app.Namespace &&
		object.GetLabels()[projectionAppNameLabel] == app.Name &&
		hasExactControllerOwner(
			object.GetOwnerReferences(),
			pipelinesv1alpha1.GroupVersion.String(),
			applicationOwnerKind,
			app.Name,
			app.UID,
		)
}

func applicationOwnerKey(object metav1.Object) (types.NamespacedName, bool) {
	owner, ok := exactControllerMetadata(
		object.GetOwnerReferences(),
		pipelinesv1alpha1.GroupVersion.String(),
		applicationOwnerKind,
	)
	if !ok {
		return types.NamespacedName{}, false
	}
	return types.NamespacedName{Namespace: object.GetNamespace(), Name: owner.Name}, true
}

func releaseOwnerKey(object metav1.Object) (types.NamespacedName, bool) {
	owner, ok := exactControllerMetadata(
		object.GetOwnerReferences(),
		pipelinesv1alpha1.GroupVersion.String(),
		releaseOwnerKind,
	)
	if !ok {
		return types.NamespacedName{}, false
	}
	return types.NamespacedName{Namespace: object.GetNamespace(), Name: owner.Name}, true
}

func exactControllerMetadata(
	owners []metav1.OwnerReference,
	apiVersion, kind string,
) (metav1.OwnerReference, bool) {
	var controller *metav1.OwnerReference
	for i := range owners {
		if owners[i].Controller == nil || !*owners[i].Controller {
			continue
		}
		if controller != nil {
			return metav1.OwnerReference{}, false
		}
		controller = &owners[i]
	}
	if controller == nil || !matchesOwnerAPIVersion(controller.APIVersion, apiVersion) || controller.Kind != kind ||
		controller.Name == "" || controller.UID == "" {
		return metav1.OwnerReference{}, false
	}
	return *controller, true
}

func objectKey(object metav1.Object) types.NamespacedName {
	return types.NamespacedName{Namespace: object.GetNamespace(), Name: object.GetName()}
}

func sortedObjectKeys[V any](objects map[types.NamespacedName]V) []types.NamespacedName {
	keys := make([]types.NamespacedName, 0, len(objects))
	for key := range objects {
		keys = append(keys, key)
	}
	sortNamespacedNames(keys)
	return keys
}

func normalizeKeys(keys []types.NamespacedName) []types.NamespacedName {
	seen := make(map[types.NamespacedName]struct{}, len(keys))
	for _, key := range keys {
		if key.Name != "" {
			seen[key] = struct{}{}
		}
	}
	result := make([]types.NamespacedName, 0, len(seen))
	for key := range seen {
		result = append(result, key)
	}
	sortNamespacedNames(result)
	return result
}

func sortNamespacedNames(keys []types.NamespacedName) {
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Namespace != keys[j].Namespace {
			return keys[i].Namespace < keys[j].Namespace
		}
		return keys[i].Name < keys[j].Name
	})
}
