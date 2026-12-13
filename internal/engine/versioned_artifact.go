package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/distribution/reference"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "sigs.k8s.io/yaml"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	// ArtifactBindingNotice states the honesty boundary of component binding matches.
	ArtifactBindingNotice = "Bindings match describes component digest correspondence only, not universal policy or deployment readiness."

	// ArtifactPublicationNotice states that publishing alone never triggers deployment.
	ArtifactPublicationNotice = "Publishing records an immutable ConfigMap snapshot and binds Application spec.source.inline only; publishing alone does not request deployment."
)

var (
	versionedArtifactRevisionRe = regexp.MustCompile(`^[a-f0-9]{40}$`)
	dnsLabelInvalidRe           = regexp.MustCompile(`[^a-z0-9-]+`)
)

// ArtifactBindingState represents per-component or overall digest binding correspondence.
type ArtifactBindingState string

const (
	ArtifactBindingMatch       ArtifactBindingState = "Match"
	ArtifactBindingMismatch    ArtifactBindingState = "Mismatch"
	ArtifactBindingMissing     ArtifactBindingState = "Missing"
	ArtifactBindingUnvalidated ArtifactBindingState = "Unvalidated"
)

// ArtifactValidationIssue describes one structured validation finding.
type ArtifactValidationIssue struct {
	Code     string
	Field    string
	Message  string
	Blocking bool
}

// ArtifactComponentBinding reports one component's declared digest and manifest correspondence.
type ArtifactComponentBinding struct {
	Name   string
	Image  string
	Digest string
	State  ArtifactBindingState
	Detail string
}

// TargetArtifactValidation summarizes complete target manifest validation.
type TargetArtifactValidation struct {
	ManifestHash        string
	CanonicalRepository string
	Components          []ArtifactComponentBinding
	Issues              []ArtifactValidationIssue
	OverallBinding      ArtifactBindingState
	Valid               bool
}

// CanonicalArtifactRepository validates and normalizes an artifact repository URL.
func CanonicalArtifactRepository(repository string) (string, error) {
	trimmed := strings.TrimSpace(repository)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("artifact repository must be an HTTP(S) repository URL without credentials, query, or fragment")
	}
	return strings.TrimSuffix(strings.TrimRight(trimmed, "/"), ".git"), nil
}

// ExtractArtifactImageDigest parses a fully qualified digest-pinned image reference.
func ExtractArtifactImageDigest(component, image string) (repo, digest string, err error) {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil || ref.String() != image {
		return "", "", fmt.Errorf("artifact image %q must be a fully qualified normalized image reference", component)
	}
	digested, ok := ref.(reference.Digested)
	if !ok || digested.Digest().Algorithm().String() != "sha256" || digested.Digest().Validate() != nil {
		return "", "", fmt.Errorf("artifact image %q must pin a full sha256 digest", component)
	}
	return reference.TrimNamed(ref).String(), digested.Digest().String(), nil
}

// BestEffortArtifactImageDigest returns the sha256 digest portion of image, or
// empty string if the reference is not a valid digest-pinned image.
func BestEffortArtifactImageDigest(component, image string) string {
	_, digest, err := ExtractArtifactImageDigest(component, image)
	if err != nil {
		return ""
	}
	return digest
}

// ComputeArtifactManifestHash returns the lowercase SHA-256 hex digest of raw manifest bytes.
func ComputeArtifactManifestHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// ValidateVersionedArtifactIdentity validates shared artifact identity fields
// independently of target manifests.
func ValidateVersionedArtifactIdentity(artifact *pipelinesv1alpha1.InlineArtifact) (canonicalRepo string, repos map[string]string, issues []ArtifactValidationIssue) {
	if artifact == nil {
		return "", nil, []ArtifactValidationIssue{{
			Code: "INCOMPLETE_IDENTITY", Field: "artifact",
			Message:  "Shared versioned artifact identity is required.",
			Blocking: true,
		}}
	}
	repo, err := CanonicalArtifactRepository(artifact.Repository)
	if err != nil {
		issues = append(issues, ArtifactValidationIssue{
			Code: "INVALID_REPOSITORY", Field: "artifact.repository",
			Message: err.Error(), Blocking: true,
		})
	} else {
		canonicalRepo = repo
	}
	if !versionedArtifactRevisionRe.MatchString(artifact.Revision) {
		issues = append(issues, ArtifactValidationIssue{
			Code: "INVALID_REVISION", Field: "artifact.revision",
			Message:  "Artifact source revision must be a full 40-character lowercase hexadecimal Git commit SHA.",
			Blocking: true,
		})
	}
	repos, imgIssues := validateArtifactImageMap(artifact.Images)
	issues = append(issues, imgIssues...)
	return canonicalRepo, repos, issues
}

