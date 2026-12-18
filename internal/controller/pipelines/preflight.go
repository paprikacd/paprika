package pipelines

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	releasePreflightCondition = "ReleasePreflight"
	preflightPassedReason     = "PreflightPassed"
	preflightFailedReason     = "PreflightFailed"
)

var imagePullSecretParamPattern = regexp.MustCompile(`^imagePullSecrets\[\d+\]\.name$`)

type releasePreflightResult struct {
	passed  bool
	message string
}

func (r *ApplicationReconciler) runReleasePreflight(ctx context.Context, app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) (releasePreflightResult, error) {
	var issues []string

	issues = append(issues, validateReleasePreflightStage(targetStage)...)
	issues = append(issues, validateReleasePreflightSource(&app.Spec.Source)...)
	issues = append(issues, validateReleasePreflightHealthChecks(app.Spec.HealthChecks)...)

	sourceSecretIssues, err := r.validateSourceSecrets(ctx, app)
	if err != nil {
		return releasePreflightResult{}, err
	}
	issues = append(issues, sourceSecretIssues...)

	parameterIssues, err := r.validateParameterSecrets(ctx, app, targetStage)
	if err != nil {
		return releasePreflightResult{}, err
	}
	issues = append(issues, parameterIssues...)

	if len(issues) > 0 {
		sort.Strings(issues)
		message := strings.Join(issues, "; ")
		meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
			Type:               releasePreflightCondition,
			Status:             metav1.ConditionFalse,
			Reason:             preflightFailedReason,
			Message:            message,
			LastTransitionTime: metav1.Now(),
		})
		return releasePreflightResult{passed: false, message: message}, nil
	}

	message := "release preflight checks passed"
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               releasePreflightCondition,
		Status:             metav1.ConditionTrue,
		Reason:             preflightPassedReason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
	return releasePreflightResult{passed: true, message: message}, nil
}

func validateReleasePreflightStage(targetStage *paprikav1.ApplicationPromotionStage) []string {
	if targetStage == nil {
		return []string{"release stage is required"}
	}
	if strings.TrimSpace(targetStage.Name) == "" {
		return []string{"release stage name is required"}
	}
	return nil
}

//nolint:cyclop,gocyclo // one case per source type, each checking its own required fields.
func validateReleasePreflightSource(source *paprikav1.ApplicationSource) []string {
	if source == nil {
		return []string{"source is required"}
	}

	switch source.Type {
	case paprikav1.SourceTypeGit:
		if source.RepoRef == "" && strings.TrimSpace(source.RepoURL) == "" {
			return []string{"git source requires repoRef or repoUrl"}
		}
	case paprikav1.SourceTypeHelm:
		if source.Chart.Path == "" && source.Chart.Name == "" {
			return []string{"helm source requires chart.path or chart.name"}
		}
		if source.Chart.Path == "" && source.Chart.Repo == "" && source.RepoRef == "" {
			return []string{"helm source requires chart.repo, repoRef, or chart.path"}
		}
	case paprikav1.SourceTypeKustomize:
		if strings.TrimSpace(source.Path) == "" {
			return []string{"kustomize source requires path"}
		}
	case paprikav1.SourceTypeS3:
		var issues []string
		if strings.TrimSpace(source.Bucket) == "" {
			issues = append(issues, "s3 source requires bucket")
		}
		if strings.TrimSpace(source.Key) == "" {
			issues = append(issues, "s3 source requires key")
		}
		return issues
	case paprikav1.SourceTypeOCI:
		oci := source.EffectiveOCI()
		if oci == nil || strings.TrimSpace(oci.URL) == "" {
			return []string{"oci source requires oci.url or image"}
		}
	case paprikav1.SourceTypeInline:
		if source.Inline == nil || strings.TrimSpace(source.Inline.ConfigMapRef) == "" {
			return []string{"inline source requires inline.configMapRef"}
		}
	default:
		return []string{fmt.Sprintf("unsupported source type %q", source.Type)}
	}
	return nil
}

