package pipelines

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	"github.com/benebsworth/paprika/internal/oci"
)

type artifactRepoError struct {
	reason  string
	message string
}

func (e *artifactRepoError) Error() string { return e.message }

type resolvedArtifactRepository struct {
	reference string
	options   oci.VerifyOptions
}

// resolveArtifactRepository resolves an Artifact or PipelineOutput's
// repositoryRef against a namespaced core.paprika.io/v1alpha1 Repository CR,
// combining its OCI base URL with a relative reference and loading optional
// registry credentials from its SecretRef.
func resolveArtifactRepository(
	ctx context.Context,
	c client.Reader,
	namespace, repositoryRef, rawRef string,
) (resolvedArtifactRepository, error) {
	var repo corev1alpha1.Repository
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: repositoryRef}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			return resolvedArtifactRepository{}, &artifactRepoError{
				reason:  "RepositoryNotFound",
				message: fmt.Sprintf("artifact repository %q not found in namespace %q", repositoryRef, namespace),
			}
		}
		return resolvedArtifactRepository{}, fmt.Errorf("getting repository %s/%s: %w", namespace, repositoryRef, err)
	}

	if repo.Spec.Type != corev1alpha1.RepositoryTypeOCI {
		return resolvedArtifactRepository{}, &artifactRepoError{
			reason:  "InvalidRepositoryType",
			message: fmt.Sprintf("artifact repository %q has type %q (expected \"oci\")", repositoryRef, repo.Spec.Type),
		}
	}

	effectiveRef, err := joinOCIRepositoryReference(repo.Spec.URL, rawRef)
	if err != nil {
		return resolvedArtifactRepository{}, &artifactRepoError{
			reason:  "InvalidReference",
			message: err.Error(),
		}
	}

	opts := oci.VerifyOptions{PlainHTTP: repo.Spec.Insecure}
	if repo.Spec.SecretRef != nil && strings.TrimSpace(repo.Spec.SecretRef.Name) != "" {
		user, pass, credErr := readRepositorySecretCredentials(ctx, c, namespace, repo.Spec.SecretRef.Name)
		if credErr != nil {
			return resolvedArtifactRepository{}, credErr
		}
		opts.Username = user
		opts.Password = pass
	}

	return resolvedArtifactRepository{
		reference: effectiveRef,
		options:   opts,
	}, nil
}

func joinOCIRepositoryReference(repoURL, rawRef string) (string, error) {
	base := strings.TrimSpace(repoURL)
	base = strings.TrimPrefix(base, "oci://")
	base = strings.TrimRight(base, "/")
	if base == "" {
		return "", errors.New("repository URL is empty")
	}

	trimmed := strings.TrimSpace(rawRef)
	if trimmed == "" {
		return "", errors.New("artifact reference is required")
	}
	if strings.HasPrefix(trimmed, "oci://") {
		return strings.TrimPrefix(trimmed, "oci://"), nil
	}
	trimmed = strings.TrimLeft(trimmed, "/")
	if strings.HasPrefix(trimmed, base+"/") || trimmed == base || strings.HasPrefix(trimmed, base+":") || strings.HasPrefix(trimmed, base+"@") {
		return trimmed, nil
	}
	return base + "/" + trimmed, nil
}

func readRepositorySecretCredentials(
	ctx context.Context,
	c client.Reader,
	namespace, secretName string,
) (username, password string, err error) {
	var sec corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: secretName}, &sec); err != nil {
		if apierrors.IsNotFound(err) {
			return "", "", &artifactRepoError{
				reason:  "RepositorySecretNotFound",
				message: fmt.Sprintf("repository credential secret %q not found in namespace %q", secretName, namespace),
			}
		}
		return "", "", fmt.Errorf("getting repository secret %s/%s: %w", namespace, secretName, err)
	}
	username = strings.TrimSpace(string(sec.Data["username"]))
	password = strings.TrimSpace(string(sec.Data["password"]))
	if password == "" {
		password = strings.TrimSpace(string(sec.Data["token"]))
	}
	return username, password, nil
}
