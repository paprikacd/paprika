package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextensionsclientset "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/openapi"
)

const (
	openAPIFetchWorkers       = 6
	clusterDiscoveryWorkers   = 4
	maxLiveOpenSchemaCRDSamps = 12
	liveCRDSamplePageLimit    = 3
	liveNamespacesPageLimit   = 200
)

// ClusterSchemaClients bundles the Kubernetes API clients used by SchemaCatalog
// to discover live API resources, OpenAPI v3 schemas, CRD printer columns,
// namespaces, and unstructured custom fields directly from a cluster's API.
type ClusterSchemaClients struct {
	Discovery     discovery.DiscoveryInterface
	APIExtensions apiextensionsclientset.Interface
	Core          kubernetes.Interface
	Dynamic       dynamic.Interface
}

type discoveredAPIResource struct {
	Group      string
	Version    string
	APIVersion string
	Resource   string
	Kind       string
	Namespaced bool
	IsCRD      bool
}

type clusterDiscoveryResult struct {
	Types          []TriggerSchemaType
	Namespaces     []string
	AnnotationKeys []string
	HasK8sBuiltins bool
}

type openAPIV3Doc struct {
	Components struct {
		Schemas map[string]*openAPIV3Schema `json:"schemas"`
	} `json:"components"`
}

type openAPIV3Schema struct {
	Ref                   string                      `json:"$ref,omitempty"`
	Type                  string                      `json:"type,omitempty"`
	Description           string                      `json:"description,omitempty"`
	Enum                  []json.RawMessage           `json:"enum,omitempty"`
	Properties            map[string]*openAPIV3Schema `json:"properties,omitempty"`
	Items                 *openAPIV3Schema            `json:"items,omitempty"`
	AllOf                 []*openAPIV3Schema          `json:"allOf,omitempty"`
	OneOf                 []*openAPIV3Schema          `json:"oneOf,omitempty"`
	AnyOf                 []*openAPIV3Schema          `json:"anyOf,omitempty"`
	AdditionalProperties  json.RawMessage             `json:"additionalProperties,omitempty"`
	PreserveUnknownFields bool                        `json:"x-kubernetes-preserve-unknown-fields,omitempty"` //nolint:tagliatelle // Kubernetes OpenAPI v3 vendor extension
	IntOrString           bool                        `json:"x-kubernetes-int-or-string,omitempty"`           //nolint:tagliatelle // Kubernetes OpenAPI v3 vendor extension
	GVKList               []openAPIGVK                `json:"x-kubernetes-group-version-kind,omitempty"`      //nolint:tagliatelle // Kubernetes OpenAPI v3 vendor extension
}

type openAPIGVK struct {
	Group   string `json:"group"`
	Version string `json:"version"`
	Kind    string `json:"kind"`
}

type openAPIGroupCache struct {
	mu    sync.RWMutex
	byURL map[string]map[string]*parsedOpenAPISchema // serverRelativeURL -> gvkKey -> parsed schema
}

type parsedOpenAPISchema struct {
	Description string
	Fields      []TriggerSchemaField
}

func newOpenAPIGroupCache() *openAPIGroupCache {
	return &openAPIGroupCache{
		byURL: make(map[string]map[string]*parsedOpenAPISchema),
	}
}

func (c *openAPIGroupCache) get(url string) (map[string]*parsedOpenAPISchema, bool) {
	if c == nil || url == "" {
		return nil, false
	}
	c.mu.RLock()
	val, ok := c.byURL[url]
	c.mu.RUnlock()
	return val, ok
}

func (c *openAPIGroupCache) put(url string, parsed map[string]*parsedOpenAPISchema) {
	if c == nil || url == "" {
		return
	}
	c.mu.Lock()
	if len(c.byURL) >= 512 {
		c.byURL = make(map[string]map[string]*parsedOpenAPISchema)
	}
	c.byURL[url] = parsed
	c.mu.Unlock()
}

