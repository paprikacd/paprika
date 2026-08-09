package vkeprofile

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPolicyLoadsStrictFixtureAndMatchesObservedContainers(t *testing.T) {
	t.Parallel()

	file, err := os.Open("testdata/policy.yaml")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })

	policy, err := LoadPolicy(file)
	require.NoError(t, err)
	require.Len(t, policy.Entries, 10)
	require.NoError(t, Validate(policy))

	byController := make(map[string]PolicyEntry, len(policy.Entries))
	for _, entry := range policy.Entries {
		byController[entry.Key.ControllerKind+"/"+entry.Key.ControllerName] = entry
	}
	cache := byController["StatefulSet/cache"]
	require.Equal(t, "stateful_unchanged", cache.ResourceClass)
	require.Equal(t, "unchanged", cache.CPULimitPolicy)
	require.Equal(t, "unchanged", cache.MemoryLimitPolicy)
	job := byController["Job/one-off"]
	require.True(t, job.ShortLived)
	require.NotNil(t, job.ShortLivedFitConcurrency)
	require.EqualValues(t, 1, *job.ShortLivedFitConcurrency)

	observed := make([]PolicyKey, 0, len(policy.Entries))
	for _, entry := range policy.Entries {
		observed = append(observed, entry.Key)
	}
	matches, err := Match(policy, observed)
	require.NoError(t, err)
	require.Len(t, matches, len(observed))
	for index, key := range observed {
		require.Equal(t, key, matches[index].Key)
	}
}

func TestPolicyRejectsUnknownFieldsPatternsAndTrailingDocuments(t *testing.T) {
	t.Parallel()

	valid := validPolicyYAML()
	tests := map[string]string{
		"unknown top-level field": strings.Replace(valid, "entries:", "version: 1\nentries:", 1),
		"unknown entry field":     strings.Replace(valid, "    resource_class:", "    inherited_from: base\n    resource_class:", 1),
		"unknown key field":       strings.Replace(valid, "      namespace:", "      pattern: api-*\n      namespace:", 1),
		"wildcard":                strings.Replace(valid, "namespace: apps", "namespace: '*'", 1),
		"YAML anchor":             strings.Replace(valid, "entries:", "entries: &shared", 1),
		"YAML alias":              "entries: &shared []\ncopy: *shared\n",
		"inline merge key":        strings.Replace(valid, "    resource_class: stateless\n", "    <<: {resource_class: stateless}\n", 1),
		"explicit merge tag":      strings.Replace(valid, "    resource_class: stateless\n", "    !!merge '<<': {resource_class: stateless}\n", 1),
		"nested inline merge":     strings.Replace(valid, "      namespace: apps\n", "      <<: {namespace: apps}\n", 1),
		"trailing document":       valid + "---\nentries: []\n",
	}

	for name, document := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadPolicy(strings.NewReader(document))
			require.Error(t, err)
		})
	}

	normalScalar := strings.Replace(valid, "risk_rationale: replicated", "risk_rationale: 'comparison << baseline'", 1)
	_, err := LoadPolicy(strings.NewReader(normalScalar))
	require.NoError(t, err, "merge-like text is valid when it is not a mapping key")
}

func TestPolicyValidatesEnumsEvidenceAndExactKeys(t *testing.T) {
	t.Parallel()

	valid := validEntry()
	tests := map[string]func(*PolicyEntry){
		"empty namespace":             func(entry *PolicyEntry) { entry.Key.Namespace = " " },
		"empty controller kind":       func(entry *PolicyEntry) { entry.Key.ControllerKind = "" },
		"empty controller name":       func(entry *PolicyEntry) { entry.Key.ControllerName = "\t" },
		"empty container name":        func(entry *PolicyEntry) { entry.Key.ContainerName = "" },
		"empty container type":        func(entry *PolicyEntry) { entry.Key.ContainerType = "" },
		"invalid resource class":      func(entry *PolicyEntry) { entry.ResourceClass = "database" },
		"invalid placement class":     func(entry *PolicyEntry) { entry.PlacementClass = "shared" },
		"invalid CPU limit policy":    func(entry *PolicyEntry) { entry.CPULimitPolicy = "omit" },
		"invalid memory limit policy": func(entry *PolicyEntry) { entry.MemoryLimitPolicy = "150%" },
		"invalid risk":                func(entry *PolicyEntry) { entry.Risk = "none" },
		"empty risk rationale":        func(entry *PolicyEntry) { entry.RiskRationale = "  " },
		"invalid owner kind":          func(entry *PolicyEntry) { entry.OwnerKind = "git" },
		"empty owner repository":      func(entry *PolicyEntry) { entry.OwnerRepository = "" },
		"empty owner path":            func(entry *PolicyEntry) { entry.OwnerPath = "\n" },
		"wildcard key":                func(entry *PolicyEntry) { entry.Key.ContainerName = "api-*" },
		"URL user info":               func(entry *PolicyEntry) { entry.OwnerRepository = "https://alice@example.com/org/repo" },
		"URL password":                func(entry *PolicyEntry) { entry.OwnerRepository = "https://alice:secret@example.com/org/repo" },
		"malformed URL user info":     func(entry *PolicyEntry) { entry.OwnerRepository = "https://alice:%zz@example.com/org/repo" },
		"SCP URL user info":           func(entry *PolicyEntry) { entry.OwnerRepository = "git@github.com:example/paprika" },
		"token-like URL query":        func(entry *PolicyEntry) { entry.OwnerRepository = "https://example.com/repo?token=secret" },
		"token-like URL fragment":     func(entry *PolicyEntry) { entry.OwnerRepository = "https://example.com/repo#access_token=secret" },
		"stateful shared without evidence": func(entry *PolicyEntry) {
			entry.ResourceClass = "stateful_unchanged"
			entry.PlacementClass = "selective_shared"
		},
		"stateful omitted CPU without evidence": func(entry *PolicyEntry) {
			entry.ResourceClass = "stateful_unchanged"
			entry.CPULimitPolicy = "omit_after_reprofile"
		},
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entry := valid
			mutate(&entry)
			require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
		})
	}
}

