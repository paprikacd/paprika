package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/sandbox/lifecycle"
)

const editorUser = "paprika-local-editor"
const controllerUser = "paprika-local-controller"

type smoke struct {
	admin, editor client.Client
	emulator      emulator
}
type report struct {
	Kubernetes           string    `json:"kubernetes"`
	Provider             string    `json:"provider"`
	SandboxUID           types.UID `json:"sandboxUid"`
	InstanceUID          types.UID `json:"instanceUid"`
	ExecutionID          string    `json:"executionId"`
	Stdout               string    `json:"stdout"`
	ExitCode             int32     `json:"exitCode"`
	FailedExitCode       int32     `json:"failedExitCode"`
	RecoveredReceipt     bool      `json:"recoveredExistingReceipt"`
	StaleUIDRejected     bool      `json:"staleUidRejected"`
	ReplacementProtected bool      `json:"replacementProtected"`
	TTLReclaimed         []string  `json:"ttlReclaimed"`
	Teardown             string    `json:"teardown"`
	RemainingInstances   int       `json:"remainingInstances"`
}

func newSmoke(c *cluster) (*smoke, error) {
	admin, err := c.clientFor("")
	if err != nil {
		return nil, err
	}
	editor, err := c.clientFor(editorUser)
	if err != nil {
		return nil, err
	}
	ctrl, err := c.clientFor(controllerUser)
	if err != nil {
		return nil, err
	}
	return &smoke{admin: admin, editor: editor, emulator: emulator{api: ctrl}}, nil
}

func (s *smoke) until(ctx context.Context, what string, done func() (bool, error)) error {
	err := wait.PollUntilContextTimeout(ctx, 150*time.Millisecond, 35*time.Second, true, func(ctx context.Context) (bool, error) {
		if err := s.emulator.step(ctx); err != nil {
			return false, err
		}
		return done()
	})
	if err != nil {
		return fmt.Errorf("waiting for %s: %w", what, err)
	}
	return nil
}

func (s *smoke) exercise(ctx context.Context, c *cluster, o *options) (report, error) {
	r := report{Provider: adapter}
	args := []string{"--as=" + editorUser, "--as-group=system:authenticated", "-n", namespace, "apply", "--server-side", "--validate=strict", "-k", filepath.Join(o.root, "config", "samples", "sandboxes")}
	box, err := s.applySamples(ctx, c, args)
	if err != nil {
		return r, err
	}
	r.SandboxUID = box.UID
	if err = s.recoverSample(ctx, c, args, box, &r); err != nil {
		return r, err
	}
	if err = s.checkOtherRuns(ctx, box, &r); err != nil {
		return r, err
	}
	if err = s.checkReplacement(ctx, box); err != nil {
		return r, err
	}
	r.ReplacementProtected = true
	if err = s.checkExpiry(ctx, box, &r); err != nil {
		return r, err
	}
	if o.serve {
		r.Teardown = "sample retained until TTL, deletion or shutdown"
	} else {
		if err = s.checkDeletion(ctx, box); err != nil {
			return r, err
		}
		r.Teardown = "finalizer held until provider absence"
	}
	err = s.checkRemaining(ctx, o.serve, &r)
	return r, err
}

func (s *smoke) checkRemaining(ctx context.Context, keepSample bool, r *report) error {
	var records corev1.ConfigMapList
	if err := s.admin.List(ctx, &records, client.InNamespace(namespace), client.MatchingLabels{instanceLabel: adapter}); err != nil {
		return fmt.Errorf("count provider instances: %w", err)
	}
	r.RemainingInstances = len(records.Items)
	if keepSample && r.RemainingInstances == 1 && records.Items[0].UID == r.InstanceUID {
		return nil
	}
	if !keepSample && r.RemainingInstances == 0 {
		return nil
	}
	return fmt.Errorf("unexpected final provider inventory (%d instances)", r.RemainingInstances)
}

// A fresh API server can acknowledge a RoleBinding before its authorizer sees it.
func (s *smoke) waitForFixtureRoles(ctx context.Context) error {
	err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 20*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, cl := range []client.Client{s.editor, s.emulator.api} {
			err := cl.List(ctx, &api.SandboxList{}, client.InNamespace(namespace), client.Limit(1))
			if apierrors.IsForbidden(err) {
				return false, nil
			}
			if err != nil {
				return false, fmt.Errorf("check lab sandbox access: %w", err)
			}
		}
		return true, nil
	})
	return operationError("wait for namespace fixture roles", err)
}

func (s *smoke) applySamples(ctx context.Context, c *cluster, args []string) (*api.Sandbox, error) {
	if err := s.waitForFixtureRoles(ctx); err != nil {
		return nil, err
	}
	if _, err := c.kube(ctx, args...); err != nil {
		return nil, err
	}
	var box api.Sandbox
	if err := s.admin.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "build-session"}, &box); err != nil {
		return nil, fmt.Errorf("read applied sandbox: %w", err)
	}
	return &box, nil
}

