package health

import (
	"fmt"
	"reflect"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

type fieldLookupState uint8

const (
	lookupFallback fieldLookupState = iota
	lookupHit
	lookupAbsent
)

// healthActivation implements CEL's interpreter.Activation with lazy,
// zero-JSON-roundtrip field access for app, status, and http probe values.
// Unreferenced variables and short-circuited branches (such as http.bodyJson
// when http.statusCode != 200) perform zero marshaling or JSON parsing.
type healthActivation struct {
	app        *paprikav1.Application
	httpResult *HTTPResult

	appVal    ref.Val
	statusVal ref.Val
	httpVal   ref.Val
}

func newHealthActivation(app *paprikav1.Application, httpResult *HTTPResult) *healthActivation {
	return &healthActivation{app: app, httpResult: httpResult}
}

func (a *healthActivation) ResolveName(name string) (any, bool) {
	switch name {
	case "http":
		return a.resolveHTTP()
	case "app":
		return a.resolveApp()
	case "status":
		return a.resolveStatus()
	default:
		return nil, false
	}
}

func (a *healthActivation) resolveHTTP() (any, bool) {
	if a.httpResult == nil {
		return nil, false
	}
	if a.httpVal == nil {
		a.httpVal = newHTTPResultMapper(a.httpResult)
	}
	return a.httpVal, true
}

func (a *healthActivation) resolveApp() (any, bool) {
	if a.app == nil {
		return nil, false
	}
	if a.appVal == nil {
		a.appVal = newAppSpecMapper(&a.app.Spec)
	}
	return a.appVal, true
}

func (a *healthActivation) resolveStatus() (any, bool) {
	if a.app == nil {
		return nil, false
	}
	if a.statusVal == nil {
		a.statusVal = newAppStatusMapper(&a.app.Status)
	}
	return a.statusVal, true
}

func (a *healthActivation) Parent() interpreter.Activation { return nil }

// lazyStructMapper implements CEL's traits.Mapper with an O(1) direct fast path
// for common fields and an on-demand materialized map fallback for uncommon or
// deeply nested fields, preserving 100% parity with JSON struct conversion.
type lazyStructMapper struct {
	fast         func(key string) (ref.Val, fieldLookupState)
	materialize  func() map[string]any
	materialized traits.Mapper
}

var _ traits.Mapper = (*lazyStructMapper)(nil)

func (m *lazyStructMapper) ensureMaterialized() traits.Mapper {
	if m.materialized == nil {
		raw := m.materialize()
		if raw == nil {
			raw = map[string]any{}
		}
		val := types.DefaultTypeAdapter.NativeToValue(raw)
		if mapper, ok := val.(traits.Mapper); ok {
			m.materialized = mapper
		}
	}
	return m.materialized
}

func (m *lazyStructMapper) Find(key ref.Val) (ref.Val, bool) {
	if ks, ok := key.(types.String); ok && m.fast != nil {
		val, state := m.fast(string(ks))
		switch state {
		case lookupHit:
			return val, true
		case lookupAbsent:
			return nil, false
		case lookupFallback:
		}
	}
	return m.ensureMaterialized().Find(key)
}

func (m *lazyStructMapper) Contains(key ref.Val) ref.Val {
	_, found := m.Find(key)
	return types.Bool(found)
}

func (m *lazyStructMapper) Get(key ref.Val) ref.Val {
	if val, found := m.Find(key); found {
		return val
	}
	return types.ValOrErr(key, "no such key: %v", key)
}

func (m *lazyStructMapper) Size() ref.Val {
	return m.ensureMaterialized().Size()
}

func (m *lazyStructMapper) Iterator() traits.Iterator {
	return m.ensureMaterialized().Iterator()
}

func (m *lazyStructMapper) ConvertToNative(typeDesc reflect.Type) (any, error) {
	val, err := m.ensureMaterialized().ConvertToNative(typeDesc)
	if err != nil {
		return nil, fmt.Errorf("convert lazy CEL map to %v: %w", typeDesc, err)
	}
	return val, nil
}

func (m *lazyStructMapper) ConvertToType(typeValue ref.Type) ref.Val {
	return m.ensureMaterialized().ConvertToType(typeValue)
}

func (m *lazyStructMapper) Equal(other ref.Val) ref.Val {
	return m.ensureMaterialized().Equal(other)
}

func (m *lazyStructMapper) Type() ref.Type { return types.MapType }

func (m *lazyStructMapper) Value() any {
	return m.ensureMaterialized().Value()
}

func newHTTPResultMapper(res *HTTPResult) *lazyStructMapper {
	var (
		jsonParsed bool
		jsonVal    ref.Val
		headersVal ref.Val
	)
	decodeJSON := func() ref.Val {
		if !jsonParsed {
			jsonParsed = true
			if decoded := parseJSONBody(res.Body); decoded != nil {
				jsonVal = types.DefaultTypeAdapter.NativeToValue(decoded)
			} else {
				jsonVal = types.NullValue
			}
		}
		return jsonVal
	}
	return &lazyStructMapper{
		fast: func(key string) (ref.Val, fieldLookupState) {
			switch key {
			case "statusCode":
				return types.Int(res.StatusCode), lookupHit
			case "body":
				return types.String(res.Body), lookupHit
			case "headers":
				if headersVal == nil {
					headersVal = types.DefaultTypeAdapter.NativeToValue(res.Headers)
				}
				return headersVal, lookupHit
			case "bodyJson", "json":
				return decodeJSON(), lookupHit
			default:
				return nil, lookupAbsent
			}
		},
		materialize: func() map[string]any {
			decoded := parseJSONBody(res.Body)
			return map[string]any{
				"statusCode": res.StatusCode,
				"body":       res.Body,
				"headers":    res.Headers,
				"bodyJson":   decoded,
				"json":       decoded,
			}
		},
	}
}

func nonEmptyString(s string) (ref.Val, fieldLookupState) {
	if s == "" {
		return nil, lookupAbsent
	}
	return types.String(s), lookupHit
}

func newAppSpecMapper(spec *paprikav1.ApplicationSpec) *lazyStructMapper {
	var (
		paramsVal ref.Val
		sourceVal ref.Val
	)
	return &lazyStructMapper{
		fast: func(key string) (ref.Val, fieldLookupState) {
			switch key {
			case "project":
				return nonEmptyString(spec.Project)
			case "strategy":
				return nonEmptyString(string(spec.Strategy))
			case "syncPolicy":
				return nonEmptyString(string(spec.SyncPolicy))
			case "parameters":
				if len(spec.Parameters) == 0 {
					return nil, lookupAbsent
				}
				if paramsVal == nil {
					paramsVal = types.DefaultTypeAdapter.NativeToValue(spec.Parameters)
				}
				return paramsVal, lookupHit
			case "source":
				if sourceVal == nil {
					sourceVal = newAppSourceMapper(&spec.Source)
				}
				return sourceVal, lookupHit
			default:
				return nil, lookupFallback
			}
		},
		materialize: func() map[string]any { return structToMap(*spec) },
	}
}

func newAppSourceMapper(src *paprikav1.ApplicationSource) *lazyStructMapper {
	return &lazyStructMapper{
		fast: func(key string) (ref.Val, fieldLookupState) {
			switch key {
			case "type":
				return types.String(src.Type), lookupHit
			case "repoURL":
				return nonEmptyString(src.RepoURL)
			case "revision":
				return nonEmptyString(src.Revision)
			case "path":
				return nonEmptyString(src.Path)
			default:
				return nil, lookupFallback
			}
		},
		materialize: func() map[string]any { return structToMap(*src) },
	}
}

func newAppStatusMapper(st *paprikav1.ApplicationStatus) *lazyStructMapper {
	return &lazyStructMapper{
		fast: func(key string) (ref.Val, fieldLookupState) {
			return lookupAppStatusField(st, key)
		},
		materialize: func() map[string]any { return structToMap(*st) },
	}
}

func lookupAppStatusField(st *paprikav1.ApplicationStatus, key string) (ref.Val, fieldLookupState) {
	switch key {
	case "phase":
		return nonEmptyString(string(st.Phase))
	case "currentStage":
		return nonEmptyString(st.CurrentStage)
	case "synced":
		if !st.Synced {
			return nil, lookupAbsent
		}
		return types.True, lookupHit
	case "observedGeneration":
		if st.ObservedGeneration == 0 {
			return nil, lookupAbsent
		}
		return types.Int(st.ObservedGeneration), lookupHit
	case "revision", "appliedRevision", "lastReleaseError", "sourceHash", "sourceRevision", "templateRef", "pipelineRef", "releaseRef":
		return lookupAppStatusString(st, key)
	default:
		return nil, lookupFallback
	}
}

func lookupAppStatusString(st *paprikav1.ApplicationStatus, key string) (ref.Val, fieldLookupState) {
	switch key {
	case "revision":
		return nonEmptyString(st.Revision)
	case "appliedRevision":
		return nonEmptyString(st.AppliedRevision)
	case "lastReleaseError":
		return nonEmptyString(st.LastReleaseError)
	case "sourceHash":
		return nonEmptyString(st.SourceHash)
	case "sourceRevision":
		return nonEmptyString(st.SourceRevision)
	case "templateRef":
		return nonEmptyString(st.TemplateRef)
	case "pipelineRef":
		return nonEmptyString(st.PipelineRef)
	case "releaseRef":
		return nonEmptyString(st.ReleaseRef)
	default:
		return nil, lookupFallback
	}
}
