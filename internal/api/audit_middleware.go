package apiserver

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/audit"
)

// auditVerbs maps a mutating RPC verb prefix to the audit Action it produces.
// A method that begins with none of these is audited when the permission it
// needs changes something, under its own verb.
var auditVerbs = map[string]string{
	"Sync":      "update",
	"Apply":     "apply",
	"Approve":   "approve",
	"Reject":    "reject",
	"Rollback":  "update",
	"Promote":   "promote",
	"Abort":     "update",
	"Cancel":    "cancel",
	"Hold":      "hold",
	"Ignore":    "ignore",
	"Resume":    "resume",
	"Retry":     "retry",
	"Skip":      "skip",
	"Create":    "create",
	"Publish":   "publish",
	"Save":      "save",
	"Terminate": "delete",
}

// NewAuditInterceptor returns a connect unary interceptor that records an audit
// event for each mutating RPC via the provided Auditor. If the auditor is nil,
// a NoopAuditor is used so the interceptor is a no-op. If broker is non-nil,
// audit events are also published to the event broker for real-time UI feedback.
//
// The interceptor must be installed after the auth interceptor
// (connect.WithInterceptors(authInterceptor, auditInterceptor)) so the
// authenticated principal is present in the request context.
func NewAuditInterceptor(a audit.Auditor, broker *events.Broker) connect.UnaryInterceptorFunc {
	if a == nil {
		a = audit.NoopAuditor{}
	}
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			procedure := req.Spec().Procedure
			action, resource, mutating := classifyAudit(procedure)
			if !mutating {
				return next(ctx, req)
			}

			resp, err := next(ctx, req)

			event := auditEvent(ctx, req, action, resource, err)
			a.Record(ctx, event)

			if broker != nil {
				brokerEvt, brokerErr := events.NewEvent(events.TypeAudit, events.AuditPayload{
					Action:    action,
					Resource:  resource,
					Name:      event.Name,
					Namespace: event.Namespace,
					Principal: event.Principal,
					Success:   event.Success,
					Error:     event.Error,
					Timestamp: event.Timestamp,
				}, nil)
				if brokerErr == nil {
					broker.Publish(ctx, events.TopicDashboard, brokerEvt)
				}
			}

			return resp, err
		}
	}
}

// auditEvent describes one call and who made it.
func auditEvent(ctx context.Context, req connect.AnyRequest, action, resource string, err error) audit.Event {
	event := audit.Event{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Action:    action,
		Resource:  resource,
		Name:      nameFromRequest(req),
		Namespace: namespaceFromRequest(req),
		Success:   err == nil,
		Extra:     map[string]string{"method": req.Spec().Procedure},
	}
	if p := auth.PrincipalFromContext(ctx); p != nil {
		event.Principal = principalString(p)
		if p.Agent != "" {
			event.Extra["agent"] = p.Agent
		}
	}
	if err != nil {
		event.Error = err.Error()
	}
	return event
}

// AuditRefusals returns a function that records each refused change. The audit
// interceptor runs after the one that refuses, so it never sees them.
func AuditRefusals(a audit.Auditor) func(context.Context, connect.AnyRequest, error) {
	return func(ctx context.Context, req connect.AnyRequest, err error) {
		if action, resource, mutating := classifyAudit(req.Spec().Procedure); mutating {
			a.Record(ctx, auditEvent(ctx, req, action, resource, err))
		}
	}
}

const maxCachedAuditProcedures = 512

type auditClassification struct {
	action   string
	resource string
	mutating bool
}

var (
	auditClassificationCache      sync.Map
	auditClassificationCacheCount atomic.Int64
)

// classifyAudit splits the connect procedure (e.g.
// "/paprika.v1.PaprikaService/SyncApplication") into an audit action and
// resource kind. RPCs that are not mutating return mutating=false.
func classifyAudit(procedure string) (action, resource string, mutating bool) {
	if cached, ok := auditClassificationCache.Load(procedure); ok {
		if entry, valid := cached.(auditClassification); valid {
			return entry.action, entry.resource, entry.mutating
		}
	}
	action, resource, mutating = computeAuditClassification(procedure)
	if auditClassificationCacheCount.Load() < maxCachedAuditProcedures {
		if _, loaded := auditClassificationCache.LoadOrStore(procedure, auditClassification{
			action:   action,
			resource: resource,
			mutating: mutating,
		}); !loaded {
			auditClassificationCacheCount.Add(1)
		}
	}
	return action, resource, mutating
}

func computeAuditClassification(procedure string) (action, resource string, mutating bool) {
	method := procedure
	if idx := strings.LastIndex(procedure, "/"); idx >= 0 {
		method = procedure[idx+1:]
	}
	for verb, act := range auditVerbs {
		if strings.HasPrefix(method, verb) {
			return act, strings.TrimPrefix(method, verb), true
		}
	}
	if required, ok := auth.PermissionFor(procedure); ok && !required.Permission.ReadOnly() {
		// A change whose verb has no action of its own, such as UpsertSavedQuery.
		verb := method
		if end := strings.IndexFunc(method[1:], unicode.IsUpper); end >= 0 {
			verb = method[:end+1]
		}
		return strings.ToLower(verb), strings.TrimPrefix(method, verb), true
	}
	return "", "", false
}

// principalString picks the most specific identifier on a Principal for the
// audit log: Subject, then Email, then display Name.
func principalString(p *auth.Principal) string {
	switch {
	case p == nil:
		return ""
	case p.Subject != "":
		return p.Subject
	case p.Email != "":
		return p.Email
	default:
		return p.Name
	}
}

// nameFromRequest extracts a Name field from the request message via its
// protobuf getter, if present.
func nameFromRequest(req connect.AnyRequest) string {
	type nameGetter interface {
		GetName() string
	}
	if g, ok := req.Any().(nameGetter); ok {
		return g.GetName()
	}
	return ""
}

// namespaceFromRequest extracts a Namespace field from the request message via
// its protobuf getter, if present.
func namespaceFromRequest(req connect.AnyRequest) string {
	type namespaceGetter interface {
		GetNamespace() string
	}
	if g, ok := req.Any().(namespaceGetter); ok {
		return g.GetNamespace()
	}
	return ""
}
