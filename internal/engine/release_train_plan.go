package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/syncwindow"
)

const (
	// ReleaseTrainPlanningOnlyNotice states the strict non-execution boundary for F28.
	ReleaseTrainPlanningOnlyNotice = "Planning only — this version set carries no execution, approval, atomic deployment, or collective rollback authority. Open each member's workflow individually."
	// ReleaseTrainRollingSyncOwnerNote clarifies that ApplicationSet RollingSync data is owner-supplied read-only context.
	ReleaseTrainRollingSyncOwnerNote = "Owner-supplied ApplicationSet RollingSync context; this plan does not schedule waves or mutate generated children."
	// ApplicationSetOwnerLabelKey matches ApplicationSetReconciler's ownership label.
	ApplicationSetOwnerLabelKey = "applicationset.paprika.io/name"
)

// ReleaseTrainPlanState is the overall review state of a version-set plan.
type ReleaseTrainPlanState string

const (
	ReleaseTrainPlanStateReady       ReleaseTrainPlanState = "ready"
	ReleaseTrainPlanStateNeedsReview ReleaseTrainPlanState = "needs_review"
	ReleaseTrainPlanStateStale       ReleaseTrainPlanState = "stale"
	ReleaseTrainPlanStateBlocked     ReleaseTrainPlanState = "blocked"
)

// ReleaseTrainMemberReadiness is the honest live readiness of one constituent Application.
type ReleaseTrainMemberReadiness string

const (
	MemberReadinessReady            ReleaseTrainMemberReadiness = "ready"
	MemberReadinessVerifying        ReleaseTrainMemberReadiness = "verifying"
	MemberReadinessAwaitingApproval ReleaseTrainMemberReadiness = "awaiting_approval"
	MemberReadinessBlockedByWindow  ReleaseTrainMemberReadiness = "blocked_by_window"
	MemberReadinessBlockedByDep     ReleaseTrainMemberReadiness = "blocked_by_dependency"
	MemberReadinessDrifted          ReleaseTrainMemberReadiness = "drifted"
	MemberReadinessDegraded         ReleaseTrainMemberReadiness = "degraded"
	MemberReadinessFailed           ReleaseTrainMemberReadiness = "failed"
	MemberReadinessUnknown          ReleaseTrainMemberReadiness = "unknown"
)

// CompatibilityStatus classifies a manually declared compatibility assumption.
type CompatibilityStatus string

const (
	CompatibilityCompatible   CompatibilityStatus = "compatible"
	CompatibilityIncompatible CompatibilityStatus = "incompatible"
	CompatibilityUnknown      CompatibilityStatus = "unknown"
)

// DependencySource separates observed controller/promotion edges from declared assumptions.
type DependencySource string

const (
	DependencySourceObservedPromotion     DependencySource = "observed_promotion"
	DependencySourceObservedOwner         DependencySource = "observed_owner"
	DependencySourceDeclaredCompatibility DependencySource = "declared_compatibility"
)

// PinDriftKind categorizes differences between a pinned plan revision and live state.
type PinDriftKind string

const (
	DriftCandidateReplaced PinDriftKind = "candidate_replaced"
	DriftConfigChanged     PinDriftKind = "config_changed"
	DriftOwnerChanged      PinDriftKind = "owner_changed"
	DriftMemberMissing     PinDriftKind = "member_missing"
	DriftMembershipChanged PinDriftKind = "membership_changed"
)

// PinnedTrainMember captures the immutable pinned identity of one Application inside a plan revision.
type PinnedTrainMember struct {
	Namespace        string    `json:"namespace"`
	Name             string    `json:"name"`
	Project          string    `json:"project,omitempty"`
	ApplicationUID   string    `json:"applicationUid,omitempty"`
	ReleaseName      string    `json:"releaseName,omitempty"`
	ReleaseUID       string    `json:"releaseUid,omitempty"`
	Version          string    `json:"version,omitempty"`
	SourceRevision   string    `json:"sourceRevision,omitempty"`
	ImageIdentity    string    `json:"imageIdentity,omitempty"`
	ConfigID         string    `json:"configId,omitempty"`
	TargetConfigHash string    `json:"targetConfigHash,omitempty"`
	TargetLabel      string    `json:"targetLabel,omitempty"`
	OwnerKind        string    `json:"ownerKind,omitempty"`
	OwnerNamespace   string    `json:"ownerNamespace,omitempty"`
	OwnerName        string    `json:"ownerName,omitempty"`
	OwnerController  string    `json:"ownerController,omitempty"`
	ObservedAt       time.Time `json:"observedAt"`
}

// Key returns the canonical namespace/name identifier for a pinned member.
func (m *PinnedTrainMember) Key() string {
	return m.Namespace + "/" + m.Name
}

// DeclaredCompatibilityAssumption captures a manually declared cross-Application compatibility claim.
type DeclaredCompatibilityAssumption struct {
	FromNamespace string              `json:"fromNamespace"`
	FromName      string              `json:"fromName"`
	ToNamespace   string              `json:"toNamespace"`
	ToName        string              `json:"toName"`
	Status        CompatibilityStatus `json:"status"`
	Note          string              `json:"note,omitempty"`
	DeclaredBy    string              `json:"declaredBy,omitempty"`
	DeclaredAt    time.Time           `json:"declaredAt,omitempty"`
}

// ReleaseTrainPlanRecord is the durable project-scoped persisted form of a version-set plan.
type ReleaseTrainPlanRecord struct {
	Namespace                string                            `json:"namespace"`
	Name                     string                            `json:"name"`
	Project                  string                            `json:"project"`
	Revision                 uint32                            `json:"revision"`
	TargetLabel              string                            `json:"targetLabel,omitempty"`
	Description              string                            `json:"description,omitempty"`
	Fingerprint              string                            `json:"fingerprint"`
	Members                  []PinnedTrainMember               `json:"members"`
	CompatibilityAssumptions []DeclaredCompatibilityAssumption `json:"compatibilityAssumptions,omitempty"`
	UpdatedAt                time.Time                         `json:"updatedAt"`
	UpdatedBy                string                            `json:"updatedBy,omitempty"`
	ObservedAt               time.Time                         `json:"observedAt"`
}

// RollingSyncOwnerContext surfaces read-only owner-supplied ApplicationSet RollingSync data.
type RollingSyncOwnerContext struct {
	ApplicationSetNamespace string            `json:"applicationSetNamespace"`
	ApplicationSetName      string            `json:"applicationSetName"`
	StrategyType            string            `json:"strategyType"`
	StepIndex               int32             `json:"stepIndex"`
	TotalSteps              int32             `json:"totalSteps"`
	UnmatchedTrailingBatch  bool              `json:"unmatchedTrailingBatch,omitempty"`
	MatchLabels             map[string]string `json:"matchLabels,omitempty"`
	MaxUpdate               string            `json:"maxUpdate,omitempty"`
	ActiveStep              int32             `json:"activeStep,omitempty"`
	PendingApps             []string          `json:"pendingApps,omitempty"`
	WaitingFor              string            `json:"waitingFor,omitempty"`
	OwnerNote               string            `json:"ownerNote"`
}

