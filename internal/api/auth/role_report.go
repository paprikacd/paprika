package auth

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/metrics"
)

// Mode is how far roles decide access.
type Mode string

const (
	// ModeLegacy ignores roles. The empty mode means the same.
	ModeLegacy Mode = "legacy"
	// ModeReport ignores roles too, and logs and counts what they would refuse.
	ModeReport Mode = "report"
)

const (
	// The same refusal is logged once in this time, however often it repeats.
	reportInterval = time.Hour
	// reportKeys bounds how many refusals are remembered at once.
	reportKeys = 4096
)

type permissionKey struct{}

type applicationKey struct{}

// withPermission records what the API method being served needs.
func withPermission(ctx context.Context, permission Permission) context.Context {
	return context.WithValue(ctx, permissionKey{}, permission)
}

// WithApplication records which application the next check is about, so that a
// role given for some applications only is judged against the right one.
func WithApplication(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, applicationKey{}, name)
}

// ApplicationFromContext returns the application a check is about, or "" when
// the caller has not said.
func ApplicationFromContext(ctx context.Context) string {
	if name, ok := ctx.Value(applicationKey{}).(string); ok {
		return name
	}
	return ""
}

// RefusalReport remembers which would-be refusals were logged, and lists them.
// One per process is shared by every authorizer in it.
type RefusalReport struct {
	mu   sync.Mutex
	seen map[refusal]time.Time
	// unsaved is what the store doesn't have yet, by who, what and where.
	unsaved map[WouldBeRefusal]*WouldBeRefusal
	now     func() time.Time

	// saving serializes saves, and guards started.
	saving sync.Mutex
	// started means that the store has a list, though it may be empty.
	started bool
	store   RefusalStore
	// kept means that the list outlives this process.
	kept bool
}

type refusal struct {
	subject string
	agent   bool
	need    need
}

// NewRefusalReport returns an empty report.
func NewRefusalReport() *RefusalReport {
	return &RefusalReport{
		seen: map[refusal]time.Time{}, unsaved: map[WouldBeRefusal]*WouldBeRefusal{}, now: time.Now, store: &memoryRefusals{},
	}
}

// first reports whether r was not logged within reportInterval.
func (l *RefusalReport) first(r *refusal) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if last, ok := l.seen[*r]; ok && now.Sub(last) < reportInterval {
		return false
	}
	if len(l.seen) >= reportKeys {
		for key, last := range l.seen {
			if now.Sub(last) >= reportInterval {
				delete(l.seen, key)
			}
		}
		if len(l.seen) >= reportKeys {
			return false // Still counted; logging more would only flood the log.
		}
	}
	l.seen[*r] = now
	return true
}

// reportingAuthorizer returns exactly what next decides. For each call next
// allows, it also asks the role model and reports a refusal.
type reportingAuthorizer struct {
	next   Authorizer
	model  *roleModel
	report *RefusalReport
}

// Authorize returns next's answer.
func (r *reportingAuthorizer) Authorize(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) error {
	err := r.next.Authorize(ctx, p, action, resource, namespace, project)
	if err == nil {
		r.compare(ctx, p, action, resource, namespace, project)
	}
	return err //nolint:wrapcheck // the answer is next's own, word for word
}

// AuthorizedProjects returns next's answer.
func (r *reportingAuthorizer) AuthorizedProjects(
	ctx context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	allowed, err := r.next.AuthorizedProjects(ctx, p, action, resource, candidates)
	if err == nil {
		// A role for some applications shows those, so the project isn't hidden.
		firstCheck := withFirstCheck(ctx, true)
		for _, project := range allowed {
			r.compare(firstCheck, p, action, resource, project.Namespace, project.Name)
		}
	}
	return allowed, err //nolint:wrapcheck // the answer is next's own, word for word
}

func (r *reportingAuthorizer) compare(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) {
	n, asked := needFor(ctx, action, resource, namespace, project)
	if !asked || p == nil {
		return
	}
	allowed, err := r.model.allows(ctx, p, &n)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Could not work out what roles would decide", "error", err.Error())
		return
	}
	if allowed {
		return
	}
	if projectNamed, first := ctx.Value(firstCheckKey{}).(bool); first && !projectNamed {
		n.Project = "" // The interceptor's guess, not where this happened.
	}
	r.report.record(ctx, p, &n, !r.model.agentMay(p, n.Permission))
}

// record counts and lists a call that roles would refuse, and logs it once in a
// while. agentLimit means that it is more than any agent may do.
func (l *RefusalReport) record(ctx context.Context, p *Principal, n *need, agentLimit bool) {
	metrics.AuthzReportRefusals.Add(ctx, 1, metric.WithAttributes(attribute.String("permission", string(n.Permission))))
	noted := WouldBeRefusal{
		Subject: p.Subject, Agent: p.Agent, Permission: n.Permission, AgentLimit: agentLimit,
		Namespace: n.Namespace, Project: n.Project, Application: n.Application, Broad: n.Possible,
	}
	if p.EmailVerified {
		noted.Email = p.Email
	}
	l.note(&noted)
	if !l.first(&refusal{subject: p.Subject, agent: p.Agent != "", need: *n}) {
		return
	}
	logf.FromContext(ctx).Info("Roles would refuse this call",
		"subject", p.Subject, "agent", p.Agent, "permission", n.Permission, "role", n.Permission.LeastRole(),
		"namespace", n.Namespace, "project", n.Project, "application", n.Application)
}