func discoverClusterFromK8sAPI(
	ctx context.Context,
	clusterName string,
	clients ClusterSchemaClients,
	openAPICache *openAPIGroupCache,
) clusterDiscoveryResult {
	var out clusterDiscoveryResult
	crdByGVK, crdMetaByKind := listClusterCRDsMap(ctx, clients.APIExtensions, clusterName)
	apiResources := listPreferredAPIResources(ctx, clients.Discovery, crdMetaByKind)

	if len(apiResources) > 0 {
		gvSchemas := fetchOpenAPIV3ForResources(ctx, clients.Discovery, apiResources, openAPICache)
		out.Types = buildDiscoveredResourceTypes(clusterName, apiResources, gvSchemas, crdByGVK)
		for i := range out.Types {
			if out.Types[i].Category == SchemaCategoryK8sBuiltin {
				out.HasK8sBuiltins = true
				break
			}
		}
	} else if len(crdByGVK) > 0 {
		// Fallback when only apiextensions clientset was registered (e.g. unit fakes without discovery).
		for _, parsed := range crdByGVK {
			out.Types = append(out.Types, parsed.schemaType)
		}
	}

	out.Namespaces = listClusterNamespaces(ctx, clients.Core)
	out.AnnotationKeys = enrichOpenSchemaCRDsFromK8sAPI(ctx, clients.Dynamic, out.Types)
	return out
}

type parsedCRDRecord struct {
	schemaType TriggerSchemaType
	printer    []apiextensionsv1.CustomResourceColumnDefinition
}

func listClusterCRDsMap(
	ctx context.Context,
	ext apiextensionsclientset.Interface,
	clusterName string,
) (byGVK map[string]*parsedCRDRecord, crdKinds map[string]bool) {
	if ext == nil {
		return nil, nil
	}
	listCtx, cancel := context.WithTimeout(ctx, defaultCRDDiscoveryLimit)
	defer cancel()
	list, err := ext.ApiextensionsV1().CustomResourceDefinitions().List(listCtx, metav1.ListOptions{})
	if err != nil || list == nil {
		return nil, nil
	}
	byGVK = make(map[string]*parsedCRDRecord, len(list.Items))
	crdKinds = make(map[string]bool, len(list.Items))
	for i := range list.Items {
		crd := &list.Items[i]
		parsed, ok := parseCRDToSchemaType(crd, clusterName)
		if !ok {
			continue
		}
		ver := pickPreferredCRDVersion(crd.Spec.Versions)
		var cols []apiextensionsv1.CustomResourceColumnDefinition
		if ver != nil {
			cols = ver.AdditionalPrinterColumns
		}
		key := gvkLookupKey(parsed.Group, parsed.Version, parsed.Kind)
		byGVK[key] = &parsedCRDRecord{schemaType: parsed, printer: cols}
		crdKinds[strings.ToLower(parsed.Group)+"|"+strings.ToLower(parsed.Kind)] = true
	}
	return byGVK, crdKinds
}

func listPreferredAPIResources(
	ctx context.Context,
	disc discovery.DiscoveryInterface,
	crdKinds map[string]bool,
) []discoveredAPIResource {
	if disc == nil {
		return nil
	}
	lists, err := discovery.ServerPreferredResources(disc)
	if len(lists) == 0 && err != nil {
		return nil
	}
	_ = ctx
	seen := make(map[string]struct{}, 64)
	out := make([]discoveredAPIResource, 0, 64)
	for _, list := range lists {
		out = appendAPIResourceList(list, crdKinds, seen, out)
	}
	return out
}

func appendAPIResourceList(
	list *metav1.APIResourceList,
	crdKinds map[string]bool,
	seen map[string]struct{},
	out []discoveredAPIResource,
) []discoveredAPIResource {
	if list == nil {
		return out
	}
	gv, parseErr := schema.ParseGroupVersion(list.GroupVersion)
	if parseErr != nil {
		return out
	}
	for i := range list.APIResources {
		res := &list.APIResources[i]
		if !isWatchableAPIResource(res) {
			continue
		}
		key := gvkLookupKey(gv.Group, gv.Version, res.Kind)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		isCRD := crdKinds[strings.ToLower(gv.Group)+"|"+strings.ToLower(res.Kind)] || !isBuiltInKubernetesGroup(gv.Group)
		out = append(out, discoveredAPIResource{
			Group:      gv.Group,
			Version:    gv.Version,
			APIVersion: list.GroupVersion,
			Resource:   res.Name,
			Kind:       res.Kind,
			Namespaced: res.Namespaced,
			IsCRD:      isCRD,
		})
	}
	return out
}

