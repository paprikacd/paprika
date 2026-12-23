package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/health"
)

type statusPatchMetadata struct {
	ResourceVersion string `json:"resourceVersion"`
}

type healthStatusPatchBody struct {
	Health       *api.HealthStatus       `json:"health"`
	HealthChecks []api.HealthCheckResult `json:"healthChecks"`
}

type healthStatusMergePatch struct {
	Metadata *statusPatchMetadata  `json:"metadata,omitempty"`
	Status   healthStatusPatchBody `json:"status"`
}

func marshalHealthStatusPatch(resourceVersion string, healthStatus api.HealthStatus, checks []api.HealthCheckResult) ([]byte, error) {
	var healthPtr *api.HealthStatus
	if healthStatus != "" {
		h := healthStatus
		healthPtr = &h
	}
	var checksSlice []api.HealthCheckResult
	if len(checks) > 0 {
		checksSlice = checks
	}
	payload := healthStatusMergePatch{
		Status: healthStatusPatchBody{
			Health:       healthPtr,
			HealthChecks: checksSlice,
		},
	}
	if resourceVersion != "" {
		payload.Metadata = &statusPatchMetadata{ResourceVersion: resourceVersion}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal health status merge patch: %w", err)
	}
	return raw, nil
}

// Persist only health fields before delivery reconciliation. Concurrent release
// updates are preserved, and observations of an old probe spec are discarded.
func (r *ApplicationReconciler) reconcileHealthStatus(ctx context.Context, app *api.Application) error {
	before := app.Status.DeepCopy()
	r.evaluateHealth(ctx, app)
	if before.Health == app.Status.Health && equality.Semantic.DeepEqual(before.HealthChecks, app.Status.HealthChecks) {
		return nil
	}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var latest api.Application
		if err := r.client.Get(ctx, client.ObjectKeyFromObject(app), &latest); err != nil {
			return fmt.Errorf("health status API operation: %w", err)
		}
		if latest.UID != app.UID || !equality.Semantic.DeepEqual(effectiveDeploymentApp(&latest).Spec.HealthChecks, effectiveDeploymentApp(app).Spec.HealthChecks) {
			return errors.New("health check configuration changed during observation; retrying")
		}
		patchBytes, err := marshalHealthStatusPatch(latest.ResourceVersion, app.Status.Health, app.Status.HealthChecks)
		if err != nil {
			return fmt.Errorf("health status API operation: %w", err)
		}
		if err := r.client.Status().Patch(ctx, &latest, client.RawPatch(types.MergePatchType, patchBytes)); err != nil {
			return fmt.Errorf("health status API operation: %w", err)
		}
		app.Status = latest.Status
		app.ResourceVersion = latest.ResourceVersion
		return nil
	})
	if err != nil {
		return fmt.Errorf("persisting health observation: %w", err)
	}
	return nil
}

func nextHealthObservation(app *api.Application, now time.Time) time.Duration {
	app = effectiveDeploymentApp(app)
	delay := time.Hour
	for _, check := range app.Spec.HealthChecks {
		period := applicationHealthCheckInterval(check.Interval)
		if check.SLO != nil {
			if _, p, err := health.SLODurations(check); err == nil {
				period = p
			}
		}
		until := period - time.Duration(now.UnixNano()%int64(period))
		if until < delay {
			delay = until
		}
	}
	return max(time.Second, delay)
}