func validateArtifactImageMap(images map[string]pipelinesv1alpha1.ArtifactImageReference) (map[string]string, []ArtifactValidationIssue) {
	if len(images) == 0 {
		return nil, []ArtifactValidationIssue{{
			Code: "INCOMPLETE_IDENTITY", Field: "artifact.images",
			Message:  "At least one digest-pinned component image is required.",
			Blocking: true,
		}}
	}
	names := sortedArtifactComponentNames(images)
	repos := make(map[string]string, len(images))
	var issues []ArtifactValidationIssue
	for _, component := range names {
		img := string(images[component])
		if strings.TrimSpace(component) == "" {
			issues = append(issues, ArtifactValidationIssue{
				Code: "INVALID_COMPONENT", Field: "artifact.images",
				Message: "Artifact component name must not be empty.", Blocking: true,
			})
			continue
		}
		repo, _, err := ExtractArtifactImageDigest(component, img)
		if err != nil {
			issues = append(issues, ArtifactValidationIssue{
				Code: "INVALID_IMAGE_DIGEST", Field: "artifact.images." + component,
				Message: err.Error(), Blocking: true,
			})
			continue
		}
		if prev, exists := repos[repo]; exists && prev != img {
			issues = append(issues, ArtifactValidationIssue{
				Code: "CONFLICTING_IMAGE_REPO", Field: "artifact.images." + component,
				Message:  fmt.Sprintf("Artifact declares conflicting versions for image repository %s.", repo),
				Blocking: true,
			})
			continue
		}
		repos[repo] = img
	}
	return repos, issues
}

// ValidateTargetArtifactManifests validates target-specific YAML manifests against
// the shared versioned artifact identity, mirroring controller admission rules.
func ValidateTargetArtifactManifests(
	payload []byte,
	artifact *pipelinesv1alpha1.InlineArtifact,
	targetNamespace, defaultNamespace string,
) TargetArtifactValidation {
	res := TargetArtifactValidation{
		ManifestHash:   ComputeArtifactManifestHash(payload),
		OverallBinding: ArtifactBindingUnvalidated,
	}
	canonicalRepo, repos, idIssues := ValidateVersionedArtifactIdentity(artifact)
	res.CanonicalRepository = canonicalRepo
	res.Issues = append(res.Issues, idIssues...)

	if strings.TrimSpace(string(payload)) == "" {
		res.Issues = append(res.Issues, ArtifactValidationIssue{
			Code: "EMPTY_MANIFESTS", Field: "manifests_yaml",
			Message: "Target manifests YAML must not be empty.", Blocking: true,
		})
		res.Components = buildUnvalidatedComponents(artifact)
		return res
	}

	if artifact == nil || len(artifact.Images) == 0 {
		res.Components = buildUnvalidatedComponents(artifact)
		return res
	}

	state := newManifestBindingState(artifact.Images)
	identities := make(map[string]struct{})
	for i, doc := range SplitYAMLDocuments(payload) {
		validateTargetArtifactDoc(i, doc, artifact.Images, repos, state, identities, targetNamespace, defaultNamespace, &res.Issues)
	}

	res.Components = finalizeComponentBindings(artifact.Images, state, &res.Issues)
	res.OverallBinding = summarizeOverallBinding(res.Components)
	res.Valid = !hasBlockingArtifactIssues(res.Issues)
	return res
}

type manifestBindingState struct {
	matched    map[string]bool
	mismatched map[string]string
}