func isWatchableAPIResource(res *metav1.APIResource) bool {
	if res == nil || res.Kind == "" || res.Name == "" || strings.Contains(res.Name, "/") {
		return false
	}
	if len(res.Verbs) == 0 {
		return true
	}
	return slices.Contains(res.Verbs, "list") || slices.Contains(res.Verbs, "watch")
}

func isBuiltInKubernetesGroup(group string) bool {
	if group == "" {
		return true
	}
	switch group {
	case "apps", "autoscaling", "batch", "extensions", "policy":
		return true
	}
	return strings.HasSuffix(group, ".k8s.io")
}

func openAPIGVPath(group, version string) string {
	if group == "" {
		return "api/" + version
	}
	return "apis/" + group + "/" + version
}

func fetchOpenAPIV3ForResources(
	ctx context.Context,
	disc discovery.DiscoveryInterface,
	resources []discoveredAPIResource,
	cache *openAPIGroupCache,
) map[string]*parsedOpenAPISchema {
	neededPaths := resolveNeededOpenAPIPaths(disc, resources)
	if len(neededPaths) == 0 {
		return nil
	}

	fetchCtx, cancel := context.WithTimeout(ctx, defaultCRDDiscoveryLimit)
	defer cancel()

	var (
		mu     sync.Mutex
		merged = make(map[string]*parsedOpenAPISchema, len(resources))
		sem    = make(chan struct{}, openAPIFetchWorkers)
		wg     sync.WaitGroup
	)
	for _, gv := range neededPaths {
		wg.Add(1)
		go func(groupVer openapi.GroupVersion) {
			defer wg.Done()
			fetchSingleOpenAPIGV(fetchCtx, groupVer, cache, sem, &mu, merged)
		}(gv)
	}
	wg.Wait()
	return merged
}

func resolveNeededOpenAPIPaths(disc discovery.DiscoveryInterface, resources []discoveredAPIResource) []openapi.GroupVersion {
	if disc == nil || len(resources) == 0 {
		return nil
	}
	oaClient := disc.OpenAPIV3()
	if oaClient == nil {
		return nil
	}
	paths, err := oaClient.Paths()
	if err != nil || len(paths) == 0 {
		return nil
	}
	return collectNeededOpenAPIPaths(resources, paths)
}

func fetchSingleOpenAPIGV(
	ctx context.Context,
	gv openapi.GroupVersion,
	cache *openAPIGroupCache,
	sem chan struct{},
	mu *sync.Mutex,
	merged map[string]*parsedOpenAPISchema,
) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return
	}
	parsed := fetchOrCachedOpenAPIGV(ctx, gv, cache)
	if len(parsed) == 0 {
		return
	}
	mu.Lock()
	for k, v := range parsed {
		merged[k] = v
	}
	mu.Unlock()
}

func collectNeededOpenAPIPaths(resources []discoveredAPIResource, paths map[string]openapi.GroupVersion) []openapi.GroupVersion {
	seen := make(map[string]struct{}, 32)
	out := make([]openapi.GroupVersion, 0, 32)
	for i := range resources {
		p := openAPIGVPath(resources[i].Group, resources[i].Version)
		if _, dup := seen[p]; dup {
			continue
		}
		if gv, ok := paths[p]; ok && gv != nil {
			seen[p] = struct{}{}
			out = append(out, gv)
		}
	}
	return out
}

func fetchOrCachedOpenAPIGV(
	ctx context.Context,
	gv openapi.GroupVersion,
	cache *openAPIGroupCache,
) map[string]*parsedOpenAPISchema {
	relURL := gv.ServerRelativeURL()
	if cached, ok := cache.get(relURL); ok {
		return cached
	}
	raw, err := openapi.ToGroupVersionWithContext(gv).SchemaWithContext(ctx, "application/json")
	if err != nil || len(raw) == 0 {
		return nil
	}
	parsed := parseOpenAPIV3Document(raw)
	if len(parsed) > 0 {
		cache.put(relURL, parsed)
	}
	return parsed
}