// TrainDependencyEdge represents one observed or declared relationship between members.
type TrainDependencyEdge struct {
	FromNamespace       string              `json:"fromNamespace"`
	FromName            string              `json:"fromName"`
	ToNamespace         string              `json:"toNamespace"`
	ToName              string              `json:"toName"`
	Source              DependencySource    `json:"source"`
	CompatibilityStatus CompatibilityStatus `json:"compatibilityStatus,omitempty"`
	Resolved            bool                `json:"resolved"`
	InCycle             bool                `json:"inCycle,omitempty"`
	Note                string              `json:"note,omitempty"`
}

// TrainBlocker describes one constituent or graph-level blocker preventing Ready state.
type TrainBlocker struct {
	Code        string `json:"code"`
	Category    string `json:"category"`
	MemberKey   string `json:"memberKey,omitempty"`
	Summary     string `json:"summary"`
	Detail      string `json:"detail,omitempty"`
	WorkflowURL string `json:"workflowUrl,omitempty"`
}

// PinDriftFinding describes a single pin or membership drift detected against live state.
type PinDriftFinding struct {
	Kind        PinDriftKind `json:"kind"`
	MemberKey   string       `json:"memberKey,omitempty"`
	Field       string       `json:"field,omitempty"`
	PinnedValue string       `json:"pinnedValue,omitempty"`
	LiveValue   string       `json:"liveValue,omitempty"`
	Detail      string       `json:"detail"`
}

// MemberWorkflowLinks holds read-only navigation pointers into existing per-Application workflows.
type MemberWorkflowLinks struct {
	OverviewURL   string `json:"overviewUrl"`
	PromotionURL  string `json:"promotionUrl"`
	PreflightURL  string `json:"preflightUrl"`
	JournalURL    string `json:"journalUrl"`
	OwnerOwnerURL string `json:"ownerUrl,omitempty"`
}

// EvaluatedTrainMember pairs a pinned member snapshot with live readiness, blockers, owner context, and drift.
type EvaluatedTrainMember struct {
	Pinned         PinnedTrainMember           `json:"pinned"`
	Live           *PinnedTrainMember          `json:"live,omitempty"`
	Readiness      ReleaseTrainMemberReadiness `json:"readiness"`
	ReadinessLabel string                      `json:"readinessLabel"`
	Stale          bool                        `json:"stale"`
	Drift          []PinDriftFinding           `json:"drift,omitempty"`
	Blockers       []TrainBlocker              `json:"blockers,omitempty"`
	RollingSync    *RollingSyncOwnerContext    `json:"rollingSync,omitempty"`
	Links          MemberWorkflowLinks         `json:"links"`
}

// ReleaseTrainEvaluation is the complete read-only review result for a pinned or draft version set.
type ReleaseTrainEvaluation struct {
	Record                    ReleaseTrainPlanRecord `json:"record"`
	PlanState                 ReleaseTrainPlanState  `json:"planState"`
	PlanStateLabel            string                 `json:"planStateLabel"`
	PlanStale                 bool                   `json:"planStale"`
	RefreshCreatesNewRevision bool                   `json:"refreshCreatesNewRevision"`
	PrimaryOwnerLabel         string                 `json:"primaryOwnerLabel,omitempty"`
	TargetLabel               string                 `json:"targetLabel,omitempty"`
	Members                   []EvaluatedTrainMember `json:"members"`
	Dependencies              []TrainDependencyEdge  `json:"dependencies,omitempty"`
	PlanBlockers              []TrainBlocker         `json:"planBlockers,omitempty"`
	MembershipDrift           []PinDriftFinding      `json:"membershipDrift,omitempty"`
	ObservedAt                time.Time              `json:"observedAt"`
	PlanningOnlyNotice        string                 `json:"planningOnlyNotice"`
}

// ReleaseTrainEvaluationInput supplies live cluster objects for read-only version-set evaluation.
type ReleaseTrainEvaluationInput struct {
	Plan              ReleaseTrainPlanRecord
	LiveApplications  map[string]*pipelinesv1alpha1.Application
	LiveReleases      map[string]*pipelinesv1alpha1.Release
	LiveAppSets       map[string]*pipelinesv1alpha1.ApplicationSet
	OwnerApplications map[string][]string
	Now               time.Time
}

// BuildPinnedTrainMember captures an immutable pinned snapshot from a live Application,
// optional current Release, and optional owning ApplicationSet.
func BuildPinnedTrainMember(
	app *pipelinesv1alpha1.Application,
	rel *pipelinesv1alpha1.Release,
	ownerSet *pipelinesv1alpha1.ApplicationSet,
	now time.Time,
) PinnedTrainMember {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cfgID, cfgHash := ComputeTargetArtifactConfigHash(app)
	ownerKind, ownerNS, ownerName, ownerCtrl := resolveMemberOwnerMetadata(app, ownerSet)
	relName, relUID := resolveMemberReleaseIdentity(app, rel)
	srcRev := resolveMemberSourceRevision(app, rel)
	imgID := resolveMemberImageIdentity(app, rel)
	version := resolveMemberVersionLabel(app, rel, srcRev)
	targetLabel := resolveMemberTargetLabel(app)

	return PinnedTrainMember{
		Namespace:        app.Namespace,
		Name:             app.Name,
		Project:          app.Spec.Project,
		ApplicationUID:   string(app.UID),
		ReleaseName:      relName,
		ReleaseUID:       relUID,
		Version:          version,
		SourceRevision:   srcRev,
		ImageIdentity:    imgID,
		ConfigID:         cfgID,
		TargetConfigHash: cfgHash,
		TargetLabel:      targetLabel,
		OwnerKind:        ownerKind,
		OwnerNamespace:   ownerNS,
		OwnerName:        ownerName,
		OwnerController:  ownerCtrl,
		ObservedAt:       now.UTC(),
	}
}