func (s *smoke) recoverSample(ctx context.Context, c *cluster, args []string, box *api.Sandbox, r *report) error {
	key := instanceKey(box)
	runKey := client.ObjectKey{Namespace: namespace, Name: "build-session-hello"}
	committed, err := s.waitForReceipt(ctx, key, runKey)
	if err != nil {
		return err
	}
	var run api.SandboxRun
	// Drop the controller and its client after committing the provider operation,
	// before publishing its result. Reapply both manifests through kubectl.
	ctrl, err := c.clientFor(controllerUser)
	if err != nil {
		return err
	}
	s.emulator = emulator{api: ctrl}
	if _, err = c.kube(ctx, args...); err != nil {
		return err
	}
	if err = s.until(ctx, "recovered run status", func() (bool, error) {
		if getErr := s.admin.Get(ctx, runKey, &run); getErr != nil {
			return false, fmt.Errorf("read recovered run: %w", getErr)
		}
		return run.Status.Phase == api.RunSucceeded, nil
	}); err != nil {
		return err
	}
	var recovered corev1.ConfigMap
	if err = s.admin.Get(ctx, key, &recovered); err != nil {
		return fmt.Errorf("read recovered instance: %w", err)
	}
	if recovered.UID != committed.UID || recovered.ResourceVersion != committed.ResourceVersion {
		return errors.New("replay changed the committed provider record")
	}
	return r.checkResult(&run, &recovered)
}

func (s *smoke) waitForReceipt(ctx context.Context, key, runKey client.ObjectKey) (*corev1.ConfigMap, error) {
	var committed corev1.ConfigMap
	var run api.SandboxRun
	err := s.until(ctx, "durable command receipt before status publication", func() (bool, error) {
		if getErr := s.admin.Get(ctx, runKey, &run); getErr != nil {
			return false, fmt.Errorf("read pending run: %w", getErr)
		}
		if getErr := s.admin.Get(ctx, key, &committed); getErr != nil {
			return false, client.IgnoreNotFound(getErr)
		}
		return committed.Data[lifecycle.ExecutionID(&run)] != "" && run.Status.Phase == api.RunRunning, nil
	})
	return &committed, err
}

func (r *report) checkResult(run *api.SandboxRun, recovered *corev1.ConfigMap) error {
	if run.Status.SandboxUID != r.SandboxUID || run.Status.ExecutionID != lifecycle.ExecutionID(run) || run.Status.Attempt != 1 {
		return errors.New("replay changed the target, attempt or execution identity")
	}
	var rec receipt
	if err := json.Unmarshal([]byte(recovered.Data[lifecycle.ExecutionID(run)]), &rec); err != nil {
		return fmt.Errorf("read provider receipt: %w", err)
	}
	if run.Status.ExitCode == nil || *run.Status.ExitCode != 0 || rec.ExitCode != 0 || rec.Stdout != "hello from Paprika\n" {
		return errors.New("sample output or exit code did not match the provider receipt")
	}
	r.InstanceUID, r.ExecutionID, r.Stdout, r.ExitCode, r.RecoveredReceipt = recovered.UID, run.Status.ExecutionID, rec.Stdout, rec.ExitCode, true
	return nil
}

func (s *smoke) checkOtherRuns(ctx context.Context, box *api.Sandbox, r *report) error {
	for _, tc := range []struct {
		name, cmd, reason string
		pin               types.UID
	}{
		{"nonzero", "/bin/false", "NonZeroExit", box.UID},
		{"stale-pin", "/bin/true", "UIDMismatch", "a-replaced-sandbox"},
		{"unsupported", "/bin/sh", "UnsupportedCommand", box.UID},
	} {
		run := &api.SandboxRun{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: tc.name}, Spec: api.SandboxRunSpec{SandboxRef: api.SandboxReference{Name: api.LocalResourceName(box.Name), UID: tc.pin}, Command: []string{tc.cmd}}}
		if err := s.editor.Create(ctx, run); err != nil {
			return fmt.Errorf("submit %s: %w", tc.name, err)
		}
		err := s.until(ctx, tc.reason, func() (bool, error) {
			if err := s.admin.Get(ctx, client.ObjectKeyFromObject(run), run); err != nil {
				return false, fmt.Errorf("read run result: %w", err)
			}
			cond := meta.FindStatusCondition(run.Status.Conditions, "Succeeded")
			return run.Status.Phase == api.RunFailed && cond != nil && cond.Reason == tc.reason, nil
		})
		if err != nil {
			return err
		}
		if err = s.checkRunReceipt(ctx, box, run, tc.reason, r); err != nil {
			return err
		}
	}
	return nil
}