func parseOpenAPIV3Document(raw []byte) map[string]*parsedOpenAPISchema {
	var doc openAPIV3Doc
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Components.Schemas) == 0 {
		return nil
	}
	out := make(map[string]*parsedOpenAPISchema, 16)
	for name, sch := range doc.Components.Schemas {
		if sch == nil || len(sch.GVKList) == 0 || isListOrMetaKind(sch.GVKList) {
			continue
		}
		fields := extractOpenAPIV3RootFields(name, sch, doc.Components.Schemas)
		parsed := &parsedOpenAPISchema{
			Description: firstSentence(sch.Description, 180),
			Fields:      fields,
		}
		for _, gvk := range sch.GVKList {
			key := gvkLookupKey(gvk.Group, gvk.Version, gvk.Kind)
			if existing, ok := out[key]; !ok || len(parsed.Fields) > len(existing.Fields) {
				out[key] = parsed
			}
		}
	}
	return out
}

func isListOrMetaKind(gvks []openAPIGVK) bool {
	if len(gvks) != 1 {
		// Meta helper types (DeleteOptions, WatchEvent, ListOptions) list dozens of GVKs.
		return len(gvks) > 2
	}
	k := gvks[0].Kind
	return strings.HasSuffix(k, "List") || k == "Status" || k == "APIResourceList" || k == "APIGroup" || k == "APIGroupList"
}

func extractOpenAPIV3RootFields(rootName string, root *openAPIV3Schema, schemas map[string]*openAPIV3Schema) []TriggerSchemaField {
	if root == nil || len(root.Properties) == 0 {
		return nil
	}
	visiting := map[string]bool{rootName: true}
	fields := make([]TriggerSchemaField, 0, 64)
	for _, sec := range prioritizedV3TopSections(root.Properties) {
		if len(fields) >= maxCRDSchemaFields {
			break
		}
		walkOpenAPIV3Prop(sec, root.Properties[sec], schemas, visiting, 1, &fields)
	}
	return fields
}