// ComputeReleaseTrainFingerprint computes a deterministic content hash over pinned
// member identities and declared compatibility assumptions so unchanged re-saves do
// not needlessly churn revisions while any pin/membership/compatibility change does.
func ComputeReleaseTrainFingerprint(
	members []PinnedTrainMember,
	assumptions []DeclaredCompatibilityAssumption,
) string {
	type fpMember struct {
		Key              string `json:"k"`
		AppUID           string `json:"au"`
		ReleaseName      string `json:"rn"`
		ReleaseUID       string `json:"ru"`
		SourceRevision   string `json:"sr"`
		ImageIdentity    string `json:"im"`
		TargetConfigHash string `json:"ch"`
		OwnerName        string `json:"on"`
		OwnerController  string `json:"oc"`
	}
	type fpCompat struct {
		From   string              `json:"f"`
		To     string              `json:"t"`
		Status CompatibilityStatus `json:"s"`
		Note   string              `json:"n"`
	}
	ms := make([]fpMember, 0, len(members))
	for i := range members {
		m := members[i]
		ms = append(ms, fpMember{
			Key:              m.Key(),
			AppUID:           m.ApplicationUID,
			ReleaseName:      m.ReleaseName,
			ReleaseUID:       m.ReleaseUID,
			SourceRevision:   m.SourceRevision,
			ImageIdentity:    m.ImageIdentity,
			TargetConfigHash: m.TargetConfigHash,
			OwnerName:        m.OwnerName,
			OwnerController:  m.OwnerController,
		})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].Key < ms[j].Key })

	cs := make([]fpCompat, 0, len(assumptions))
	for i := range assumptions {
		a := assumptions[i]
		cs = append(cs, fpCompat{
			From:   a.FromNamespace + "/" + a.FromName,
			To:     a.ToNamespace + "/" + a.ToName,
			Status: a.Status,
			Note:   strings.TrimSpace(a.Note),
		})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].From != cs[j].From {
			return cs[i].From < cs[j].From
		}
		if cs[i].To != cs[j].To {
			return cs[i].To < cs[j].To
		}
		return cs[i].Status < cs[j].Status
	})

	payload, err := json.Marshal(struct {
		Members []fpMember `json:"m"`
		Compat  []fpCompat `json:"c"`
	}{Members: ms, Compat: cs})
	if err != nil {
		payload = []byte(fmt.Sprintf("%v|%v", ms, cs))
	}
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// EvaluateReleaseTrainPlan performs a pure, read-only evaluation of a version-set
// plan against live cluster objects, separating observed promotion/owner edges from
// manually declared compatibility assumptions and detecting pin/membership drift.
func EvaluateReleaseTrainPlan(in *ReleaseTrainEvaluationInput) ReleaseTrainEvaluation {
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	plan := in.Plan
	if plan.Fingerprint == "" {
		plan.Fingerprint = ComputeReleaseTrainFingerprint(plan.Members, plan.CompatibilityAssumptions)
	}

	memberSet := make(map[string]int, len(plan.Members))
	for i := range plan.Members {
		memberSet[plan.Members[i].Key()] = i
	}

	evalMembers := make([]EvaluatedTrainMember, len(plan.Members))
	for i := range plan.Members {
		evalMembers[i] = evaluateSingleTrainMember(&plan.Members[i], in, now)
	}

	edges := collectTrainDependencyEdges(&plan, evalMembers, memberSet, in)
	graphBlockers, memberGraphBlockers := validateTrainDependencyGraph(edges, memberSet)

	for key, blockers := range memberGraphBlockers {
		idx, ok := memberSet[key]
		if !ok {
			continue
		}
		evalMembers[idx].Blockers = append(evalMembers[idx].Blockers, blockers...)
		if evalMembers[idx].Readiness == MemberReadinessReady {
			evalMembers[idx].Readiness = MemberReadinessBlockedByDep
			evalMembers[idx].ReadinessLabel = memberReadinessLabel(MemberReadinessBlockedByDep)
		}
	}

	membershipDrift := detectOwnerMembershipDrift(&plan, memberSet, in)
	planStale := len(membershipDrift) > 0
	for i := range evalMembers {
		if evalMembers[i].Stale {
			planStale = true
		}
	}

	planState := deriveOverallPlanState(evalMembers, graphBlockers, planStale)
	primaryOwner := derivePrimaryOwnerLabel(evalMembers)
	targetLabel := derivePlanTargetLabel(plan.TargetLabel, evalMembers)

	return ReleaseTrainEvaluation{
		Record:                    plan,
		PlanState:                 planState,
		PlanStateLabel:            planStateLabel(planState),
		PlanStale:                 planStale,
		RefreshCreatesNewRevision: planStale,
		PrimaryOwnerLabel:         primaryOwner,
		TargetLabel:               targetLabel,
		Members:                   evalMembers,
		Dependencies:              edges,
		PlanBlockers:              graphBlockers,
		MembershipDrift:           membershipDrift,
		ObservedAt:                now,
		PlanningOnlyNotice:        ReleaseTrainPlanningOnlyNotice,
	}
}

func evaluateSingleTrainMember(
	pinned *PinnedTrainMember,
	in *ReleaseTrainEvaluationInput,
	now time.Time,
) EvaluatedTrainMember {
	key := pinned.Key()
	links := buildMemberWorkflowLinks(pinned)
	liveApp := in.LiveApplications[key]
	if liveApp == nil {
		return evaluateMissingTrainMember(pinned, &links)
	}

	liveRel := findLiveMemberRelease(liveApp, in.LiveReleases)
	ownerSet := findMemberOwnerSet(liveApp, in.LiveAppSets)
	liveSnap := BuildPinnedTrainMember(liveApp, liveRel, ownerSet, now)
	rollingCtx := buildRollingSyncOwnerContext(liveApp, ownerSet)
	if rollingCtx != nil {
		links.OwnerOwnerURL = fmt.Sprintf(
			"/dashboard/applicationsets/detail/?namespace=%s&name=%s",
			rollingCtx.ApplicationSetNamespace, rollingCtx.ApplicationSetName,
		)
	}

	drift := comparePinnedVsLiveMember(pinned, &liveSnap)
	readiness, blockers := evaluateMemberLiveReadiness(liveApp, liveRel, rollingCtx, &links, now)
	if len(drift) > 0 && readiness == MemberReadinessReady {
		readiness = MemberReadinessDrifted
	}

	return EvaluatedTrainMember{
		Pinned:         *pinned,
		Live:           &liveSnap,
		Readiness:      readiness,
		ReadinessLabel: memberReadinessLabel(readiness),
		Stale:          len(drift) > 0,
		Drift:          drift,
		Blockers:       blockers,
		RollingSync:    rollingCtx,
		Links:          links,
	}
}

func evaluateMissingTrainMember(pinned *PinnedTrainMember, links *MemberWorkflowLinks) EvaluatedTrainMember {
	key := pinned.Key()
	drift := []PinDriftFinding{{
		Kind:        DriftMemberMissing,
		MemberKey:   key,
		Field:       "application",
		PinnedValue: pinned.ApplicationUID,
		LiveValue:   "missing",
		Detail:      fmt.Sprintf("Pinned Application %s was not found in the live cluster.", key),
	}}
	blockers := []TrainBlocker{{
		Code:        "member_missing",
		Category:    "drift",
		MemberKey:   key,
		Summary:     "Application missing",
		Detail:      fmt.Sprintf("Pinned Application %s is no longer present; refresh the version set to remove or replace it.", key),
		WorkflowURL: links.OverviewURL,
	}}
	return EvaluatedTrainMember{
		Pinned:         *pinned,
		Readiness:      MemberReadinessUnknown,
		ReadinessLabel: memberReadinessLabel(MemberReadinessUnknown),
		Stale:          true,
		Drift:          drift,
		Blockers:       blockers,
		Links:          *links,
	}
}

func comparePinnedVsLiveMember(pinned, live *PinnedTrainMember) []PinDriftFinding {
	key := pinned.Key()
	findings := appendCandidateIdentityDrift(nil, key, pinned, live)
	findings = appendConfigAndOwnerDrift(findings, key, pinned, live)
	return findings
}