func TestPolicyValidatesMemoryLimitContracts(t *testing.T) {
	t.Parallel()

	positive := int64(400)
	zero := int64(0)
	tests := []struct {
		name    string
		policy  string
		bytes   *int64
		reason  string
		wantErr bool
	}{
		{name: "default 150", policy: "default_150"},
		{name: "unchanged", policy: "unchanged"},
		{name: "exception", policy: "exception", bytes: &positive, reason: "vendor maximum"},
		{name: "exception missing bytes", policy: "exception", reason: "vendor maximum", wantErr: true},
		{name: "exception zero bytes", policy: "exception", bytes: &zero, reason: "vendor maximum", wantErr: true},
		{name: "exception missing reason", policy: "exception", bytes: &positive, wantErr: true},
		{name: "bytes forbidden otherwise", policy: "default_150", bytes: &positive, wantErr: true},
		{name: "reason forbidden otherwise", policy: "unchanged", reason: "not relevant", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			entry := validEntry()
			entry.MemoryLimitPolicy = tt.policy
			entry.MemoryLimitExceptionBytes = tt.bytes
			entry.MemoryLimitExceptionReason = tt.reason
			err := Validate(Policy{Entries: []PolicyEntry{entry}})
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestPolicyRejectsCredentialsAndMalformedURLParametersInBothOwnerFields(t *testing.T) {
	t.Parallel()

	unsafeValues := []string{
		"https://alice@example.com/org/repo/path",
		"https://alice:secret@example.com/org/repo/path",
		"https://alice%3Asecret@example.com/org/repo/path",
		"https://example.com/org/repo/path?token=secret",
		"https://example.com/org/repo/path?%74oken=secret",
		"https://example.com/org/repo/path#access_token=secret",
		"https://example.com/org/repo/path?ref=main;next=dev",
		"https://example.com/org/repo/path?ref=%zz",
		"https://example.com/org/repo/path#ref=%zz",
	}
	for _, unsafeValue := range unsafeValues {
		unsafeValue := unsafeValue
		t.Run("repository rejects "+unsafeValue, func(t *testing.T) {
			t.Parallel()
			entry := validEntry()
			entry.OwnerRepository = unsafeValue
			require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
		})
		t.Run("path rejects "+unsafeValue, func(t *testing.T) {
			t.Parallel()
			entry := validEntry()
			entry.OwnerPath = unsafeValue
			require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
		})
	}

	innocentValues := []string{
		"deploy/user@example.com/chart.yaml",
		"charts/api@v2/templates",
		"team@scope:component",
		"repo/relative/path",
		"deploy/100%/author@team",
		"https://example.com/org/repo/path?author=alice&authority=platform&ref=main",
	}
	for _, innocentValue := range innocentValues {
		innocentValue := innocentValue
		t.Run("path allows "+innocentValue, func(t *testing.T) {
			t.Parallel()
			entry := validEntry()
			entry.OwnerPath = innocentValue
			require.NoError(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
		})
	}

	entry := validEntry()
	entry.OwnerRepository = "https://example.com/org/repo?author=alice&authority=platform&ref=main"
	require.NoError(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
}

func TestPolicyMemoryLimitRecommendationValidation(t *testing.T) {
	t.Parallel()

	current := int64(600)
	entry := validEntry()
	entry.MemoryLimitPolicy = "unchanged"
	require.NoError(t, ValidateRecommendation(&entry, RecommendationInput{
		ProposedMemoryRequestBytes: 400,
		CurrentMemoryLimitBytes:    &current,
		ObservedPeakMemoryBytes:    550,
	}))

	tests := map[string]RecommendationInput{
		"absent current limit": {
			ProposedMemoryRequestBytes: 400, ObservedPeakMemoryBytes: 300,
		},
		"current below proposed request": {
			ProposedMemoryRequestBytes: 700, CurrentMemoryLimitBytes: &current, ObservedPeakMemoryBytes: 500,
		},
		"current below observed peak": {
			ProposedMemoryRequestBytes: 400, CurrentMemoryLimitBytes: &current, ObservedPeakMemoryBytes: 650,
		},
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Error(t, ValidateRecommendation(&entry, input))
		})
	}

	defaultEntry := validEntry()
	defaultEntry.MemoryLimitPolicy = "default_150"
	limit, err := ProposedMemoryLimitBytes(&defaultEntry, RecommendationInput{ProposedMemoryRequestBytes: 401})
	require.NoError(t, err)
	require.NotNil(t, limit)
	require.EqualValues(t, 602, *limit, "default_150 is 150% of the proposed request, rounded up to a whole byte")

	limit, err = ProposedMemoryLimitBytes(&defaultEntry, RecommendationInput{ProposedMemoryRequestBytes: 400})
	require.NoError(t, err)
	require.EqualValues(t, 600, *limit)

	_, err = ProposedMemoryLimitBytes(&defaultEntry, RecommendationInput{ProposedMemoryRequestBytes: maxDefaultMemoryRequestBytes + 1})
	require.Error(t, err)
}

func TestPolicyShortLivedConcurrencyAndWorkloadAgreement(t *testing.T) {
	t.Parallel()

	concurrency := int32(3)
	first := validEntry()
	first.Key.ControllerKind = "CronJob"
	first.Key.ControllerName = "sweep"
	first.ShortLived = true
	first.ShortLivedFitConcurrency = &concurrency
	second := first
	second.Key.ContainerName = "helper"
	second.Key.ContainerType = "restartable_sidecar"
	require.NoError(t, Validate(Policy{Entries: []PolicyEntry{first, second}}))

	zero := int32(0)
	tests := map[string]func(*PolicyEntry, *PolicyEntry){
		"short lived only Job or CronJob": func(left, _ *PolicyEntry) { left.Key.ControllerKind = "Deployment" },
		"short lived needs concurrency":   func(left, _ *PolicyEntry) { left.ShortLivedFitConcurrency = nil },
		"concurrency must be positive":    func(left, _ *PolicyEntry) { left.ShortLivedFitConcurrency = &zero },
		"long running forbids concurrency": func(left, _ *PolicyEntry) {
			left.ShortLived = false
		},
		"placement must agree":   func(_, right *PolicyEntry) { right.PlacementClass = "core_only" },
		"owner kind must agree":  func(_, right *PolicyEntry) { right.OwnerKind = "provider_managed" },
		"owner repo must agree":  func(_, right *PolicyEntry) { right.OwnerRepository = "provider:vultr" },
		"owner path must agree":  func(_, right *PolicyEntry) { right.OwnerPath = "vke/managed" },
		"short lived must agree": func(_, right *PolicyEntry) { right.ShortLived = false; right.ShortLivedFitConcurrency = nil },
		"concurrency must agree": func(_, right *PolicyEntry) { other := int32(2); right.ShortLivedFitConcurrency = &other },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			left, right := first, second
			mutate(&left, &right)
			require.Error(t, Validate(Policy{Entries: []PolicyEntry{left, right}}))
		})
	}
}

func TestPolicyStatefulRulesAndExceptionReasonsAreIndependent(t *testing.T) {
	t.Parallel()

	entry := validEntry()
	entry.ResourceClass = "stateful_unchanged"
	entry.PlacementClass = "core_only"
	entry.CPULimitPolicy = "unchanged"
	entry.MemoryLimitPolicy = "unchanged"
	require.NoError(t, Validate(Policy{Entries: []PolicyEntry{entry}}))

	entry.PlacementClass = "selective_shared"
	entry.StatefulExceptionReason = "replicated cache tolerates core-node loss"
	require.NoError(t, Validate(Policy{Entries: []PolicyEntry{entry}}))
	entry.StatefulExceptionReason = "*"
	require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}), "wildcards are not evidence")
	entry.StatefulExceptionReason = "replicated cache tolerates core-node loss"

	bytes := int64(500)
	entry.MemoryLimitPolicy = "exception"
	entry.MemoryLimitExceptionBytes = &bytes
	entry.MemoryLimitExceptionReason = ""
	require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}), "stateful evidence cannot replace memory-limit evidence")
	entry.MemoryLimitExceptionReason = "*"
	require.Error(t, Validate(Policy{Entries: []PolicyEntry{entry}}), "wildcards are not memory-limit evidence")

	entry.MemoryLimitPolicy = "unchanged"
	entry.MemoryLimitExceptionBytes = nil
	entry.MemoryLimitExceptionReason = ""
	entry.PlacementClass = "core_only"
	entry.CPULimitPolicy = "bounded"
	entry.StatefulExceptionReason = ""
	require.NoError(t, Validate(Policy{Entries: []PolicyEntry{entry}}), "bounded CPU is valid without a stateful exception")
}