func (s *smoke) checkRunReceipt(ctx context.Context, box *api.Sandbox, run *api.SandboxRun, reason string, r *report) error {
	var record corev1.ConfigMap
	if err := s.admin.Get(ctx, instanceKey(box), &record); err != nil {
		return fmt.Errorf("read instance after %s: %w", run.Name, err)
	}
	_, executed := record.Data[lifecycle.ExecutionID(run)]
	if reason == "NonZeroExit" {
		if !executed || run.Status.ExitCode == nil || *run.Status.ExitCode != 1 {
			return errors.New("nonzero exit lost its execution receipt")
		}
		r.FailedExitCode = *run.Status.ExitCode
	} else if executed || run.Status.ExitCode != nil {
		return fmt.Errorf("rejected %s produced a process result", run.Name)
	}
	if reason == "UIDMismatch" {
		r.StaleUIDRejected = true
	}
	return nil
}

func (s *smoke) checkExpiry(ctx context.Context, base *api.Sandbox, r *report) error {
	for _, tc := range []struct {
		name string
		life api.SandboxLifecycle
	}{
		{"idle", api.SandboxLifecycle{IdleTTLSeconds: ptr.To(int32(3)), MaxLifetimeSeconds: 30}},
		{"maximum", api.SandboxLifecycle{MaxLifetimeSeconds: 3}},
	} {
		box, err := s.readySandbox(ctx, "expiry-"+tc.name, base)
		if err != nil {
			return err
		}
		// Arm the short deadline after observing Ready. A slow CI worker may
		// otherwise expire the sandbox before it ever provisions an instance.
		box.Spec.Lifecycle = &tc.life
		if err = s.editor.Update(ctx, box); err != nil {
			return fmt.Errorf("update %s expiry: %w", tc.name, err)
		}
		if err := s.waitAbsent(ctx, box); err != nil {
			return err
		}
		r.TTLReclaimed = append(r.TTLReclaimed, tc.name)
	}
	return nil
}

func (s *smoke) readySandbox(ctx context.Context, name string, base *api.Sandbox) (*api.Sandbox, error) {
	box := &api.Sandbox{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Spec: *base.Spec.DeepCopy()}
	if err := s.editor.Create(ctx, box); err != nil {
		return nil, fmt.Errorf("create %s: %w", name, err)
	}
	key := client.ObjectKeyFromObject(box)
	err := s.until(ctx, name+" ready", func() (bool, error) {
		if err := s.admin.Get(ctx, key, box); err != nil {
			return false, fmt.Errorf("read %s: %w", name, err)
		}
		return box.Status.Phase == api.SandboxReady && box.Status.ProviderRef != nil, nil
	})
	return box, err
}

// Lose a provider instance after the controller claimed an unpinned run.
// Reusing the Sandbox name must not deliver the old command to its replacement.
func (s *smoke) checkReplacement(ctx context.Context, base *api.Sandbox) error {
	box, err := s.readySandbox(ctx, "replaceable", base)
	if err != nil {
		return err
	}
	run := &api.SandboxRun{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "interrupted"}, Spec: api.SandboxRunSpec{
		SandboxRef: api.SandboxReference{Name: api.LocalResourceName(box.Name)}, Command: []string{"/bin/true"},
	}}
	if err = s.editor.Create(ctx, run); err != nil {
		return fmt.Errorf("submit interrupted run: %w", err)
	}
	runKey := client.ObjectKeyFromObject(run)
	if err = s.until(ctx, "claimed run", func() (bool, error) {
		if getErr := s.admin.Get(ctx, runKey, run); getErr != nil {
			return false, fmt.Errorf("read claimed run: %w", getErr)
		}
		return run.Status.Phase == api.RunRunning && run.Status.SandboxUID == box.UID, nil
	}); err != nil {
		return err
	}
	if err = s.loseBeforeDispatch(ctx, box, run); err != nil {
		return err
	}
	if err = s.waitForLoss(ctx, box, run); err != nil {
		return err
	}
	return s.replaceLostSandbox(ctx, box, run)
}

func (s *smoke) waitForLoss(ctx context.Context, box *api.Sandbox, run *api.SandboxRun) error {
	return s.until(ctx, "lost instance and ambiguous run", func() (bool, error) {
		if getErr := s.admin.Get(ctx, client.ObjectKeyFromObject(run), run); getErr != nil {
			return false, fmt.Errorf("observe interrupted run: %w", getErr)
		}
		if getErr := s.admin.Get(ctx, client.ObjectKeyFromObject(box), box); getErr != nil {
			return false, fmt.Errorf("observe lost instance: %w", getErr)
		}
		return run.Status.Phase == api.RunUnknown && box.Status.Phase == api.SandboxDegraded, nil
	})
}