func appendCandidateIdentityDrift(findings []PinDriftFinding, key string, pinned, live *PinnedTrainMember) []PinDriftFinding {
	if pinned.ApplicationUID != "" && live.ApplicationUID != "" && pinned.ApplicationUID != live.ApplicationUID {
		findings = append(findings, PinDriftFinding{
			Kind: DriftCandidateReplaced, MemberKey: key, Field: "applicationUid",
			PinnedValue: pinned.ApplicationUID, LiveValue: live.ApplicationUID,
			Detail: "Application UID changed since this plan revision was pinned.",
		})
	}
	if releasePinChanged(pinned, live) {
		findings = append(findings, PinDriftFinding{
			Kind: DriftCandidateReplaced, MemberKey: key, Field: "release",
			PinnedValue: formatReleasePin(pinned.ReleaseName, pinned.ReleaseUID),
			LiveValue:   formatReleasePin(live.ReleaseName, live.ReleaseUID),
			Detail:      "Live Release candidate changed since this plan revision was pinned.",
		})
	}
	if nonEmptyDiffers(pinned.SourceRevision, live.SourceRevision) {
		findings = append(findings, PinDriftFinding{
			Kind: DriftCandidateReplaced, MemberKey: key, Field: "sourceRevision",
			PinnedValue: pinned.SourceRevision, LiveValue: live.SourceRevision,
			Detail: "Source revision changed since this plan revision was pinned.",
		})
	}
	if nonEmptyDiffers(pinned.ImageIdentity, live.ImageIdentity) {
		findings = append(findings, PinDriftFinding{
			Kind: DriftCandidateReplaced, MemberKey: key, Field: "imageIdentity",
			PinnedValue: pinned.ImageIdentity, LiveValue: live.ImageIdentity,
			Detail: "Image identity changed since this plan revision was pinned.",
		})
	}
	return findings
}

func appendConfigAndOwnerDrift(findings []PinDriftFinding, key string, pinned, live *PinnedTrainMember) []PinDriftFinding {
	if nonEmptyDiffers(pinned.TargetConfigHash, live.TargetConfigHash) {
		findings = append(findings, PinDriftFinding{
			Kind: DriftConfigChanged, MemberKey: key, Field: "targetConfigHash",
			PinnedValue: pinned.ConfigID, LiveValue: live.ConfigID,
			Detail: "Desired target configuration changed since this plan revision was pinned.",
		})
	}
	if pinned.OwnerName != live.OwnerName || pinned.OwnerController != live.OwnerController {
		findings = append(findings, PinDriftFinding{
			Kind: DriftOwnerChanged, MemberKey: key, Field: "owner",
			PinnedValue: formatOwnerDisplay(pinned.OwnerName, pinned.OwnerController),
			LiveValue:   formatOwnerDisplay(live.OwnerName, live.OwnerController),
			Detail:      "Owning ApplicationSet or strategy changed since this plan revision was pinned.",
		})
	}
	return findings
}

func releasePinChanged(pinned, live *PinnedTrainMember) bool {
	if pinned.ReleaseName != live.ReleaseName {
		return true
	}
	return nonEmptyDiffers(pinned.ReleaseUID, live.ReleaseUID)
}

func nonEmptyDiffers(a, b string) bool {
	return a != "" && b != "" && a != b
}

func evaluateMemberLiveReadiness(
	app *pipelinesv1alpha1.Application,
	rel *pipelinesv1alpha1.Release,
	rollingCtx *RollingSyncOwnerContext,
	links *MemberWorkflowLinks,
	now time.Time,
) (readiness ReleaseTrainMemberReadiness, blockers []TrainBlocker) {
	key := app.Namespace + "/" + app.Name
	blockers = collectSyncWindowBlockers(app, key, links.OverviewURL, now)
	phaseReadiness, phaseBlockers := classifyMemberPhase(app, rel, key, links)
	blockers = append(blockers, phaseBlockers...)
	if rollingCtx != nil && rollingCtx.WaitingFor != "" && rollingCtx.WaitingFor != app.Name {
		blockers = append(blockers, TrainBlocker{
			Code:        "rollingsync_gated",
			Category:    "owner_rollingsync",
			MemberKey:   key,
			Summary:     "Owner RollingSync waiting on " + rollingCtx.WaitingFor,
			Detail:      fmt.Sprintf("ApplicationSet %s step %d is currently gated on %s.", rollingCtx.ApplicationSetName, rollingCtx.ActiveStep, rollingCtx.WaitingFor),
			WorkflowURL: links.OwnerOwnerURL,
		})
	}

	if hasSyncWindowBlocker(blockers) {
		return MemberReadinessBlockedByWindow, blockers
	}
	if phaseReadiness != MemberReadinessReady {
		return phaseReadiness, blockers
	}
	if len(blockers) > 0 {
		return MemberReadinessBlockedByDep, blockers
	}
	return MemberReadinessReady, nil
}

func collectSyncWindowBlockers(
	app *pipelinesv1alpha1.Application,
	key, overviewURL string,
	now time.Time,
) []TrainBlocker {
	if len(app.Spec.SyncWindows) == 0 {
		return nil
	}
	stage := resolveMemberTargetStage(app)
	opts := syncwindow.ExplainOptions{Now: now, Stage: stage}
	exp := syncwindow.NewEvaluator().Explain(app.Spec.SyncWindows, &opts)
	if exp.Current.Allowed {
		return nil
	}
	return []TrainBlocker{{
		Code:        "sync_window_blocked",
		Category:    "sync_window",
		MemberKey:   key,
		Summary:     "Blocked by window",
		Detail:      exp.Current.Reason,
		WorkflowURL: overviewURL,
	}}
}

func classifyMemberPhase(
	app *pipelinesv1alpha1.Application,
	rel *pipelinesv1alpha1.Release,
	key string,
	links *MemberWorkflowLinks,
) (ReleaseTrainMemberReadiness, []TrainBlocker) {
	if app.Status.Promotion != nil {
		if r, b, handled := classifyPromotionPhase(app.Status.Promotion, key, links.PromotionURL); handled {
			return r, b
		}
	}
	if rel != nil {
		if r, b, handled := classifyReleasePhase(rel, key, links.JournalURL); handled {
			return r, b
		}
	}
	return classifyApplicationPhase(app, key, links.OverviewURL)
}

func classifyPromotionPhase(
	promo *pipelinesv1alpha1.ApplicationPromotionStatus,
	key, promoURL string,
) (ReleaseTrainMemberReadiness, []TrainBlocker, bool) {
	switch promo.Phase {
	case "Verifying":
		return MemberReadinessVerifying, []TrainBlocker{{
			Code: "promotion_verifying", Category: "verification", MemberKey: key,
			Summary: "Verifying candidate", Detail: firstNonEmptyStr(promo.Message, "Promotion verification pipeline or gates are still running."),
			WorkflowURL: promoURL,
		}}, true
	case "AwaitingApproval":
		return MemberReadinessAwaitingApproval, []TrainBlocker{{
			Code: "promotion_awaiting_approval", Category: "approval", MemberKey: key,
			Summary: "Awaiting approval", Detail: firstNonEmptyStr(promo.Message, "Candidate requires explicit approval in the member's Promotion workflow."),
			WorkflowURL: promoURL,
		}}, true
	case "Failed":
		return MemberReadinessFailed, []TrainBlocker{{
			Code: "promotion_failed", Category: "verification", MemberKey: key,
			Summary: "Promotion verification failed", Detail: firstNonEmptyStr(promo.Message, "Candidate failed promotion verification."),
			WorkflowURL: promoURL,
		}}, true
	default:
		return MemberReadinessReady, nil, false
	}
}

