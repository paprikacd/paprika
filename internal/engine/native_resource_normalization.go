package engine

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

// ServiceSpec serializes publishNotReadyAddresses with omitempty. An explicit
// false therefore matches the omitted live field. Only this core Service field
// is normalized; true, custom resources, and other false fields remain visible.
func normalizeServicePublishNotReadyAddresses(desired, live unstructured.Unstructured) unstructured.Unstructured {
	if desired.GetAPIVersion() != "v1" || desired.GetKind() != "Service" || live.GetAPIVersion() != "v1" || live.GetKind() != "Service" {
		return desired
	}
	value, found, err := unstructured.NestedBool(desired.Object, "spec", "publishNotReadyAddresses")
	if err != nil || !found || value {
		return desired
	}
	if _, present, readErr := unstructured.NestedFieldNoCopy(live.Object, "spec", "publishNotReadyAddresses"); readErr != nil || present {
		return desired
	}
	normalized := desired.DeepCopy()
	unstructured.RemoveNestedField(normalized.Object, "spec", "publishNotReadyAddresses")
	return *normalized
}

// PriorityClass serializes globalDefault with omitempty: an absent value means
// false. Normalize both copies so a live true value still reports drift.
func normalizePriorityClassDefaults(obj unstructured.Unstructured) unstructured.Unstructured {
	if _, present := obj.Object["globalDefault"]; present {
		return obj
	}
	normalized := obj.DeepCopy()
	normalized.Object["globalDefault"] = false
	return *normalized
}

// API storage canonicalizes ResourceQuota quantities just as it does container
// requests. Compare quantity values, without normalizing unrelated CRD fields.
func normalizeQuotaQuantities(obj unstructured.Unstructured) unstructured.Unstructured {
	rawHard, found, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", "hard")
	if err != nil || !found {
		return obj
	}
	hardMap, ok := rawHard.(map[string]interface{})
	if !ok || !quotaMapNeedsNormalization(hardMap) {
		return obj
	}
	normalized := obj.DeepCopy()
	hard, found, err := unstructured.NestedMap(normalized.Object, "spec", "hard")
	if err != nil || !found {
		return obj
	}
	for key, value := range hard {
		if quantity, ok := parseQuantity(value); ok {
			hard[key] = quantity.String()
		}
	}
	// NestedMap was successfully read from this path; setting the same type
	// cannot fail unless the object is concurrently mutated (this is a copy).
	if err := unstructured.SetNestedMap(normalized.Object, hard, "spec", "hard"); err != nil {
		return obj
	}
	return *normalized
}

func quotaMapNeedsNormalization(hard map[string]interface{}) bool {
	for _, value := range hard {
		quantity, ok := parseQuantity(value)
		if !ok {
			continue
		}
		if s, isStr := value.(string); !isStr || s != quantity.String() {
			return true
		}
	}
	return false
}

// NetworkPolicy omits empty rule lists in API responses, and the API server
// drops null fields. A null, absent, or empty spec.ingress or spec.egress list
// therefore means the same thing: no rules of that kind. With the matching
// entry in policyTypes, that denies all traffic of that kind. A live nonempty
// list must remain visible as drift, because an empty desired list denies the
// traffic that the live rules allow.
func normalizeEmptyNetworkPolicyRules(desired, live unstructured.Unstructured) (normalized unstructured.Unstructured, equal bool) {
	needsCopy, ok := inspectNetworkPolicyRules(desired, live)
	if !ok {
		return desired, false
	}
	if !needsCopy {
		return desired, true
	}

	normalizedObject := desired.DeepCopy()
	for _, field := range []string{"ingress", "egress"} {
		dRules, _, _ := networkPolicyRuleListNoCopy(normalizedObject.Object, field)
		if len(dRules) == 0 {
			unstructured.RemoveNestedField(normalizedObject.Object, "spec", field)
			continue
		}
		for _, rule := range dRules {
			pruneEmptyNetworkPolicyLists(rule)
		}
	}
	if spec, ok := normalizedObject.Object["spec"].(map[string]interface{}); ok {
		pruneEmptyNetworkPolicyLists(spec["podSelector"])
	}
	return *normalizedObject, true
}

