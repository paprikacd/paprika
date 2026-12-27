package auth

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	// refusalsKept is how many would-be refusals the list holds.
	refusalsKept = 500
	// refusalsKeptFor is how long one stays after it last happened.
	refusalsKeptFor = 30 * 24 * time.Hour
	// refusalSaveEvery is how often each process adds what it saw to the list.
	refusalSaveEvery = time.Minute
	// refusalSaveTimeout bounds one write, the last one at shutdown included.
	refusalSaveTimeout = 5 * time.Second
	// maxNameLength is the longest a Kubernetes name or an email gets. A request
	// can hold a longer one, and an agent calls itself anything.
	maxNameLength = 253
)

// WouldBeRefusal is something that was allowed and that roles would refuse:
// who did it, what it was and where.
type WouldBeRefusal struct {
	Subject string `json:"subject"`
	// Email is empty unless the sign-in provider verified it.
	Email string `json:"email,omitempty"`
	// Agent is what the last agent to do this calls itself.
	Agent       string     `json:"agent,omitempty"`
	Permission  Permission `json:"permission"`
	Namespace   string     `json:"namespace,omitempty"`
	Project     string     `json:"project,omitempty"`
	Application string     `json:"application,omitempty"`
	// Broad means that this was seen before the call was matched to an object,
	// so where it happened may be missing.
	Broad bool `json:"broad,omitempty"`
	// AgentLimit is set when the permission is more than any agent may have, so
	// that no role of the person changes it.
	AgentLimit bool      `json:"agentLimit,omitempty"`
	Count      int64     `json:"count"`
	First      time.Time `json:"first"`
	Last       time.Time `json:"last"`
}

// same reports whether both are about one person doing one thing in one place.
func (r *WouldBeRefusal) same(other *WouldBeRefusal) bool {
	return r.sameDoing(other) && r.Broad == other.Broad &&
		r.Namespace == other.Namespace && r.Project == other.Project && r.Application == other.Application
}

func (r *WouldBeRefusal) sameDoing(other *WouldBeRefusal) bool {
	return r.Subject == other.Subject && (r.Agent == "") == (other.Agent == "") && r.Permission == other.Permission
}

// RefusalList is what roles would have refused since the report was turned on.
type RefusalList struct {
	Since time.Time `json:"since"`
	// Refusals are in order of when they last happened, newest first.
	Refusals []WouldBeRefusal `json:"refusals"`
	// Full means that older ones made room for newer ones.
	Full bool `json:"full,omitempty"`
	// Kept means that the list outlives this process.
	Kept bool `json:"-"`
}

// add puts what one process saw into the list, and drops what is too old.
func (l *RefusalList) add(seen []WouldBeRefusal, now time.Time) {
	if l.Since.IsZero() {
		l.Since = now
	}
	for i := range seen {
		at := slices.IndexFunc(l.Refusals, func(r WouldBeRefusal) bool { return r.same(&seen[i]) })
		if at < 0 {
			l.Refusals = append(l.Refusals, seen[i])
			continue
		}
		merged := &l.Refusals[at]
		if newer := &seen[i]; !newer.Last.Before(merged.Last) {
			merged.Last, merged.Agent, merged.Email, merged.AgentLimit = newer.Last, newer.Agent, newer.Email, newer.AgentLimit
		}
		if seen[i].First.Before(merged.First) {
			merged.First = seen[i].First
		}
		merged.Count += seen[i].Count
	}
	l.Refusals = slices.DeleteFunc(l.Refusals, func(r WouldBeRefusal) bool { return now.Sub(r.Last) > refusalsKeptFor })
	slices.SortStableFunc(l.Refusals, func(a, b WouldBeRefusal) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Permission, b.Permission))
	})
	if len(l.Refusals) > refusalsKept {
		l.Refusals, l.Full = l.Refusals[:refusalsKept], true
	}
}

// withoutEchoes leaves out a broad refusal when the same call was then refused
// for the object it led to. That one says where.
func (l *RefusalList) withoutEchoes() []WouldBeRefusal {
	return slices.DeleteFunc(slices.Clone(l.Refusals), func(broad WouldBeRefusal) bool {
		return broad.Broad && slices.ContainsFunc(l.Refusals, func(exact WouldBeRefusal) bool {
			return !exact.Broad && exact.sameDoing(&broad) && !exact.Last.Before(broad.Last) &&
				(broad.Namespace == "" || broad.Namespace == exact.Namespace) &&
				(broad.Project == "" || broad.Project == exact.Project)
		})
	})
}

// RefusalStore keeps the list for every process that adds to it.
type RefusalStore interface {
	// Add puts seen into the list. With nothing seen it only starts the list.
	Add(ctx context.Context, seen []WouldBeRefusal, now time.Time) error
	Read(ctx context.Context) (*RefusalList, error)
}