func newManifestBindingState(images map[string]pipelinesv1alpha1.ArtifactImageReference) *manifestBindingState {
	return &manifestBindingState{
		matched:    make(map[string]bool, len(images)),
		mismatched: make(map[string]string, len(images)),
	}
}

func validateTargetArtifactDoc(
	docIndex int,
	doc []byte,
	images map[string]pipelinesv1alpha1.ArtifactImageReference,
	repos map[string]string,
	state *manifestBindingState,
	identities map[string]struct{},
	targetNamespace, defaultNamespace string,
	issues *[]ArtifactValidationIssue,
) {
	if strings.TrimSpace(string(doc)) == "" {
		return
	}
	var object map[string]any
	if err := k8syaml.Unmarshal(doc, &object); err != nil {
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "INVALID_YAML", Field: fmt.Sprintf("manifests_yaml[%d]", docIndex),
			Message: fmt.Sprintf("Failed to decode YAML document %d: %v", docIndex, err), Blocking: true,
		})
		return
	}
	if len(object) == 0 {
		return
	}
	obj := &unstructured.Unstructured{Object: object}
	if obj.GetKind() == "List" {
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "LIST_UNSUPPORTED", Field: fmt.Sprintf("manifests_yaml[%d]", docIndex),
			Message: "Inline artifact payload must contain individual resource documents, not List objects.", Blocking: true,
		})
		return
	}
	if err := checkArtifactResourceMeta(obj, targetNamespace, defaultNamespace, identities); err != nil {
		*issues = append(*issues, *err)
		return
	}
	validateArtifactWorkloadContainers(obj, images, repos, state, issues)
}

func checkArtifactResourceMeta(
	obj *unstructured.Unstructured,
	targetNamespace, defaultNamespace string,
	identities map[string]struct{},
) *ArtifactValidationIssue {
	if obj.GetAPIVersion() == "" || obj.GetKind() == "" || obj.GetName() == "" {
		return &ArtifactValidationIssue{
			Code: "INCOMPLETE_RESOURCE", Field: "manifests_yaml",
			Message: "Every manifest resource requires apiVersion, kind, and metadata.name.", Blocking: true,
		}
	}
	clusterScoped := isArtifactClusterScopedKind(obj.GetKind())
	ns := obj.GetNamespace()
	if targetNamespace != "" && ns != "" && ns != targetNamespace && !clusterScoped {
		return &ArtifactValidationIssue{
			Code: "NAMESPACE_MISMATCH", Field: fmt.Sprintf("%s/%s", obj.GetKind(), obj.GetName()),
			Message: fmt.Sprintf("Resource %s/%s targets namespace %q instead of target namespace %q.", obj.GetKind(), obj.GetName(), ns, targetNamespace), Blocking: true,
		}
	}
	id := artifactResourceIdentityKey(obj, defaultNamespace, clusterScoped)
	if _, dup := identities[id]; dup {
		return &ArtifactValidationIssue{
			Code: "DUPLICATE_RESOURCE", Field: fmt.Sprintf("%s/%s", obj.GetKind(), obj.GetName()),
			Message: fmt.Sprintf("Duplicate resource identity %s/%s in target manifests.", obj.GetKind(), obj.GetName()), Blocking: true,
		}
	}
	identities[id] = struct{}{}
	return nil
}

func artifactResourceIdentityKey(obj *unstructured.Unstructured, defaultNamespace string, clusterScoped bool) string {
	effectiveNS := obj.GetNamespace()
	if clusterScoped {
		effectiveNS = ""
	} else if effectiveNS == "" {
		effectiveNS = defaultNamespace
	}
	group := ""
	if parts := strings.SplitN(obj.GetAPIVersion(), "/", 2); len(parts) == 2 {
		group = parts[0]
	}
	return strings.Join([]string{group, obj.GetKind(), effectiveNS, obj.GetName()}, "\x00")
}