func classifyReleasePhase(
	rel *pipelinesv1alpha1.Release,
	key, journalURL string,
) (ReleaseTrainMemberReadiness, []TrainBlocker, bool) {
	switch rel.Status.Phase {
	case pipelinesv1alpha1.ReleaseVerifying, pipelinesv1alpha1.ReleasePromoting, pipelinesv1alpha1.ReleaseCanarying:
		return MemberReadinessVerifying, []TrainBlocker{{
			Code: "release_in_progress", Category: "release", MemberKey: key,
			Summary: fmt.Sprintf("Release %s is %s", rel.Name, rel.Status.Phase),
			Detail:  "Active release has not reached Complete state.", WorkflowURL: journalURL,
		}}, true
	case pipelinesv1alpha1.ReleaseAwaitingApproval:
		return MemberReadinessAwaitingApproval, []TrainBlocker{{
			Code: "release_awaiting_approval", Category: "approval", MemberKey: key,
			Summary: "Release awaiting approval", Detail: fmt.Sprintf("Release %s requires approval in the member workflow.", rel.Name),
			WorkflowURL: journalURL,
		}}, true
	case pipelinesv1alpha1.ReleaseFailed:
		return MemberReadinessFailed, []TrainBlocker{{
			Code: "release_failed", Category: "release", MemberKey: key,
			Summary: "Release failed", Detail: fmt.Sprintf("Release %s is in Failed phase.", rel.Name),
			WorkflowURL: journalURL,
		}}, true
	case pipelinesv1alpha1.ReleasePending,
		pipelinesv1alpha1.ReleaseComplete,
		pipelinesv1alpha1.ReleaseRolledBack,
		pipelinesv1alpha1.ReleaseSuperseded:
		return MemberReadinessReady, nil, false
	default:
		return MemberReadinessReady, nil, false
	}
}

func classifyApplicationPhase(
	app *pipelinesv1alpha1.Application,
	key, overviewURL string,
) (ReleaseTrainMemberReadiness, []TrainBlocker) {
	switch app.Status.Phase {
	case pipelinesv1alpha1.ApplicationHealthy:
		return MemberReadinessReady, nil
	case pipelinesv1alpha1.ApplicationPending,
		pipelinesv1alpha1.ApplicationBuilding,
		pipelinesv1alpha1.ApplicationPromoting,
		pipelinesv1alpha1.ApplicationCanarying,
		pipelinesv1alpha1.ApplicationVerifying:
		return MemberReadinessVerifying, []TrainBlocker{{
			Code: "app_progressing", Category: "health", MemberKey: key,
			Summary: fmt.Sprintf("Application %s", app.Status.Phase),
			Detail:  "Application is still reconciling or verifying live state.", WorkflowURL: overviewURL,
		}}
	case pipelinesv1alpha1.ApplicationDegraded:
		return MemberReadinessDegraded, []TrainBlocker{{
			Code: "app_degraded", Category: "health", MemberKey: key,
			Summary: "Application degraded", Detail: "Application reports Degraded health.", WorkflowURL: overviewURL,
		}}
	case pipelinesv1alpha1.ApplicationFailed, pipelinesv1alpha1.ApplicationRolledBack:
		return MemberReadinessFailed, []TrainBlocker{{
			Code: "app_failed", Category: "health", MemberKey: key,
			Summary: fmt.Sprintf("Application %s", app.Status.Phase),
			Detail:  "Application requires recovery before inclusion in a ready set.", WorkflowURL: overviewURL,
		}}
	default:
		return MemberReadinessUnknown, []TrainBlocker{{
			Code: "app_phase_unknown", Category: "health", MemberKey: key,
			Summary: "Readiness unknown", Detail: "Application has not reported a Healthy phase.", WorkflowURL: overviewURL,
		}}
	}
}

func collectTrainDependencyEdges(
	plan *ReleaseTrainPlanRecord,
	members []EvaluatedTrainMember,
	memberSet map[string]int,
	in *ReleaseTrainEvaluationInput,
) []TrainDependencyEdge {
	edges := make([]TrainDependencyEdge, 0, len(plan.CompatibilityAssumptions))
	for i := range members {
		edges = append(edges, observedPromotionEdges(&members[i], memberSet, in)...)
	}
	edges = append(edges, observedOwnerRollingSyncEdges(members)...)
	for i := range plan.CompatibilityAssumptions {
		a := plan.CompatibilityAssumptions[i]
		_, fromInPlan := memberSet[a.FromNamespace+"/"+a.FromName]
		_, toInPlan := memberSet[a.ToNamespace+"/"+a.ToName]
		_, fromLive := in.LiveApplications[a.FromNamespace+"/"+a.FromName]
		_, toLive := in.LiveApplications[a.ToNamespace+"/"+a.ToName]
		resolved := fromInPlan && toInPlan && fromLive && toLive
		status := a.Status
		if status == "" {
			status = CompatibilityUnknown
		}
		edges = append(edges, TrainDependencyEdge{
			FromNamespace:       a.FromNamespace,
			FromName:            a.FromName,
			ToNamespace:         a.ToNamespace,
			ToName:              a.ToName,
			Source:              DependencySourceDeclaredCompatibility,
			CompatibilityStatus: status,
			Resolved:            resolved,
			Note:                a.Note,
		})
	}
	return edges
}

func observedPromotionEdges(
	member *EvaluatedTrainMember,
	memberSet map[string]int,
	in *ReleaseTrainEvaluationInput,
) []TrainDependencyEdge {
	liveApp := in.LiveApplications[member.Pinned.Key()]
	if liveApp == nil || liveApp.Spec.Trigger == nil ||
		liveApp.Spec.Trigger.Type != pipelinesv1alpha1.ApplicationTriggerPromotion ||
		liveApp.Spec.Trigger.From == nil {
		return nil
	}
	upNS := firstNonEmptyStr(liveApp.Spec.Trigger.From.Namespace, liveApp.Namespace)
	upName := liveApp.Spec.Trigger.From.Name
	upKey := upNS + "/" + upName
	_, inLive := in.LiveApplications[upKey]
	_, inPlan := memberSet[upKey]
	note := "Observed spec.trigger.from promotion upstream"
	if !inLive {
		note = fmt.Sprintf("Upstream promotion source %s not found", upKey)
	} else if !inPlan {
		note = fmt.Sprintf("Observed upstream promotion source %s (outside this version set)", upKey)
	}
	return []TrainDependencyEdge{{
		FromNamespace: member.Pinned.Namespace,
		FromName:      member.Pinned.Name,
		ToNamespace:   upNS,
		ToName:        upName,
		Source:        DependencySourceObservedPromotion,
		Resolved:      inLive,
		Note:          note,
	}}
}