func TestPolicyMatchRejectsDuplicateMissingStaleAndUnmatchedEntries(t *testing.T) {
	t.Parallel()

	first := validEntry()
	second := first
	second.Key.ContainerName = "sidecar"
	second.Key.ContainerType = "restartable_sidecar"
	policy := Policy{Entries: []PolicyEntry{first, second}}

	_, err := Match(Policy{Entries: []PolicyEntry{first}}, []PolicyKey{first.Key, first.Key})
	require.Error(t, err, "duplicate observed matrix entries must fail")

	_, err = Match(policy, []PolicyKey{first.Key})
	require.Error(t, err, "stale policy entries must fail")

	missing := first.Key
	missing.ContainerName = "missing"
	_, err = Match(policy, []PolicyKey{first.Key, missing})
	require.Error(t, err, "observations without policy must fail")

	duplicatePolicy := Policy{Entries: []PolicyEntry{first, first}}
	_, err = Match(duplicatePolicy, []PolicyKey{first.Key})
	require.Error(t, err, "duplicate policy entries must fail")
}

func TestPolicyMatchDeepCopiesOptionalPointerFields(t *testing.T) {
	t.Parallel()

	exceptionBytes := int64(512)
	exception := validEntry()
	exception.MemoryLimitPolicy = "exception"
	exception.MemoryLimitExceptionBytes = &exceptionBytes
	exception.MemoryLimitExceptionReason = "measured vendor floor"

	concurrency := int32(2)
	job := validEntry()
	job.Key.Namespace = "jobs"
	job.Key.ControllerKind = "Job"
	job.Key.ControllerName = "fallback"
	job.Key.ContainerName = "fallback"
	job.ShortLived = true
	job.ShortLivedFitConcurrency = &concurrency

	policy := Policy{Entries: []PolicyEntry{exception, job}}
	matches, err := Match(policy, []PolicyKey{exception.Key, job.Key})
	require.NoError(t, err)
	require.NotSame(t, policy.Entries[0].MemoryLimitExceptionBytes, matches[0].MemoryLimitExceptionBytes)
	require.NotSame(t, policy.Entries[1].ShortLivedFitConcurrency, matches[1].ShortLivedFitConcurrency)

	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		*matches[0].MemoryLimitExceptionBytes = 1024
		*matches[1].ShortLivedFitConcurrency = 4
	}()
	go func() {
		defer wait.Done()
		*policy.Entries[0].MemoryLimitExceptionBytes = 2048
		*policy.Entries[1].ShortLivedFitConcurrency = 8
	}()
	wait.Wait()

	require.EqualValues(t, 1024, *matches[0].MemoryLimitExceptionBytes)
	require.EqualValues(t, 4, *matches[1].ShortLivedFitConcurrency)
	require.EqualValues(t, 2048, *policy.Entries[0].MemoryLimitExceptionBytes)
	require.EqualValues(t, 8, *policy.Entries[1].ShortLivedFitConcurrency)
}

func validEntry() PolicyEntry {
	return PolicyEntry{
		Key: PolicyKey{
			Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api",
			ContainerName: "api", ContainerType: "app",
		},
		ResourceClass: "stateless", PlacementClass: "selective_shared",
		CPULimitPolicy: "bounded", MemoryLimitPolicy: "default_150",
		Risk: "low", RiskRationale: "horizontally replicated and disruption tolerant",
		OwnerKind: "source", OwnerRepository: "https://github.com/example/paprika", OwnerPath: "deploy/api",
	}
}

func validPolicyYAML() string {
	return `entries:
  - key:
      namespace: apps
      controller_kind: Deployment
      controller_name: api
      container_name: api
      container_type: app
    resource_class: stateless
    placement_class: selective_shared
    cpu_limit_policy: bounded
    memory_limit_policy: default_150
    risk: low
    risk_rationale: replicated
    short_lived: false
    owner_kind: source
    owner_repository: https://github.com/example/paprika
    owner_path: deploy/api
`
}