func validateArtifactWorkloadContainers(
	obj *unstructured.Unstructured,
	images map[string]pipelinesv1alpha1.ArtifactImageReference,
	repos map[string]string,
	state *manifestBindingState,
	issues *[]ArtifactValidationIssue,
) {
	path := artifactWorkloadPodSpecPath(obj.GetKind())
	if path == nil {
		return
	}
	for _, field := range []string{"containers", "initContainers"} {
		containers, _, err := unstructured.NestedSlice(obj.Object, append(slices.Clone(path), field)...)
		if err != nil {
			*issues = append(*issues, ArtifactValidationIssue{
				Code: "INVALID_CONTAINER", Field: fmt.Sprintf("%s/%s", obj.GetKind(), obj.GetName()),
				Message: fmt.Sprintf("Unable to read %s on %s/%s: %v", field, obj.GetKind(), obj.GetName(), err), Blocking: true,
			})
			continue
		}
		for _, item := range containers {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			checkSingleArtifactContainer(obj, c, images, repos, state, issues)
		}
	}
	checkPrimaryComponentLabel(obj, path, images, state, issues)
}

func checkSingleArtifactContainer(
	obj *unstructured.Unstructured,
	c map[string]any,
	images map[string]pipelinesv1alpha1.ArtifactImageReference,
	repos map[string]string,
	state *manifestBindingState,
	issues *[]ArtifactValidationIssue,
) {
	cName, hasName := c["name"].(string)
	cImage, hasImage := c["image"].(string)
	if !hasName || !hasImage {
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "INVALID_CONTAINER", Field: fmt.Sprintf("%s/%s", obj.GetKind(), obj.GetName()),
			Message: fmt.Sprintf("Container in %s/%s must declare both name and image.", obj.GetKind(), obj.GetName()), Blocking: true,
		})
		return
	}
	if expected, declared := images[cName]; declared && cImage != string(expected) {
		msg := fmt.Sprintf("Container %q in %s/%s uses %s instead of declared %s.", cName, obj.GetKind(), obj.GetName(), cImage, expected)
		state.mismatched[cName] = msg
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "COMPONENT_MISMATCH", Field: "artifact.images." + cName,
			Message: msg, Blocking: true,
		})
		return
	}
	ref, err := reference.ParseNormalizedNamed(cImage)
	if err != nil {
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "INVALID_IMAGE_DIGEST", Field: fmt.Sprintf("%s/%s/%s", obj.GetKind(), obj.GetName(), cName),
			Message: fmt.Sprintf("Container %q has an invalid image reference %q.", cName, cImage), Blocking: true,
		})
		return
	}
	if expected, declared := repos[reference.TrimNamed(ref).String()]; declared && cImage != expected {
		*issues = append(*issues, ArtifactValidationIssue{
			Code: "COMPONENT_MISMATCH", Field: fmt.Sprintf("%s/%s/%s", obj.GetKind(), obj.GetName(), cName),
			Message: fmt.Sprintf("Container %q reuses application image repository with different digest (%s vs %s).", cName, cImage, expected), Blocking: true,
		})
	}
}

func checkPrimaryComponentLabel(
	obj *unstructured.Unstructured,
	path []string,
	images map[string]pipelinesv1alpha1.ArtifactImageReference,
	state *manifestBindingState,
	issues *[]ArtifactValidationIssue,
) {
	switch obj.GetKind() {
	case "Deployment", "StatefulSet", "DaemonSet", "Rollout", "Pod":
	default:
		return
	}
	component := obj.GetLabels()["app.kubernetes.io/component"]
	expected, declared := images[component]
	if !declared {
		return
	}
	containers, _, err := unstructured.NestedSlice(obj.Object, append(slices.Clone(path), "containers")...)
	if err != nil {
		return
	}
	for _, item := range containers {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if c["name"] == component && c["image"] == string(expected) {
			state.matched[component] = true
			return
		}
	}
	msg := fmt.Sprintf("Primary workload %s/%s labeled component %q does not deploy %s.", obj.GetKind(), obj.GetName(), component, expected)
	state.mismatched[component] = msg
	*issues = append(*issues, ArtifactValidationIssue{
		Code: "COMPONENT_MISMATCH", Field: "artifact.images." + component,
		Message: msg, Blocking: true,
	})
}