func observedOwnerRollingSyncEdges(members []EvaluatedTrainMember) []TrainDependencyEdge {
	var edges []TrainDependencyEdge
	for i := range members {
		ri := members[i].RollingSync
		if ri == nil || ri.StrategyType != "RollingSync" {
			continue
		}
		for j := range members {
			rj := members[j].RollingSync
			if rj == nil || rj.StrategyType != "RollingSync" {
				continue
			}
			if ri.ApplicationSetNamespace != rj.ApplicationSetNamespace || ri.ApplicationSetName != rj.ApplicationSetName {
				continue
			}
			if ri.StepIndex > rj.StepIndex {
				edges = append(edges, TrainDependencyEdge{
					FromNamespace: members[i].Pinned.Namespace,
					FromName:      members[i].Pinned.Name,
					ToNamespace:   members[j].Pinned.Namespace,
					ToName:        members[j].Pinned.Name,
					Source:        DependencySourceObservedOwner,
					Resolved:      true,
					Note:          fmt.Sprintf("Owner %s RollingSync step %d follows step %d", ri.ApplicationSetName, ri.StepIndex, rj.StepIndex),
				})
			}
		}
	}
	return edges
}

func validateTrainDependencyGraph(
	edges []TrainDependencyEdge,
	memberSet map[string]int,
) (planBlockers []TrainBlocker, perMember map[string][]TrainBlocker) {
	perMember = make(map[string][]TrainBlocker)
	cycleNodes := detectDependencyCycles(edges)

	for i := range edges {
		e := &edges[i]
		fromKey := e.FromNamespace + "/" + e.FromName
		toKey := e.ToNamespace + "/" + e.ToName
		if cycleNodes[fromKey] && cycleNodes[toKey] {
			e.InCycle = true
		}
		validateSingleEdge(e, fromKey, toKey, memberSet, &planBlockers, perMember)
	}

	if len(cycleNodes) > 0 {
		sortedNodes := slices.Collect(maps.Keys(cycleNodes))
		sort.Strings(sortedNodes)
		b := TrainBlocker{
			Code:     "dependency_cycle",
			Category: "dependency",
			Summary:  "Dependency cycle detected",
			Detail:   fmt.Sprintf("Cycle across %s prevents Ready status.", strings.Join(sortedNodes, " -> ")),
		}
		planBlockers = append(planBlockers, b)
		for _, node := range sortedNodes {
			if _, ok := memberSet[node]; ok {
				mb := b
				mb.MemberKey = node
				perMember[node] = append(perMember[node], mb)
			}
		}
	}
	return planBlockers, perMember
}

func validateSingleEdge(
	e *TrainDependencyEdge,
	fromKey, toKey string,
	memberSet map[string]int,
	planBlockers *[]TrainBlocker,
	perMember map[string][]TrainBlocker,
) {
	if !e.Resolved {
		b := TrainBlocker{
			Code:      "unresolved_dependency",
			Category:  "dependency",
			MemberKey: fromKey,
			Summary:   fmt.Sprintf("Unresolved reference %s -> %s", fromKey, toKey),
			Detail:    firstNonEmptyStr(e.Note, "Referenced Application could not be resolved; unresolved references never become Ready."),
		}
		*planBlockers = append(*planBlockers, b)
		recordMemberBlockerIfInPlan(fromKey, &b, memberSet, perMember)
		recordMemberBlockerIfInPlan(toKey, &b, memberSet, perMember)
	}
	if e.Source != DependencySourceDeclaredCompatibility {
		return
	}
	switch e.CompatibilityStatus {
	case CompatibilityUnknown:
		b := TrainBlocker{
			Code:      "compatibility_unknown",
			Category:  "compatibility",
			MemberKey: fromKey,
			Summary:   fmt.Sprintf("Unknown compatibility (%s <-> %s)", e.FromName, e.ToName),
			Detail:    firstNonEmptyStr(e.Note, "Declared compatibility is marked unknown and cannot be treated as Ready."),
		}
		*planBlockers = append(*planBlockers, b)
		recordMemberBlockerIfInPlan(fromKey, &b, memberSet, perMember)
		recordMemberBlockerIfInPlan(toKey, &b, memberSet, perMember)
	case CompatibilityIncompatible:
		b := TrainBlocker{
			Code:      "compatibility_incompatible",
			Category:  "compatibility",
			MemberKey: fromKey,
			Summary:   fmt.Sprintf("Incompatible assumption (%s <-> %s)", e.FromName, e.ToName),
			Detail:    firstNonEmptyStr(e.Note, "Declared compatibility assumption marks these versions incompatible."),
		}
		*planBlockers = append(*planBlockers, b)
		recordMemberBlockerIfInPlan(fromKey, &b, memberSet, perMember)
		recordMemberBlockerIfInPlan(toKey, &b, memberSet, perMember)
	case CompatibilityCompatible:
		// Declared compatible assumption adds no blocker when resolved & acyclic.
	}
}

func recordMemberBlockerIfInPlan(key string, b *TrainBlocker, memberSet map[string]int, perMember map[string][]TrainBlocker) {
	if b == nil {
		return
	}
	if _, ok := memberSet[key]; ok {
		mb := *b
		mb.MemberKey = key
		perMember[key] = append(perMember[key], mb)
	}
}

func detectDependencyCycles(edges []TrainDependencyEdge) map[string]bool {
	adj := make(map[string][]string)
	for i := range edges {
		from := edges[i].FromNamespace + "/" + edges[i].FromName
		to := edges[i].ToNamespace + "/" + edges[i].ToName
		adj[from] = append(adj[from], to)
	}
	state := make(map[string]int) // 0=unvisited, 1=visiting, 2=done
	inCycle := make(map[string]bool)
	var stack []string
	var dfs func(string)
	dfs = func(u string) {
		state[u] = 1
		stack = append(stack, u)
		for _, v := range adj[u] {
			switch state[v] {
			case 1:
				markCycleStack(stack, v, inCycle)
			case 0:
				dfs(v)
			}
		}
		stack = stack[:len(stack)-1]
		state[u] = 2
	}
	nodes := slices.Collect(maps.Keys(adj))
	sort.Strings(nodes)
	for _, n := range nodes {
		if state[n] == 0 {
			dfs(n)
		}
	}
	return inCycle
}

func markCycleStack(stack []string, target string, inCycle map[string]bool) {
	for i := len(stack) - 1; i >= 0; i-- {
		inCycle[stack[i]] = true
		if stack[i] == target {
			return
		}
	}
}

func detectOwnerMembershipDrift(
	plan *ReleaseTrainPlanRecord,
	memberSet map[string]int,
	in *ReleaseTrainEvaluationInput,
) []PinDriftFinding {
	if len(in.OwnerApplications) == 0 {
		return nil
	}
	ownersSeen := make(map[string]struct{})
	for i := range plan.Members {
		m := plan.Members[i]
		if m.OwnerKind == "ApplicationSet" && m.OwnerName != "" {
			ownersSeen[firstNonEmptyStr(m.OwnerNamespace, m.Namespace)+"/"+m.OwnerName] = struct{}{}
		}
	}
	var findings []PinDriftFinding
	ownerKeys := slices.Collect(maps.Keys(ownersSeen))
	sort.Strings(ownerKeys)
	for _, ownerKey := range ownerKeys {
		ownedApps := in.OwnerApplications[ownerKey]
		for _, appKey := range ownedApps {
			if _, ok := memberSet[appKey]; !ok {
				findings = append(findings, PinDriftFinding{
					Kind:        DriftMembershipChanged,
					MemberKey:   appKey,
					Field:       "membership",
					PinnedValue: "not pinned",
					LiveValue:   appKey,
					Detail:      fmt.Sprintf("ApplicationSet %s now owns %s, which is not pinned in this revision.", ownerKey, appKey),
				})
			}
		}
	}
	return findings
}