func validateReleasePreflightHealthChecks(checks []paprikav1.HealthCheck) []string {
	var issues []string
	for _, check := range checks {
		if check.HTTPProbe == nil || strings.TrimSpace(check.HTTPProbe.URL) == "" {
			continue
		}
		parsed, err := url.Parse(check.HTTPProbe.URL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			issues = append(issues, fmt.Sprintf("health check %q has invalid httpProbe.url", check.Name))
			continue
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			issues = append(issues, fmt.Sprintf("health check %q httpProbe.url must use http or https", check.Name))
		}
	}
	return issues
}

//nolint:cyclop,nestif // one branch per place a source names a secret: its repository, the source itself and OCI.
func (r *ApplicationReconciler) validateSourceSecrets(ctx context.Context, app *paprikav1.Application) ([]string, error) {
	var issues []string
	source := &app.Spec.Source

	if source.RepoRef != "" {
		var repo corev1alpha1.Repository
		if err := r.client.Get(ctx, client.ObjectKey{Name: source.RepoRef, Namespace: app.Namespace}, &repo); err != nil {
			if apierrors.IsNotFound(err) {
				issues = append(issues, fmt.Sprintf("repository %q referenced by source.repoRef does not exist", source.RepoRef))
			} else {
				return nil, fmt.Errorf("checking repository %s/%s: %w", app.Namespace, source.RepoRef, err)
			}
		} else if repo.Spec.SecretRef != nil && repo.Spec.SecretRef.Name != "" {
			secretIssues, err := r.validateNamedSecret(ctx, app.Namespace, repo.Spec.SecretRef.Name, "repository credential")
			if err != nil {
				return nil, err
			}
			issues = append(issues, secretIssues...)
		}
	}

	if source.SecretRef != "" {
		secretIssues, err := r.validateNamedSecret(ctx, app.Namespace, source.SecretRef, "source.secretRef")
		if err != nil {
			return nil, err
		}
		issues = append(issues, secretIssues...)
	}

	if oci := source.EffectiveOCI(); oci != nil && oci.SecretRef != "" && oci.SecretRef != source.SecretRef {
		secretIssues, err := r.validateNamedSecret(ctx, app.Namespace, oci.SecretRef, "source.oci.secretRef")
		if err != nil {
			return nil, err
		}
		issues = append(issues, secretIssues...)
	}

	return issues, nil
}

func (r *ApplicationReconciler) validateParameterSecrets(ctx context.Context, app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) ([]string, error) {
	params := releaseParameters(app, targetStage, stableApplicationReleaseName(app.Name))
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var issues []string
	for _, key := range keys {
		secretName := strings.TrimSpace(params[key])
		if secretName == "" {
			continue
		}
		switch {
		case key == "secretEnv.existingSecret":
			secretIssues, err := r.validateNamedSecret(ctx, app.Namespace, secretName, key)
			if err != nil {
				return nil, err
			}
			issues = append(issues, secretIssues...)
		case imagePullSecretParamPattern.MatchString(key):
			secretIssues, err := r.validateNamedSecret(ctx, app.Namespace, secretName, key)
			if err != nil {
				return nil, err
			}
			issues = append(issues, secretIssues...)
		}
	}
	return issues, nil
}

func (r *ApplicationReconciler) validateNamedSecret(ctx context.Context, namespace, name, contextLabel string) ([]string, error) {
	var secret corev1.Secret
	if err := r.client.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &secret); err != nil {
		if apierrors.IsNotFound(err) {
			return []string{fmt.Sprintf("secret %q referenced by %s does not exist", name, contextLabel)}, nil
		}
		return nil, fmt.Errorf("checking secret %s/%s referenced by %s: %w", namespace, name, contextLabel, err)
	}
	return nil, nil
}