func prioritizedV3TopSections(props map[string]*openAPIV3Schema) []string {
	var out []string
	for _, pref := range []string{"status", "spec"} {
		if _, ok := props[pref]; ok {
			out = append(out, pref)
		}
	}
	var rest []string
	for k := range props {
		if k != "status" && k != "spec" && k != "apiVersion" && k != "kind" && k != "metadata" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func resolveOpenAPIV3Schema(
	s *openAPIV3Schema,
	schemas map[string]*openAPIV3Schema,
	visiting map[string]bool,
) (resolved *openAPIV3Schema, refName, desc string, cyclic bool) {
	if s == nil {
		return nil, "", "", false
	}
	desc = s.Description
	cur := s
	for range 4 {
		targetRef := extractSchemaRef(cur)
		if targetRef == "" {
			return cur, refName, firstNonEmpty(desc, cur.Description), false
		}
		if visiting[targetRef] {
			return nil, targetRef, desc, true
		}
		next, ok := schemas[targetRef]
		if !ok || next == nil {
			return cur, refName, firstNonEmpty(desc, cur.Description), false
		}
		refName = targetRef
		if desc == "" {
			desc = next.Description
		}
		cur = next
	}
	return cur, refName, firstNonEmpty(desc, cur.Description), false
}

func extractSchemaRef(s *openAPIV3Schema) string {
	const prefix = "#/components/schemas/"
	if strings.HasPrefix(s.Ref, prefix) {
		return strings.TrimPrefix(s.Ref, prefix)
	}
	if len(s.AllOf) == 1 && s.AllOf[0] != nil && strings.HasPrefix(s.AllOf[0].Ref, prefix) {
		return strings.TrimPrefix(s.AllOf[0].Ref, prefix)
	}
	return ""
}

func normalizeOpenAPIV3Type(prop *openAPIV3Schema) string {
	if prop.IntOrString {
		return "string"
	}
	if mapped, ok := openAPIScalarTypes[prop.Type]; ok {
		return mapped
	}
	if inferred := inferUnionOpenAPIV3Type(prop.OneOf, prop.AnyOf); inferred != "" {
		return inferred
	}
	if additionalPropsIsMap(prop.AdditionalProperties) {
		return "map"
	}
	if prop.Type == "object" {
		return "object"
	}
	return "string"
}

func inferUnionOpenAPIV3Type(oneOf, anyOf []*openAPIV3Schema) string {
	branches := oneOf
	if len(branches) == 0 {
		branches = anyOf
	}
	fallback := ""
	for _, b := range branches {
		if b == nil {
			continue
		}
		if b.Type == "string" {
			return "string"
		}
		if mapped, ok := openAPIScalarTypes[b.Type]; ok && fallback == "" {
			fallback = mapped
		}
	}
	return fallback
}

func walkOpenAPIV3Prop(
	prefix string,
	raw *openAPIV3Schema,
	schemas map[string]*openAPIV3Schema,
	visiting map[string]bool,
	depth int,
	out *[]TriggerSchemaField,
) {
	if raw == nil || len(*out) >= maxCRDSchemaFields || depth > maxCRDSchemaDepth {
		return
	}
	prop, refName, desc, cyclic := resolveOpenAPIV3Schema(raw, schemas, visiting)
	if cyclic {
		*out = append(*out, TriggerSchemaField{
			Path:             prefix,
			CELExpr:          prefix,
			ValueType:        "object",
			Description:      firstSentence(desc, 140),
			RequiresHasCheck: true,
			Source:           "openapi",
		})
		return
	}
	if prop == nil {
		return
	}
	if refName != "" {
		visiting[refName] = true
		defer delete(visiting, refName)
	}
	if prop.Type == "array" {
		walkOpenAPIV3Array(prefix, prop, desc, schemas, visiting, depth, out)
		return
	}
	if len(prop.Properties) == 0 {
		*out = append(*out, openAPIV3PropToField(prefix, prop, desc))
		return
	}
	if prop.PreserveUnknownFields {
		*out = append(*out, openAPIV3PropToField(prefix, prop, desc))
	}
	walkOpenAPIV3Children(prefix, prop.Properties, schemas, visiting, depth, out)
}

func walkOpenAPIV3Children(
	prefix string,
	props map[string]*openAPIV3Schema,
	schemas map[string]*openAPIV3Schema,
	visiting map[string]bool,
	depth int,
	out *[]TriggerSchemaField,
) {
	containers := appendOpenAPIV3LeafProps(prefix, props, schemas, visiting, out)
	if depth >= maxCRDSchemaDepth {
		return
	}
	for _, k := range containers {
		if len(*out) >= maxCRDSchemaFields {
			return
		}
		walkOpenAPIV3Prop(prefix+"."+k, props[k], schemas, visiting, depth+1, out)
	}
}

func walkOpenAPIV3Array(
	prefix string,
	prop *openAPIV3Schema,
	desc string,
	schemas map[string]*openAPIV3Schema,
	visiting map[string]bool,
	depth int,
	out *[]TriggerSchemaField,
) {
	field := openAPIV3PropToField(prefix, prop, desc)
	itemSchema, itemRef, _, cyclic := resolveOpenAPIV3Schema(prop.Items, schemas, visiting)
	field.ArrayItemType = inferOpenAPIV3ArrayItemType(itemSchema, cyclic)
	*out = append(*out, field)
	if itemSchema == nil || cyclic || len(itemSchema.Properties) == 0 || depth >= maxCRDSchemaDepth {
		return
	}
	if itemRef != "" {
		visiting[itemRef] = true
		defer delete(visiting, itemRef)
	}
	walkOpenAPIV3Children(prefix+"[]", itemSchema.Properties, schemas, visiting, depth+1, out)
}

func inferOpenAPIV3ArrayItemType(itemSchema *openAPIV3Schema, cyclic bool) string {
	if itemSchema == nil || cyclic {
		return ""
	}
	if len(itemSchema.Properties) > 0 {
		return "object"
	}
	return normalizeOpenAPIV3Type(itemSchema)
}

func appendOpenAPIV3LeafProps(
	prefix string,
	props map[string]*openAPIV3Schema,
	schemas map[string]*openAPIV3Schema,
	visiting map[string]bool,
	out *[]TriggerSchemaField,
) []string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var containers []string
	for _, k := range keys {
		if len(*out) >= maxCRDSchemaFields {
			return containers
		}
		resolved, _, desc, cyclic := resolveOpenAPIV3Schema(props[k], schemas, visiting)
		if resolved == nil || cyclic {
			continue
		}
		if resolved.Type == "array" || len(resolved.Properties) > 0 {
			containers = append(containers, k)
			continue
		}
		*out = append(*out, openAPIV3PropToField(prefix+"."+k, resolved, desc))
	}
	return containers
}

func openAPIV3PropToField(path string, prop *openAPIV3Schema, desc string) TriggerSchemaField {
	valType := internString(normalizeOpenAPIV3Type(prop))
	preserve := prop.PreserveUnknownFields || additionalPropsAllowsUnknown(prop.AdditionalProperties)
	internedPath := internString(path)
	return TriggerSchemaField{
		Path:             internedPath,
		CELExpr:          internedPath,
		ValueType:        valType,
		Description:      firstSentence(firstNonEmpty(desc, prop.Description), 140),
		EnumValues:       extractRawJSONEnums(prop.Enum),
		RequiresHasCheck: true,
		Source:           "openapi",
		PreserveUnknown:  preserve,
	}
}

func additionalPropsAllowsUnknown(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return bytes.Equal(trimmed, []byte("true")) || bytes.Equal(trimmed, []byte("{}"))
}

func additionalPropsIsMap(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("false")) {
		return false
	}
	return bytes.Equal(trimmed, []byte("true")) || trimmed[0] == '{'
}