func buildRollingSyncOwnerContext(
	app *pipelinesv1alpha1.Application,
	ownerSet *pipelinesv1alpha1.ApplicationSet,
) *RollingSyncOwnerContext {
	if ownerSet == nil {
		return nil
	}
	strategyType := resolveAppSetStrategyType(ownerSet)
	ctx := &RollingSyncOwnerContext{
		ApplicationSetNamespace: ownerSet.Namespace,
		ApplicationSetName:      ownerSet.Name,
		StrategyType:            strategyType,
		OwnerNote:               ReleaseTrainRollingSyncOwnerNote,
	}
	if strategyType == "RollingSync" && ownerSet.Spec.Strategy != nil && ownerSet.Spec.Strategy.RollingSync != nil {
		populateRollingSyncStepContext(ctx, app.Labels, ownerSet.Spec.Strategy.RollingSync.Steps)
	}
	if ownerSet.Status.RollingSync != nil {
		ctx.ActiveStep = safeInt32Train(ownerSet.Status.RollingSync.Step)
		ctx.PendingApps = slices.Clone(ownerSet.Status.RollingSync.Pending)
		ctx.WaitingFor = ownerSet.Status.RollingSync.WaitingFor
	}
	return ctx
}

func resolveAppSetStrategyType(ownerSet *pipelinesv1alpha1.ApplicationSet) string {
	if ownerSet.Spec.Strategy != nil && ownerSet.Spec.Strategy.Type != "" {
		return ownerSet.Spec.Strategy.Type
	}
	return "All"
}

func populateRollingSyncStepContext(
	ctx *RollingSyncOwnerContext,
	appLabels map[string]string,
	steps []pipelinesv1alpha1.RollingSyncStep,
) {
	ctx.TotalSteps = safeInt32Train(len(steps))
	for i := range steps {
		if !rollingSyncLabelsMatch(appLabels, steps[i].MatchLabels) {
			continue
		}
		ctx.StepIndex = safeInt32Train(i + 1)
		ctx.MatchLabels = maps.Clone(steps[i].MatchLabels)
		if steps[i].MaxUpdate != nil {
			ctx.MaxUpdate = steps[i].MaxUpdate.String()
		} else {
			ctx.MaxUpdate = "100%"
		}
		return
	}
	ctx.StepIndex = safeInt32Train(len(steps) + 1)
	ctx.UnmatchedTrailingBatch = true
	ctx.MaxUpdate = "100%"
}

func rollingSyncLabelsMatch(appLabels, matchLabels map[string]string) bool {
	for k, v := range matchLabels {
		if appLabels[k] != v {
			return false
		}
	}
	return true
}

func deriveOverallPlanState(
	members []EvaluatedTrainMember,
	planBlockers []TrainBlocker,
	planStale bool,
) ReleaseTrainPlanState {
	if len(members) == 0 {
		return ReleaseTrainPlanStateNeedsReview
	}
	if hasHardPlanBlocker(planBlockers) {
		return ReleaseTrainPlanStateBlocked
	}
	if planStale {
		return ReleaseTrainPlanStateStale
	}
	allReady := true
	for i := range members {
		if members[i].Readiness != MemberReadinessReady || len(members[i].Blockers) > 0 {
			allReady = false
			break
		}
	}
	if allReady {
		return ReleaseTrainPlanStateReady
	}
	return ReleaseTrainPlanStateNeedsReview
}

func hasHardPlanBlocker(blockers []TrainBlocker) bool {
	for i := range blockers {
		switch blockers[i].Code {
		case "dependency_cycle", "unresolved_dependency", "compatibility_incompatible":
			return true
		}
	}
	return false
}

func derivePrimaryOwnerLabel(members []EvaluatedTrainMember) string {
	seen := make(map[string]struct{})
	var labels []string
	for i := range members {
		p := members[i].Pinned
		if p.OwnerName == "" {
			continue
		}
		lbl := formatOwnerDisplay(p.OwnerName, p.OwnerController)
		if _, ok := seen[lbl]; !ok {
			seen[lbl] = struct{}{}
			labels = append(labels, lbl)
		}
	}
	sort.Strings(labels)
	return strings.Join(labels, ", ")
}

func derivePlanTargetLabel(explicit string, members []EvaluatedTrainMember) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	seen := make(map[string]struct{})
	var targets []string
	for i := range members {
		t := strings.TrimSpace(members[i].Pinned.TargetLabel)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; !ok {
			seen[t] = struct{}{}
			targets = append(targets, t)
		}
	}
	sort.Strings(targets)
	return strings.Join(targets, ", ")
}

func resolveMemberOwnerMetadata(
	app *pipelinesv1alpha1.Application,
	ownerSet *pipelinesv1alpha1.ApplicationSet,
) (kind, ns, name, controller string) {
	if ownerSet != nil {
		ctrl := "All"
		if ownerSet.Spec.Strategy != nil && ownerSet.Spec.Strategy.Type != "" {
			ctrl = ownerSet.Spec.Strategy.Type
		}
		return "ApplicationSet", ownerSet.Namespace, ownerSet.Name, ctrl
	}
	for _, ref := range app.OwnerReferences {
		if ref.Kind == "ApplicationSet" {
			return "ApplicationSet", app.Namespace, ref.Name, ""
		}
	}
	if lbl := strings.TrimSpace(app.Labels[ApplicationSetOwnerLabelKey]); lbl != "" {
		return "ApplicationSet", app.Namespace, lbl, ""
	}
	return "Standalone", "", "", ""
}

func resolveMemberReleaseIdentity(app *pipelinesv1alpha1.Application, rel *pipelinesv1alpha1.Release) (name, uid string) {
	if rel != nil {
		return rel.Name, string(rel.UID)
	}
	if app.Status.Promotion != nil && app.Status.Promotion.SourceRelease != "" {
		return app.Status.Promotion.SourceRelease, app.Status.Promotion.SourceReleaseUID
	}
	if app.Status.DeploymentObservation != nil && app.Status.DeploymentObservation.Release != "" {
		return app.Status.DeploymentObservation.Release, app.Status.DeploymentObservation.ReleaseUID
	}
	return app.Status.ReleaseRef, ""
}

func resolveMemberSourceRevision(app *pipelinesv1alpha1.Application, rel *pipelinesv1alpha1.Release) string {
	if rev := artifactSourceRevision(rel, app); rev != "" {
		return rev
	}
	if app.Status.Promotion != nil && app.Status.Promotion.Revision != "" {
		return app.Status.Promotion.Revision
	}
	if app.Status.DeploymentObservation != nil && app.Status.DeploymentObservation.Revision != "" {
		return app.Status.DeploymentObservation.Revision
	}
	return firstNonEmptyStr(app.Status.SourceRevision, app.Status.Revision, app.Spec.Source.Revision)
}