func inspectNetworkPolicyRules(desired, live unstructured.Unstructured) (needsCopy, ok bool) {
	for _, field := range []string{"ingress", "egress"} {
		fieldNeedsCopy, fieldOK := inspectNetworkPolicyRuleField(desired.Object, live.Object, field)
		if !fieldOK {
			return false, false
		}
		if fieldNeedsCopy {
			needsCopy = true
		}
	}
	if !needsCopy && networkPolicyPodSelectorNeedsCopy(desired.Object) {
		needsCopy = true
	}
	return needsCopy, true
}

func inspectNetworkPolicyRuleField(desiredObj, liveObj map[string]interface{}, field string) (needsCopy, ok bool) {
	dRules, dFound, dOK := networkPolicyRuleListNoCopy(desiredObj, field)
	lRules, _, lOK := networkPolicyRuleListNoCopy(liveObj, field)
	if !dOK || !lOK {
		return false, false
	}
	if len(dRules) == 0 {
		if len(lRules) != 0 {
			return false, false
		}
		return dFound, true
	}
	return hasEmptyNetworkPolicyCollection(dRules), true
}

func networkPolicyPodSelectorNeedsCopy(obj map[string]interface{}) bool {
	spec, isMap := obj["spec"].(map[string]interface{})
	if !isMap {
		return false
	}
	return hasEmptyNetworkPolicyCollection(spec["podSelector"])
}

// networkPolicyRuleListNoCopy reads spec.<field> as a rule list without deep
// copying. A null or absent field is an empty list. A value of any other type
// is not a rule list, and ok is false.
func networkPolicyRuleListNoCopy(obj map[string]interface{}, field string) (rules []interface{}, found, ok bool) {
	value, found, err := unstructured.NestedFieldNoCopy(obj, "spec", field)
	if err != nil {
		return nil, false, false
	}
	if !found || value == nil {
		return nil, found, true
	}
	rules, ok = value.([]interface{})
	return rules, found, ok
}

func hasEmptyNetworkPolicyCollection(value interface{}) bool {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, child := range v {
			if networkPolicyOmitEmptyKeys[key] && isEmptyCollection(child) {
				return true
			}
			if hasEmptyNetworkPolicyCollection(child) {
				return true
			}
		}
	case []interface{}:
		for _, child := range v {
			if hasEmptyNetworkPolicyCollection(child) {
				return true
			}
		}
	}
	return false
}

// networkPolicyOmitEmptyKeys are the NetworkPolicy list and map fields that
// the API types tag omitempty. For these fields an empty value is stored as an
// absent key, so an empty desired value must match a live object that has no
// key. Selectors are not in this set: an empty podSelector or
// namespaceSelector inside a peer selects all pods or namespaces, and the API
// server keeps it.
var networkPolicyOmitEmptyKeys = map[string]bool{
	"ports":            true,
	"from":             true,
	"to":               true,
	"except":           true,
	"matchLabels":      true,
	"matchExpressions": true,
	"values":           true,
}

// pruneEmptyNetworkPolicyLists removes, in place, the omitempty keys whose
// value is null, an empty list, or an empty map. The caller passes a value
// from a deep copy of the desired object.
func pruneEmptyNetworkPolicyLists(value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, child := range v {
			if networkPolicyOmitEmptyKeys[key] && isEmptyCollection(child) {
				delete(v, key)
				continue
			}
			pruneEmptyNetworkPolicyLists(child)
		}
	case []interface{}:
		for _, child := range v {
			pruneEmptyNetworkPolicyLists(child)
		}
	}
}

func isEmptyCollection(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return true
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	default:
		return false
	}
}
