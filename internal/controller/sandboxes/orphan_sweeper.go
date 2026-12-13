package sandboxes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	sb "github.com/benebsworth/paprika/internal/sandboxes"
)

// OrphanSweepReport summarizes one orphan sweep pass across registered sandbox providers (#281).
type OrphanSweepReport struct {
	Inspected int
	Orphans   int
	Deleted   int
	Errors    []string
}

// OrphanSweeper detects and terminates external sandbox instances whose owning Sandbox CR no longer exists (#281).
type OrphanSweeper struct {
	Client         client.Client
	Registry       *sb.Registry
	Telemetry      *sb.Telemetry
	ControlPlaneID string
	MinOrphanAge   time.Duration
	NowFn          func() time.Time
}

// Sweep compares owned external instances against live Kubernetes Sandbox UIDs and deletes confirmed orphans.
func (s *OrphanSweeper) Sweep(ctx context.Context) (OrphanSweepReport, error) {
	var list sandboxv1alpha1.SandboxList
	if err := s.Client.List(ctx, &list); err != nil {
		return OrphanSweepReport{}, fmt.Errorf("listing live sandboxes for orphan sweep: %w", err)
	}
	liveUIDs := make(map[types.UID]struct{}, len(list.Items))
	for i := range list.Items {
		liveUIDs[list.Items[i].UID] = struct{}{}
	}

	now := time.Now().UTC()
	if s.NowFn != nil {
		now = s.NowFn().UTC()
	}
	cpID := s.ControlPlaneID
	if cpID == "" {
		cpID = "paprika-default"
	}

	var report OrphanSweepReport
	for _, provider := range s.Registry.All() {
		s.sweepProvider(ctx, provider, cpID, liveUIDs, now, &report)
	}
	return report, nil
}

func (s *OrphanSweeper) sweepProvider(
	ctx context.Context,
	provider sb.Provider,
	cpID string,
	liveUIDs map[types.UID]struct{},
	now time.Time,
	report *OrphanSweepReport,
) {
	owned, err := provider.ListOwnedSandboxes(ctx, cpID)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("%s: %s", provider.Name(), sb.RedactSecrets(err.Error())))
		return
	}
	var providerOrphans int64
	for i := range owned {
		report.Inspected++
		inst := &owned[i]
		if _, exists := liveUIDs[inst.SandboxUID]; exists {
			continue
		}
		if s.MinOrphanAge > 0 && !inst.CreatedAt.IsZero() && now.Sub(inst.CreatedAt) < s.MinOrphanAge {
			continue
		}
		report.Orphans++
		providerOrphans++
		derr := provider.DeleteSandbox(ctx, inst.InstanceID, "orphan-sweep-"+inst.InstanceID)
		if derr != nil && !errors.Is(derr, sb.ErrInstanceNotFound) {
			report.Errors = append(report.Errors, fmt.Sprintf("%s/%s: %s", provider.Name(), inst.InstanceID, sb.RedactSecrets(derr.Error())))
			continue
		}
		report.Deleted++
	}
	s.Telemetry.RecordOrphans(ctx, provider.Name(), providerOrphans)
}