func artifactSourceRevision(rel *pipelinesv1alpha1.Release, app *pipelinesv1alpha1.Application) string {
	if rel != nil && rel.Spec.ManifestSource != nil && rel.Spec.ManifestSource.Artifact != nil {
		if rel.Spec.ManifestSource.Artifact.Revision != "" {
			return rel.Spec.ManifestSource.Artifact.Revision
		}
	}
	if app.Spec.Source.Inline != nil && app.Spec.Source.Inline.Artifact != nil {
		return app.Spec.Source.Inline.Artifact.Revision
	}
	return ""
}

func resolveMemberImageIdentity(app *pipelinesv1alpha1.Application, rel *pipelinesv1alpha1.Release) string {
	if rel != nil && rel.Spec.ManifestSource != nil && rel.Spec.ManifestSource.Artifact != nil {
		if img := firstArtifactComponentImage(rel.Spec.ManifestSource.Artifact); img != "" {
			return img
		}
	}
	if app.Spec.Source.Inline != nil && app.Spec.Source.Inline.Artifact != nil {
		if img := firstArtifactComponentImage(app.Spec.Source.Inline.Artifact); img != "" {
			return img
		}
	}
	if app.Spec.Source.Type == "oci" && app.Spec.Source.RepoURL != "" {
		return app.Spec.Source.RepoURL
	}
	return ""
}

func firstArtifactComponentImage(art *pipelinesv1alpha1.InlineArtifact) string {
	if art == nil || len(art.Images) == 0 {
		return ""
	}
	names := slices.Collect(maps.Keys(art.Images))
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		if img := strings.TrimSpace(string(art.Images[name])); img != "" {
			parts = append(parts, img)
		}
	}
	return strings.Join(parts, ", ")
}

func resolveMemberVersionLabel(app *pipelinesv1alpha1.Application, rel *pipelinesv1alpha1.Release, srcRev string) string {
	if app.Spec.Source.Revision != "" && strings.HasPrefix(app.Spec.Source.Revision, "v") {
		return app.Spec.Source.Revision
	}
	if srcRev != "" {
		if len(srcRev) > 12 && !strings.HasPrefix(srcRev, "v") {
			return srcRev[:12]
		}
		return srcRev
	}
	if rel != nil && rel.Name != "" {
		return rel.Name
	}
	return firstNonEmptyStr(app.Status.ReleaseRef, "unpinned")
}

func resolveMemberTargetLabel(app *pipelinesv1alpha1.Application) string {
	stage := resolveMemberTargetStage(app)
	targetNS := firstNonEmptyStr(app.Spec.Source.TargetNamespace, app.Namespace)
	if stage != "" && stage != targetNS {
		return stage + " / " + targetNS
	}
	return targetNS
}

func resolveMemberTargetStage(app *pipelinesv1alpha1.Application) string {
	if app.Status.CurrentStage != "" {
		return app.Status.CurrentStage
	}
	if len(app.Spec.Stages) == 0 {
		return ""
	}
	first := 0
	for i := range app.Spec.Stages {
		if app.Spec.Stages[i].Ring < app.Spec.Stages[first].Ring {
			first = i
		}
	}
	return app.Spec.Stages[first].Name
}

func findLiveMemberRelease(app *pipelinesv1alpha1.Application, liveReleases map[string]*pipelinesv1alpha1.Release) *pipelinesv1alpha1.Release {
	if len(liveReleases) == 0 {
		return nil
	}
	if app.Status.Promotion != nil && app.Status.Promotion.SourceRelease != "" {
		upNS := firstNonEmptyStr(app.Status.Promotion.SourceApplication.Namespace, app.Namespace)
		if rel := liveReleases[upNS+"/"+app.Status.Promotion.SourceRelease]; rel != nil {
			return rel
		}
	}
	if app.Status.ReleaseRef != "" {
		return liveReleases[app.Namespace+"/"+app.Status.ReleaseRef]
	}
	return nil
}

func findMemberOwnerSet(app *pipelinesv1alpha1.Application, sets map[string]*pipelinesv1alpha1.ApplicationSet) *pipelinesv1alpha1.ApplicationSet {
	if len(sets) == 0 {
		return nil
	}
	for _, ref := range app.OwnerReferences {
		if ref.Kind == "ApplicationSet" {
			if s := sets[app.Namespace+"/"+ref.Name]; s != nil {
				return s
			}
		}
	}
	if lbl := strings.TrimSpace(app.Labels[ApplicationSetOwnerLabelKey]); lbl != "" {
		return sets[app.Namespace+"/"+lbl]
	}
	return nil
}

func buildMemberWorkflowLinks(m *PinnedTrainMember) MemberWorkflowLinks {
	base := fmt.Sprintf("/dashboard/application/?namespace=%s&name=%s", m.Namespace, m.Name)
	links := MemberWorkflowLinks{
		OverviewURL:  base,
		PromotionURL: base + "&tab=promotion",
		PreflightURL: base + "&tab=preflight",
		JournalURL:   base + "&tab=journal",
	}
	if m.OwnerKind == "ApplicationSet" && m.OwnerName != "" {
		links.OwnerOwnerURL = fmt.Sprintf(
			"/dashboard/applicationsets/detail/?namespace=%s&name=%s",
			firstNonEmptyStr(m.OwnerNamespace, m.Namespace), m.OwnerName,
		)
	}
	return links
}

func hasSyncWindowBlocker(blockers []TrainBlocker) bool {
	for i := range blockers {
		if blockers[i].Code == "sync_window_blocked" {
			return true
		}
	}
	return false
}

var memberReadinessLabels = map[ReleaseTrainMemberReadiness]string{
	MemberReadinessReady:            "Ready",
	MemberReadinessVerifying:        "Verifying",
	MemberReadinessAwaitingApproval: "Awaiting approval",
	MemberReadinessBlockedByWindow:  "Blocked by window",
	MemberReadinessBlockedByDep:     "Blocked by dependency",
	MemberReadinessDrifted:          "Drifted",
	MemberReadinessDegraded:         "Degraded",
	MemberReadinessFailed:           "Failed",
	MemberReadinessUnknown:          "Unknown",
}

func memberReadinessLabel(r ReleaseTrainMemberReadiness) string {
	if lbl, ok := memberReadinessLabels[r]; ok {
		return lbl
	}
	return "Unknown"
}

func planStateLabel(s ReleaseTrainPlanState) string {
	switch s {
	case ReleaseTrainPlanStateReady:
		return "Ready for member workflows"
	case ReleaseTrainPlanStateNeedsReview:
		return "Needs review"
	case ReleaseTrainPlanStateStale:
		return "Stale — refresh required"
	case ReleaseTrainPlanStateBlocked:
		return "Blocked"
	default:
		return "Needs review"
	}
}

func formatReleasePin(name, uid string) string {
	if name == "" {
		return "none"
	}
	if uid == "" {
		return name
	}
	return name + " (" + uid + ")"
}

func formatOwnerDisplay(name, ctrl string) string {
	if name == "" {
		return "Standalone"
	}
	if ctrl == "" {
		return name
	}
	return name + " · " + ctrl
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func safeInt32Train(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