func finalizeComponentBindings(
	images map[string]pipelinesv1alpha1.ArtifactImageReference,
	state *manifestBindingState,
	issues *[]ArtifactValidationIssue,
) []ArtifactComponentBinding {
	names := sortedArtifactComponentNames(images)
	out := make([]ArtifactComponentBinding, 0, len(names))
	for _, comp := range names {
		img := string(images[comp])
		digest := BestEffortArtifactImageDigest(comp, img)
		entry := ArtifactComponentBinding{Name: comp, Image: img, Digest: digest}
		switch {
		case state.mismatched[comp] != "":
			entry.State = ArtifactBindingMismatch
			entry.Detail = state.mismatched[comp]
		case state.matched[comp]:
			entry.State = ArtifactBindingMatch
			entry.Detail = "Declared digest matches primary workload container."
		default:
			entry.State = ArtifactBindingMissing
			entry.Detail = fmt.Sprintf("No primary workload labeled app.kubernetes.io/component=%s deploys this image.", comp)
			*issues = append(*issues, ArtifactValidationIssue{
				Code: "MISSING_COMPONENT", Field: "artifact.images." + comp,
				Message: entry.Detail, Blocking: true,
			})
		}
		out = append(out, entry)
	}
	return out
}

func buildUnvalidatedComponents(artifact *pipelinesv1alpha1.InlineArtifact) []ArtifactComponentBinding {
	if artifact == nil {
		return nil
	}
	names := sortedArtifactComponentNames(artifact.Images)
	out := make([]ArtifactComponentBinding, 0, len(names))
	for _, comp := range names {
		img := string(artifact.Images[comp])
		digest := BestEffortArtifactImageDigest(comp, img)
		out = append(out, ArtifactComponentBinding{
			Name:   comp,
			Image:  img,
			Digest: digest,
			State:  ArtifactBindingUnvalidated,
			Detail: "Target manifests not yet provided or valid.",
		})
	}
	return out
}

func summarizeOverallBinding(components []ArtifactComponentBinding) ArtifactBindingState {
	if len(components) == 0 {
		return ArtifactBindingUnvalidated
	}
	for _, c := range components {
		if c.State == ArtifactBindingMismatch {
			return ArtifactBindingMismatch
		}
	}
	for _, c := range components {
		if c.State == ArtifactBindingMissing {
			return ArtifactBindingMissing
		}
	}
	for _, c := range components {
		if c.State == ArtifactBindingUnvalidated {
			return ArtifactBindingUnvalidated
		}
	}
	return ArtifactBindingMatch
}

func hasBlockingArtifactIssues(issues []ArtifactValidationIssue) bool {
	for _, issue := range issues {
		if issue.Blocking {
			return true
		}
	}
	return false
}

// CompatibleVersionedArtifacts verifies that two InlineArtifact declarations
// share identical canonical repository, commit revision, and digest-pinned image map.
func CompatibleVersionedArtifacts(left, right *pipelinesv1alpha1.InlineArtifact) error {
	if left == nil || right == nil {
		return errors.New("inline promotion requires versioned artifacts in both Applications")
	}
	leftRepo, err := CanonicalArtifactRepository(left.Repository)
	if err != nil {
		return err
	}
	rightRepo, err := CanonicalArtifactRepository(right.Repository)
	if err != nil {
		return err
	}
	if leftRepo != rightRepo || left.Revision != right.Revision || !reflect.DeepEqual(left.Images, right.Images) {
		return errors.New("target artifact identity differs from upstream repository, revision, or component digests")
	}
	return nil
}

// ComputeTargetArtifactConfigHash derives a deterministic target-specific config
// fingerprint (`cfg-<6hex>` and full SHA-256) distinct from shared artifact identity.
func ComputeTargetArtifactConfigHash(app *pipelinesv1alpha1.Application) (configID, configHash string) {
	if app == nil {
		return "cfg-000000", ""
	}
	payload := struct {
		Namespace         string                                        `json:"namespace"`
		Name              string                                        `json:"name"`
		TargetNamespace   string                                        `json:"targetNamespace,omitempty"`
		Parameters        map[string]string                             `json:"parameters,omitempty"`
		Stages            []pipelinesv1alpha1.ApplicationPromotionStage `json:"stages,omitempty"`
		SyncPolicy        pipelinesv1alpha1.SyncPolicy                  `json:"syncPolicy,omitempty"`
		SyncOptions       *pipelinesv1alpha1.SyncOptions                `json:"syncOptions,omitempty"`
		IgnoreDifferences []pipelinesv1alpha1.IgnoreDiff                `json:"ignoreDifferences,omitempty"`
	}{
		Namespace:         app.Namespace,
		Name:              app.Name,
		TargetNamespace:   app.Spec.Source.TargetNamespace,
		Parameters:        app.Spec.Parameters,
		Stages:            app.Spec.Stages,
		SyncPolicy:        app.Spec.SyncPolicy,
		SyncOptions:       app.Spec.SyncOptions,
		IgnoreDifferences: app.Spec.IgnoreDifferences,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(app.Namespace + "/" + app.Name)
	}
	sum := sha256.Sum256(raw)
	full := hex.EncodeToString(sum[:])
	return "cfg-" + full[:6], full
}

