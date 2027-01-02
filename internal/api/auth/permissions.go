package auth

import (
	"maps"
	"slices"

	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

// Permission names one thing a person or an agent may do. Roles are sets of
// permissions; API methods, agent tools and HTTP routes each need one.
type Permission string

const (
	PermissionApplicationsView      Permission = "applications.view"
	PermissionApplicationsLogs      Permission = "applications.logs"
	PermissionApplicationsManifests Permission = "applications.manifests"
	PermissionApplicationsSync      Permission = "applications.sync"
	// PermissionApplicationsRestart covers restarting and scaling a workload,
	// the two live changes that leave what is deployed alone.
	PermissionApplicationsRestart Permission = "applications.restart"
	// PermissionApplicationsPatch covers any other change to a live resource
	// outside Git.
	PermissionApplicationsPatch  Permission = "applications.patch"
	PermissionApplicationsEdit   Permission = "applications.edit"
	PermissionApplicationsDelete Permission = "applications.delete"
	// PermissionAccessManage covers giving and removing roles.
	PermissionAccessManage Permission = "access.manage"
	// PermissionAgentsManage covers seeing and ending other people's agents.
	PermissionAgentsManage     Permission = "agents.manage"
	PermissionGatesApprove     Permission = "gates.approve"
	PermissionReleasesRollback Permission = "releases.rollback"
	PermissionRolloutsControl  Permission = "rollouts.control"
	PermissionRolloutsOverride Permission = "rollouts.override"
	PermissionPipelinesEdit    Permission = "pipelines.edit"
	// PermissionRecordsWrite covers plans, runbooks and casebooks: notes about
	// an application that change nothing running.
	PermissionRecordsWrite   Permission = "records.write"
	PermissionWorkflowsView  Permission = "workflows.view"
	PermissionWorkflowsRun   Permission = "workflows.run"
	PermissionWorkloadsView  Permission = "workloads.view"
	PermissionWorkloadsRun   Permission = "workloads.run"
	PermissionStreamView     Permission = "stream.view"
	PermissionStreamManage   Permission = "stream.manage"
	PermissionClustersView   Permission = "clusters.view"
	PermissionDashboardsView Permission = "dashboards.view"
	PermissionDashboardsEdit Permission = "dashboards.edit"
	// PermissionSignalsQuery reads metrics, logs, traces and records from a
	// connected provider.
	PermissionSignalsQuery    Permission = "signals.query"
	PermissionProvidersView   Permission = "providers.view"
	PermissionProvidersManage Permission = "providers.manage"
	// PermissionInstallView covers what belongs to no project, such as clusters
	// that no application deploys to.
	PermissionInstallView Permission = "install.view"
)

// readOnlyPermissionSet lists permissions that look and change nothing.
var readOnlyPermissionSet = map[Permission]struct{}{
	PermissionApplicationsView:      {},
	PermissionApplicationsLogs:      {},
	PermissionApplicationsManifests: {},
	PermissionWorkflowsView:         {},
	PermissionWorkloadsView:         {},
	PermissionStreamView:            {},
	PermissionClustersView:          {},
	PermissionDashboardsView:        {},
	PermissionSignalsQuery:          {},
	PermissionProvidersView:         {},
	PermissionInstallView:           {},
}

// ReadOnly reports whether p lets its holder look and change nothing.
func (p Permission) ReadOnly() bool {
	_, ok := readOnlyPermissionSet[p]
	return ok
}

// Permissions returns every permission in alphabetical order.
func Permissions() []Permission { return slices.Sorted(maps.Keys(permissionLabels)) }

// ProcedurePermission is what one API method needs. Action and Resource are
// what auth.rbac rules and AppProject actions are matched against.
type ProcedurePermission struct {
	Permission Permission
	Action     Action
	Resource   Resource
}

// PermissionFor returns what an API method needs. A method that is missing from
// the list has no permission, and callers must refuse it.
func PermissionFor(procedure string) (ProcedurePermission, bool) {
	p, ok := procedurePermissions[procedure]
	return p, ok
}

var procedurePermissions = map[string]ProcedurePermission{
	workflowsv1connect.WorkflowPlatformServiceListAgentTasksProcedure:                     {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceGetAgentTaskProcedure:                       {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceCreateAgentTaskProcedure:                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceContinueAgentTaskProcedure:                  {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceCancelAgentTaskProcedure:                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceEvaluateAgentFixtureProcedure:               {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceListWorkflowDefinitionsProcedure:            {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceGetWorkflowDefinitionProcedure:              {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceSaveWorkflowDraftProcedure:                  {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceValidateWorkflowDraftProcedure:              {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServicePublishWorkflowVersionProcedure:             {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceProposeWorkflowDiffProcedure:                {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceTestWorkflowDraftProcedure:                  {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceListEffectInvocationsProcedure:              {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceGetEffectInvocationProcedure:                {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceCreateEffectIntentProcedure:                 {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceRevalidateEffectTargetProcedure:             {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceReconcileEffectInvocationProcedure:          {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceRecordEffectVerificationProcedure:           {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceEvaluateEffectSafetyScenarioProcedure:       {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceGetRunInspectorProcedure:                    {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceTestRunRecordedInputsProcedure:              {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServiceForkWorkflowRunProcedure:                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	workflowsv1connect.WorkflowPlatformServicePromoteRunToTemplateDraftProcedure:          {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	streamv1connect.StreamServiceWatchStreamProcedure:                                     {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceGetStreamSnapshotProcedure:                               {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceSetStreamFocusProcedure:                                  {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceAcknowledgeAnomalyProcedure:                              {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceListIncidentCapsulesProcedure:                            {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceGetIncidentCapsuleProcedure:                              {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceTriggerFlightCaptureProcedure:                            {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceSetCapsulePinProcedure:                                   {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceGetRolloutGuardianProcedure:                              {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceStartRolloutGuardProcedure:                               {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceOverrideWaveBreakerProcedure:                             {PermissionRolloutsOverride, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceListRecordingTriggersProcedure:                           {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceUpsertRecordingTriggerProcedure:                          {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceDeleteRecordingTriggerProcedure:                          {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceTestRecordingTriggerProcedure:                            {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceGetRecordingTriggerSchemaProcedure:                       {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceListSavedQueriesProcedure:                                {PermissionStreamView, ActionRead, ResourceApplications},
	streamv1connect.StreamServiceUpsertSavedQueryProcedure:                                {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceDeleteSavedQueryProcedure:                                {PermissionStreamManage, ActionWrite, ResourceApplications},
	streamv1connect.StreamServiceTailStreamProcedure:                                      {PermissionStreamView, ActionRead, ResourceApplications},
	intelligencev1connect.IntelligenceServiceListIncidentCasesProcedure:                   {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetIncidentCaseProcedure:                     {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceUpsertIncidentCaseProcedure:                  {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceDispatchHypothesisTestProcedure:              {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceRecordHypothesisTestOutcomeProcedure:         {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceEvaluateIncidentIntelligenceFixtureProcedure: {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetTemporalSystemAtlasProcedure:              {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetRecoveryRehearsalProcedure:                {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServicePrepareRecoveryHandoffProcedure:              {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetAgentOpsBoardProcedure:                    {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceCreateSamplingWindowComparisonProcedure:      {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceSteerAgentOpsProcedure:                       {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetIncidentMemoryProcedure:                   {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServicePromotePrecedentTemplateDraftProcedure:       {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceCompileMissionDashboardProcedure:             {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetResilienceRiskWorkspaceProcedure:          {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	intelligencev1connect.IntelligenceServiceGetAIWorkloadTraceFixtureProcedure:           {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceListPipelinesProcedure:                                        {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceListReleasesProcedure:                                         {PermissionApplicationsView, ActionRead, ResourceReleases},
	v1connect.PaprikaServiceListStagesProcedure:                                           {PermissionApplicationsView, ActionRead, ResourceStages},
	v1connect.PaprikaServiceListApplicationsProcedure:                                     {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListPoliciesProcedure:                                         {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListApplicationSetsProcedure:                                  {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetMyAccessProcedure:                                          {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetAccessReportProcedure:                                      {PermissionInstallView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetApplicationSetProcedure:                                    {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListNotificationConfigsProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetApplicationProcedure:                                       {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceSyncApplicationProcedure:                                      {PermissionApplicationsSync, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceApproveGateProcedure:                                          {PermissionGatesApprove, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceListGateStatusProcedure:                                       {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceRejectGateProcedure:                                           {PermissionGatesApprove, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceResolveSourceProcedure:                                        {PermissionApplicationsManifests, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceRenderProcedure:                                               {PermissionApplicationsManifests, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceApplyBundleProcedure:                                          {PermissionApplicationsEdit, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceRollbackReleaseProcedure:                                      {PermissionReleasesRollback, ActionWrite, ResourceReleases},
	v1connect.PaprikaServiceListRolloutsProcedure:                                         {PermissionApplicationsView, ActionRead, ResourceRollouts},
	v1connect.PaprikaServiceGetRolloutProcedure:                                           {PermissionApplicationsView, ActionRead, ResourceRollouts},
	v1connect.PaprikaServicePromoteRolloutProcedure:                                       {PermissionRolloutsControl, ActionWrite, ResourceRollouts},
	v1connect.PaprikaServiceAbortRolloutProcedure:                                         {PermissionRolloutsControl, ActionWrite, ResourceRollouts},
	v1connect.PaprikaServiceListAnalysisRunsProcedure:                                     {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetAnalysisRunProcedure:                                       {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetPipelineProcedure:                                          {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetArtifactProcedure:                                          {PermissionApplicationsView, ActionRead, ResourceArtifacts},
	v1connect.PaprikaServiceListArtifactsProcedure:                                        {PermissionApplicationsView, ActionRead, ResourceArtifacts},
	v1connect.PaprikaServiceRetryStepProcedure:                                            {PermissionApplicationsSync, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceSkipStepProcedure:                                             {PermissionPipelinesEdit, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceCancelPipelineProcedure:                                       {PermissionApplicationsSync, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceGetStepLogsProcedure:                                          {PermissionApplicationsLogs, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetResourceProcedure:                                          {PermissionApplicationsManifests, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetResourceTreeProcedure:                                      {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetResourceLogsProcedure:                                      {PermissionApplicationsLogs, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetResourceTreeDetailedProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceStreamResourceLogsProcedure:                                   {PermissionApplicationsLogs, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceInvestigateProcedure:                                          {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListInvestigatorPluginsProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceQueryApplicationsProcedure:                                    {PermissionApplicationsView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceQueryFleetMapProcedure:                                        {PermissionApplicationsView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceQueryFleetMatrixProcedure:                                     {PermissionApplicationsView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceGetSystemStatusProcedure:                                      {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetDataSourcesProcedure:                                       {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListClustersProcedure:                                         {PermissionClustersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetClusterProcedure:                                           {PermissionClustersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceQueryApplicationSignalsProcedure:                              {PermissionApplicationsView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceQueryCostProcedure:                                            {PermissionApplicationsView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceListSourceEventsProcedure:                                     {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListRolloutHistoryProcedure:                                   {PermissionApplicationsView, ActionRead, ResourceRollouts},
	v1connect.PaprikaServiceListPipelineRunsProcedure:                                     {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetPipelineRunProcedure:                                       {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetRevisionInfoProcedure:                                      {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetApplicationOwnershipProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListDriftDetailsProcedure:                                     {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetApplicationLifecycleProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetRolloutHoldProcedure:                                       {PermissionApplicationsView, ActionRead, ResourceRollouts},
	v1connect.PaprikaServiceHoldRolloutProcedure:                                          {PermissionRolloutsControl, ActionWrite, ResourceRollouts},
	v1connect.PaprikaServiceResumeRolloutProcedure:                                        {PermissionRolloutsControl, ActionWrite, ResourceRollouts},
	v1connect.PaprikaServiceIgnoreDriftedFieldProcedure:                                   {PermissionApplicationsEdit, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceApplyResourcePatchProcedure:                                   {PermissionApplicationsRestart, ActionWrite, ResourceApplications}, // Its handler asks for PermissionApplicationsPatch unless the patch only restarts or scales.
	v1connect.PaprikaServiceSyncResourcesProcedure:                                        {PermissionApplicationsSync, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceListObservabilityProvidersProcedure:                           {PermissionProvidersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetObservabilityUsageProcedure:                                {PermissionProvidersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListObservabilityProviderTypesProcedure:                       {PermissionProvidersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetObservabilityProviderTypeProcedure:                         {PermissionProvidersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceValidateObservabilityProviderProcedure:                        {PermissionProvidersView, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceCreateObservabilityProviderProcedure:                          {PermissionProvidersManage, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceGetSystemHealthProcedure:                                      {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListWorkloadsProcedure:                                        {PermissionWorkloadsView, ActionRead, ResourceWorkloads},
	v1connect.PaprikaServiceGetWorkloadProcedure:                                          {PermissionWorkloadsView, ActionRead, ResourceWorkloads},
	v1connect.PaprikaServiceCreateWorkloadProcedure:                                       {PermissionWorkloadsRun, ActionWrite, ResourceWorkloads},
	v1connect.PaprikaServiceCreateWorkloadRunProcedure:                                    {PermissionWorkloadsRun, ActionWrite, ResourceWorkloads},
	v1connect.PaprikaServiceTerminateWorkloadProcedure:                                    {PermissionWorkloadsRun, ActionWrite, ResourceWorkloads},
	v1connect.PaprikaServiceListComputeProcedure:                                          {PermissionWorkloadsView, ActionRead, ResourceCompute},
	v1connect.PaprikaServiceGetComputePodProcedure:                                        {PermissionWorkloadsView, ActionRead, ResourceCompute},
	v1connect.PaprikaServiceGetApplicationSyncWindowsProcedure:                            {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetPipelineRetryPreviewProcedure:                              {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetReleaseRollbackPlanProcedure:                               {PermissionApplicationsView, ActionRead, ResourceReleases},
	v1connect.PaprikaServiceGetApplicationPromotionProcedure:                              {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceApproveApplicationPromotionProcedure:                          {PermissionGatesApprove, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceRetryApplicationPromotionVerificationProcedure:                {PermissionApplicationsSync, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceGetFleetDriftReviewProcedure:                                  {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetRolloutDecisionEvidenceProcedure:                           {PermissionApplicationsView, ActionRead, ResourceRollouts},
	v1connect.PaprikaServiceGetDeploymentPreflightProcedure:                               {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetArtifactComposerProcedure:                                  {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceReviewArtifactPublicationProcedure:                            {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServicePublishVersionedArtifactProcedure:                             {PermissionApplicationsEdit, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceGetDeploymentExecutionJournalProcedure:                        {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListReleaseTrainPlansProcedure:                                {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetReleaseTrainPlanProcedure:                                  {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceReviewReleaseTrainPlanProcedure:                               {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceSaveReleaseTrainPlanProcedure:                                 {PermissionRecordsWrite, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceListRunbookChecklistsProcedure:                                {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetRunbookChecklistProcedure:                                  {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceSaveRunbookChecklistProcedure:                                 {PermissionRecordsWrite, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceRunChecklistDiagnosticReadProcedure:                           {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetClusterCapacityScenariosProcedure:                          {PermissionClustersView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListInvestigationCasebooksProcedure:                           {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetInvestigationCasebookProcedure:                             {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceCreateInvestigationCasebookProcedure:                          {PermissionRecordsWrite, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceSaveInvestigationCasebookNotesProcedure:                       {PermissionRecordsWrite, ActionWrite, ResourceApplications},
	v1connect.PaprikaServiceCompareCasebookWithCurrentProcedure:                           {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceGetIncidentReplayProcedure:                                    {PermissionApplicationsView, ActionRead, ResourceApplications},
	v1connect.PaprikaServiceListWorkflowActionsProcedure:                                  {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetWorkflowActionProcedure:                                    {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceSaveWorkflowActionDraftProcedure:                              {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServicePublishWorkflowActionVersionProcedure:                         {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceTestWorkflowActionFixtureProcedure:                            {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceListWorkflowRunsProcedure:                                     {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceGetWorkflowRunProcedure:                                       {PermissionWorkflowsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceCreateWorkflowRunProcedure:                                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceHoldWorkflowRunProcedure:                                      {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceResumeWorkflowRunProcedure:                                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceResumeWorkflowWaitProcedure:                                   {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceCancelWorkflowRunProcedure:                                    {PermissionWorkflowsRun, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceStreamPipelineEventsProcedure:                                 {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceValidatePipelineYAMLProcedure:                                 {PermissionApplicationsView, ActionRead, ResourcePipelines},
	v1connect.PaprikaServiceApplyPipelineYAMLProcedure:                                    {PermissionPipelinesEdit, ActionWrite, ResourcePipelines},
	v1connect.PaprikaServiceStreamFleetEventsProcedure:                                    {PermissionApplicationsView, ActionRead, ResourceApplications},
}