func extractRawJSONEnums(enums []json.RawMessage) []string {
	if len(enums) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(enums), maxSchemaEnumValues))
	for i := range enums {
		if len(out) >= maxSchemaEnumValues {
			break
		}
		var s string
		if err := json.Unmarshal(enums[i], &s); err == nil && s != "" {
			out = append(out, s)
			continue
		}
		raw := strings.TrimSpace(string(enums[i]))
		if raw != "" && raw != "null" {
			out = append(out, raw)
		}
	}
	return out
}

func buildDiscoveredResourceTypes(
	clusterName string,
	resources []discoveredAPIResource,
	gvSchemas map[string]*parsedOpenAPISchema,
	crdByGVK map[string]*parsedCRDRecord,
) []TriggerSchemaType {
	out := make([]TriggerSchemaType, 0, len(resources))
	for i := range resources {
		res := &resources[i]
		key := gvkLookupKey(res.Group, res.Version, res.Kind)
		oa := gvSchemas[key]
		crdRec := crdByGVK[key]

		category := SchemaCategoryK8sBuiltin
		idPrefix := "k8s:"
		if res.IsCRD || crdRec != nil {
			category = SchemaCategoryClusterCRD
			idPrefix = "crd:"
		}

		fields := assembleDiscoveredFields(res, oa, crdRec)
		desc := resolveDiscoveredDescription(res, oa, crdRec)
		out = append(out, TriggerSchemaType{
			ID:          idPrefix + res.APIVersion + "/" + res.Kind,
			Kind:        res.Kind,
			APIVersion:  res.APIVersion,
			Group:       res.Group,
			Version:     res.Version,
			Resource:    res.Resource,
			Category:    category,
			Description: desc,
			Clusters:    []string{clusterName},
			Namespaced:  res.Namespaced,
			SignalHint:  signalHintForResource(res),
			Fields:      fields,
		})
	}
	return out
}

func assembleDiscoveredFields(
	res *discoveredAPIResource,
	oa *parsedOpenAPISchema,
	crdRec *parsedCRDRecord,
) []TriggerSchemaField {
	var openAPIFields []TriggerSchemaField
	switch {
	case oa != nil && len(oa.Fields) > 0:
		openAPIFields = oa.Fields
	case crdRec != nil && len(crdRec.schemaType.Fields) > 0:
		return crdRec.schemaType.Fields
	}
	var printerFields []TriggerSchemaField
	if crdRec != nil && len(crdRec.printer) > 0 {
		printerFields = extractPrinterColumnFields(crdRec.printer, openAPIFields)
	}
	combined := make([]TriggerSchemaField, 0, len(printerFields)+len(openAPIFields)+12)
	combined = append(combined, printerFields...)
	if res.Kind == "Event" && (res.Group == "" || res.Group == "events.k8s.io") {
		combined = append(combined, TriggerSchemaField{
			Path: "reason", CELExpr: "reason", ValueType: "string",
			Description: "Kubernetes Event reason (e.g. OOMKilled, FailedScheduling, BackOff).",
			Source:      "builtin",
		})
	}
	combined = append(combined, openAPIFields...)
	combined = append(combined, defaultK8sCommonFields()...)
	return deduplicateSchemaFields(combined)
}

func resolveDiscoveredDescription(
	res *discoveredAPIResource,
	oa *parsedOpenAPISchema,
	crdRec *parsedCRDRecord,
) string {
	if oa != nil && oa.Description != "" {
		return oa.Description
	}
	if crdRec != nil && crdRec.schemaType.Description != "" {
		return crdRec.schemaType.Description
	}
	return "Kubernetes API resource " + res.APIVersion + "/" + res.Kind
}