// DeterministicArtifactConfigMapName generates a DNS-1123 safe immutable ConfigMap
// name bound to the Application name and manifest content hash.
func DeterministicArtifactConfigMapName(appName, manifestHash string) string {
	clean := strings.ToLower(strings.TrimSpace(appName))
	clean = dnsLabelInvalidRe.ReplaceAllString(clean, "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		clean = "app"
	}
	shortHash := manifestHash
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	if shortHash == "" {
		shortHash = "snapshot"
	}
	suffix := "-artifact-" + shortHash
	maxPrefix := 63 - len(suffix)
	if len(clean) > maxPrefix {
		clean = strings.TrimRight(clean[:maxPrefix], "-")
	}
	return clean + suffix
}

// ArtifactPublicationTokenInput contains every immutable field bound by a publication review token.
type ArtifactPublicationTokenInput struct {
	ApplicationUID              string
	ApplicationNamespace        string
	ApplicationName             string
	ExpectedResourceVersion     string
	ExpectedCurrentManifestHash string
	ExpectedCurrentConfigMap    string
	ConfigMapName               string
	ManifestHash                string
	Artifact                    *pipelinesv1alpha1.InlineArtifact
}

// ComputeArtifactPublicationToken deterministically binds exact manifest bytes,
// shared artifact identity, target Application UID, and expected current intent.
func ComputeArtifactPublicationToken(in *ArtifactPublicationTokenInput) string {
	repo := ""
	rev := ""
	var imagePairs []string
	if in.Artifact != nil {
		if norm, err := CanonicalArtifactRepository(in.Artifact.Repository); err == nil {
			repo = norm
		} else {
			repo = strings.TrimSpace(in.Artifact.Repository)
		}
		rev = in.Artifact.Revision
		for _, comp := range sortedArtifactComponentNames(in.Artifact.Images) {
			imagePairs = append(imagePairs, comp+"="+string(in.Artifact.Images[comp]))
		}
	}
	parts := []string{
		"pub-v1",
		in.ApplicationUID,
		in.ApplicationNamespace,
		in.ApplicationName,
		in.ExpectedResourceVersion,
		in.ExpectedCurrentManifestHash,
		in.ExpectedCurrentConfigMap,
		in.ConfigMapName,
		in.ManifestHash,
		repo,
		rev,
		strings.Join(imagePairs, ","),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "pub-" + hex.EncodeToString(sum[:16])
}

func sortedArtifactComponentNames(images map[string]pipelinesv1alpha1.ArtifactImageReference) []string {
	names := make([]string, 0, len(images))
	for k := range images {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

func artifactWorkloadPodSpecPath(kind string) []string {
	switch kind {
	case "Pod":
		return []string{"spec"}
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "ReplicationController", "Job", "Rollout":
		return []string{"spec", "template", "spec"}
	case "CronJob":
		return []string{"spec", "jobTemplate", "spec", "template", "spec"}
	default:
		return nil
	}
}

func isArtifactClusterScopedKind(kind string) bool {
	switch kind {
	case "Namespace", "Node", "PersistentVolume", "ClusterRole", "ClusterRoleBinding",
		"CustomResourceDefinition", "StorageClass", "IngressClass", "PriorityClass",
		"ValidatingWebhookConfiguration", "MutatingWebhookConfiguration", "RuntimeClass":
		return true
	default:
		return false
	}
}
