package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

const (
	agentOpsKindLabel    = "paprika.io/kind"
	agentOpsKindValue    = "agent-ops-board"
	agentOpsPayloadKey   = "agent-ops-board.json"
	memoryTmplKindValue  = "investigation-template-draft"
	memoryTmplPayloadKey = "template-draft.json"
)

// GetTemporalSystemAtlas returns the live #270 Living System Atlas in Observed, Historical, or Scenario mode.
func (s *IntelligenceServer) GetTemporalSystemAtlas(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetTemporalSystemAtlasRequest],
) (*connect.Response[intelligencev1.GetTemporalSystemAtlasResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	atlas, err := buildLiveTemporalAtlas(
		&snap,
		strings.TrimSpace(req.Msg.GetIncidentCaseId()),
		intelligence.AtlasMode(strings.TrimSpace(req.Msg.GetMode())),
		strings.TrimSpace(req.Msg.GetSelectedTimeLabel()),
		strings.TrimSpace(req.Msg.GetSelectedIdentityId()),
		s.now().UTC(),
	)
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	return connect.NewResponse(&intelligencev1.GetTemporalSystemAtlasResponse{
		Atlas: toProtoTemporalSystemAtlas(&atlas),
	}), nil
}

// GetRecoveryRehearsal returns the read-only #271 Recovery Rehearsal workspace derived from live cluster resources.
func (s *IntelligenceServer) GetRecoveryRehearsal(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetRecoveryRehearsalRequest],
) (*connect.Response[intelligencev1.GetRecoveryRehearsalResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	ws := buildLiveRecoveryRehearsal(&snap, req.Msg.GetIncidentCaseId(), req.Msg.GetSelectedPlanId(), s.now().UTC())
	return connect.NewResponse(&intelligencev1.GetRecoveryRehearsalResponse{
		Workspace: toProtoRecoveryRehearsal(&ws),
	}), nil
}

// PrepareRecoveryHandoff pins exact plan version, plan hash, and target binding for #267 dispatch revalidation.
func (s *IntelligenceServer) PrepareRecoveryHandoff(
	ctx context.Context,
	req *connect.Request[intelligencev1.PrepareRecoveryHandoffRequest],
) (*connect.Response[intelligencev1.PrepareRecoveryHandoffResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, defaultActionNamespace(ns), defaultActionProject(proj), auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	ws := buildLiveRecoveryRehearsal(&snap, req.Msg.GetIncidentCaseId(), req.Msg.GetPlanId(), s.now().UTC())
	handoff, err := intelligence.PrepareRecoveryHandoff(&ws, strings.TrimSpace(req.Msg.GetPlanId()), s.now().UTC())
	if err != nil {
		if errors.Is(err, intelligence.ErrRecoveryPlanNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, fleetInvalidArgument("%v", err)
	}
	return connect.NewResponse(&intelligencev1.PrepareRecoveryHandoffResponse{
		Handoff: &intelligencev1.RecoveryHandoffContract{
			HandoffId:                      handoff.HandoffID,
			IncidentCaseId:                 handoff.IncidentCaseID,
			PlanId:                         handoff.PlanID,
			PlanVersion:                    handoff.PlanVersion,
			PlanHash:                       handoff.PlanHash,
			Target:                         toProtoRecoveryTarget(&handoff.Target),
			EffectDispatched:               handoff.EffectDispatched,
			RevalidationRequiredAtDispatch: handoff.RevalidationRequiredAtDispatch,
			HandoffNotice:                  handoff.HandoffNotice,
		},
	}), nil
}

// GetAgentOpsBoard loads the persisted #272 Agent Operations supervision board or projects live tasks and runs.
func (s *IntelligenceServer) GetAgentOpsBoard(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetAgentOpsBoardRequest],
) (*connect.Response[intelligencev1.GetAgentOpsBoardResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	board := s.loadOrInitAgentOpsBoard(ctx, ns, proj, req.Msg.GetIncidentCaseId())
	return connect.NewResponse(&intelligencev1.GetAgentOpsBoardResponse{
		Board: toProtoAgentOpsBoard(&board),
	}), nil
}

// CreateSamplingWindowComparison spawns a bounded sampling-window comparison task for a surfaced conflict (#272).
func (s *IntelligenceServer) CreateSamplingWindowComparison(
	ctx context.Context,
	req *connect.Request[intelligencev1.CreateSamplingWindowComparisonRequest],
) (*connect.Response[intelligencev1.CreateSamplingWindowComparisonResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	board := s.loadOrInitAgentOpsBoard(ctx, ns, proj, req.Msg.GetIncidentCaseId())
	stream, err := intelligence.CreateSamplingWindowComparisonTask(&board, strings.TrimSpace(req.Msg.GetConflictId()), s.now().UTC())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if saveErr := s.saveJSONConfigMap(ctx, ns, proj, agentOpsConfigMapName(board.IncidentCaseID), agentOpsKindValue, agentOpsPayloadKey, &board); saveErr != nil {
		return nil, saveErr
	}
	return connect.NewResponse(&intelligencev1.CreateSamplingWindowComparisonResponse{
		CreatedStream: toProtoSpecialistWorkStream(&stream),
		Board:         toProtoAgentOpsBoard(&board),
	}), nil
}

// SteerAgentOps pauses or stops the workflow runs, or stops or continues the agent tasks, that the board shows,
// and says what became of each. The board itself is only ever read back from them.
func (s *IntelligenceServer) SteerAgentOps(
	ctx context.Context,
	req *connect.Request[intelligencev1.SteerAgentOpsRequest],
) (*connect.Response[intelligencev1.SteerAgentOpsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	// Each task and run is checked in its own project before it is changed. When the request names one project,
	// that one is checked first.
	if ns != "" && proj != "" {
		if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, authErr)
		}
	}
	steer := &steeringRequest{
		action:      strings.TrimSpace(req.Msg.GetAction()),
		streamIDs:   namedStreams(req.Msg.GetStreamId(), req.Msg.GetStreamIds()),
		extraBudget: int(req.Msg.GetExtraBudget()),
		note:        strings.TrimSpace(req.Msg.GetNote()),
		actor:       principalActorFromContext(ctx),
	}
	if len(req.Msg.GetStreamIds()) > 0 && len(steer.streamIDs) == 0 {
		return nil, fleetInvalidArgument("stream_ids names nothing")
	}
	if err := steer.validate(); err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	outcomes := s.steerSnapshot(ctx, &snap, steer)
	if err := steeringError(steer, outcomes); err != nil {
		return nil, err
	}
	board := s.agentOpsBoardFor(ctx, &snap, req.Msg.GetIncidentCaseId())
	return connect.NewResponse(&intelligencev1.SteerAgentOpsResponse{
		Board:    toProtoAgentOpsBoard(&board),
		Outcomes: toProtoAgentOpsSteeringOutcomes(outcomes),
	}), nil
}

// GetIncidentMemory returns authorized precedent comparison (#273) across retained persisted incident cases.
func (s *IntelligenceServer) GetIncidentMemory(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetIncidentMemoryRequest],
) (*connect.Response[intelligencev1.GetIncidentMemoryResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	ws := buildLiveIncidentMemory(&snap, req.Msg.GetIncidentCaseId(), req.Msg.GetSelectedPrecedentId())
	return connect.NewResponse(&intelligencev1.GetIncidentMemoryResponse{
		Workspace: toProtoIncidentMemoryWorkspace(&ws),
	}), nil
}

// PromotePrecedentTemplateDraft creates and persists an unpublished, disabled investigation template draft (#273).
func (s *IntelligenceServer) PromotePrecedentTemplateDraft(
	ctx context.Context,
	req *connect.Request[intelligencev1.PromotePrecedentTemplateDraftRequest],
) (*connect.Response[intelligencev1.PromotePrecedentTemplateDraftResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, strings.TrimSpace(req.Msg.GetNamespace()), strings.TrimSpace(req.Msg.GetProject()))
	ws := buildLiveIncidentMemory(&snap, req.Msg.GetIncidentCaseId(), req.Msg.GetPrecedentId())
	draft, err := intelligence.PromotePrecedentToTemplateDraft(&ws, strings.TrimSpace(req.Msg.GetPrecedentId()), strings.TrimSpace(req.Msg.GetDraftId()), s.now().UTC())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if saveErr := s.saveJSONConfigMap(ctx, ns, proj, templateDraftConfigMapName(draft.TemplateID), memoryTmplKindValue, memoryTmplPayloadKey, &draft); saveErr != nil {
		return nil, saveErr
	}
	return connect.NewResponse(&intelligencev1.PromotePrecedentTemplateDraftResponse{
		Draft: &intelligencev1.InvestigationTemplateDraft{
			TemplateId:           draft.TemplateID,
			SourcePrecedentId:    draft.SourcePrecedentID,
			Title:                draft.Title,
			Published:            draft.Published,
			AutoEnabled:          draft.AutoEnabled,
			RequiredObservations: draft.RequiredObservations,
			DecisionPoints:       draft.DecisionPoints,
			EvidenceReferences:   draft.EvidenceReferences,
			ChecklistOwnerRef:    draft.ChecklistOwnerRef,
			WorkflowDraftOwner:   draft.WorkflowDraftOwner,
		},
	}), nil
}

func (s *IntelligenceServer) loadOrInitAgentOpsBoard(ctx context.Context, ns, proj, caseID string) intelligence.AgentOpsSupervisionBoard {
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	return s.agentOpsBoardFor(ctx, &snap, caseID)
}

// agentOpsBoardFor builds the board from the snapshot. An incident's kept board adds what only it holds, such as
// where agents disagree.
func (s *IntelligenceServer) agentOpsBoardFor(ctx context.Context, snap *intelligenceFleetSnapshot, caseID string) intelligence.AgentOpsSupervisionBoard {
	id := strings.TrimSpace(caseID)
	live := buildLiveAgentOpsBoard(snap, id, s.now().UTC())
	if id == "" {
		return live
	}
	kept, ok := s.loadPersistedAgentOpsBoard(ctx, defaultActionNamespace(snap.Namespace), snap.Project, id)
	if !ok {
		return live
	}
	followLiveStreams(&kept, &live)
	return kept
}

func (s *IntelligenceServer) loadPersistedAgentOpsBoard(ctx context.Context, ns, requestedProject, caseID string) (intelligence.AgentOpsSupervisionBoard, bool) {
	if s.client == nil {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: agentOpsConfigMapName(caseID)}, &cm); err != nil {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	cmProj := defaultActionProject(cm.Labels[incidentCaseProjectLabel])
	if requestedProject != "" && cmProj != defaultActionProject(requestedProject) {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	if s.authorizeNamespaceProject(ctx, ns, cmProj, auth.ActionRead, auth.ResourcePipelines) != nil {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	raw := cm.Data[agentOpsPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	var persisted intelligence.AgentOpsSupervisionBoard
	if err := json.Unmarshal([]byte(raw), &persisted); err != nil || persisted.BoardID == "" {
		return intelligence.AgentOpsSupervisionBoard{}, false
	}
	return persisted, true
}

func (s *IntelligenceServer) saveJSONConfigMap(ctx context.Context, ns, proj, cmName, kindValue, dataKey string, payload any) error {
	if s.client == nil {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", kindValue, err)
	}
	var existing corev1.ConfigMap
	err = s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &existing)
	if apierrors.IsNotFound(err) {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cmName,
				Namespace: ns,
				Labels: map[string]string{
					agentOpsKindLabel:        kindValue,
					incidentCaseProjectLabel: defaultActionProject(proj),
				},
			},
			Data: map[string]string{dataKey: string(raw)},
		}
		if createErr := s.client.Create(ctx, cm); createErr != nil {
			return fmt.Errorf("create %s ConfigMap: %w", kindValue, createErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get %s ConfigMap: %w", kindValue, err)
	}
	existingProj := defaultActionProject(existing.Labels[incidentCaseProjectLabel])
	if authErr := s.authorizeNamespaceProject(ctx, ns, existingProj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return connect.NewError(connect.CodePermissionDenied, authErr)
	}
	if existing.Data == nil {
		existing.Data = map[string]string{}
	}
	existing.Data[dataKey] = string(raw)
	if updateErr := s.client.Update(ctx, &existing); updateErr != nil {
		return fmt.Errorf("update %s ConfigMap: %w", kindValue, updateErr)
	}
	return nil
}

func agentOpsConfigMapName(caseID string) string {
	sum := sha256.Sum256([]byte("agentops:" + strings.TrimSpace(caseID)))
	return "paprika-agentops-" + hex.EncodeToString(sum[:8])
}

func templateDraftConfigMapName(templateID string) string {
	sum := sha256.Sum256([]byte("memory-tmpl:" + strings.TrimSpace(templateID)))
	return "paprika-invtmpl-" + hex.EncodeToString(sum[:8])
}