func signalHintForResource(res *discoveredAPIResource) string {
	if res.Kind == "Event" && (res.Group == "" || res.Group == "events.k8s.io") {
		return string(SignalK8sEvent)
	}
	return string(crdSignalKind(res.Resource))
}

func listClusterNamespaces(ctx context.Context, core kubernetes.Interface) []string {
	if core == nil {
		return nil
	}
	listCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	list, err := core.CoreV1().Namespaces().List(listCtx, metav1.ListOptions{Limit: liveNamespacesPageLimit})
	if err != nil || list == nil {
		return nil
	}
	out := make([]string, 0, len(list.Items))
	for i := range list.Items {
		if name := list.Items[i].Name; name != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// enrichOpenSchemaCRDsFromK8sAPI inspects live CRD instances directly via the
// Kubernetes Dynamic API whenever a CRD declares x-kubernetes-preserve-unknown-fields
// or has an open/schemaless definition so custom fields are discovered straight
// from etcd even before any stream events occur.
func enrichOpenSchemaCRDsFromK8sAPI(
	ctx context.Context,
	dyn dynamic.Interface,
	types []TriggerSchemaType,
) []string {
	if dyn == nil || len(types) == 0 {
		return nil
	}
	sampleCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	annKeys := make(map[string]struct{}, 16)
	sampled := 0
	for i := range types {
		if sampled >= maxLiveOpenSchemaCRDSamps || sampleCtx.Err() != nil {
			break
		}
		t := &types[i]
		if t.Category != SchemaCategoryClusterCRD || t.Resource == "" || !needsLiveK8sCustomFieldSampling(t) {
			continue
		}
		sampled++
		sampleCRDCustomFieldsFromAPI(sampleCtx, dyn, t, annKeys)
	}
	return sortedMapKeys(annKeys)
}

func needsLiveK8sCustomFieldSampling(t *TriggerSchemaType) bool {
	openAPICount := 0
	for i := range t.Fields {
		if t.Fields[i].PreserveUnknown {
			return true
		}
		if t.Fields[i].Source == "openapi" {
			openAPICount++
		}
	}
	return openAPICount == 0
}

func sampleCRDCustomFieldsFromAPI(
	ctx context.Context,
	dyn dynamic.Interface,
	t *TriggerSchemaType,
	annKeys map[string]struct{},
) {
	gvr := schema.GroupVersionResource{Group: t.Group, Version: t.Version, Resource: t.Resource}
	list, err := dyn.Resource(gvr).List(ctx, metav1.ListOptions{Limit: liveCRDSamplePageLimit})
	if err != nil || list == nil || len(list.Items) == 0 {
		return
	}
	obs := &observedKindSchema{
		kind:       t.Kind,
		apiVersion: t.APIVersion,
		clusters:   make(map[string]struct{}),
		fields:     make(map[string]*observedFieldEntry),
	}
	for i := range list.Items {
		obj := list.Items[i].Object
		collectAnnotationKeys(obj, annKeys)
		for _, section := range []string{"status", "spec"} {
			if sub, ok := obj[section].(map[string]any); ok {
				walkObservedMap(section, sub, 1, obs.fields)
			}
		}
	}
	if len(obs.fields) > 0 {
		mergeObservedFieldsIntoType(t, obs)
	}
}

func gvkLookupKey(group, version, kind string) string {
	return strings.ToLower(group) + "|" + strings.ToLower(version) + "|" + strings.ToLower(kind)
}

var preferredBuiltinOrder = map[string]int{
	"Pod":                     1,
	"Deployment":              2,
	"StatefulSet":             3,
	"DaemonSet":               4,
	"ReplicaSet":              5,
	"Job":                     6,
	"CronJob":                 7,
	"Service":                 8,
	"Ingress":                 9,
	"Node":                    10,
	"Event":                   11,
	"Namespace":               12,
	"HorizontalPodAutoscaler": 13,
	"PersistentVolumeClaim":   14,
	"NetworkPolicy":           15,
	"PodDisruptionBudget":     16,
	"ConfigMap":               17,
	"Secret":                  18,
}

func builtinSortRank(kind string) int {
	if rank, ok := preferredBuiltinOrder[kind]; ok {
		return rank
	}
	return 100
}