func (s *smoke) loseBeforeDispatch(ctx context.Context, box *api.Sandbox, run *api.SandboxRun) error {
	var record corev1.ConfigMap
	if err := s.admin.Get(ctx, instanceKey(box), &record); err != nil {
		return fmt.Errorf("read instance before loss: %w", err)
	}
	if _, ok := record.Data[lifecycle.ExecutionID(run)]; ok {
		return errors.New("expected loss before dispatch")
	}
	if err := s.admin.Delete(ctx, &record, client.Preconditions{UID: &record.UID}); err != nil {
		return fmt.Errorf("simulate provider loss: %w", err)
	}
	return nil
}

func (s *smoke) replaceLostSandbox(ctx context.Context, old *api.Sandbox, run *api.SandboxRun) error {
	if err := s.editor.Delete(ctx, old); err != nil {
		return fmt.Errorf("delete lost sandbox: %w", err)
	}
	if err := s.waitAbsent(ctx, old); err != nil {
		return err
	}
	next, err := s.readySandbox(ctx, old.Name, old)
	if err != nil {
		return err
	}
	if next.UID == old.UID || next.Status.ProviderRef.ID == old.Status.ProviderRef.ID {
		return errors.New("replacement reused an old identity")
	}
	if err = s.checkOldExecution(ctx, old, next, run); err != nil {
		return err
	}
	if err = s.editor.Delete(ctx, next); err != nil {
		return fmt.Errorf("delete replacement: %w", err)
	}
	return s.waitAbsent(ctx, next)
}

func (s *smoke) checkOldExecution(ctx context.Context, old, next *api.Sandbox, run *api.SandboxRun) error {
	var fresh corev1.ConfigMap
	if err := s.admin.Get(ctx, instanceKey(next), &fresh); err != nil {
		return fmt.Errorf("read new instance: %w", err)
	}
	if _, ok := fresh.Data[lifecycle.ExecutionID(run)]; ok {
		return errors.New("old command reached replacement")
	}
	current := &api.SandboxRun{}
	if err := s.admin.Get(ctx, client.ObjectKeyFromObject(run), current); err != nil {
		return fmt.Errorf("read original run: %w", err)
	}
	if current.Status.SandboxUID != old.UID || current.Status.Phase != api.RunUnknown || current.Status.ExitCode != nil {
		return errors.New("lost execution did not retain its original target and unknown outcome")
	}
	return nil
}

func (s *smoke) waitAbsent(ctx context.Context, box *api.Sandbox) error {
	return s.until(ctx, "sandbox and instance deletion", func() (bool, error) {
		for _, obj := range []client.Object{&api.Sandbox{}, &corev1.ConfigMap{}} {
			key := instanceKey(box)
			if _, isBox := obj.(*api.Sandbox); isBox {
				key = client.ObjectKeyFromObject(box)
			}
			err := s.admin.Get(ctx, key, obj)
			if err == nil || !apierrors.IsNotFound(err) {
				return false, operationError("check resource absence", err)
			}
		}
		return true, nil
	})
}

func (s *smoke) checkDeletion(ctx context.Context, box *api.Sandbox) error {
	const hold = "sandboxes.paprika.io/test-hold"
	key := instanceKey(box)
	var record corev1.ConfigMap
	if err := s.admin.Get(ctx, key, &record); err != nil {
		return fmt.Errorf("get instance before deletion: %w", err)
	}
	controllerutil.AddFinalizer(&record, hold)
	if err := s.admin.Update(ctx, &record); err != nil {
		return fmt.Errorf("hold provider deletion: %w", err)
	}
	if err := s.editor.Delete(ctx, box); err != nil {
		return fmt.Errorf("request sandbox deletion: %w", err)
	}
	err := s.until(ctx, "provider deletion and retained sandbox finalizer", func() (bool, error) {
		var current api.Sandbox
		if err := s.admin.Get(ctx, client.ObjectKeyFromObject(box), &current); err != nil {
			return false, fmt.Errorf("read terminating sandbox: %w", err)
		}
		record = corev1.ConfigMap{}
		if err := s.admin.Get(ctx, key, &record); err != nil {
			return false, fmt.Errorf("read held instance: %w", err)
		}
		return current.Status.Phase == api.SandboxTerminating && controllerutil.ContainsFinalizer(&current, finalizer) && !record.DeletionTimestamp.IsZero(), nil
	})
	if err != nil {
		return err
	}
	controllerutil.RemoveFinalizer(&record, hold)
	if err = s.admin.Update(ctx, &record); err != nil {
		return fmt.Errorf("release held deletion: %w", err)
	}
	return s.waitAbsent(ctx, box)
}