// note remembers r until the next save.
func (l *RefusalReport) note(r *WouldBeRefusal) {
	r.Subject, r.Email, r.Agent = short(r.Subject), short(r.Email), short(r.Agent)
	r.Namespace, r.Project, r.Application = short(r.Namespace), short(r.Project), short(r.Application)
	r.Count, r.First, r.Last = 0, time.Time{}, time.Time{}
	key := *r
	key.Email, key.Agent, key.AgentLimit = "", "", r.Agent != ""

	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now().UTC()
	seen, ok := l.unsaved[key]
	if !ok {
		if len(l.unsaved) >= refusalsKept {
			return // Still counted and logged.
		}
		r.First = now
		seen = r
		l.unsaved[key] = seen
	}
	seen.Email, seen.Agent, seen.AgentLimit = r.Email, r.Agent, r.AgentLimit
	seen.Last = now
	seen.Count++
}

func short(name string) string {
	if len(name) <= maxNameLength {
		return name
	}
	return string([]rune(name[:maxNameLength]))
}

// Save adds what this process saw since the last save to the list. What can't
// be saved stays for the next time.
func (l *RefusalReport) Save(ctx context.Context) error {
	l.saving.Lock()
	defer l.saving.Unlock()

	l.mu.Lock()
	unsaved, now := l.unsaved, l.now().UTC()
	l.unsaved = map[WouldBeRefusal]*WouldBeRefusal{}
	l.mu.Unlock()
	if len(unsaved) == 0 && l.started {
		return nil
	}
	seen := make([]WouldBeRefusal, 0, len(unsaved))
	for _, r := range unsaved {
		seen = append(seen, *r)
	}
	err := l.store.Add(ctx, seen, now)
	if err == nil {
		l.started = true
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, older := range unsaved {
		if newer, ok := l.unsaved[key]; ok {
			newer.First = older.First
			newer.Count += older.Count
			continue
		}
		l.unsaved[key] = older
	}
	return fmt.Errorf("save what roles would refuse: %w", err)
}

// KeepIn saves the list in store every minute, and once more when ctx ends or
// stop is called. stop waits for that last save. Without a store the list ends
// with the process. Call it before the report is in use.
func (l *RefusalReport) KeepIn(ctx context.Context, store RefusalStore) (stop func()) {
	l.store, l.kept = store, true
	ctx, cancel := context.WithCancel(ctx)
	var done sync.WaitGroup
	done.Go(func() {
		ticker := time.NewTicker(refusalSaveEvery)
		defer ticker.Stop()
		failing := false
		for running := true; running; {
			failing = l.trySave(ctx, failing)
			select {
			case <-ctx.Done():
				running = false
			case <-ticker.C:
			}
		}
		l.trySave(ctx, false)
	})
	return func() {
		cancel()
		done.Wait()
	}
}

// trySave logs the first failure of several in a row.
func (l *RefusalReport) trySave(ctx context.Context, failing bool) (failed bool) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refusalSaveTimeout)
	defer cancel()
	err := l.Save(saveCtx)
	if err != nil && !failing {
		logf.FromContext(ctx).Error(err, "The list of what roles would refuse is not being saved; trying again every minute")
	}
	return err != nil
}

// List returns what roles would have refused, as every process saved it.
func (l *RefusalReport) List(ctx context.Context) (*RefusalList, error) {
	if err := l.Save(ctx); err != nil {
		return nil, err
	}
	list, err := l.store.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read what roles would refuse: %w", err)
	}
	list.Refusals, list.Kept = list.withoutEchoes(), l.kept
	return list, nil
}

// memoryRefusals is the store of a process that was given no other.
type memoryRefusals struct {
	mu   sync.Mutex
	list RefusalList
}

func (m *memoryRefusals) Add(_ context.Context, seen []WouldBeRefusal, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list.add(seen, now)
	return nil
}

func (m *memoryRefusals) Read(context.Context) (*RefusalList, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.list
	list.Refusals = slices.Clone(m.list.Refusals)
	return &list, nil
}

// RefusalTeller is implemented by an authorizer that reports what roles would
// refuse.
type RefusalTeller interface {
	// WouldBeRefused returns the list to p, who must be an admin of the whole
	// install by role. It names people, so today's rules don't open it.
	WouldBeRefused(ctx context.Context, p *Principal) (*RefusalList, error)
}

var _ RefusalTeller = (*reportingAuthorizer)(nil)

// WouldBeRefused returns the report's list.
func (r *reportingAuthorizer) WouldBeRefused(ctx context.Context, p *Principal) (*RefusalList, error) {
	if p == nil {
		return nil, ErrUnauthorized
	}
	n := need{Permission: PermissionInstallView, Action: ActionRead, Resource: ResourceApplications}
	allowed, err := r.model.allows(ctx, p, &n)
	if err != nil {
		return nil, fmt.Errorf("work out access: %w", err)
	}
	if !allowed {
		return nil, &Refusal{need: n}
	}
	return r.report.List(ctx)
}
