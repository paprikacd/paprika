package insights

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
)

const (
	maxStoredAlertRules = 500
	maxAlertRuleBytes   = 64 << 10
)

var (
	validAlertRuleKinds     = map[string]bool{"metrics": true, "records": true}
	validAlertRuleOperators = map[string]bool{">": true, ">=": true, "<": true, "<=": true}
	validAlertRuleSeverity  = map[string]bool{"info": true, "warning": true, "critical": true}
	validAlertRuleStates    = map[string]bool{"normal": true, "pending": true, "firing": true, "silenced": true}
)

// AlertApplicationRef links an alert rule to a Paprika Application.
type AlertApplicationRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// AlertVisualConfig stores optional visual badge metadata for an alert rule.
type AlertVisualConfig struct {
	Emoji    string `json:"emoji,omitempty"`
	Icon     string `json:"icon,omitempty"`
	ImageURL string `json:"imageUrl,omitempty"`
}

// AlertGroupingConfig configures instance grouping and deduplication.
type AlertGroupingConfig struct {
	GroupBy               []string `json:"groupBy"`
	GroupWaitSeconds      int      `json:"groupWaitSeconds,omitempty"`
	RepeatIntervalMinutes int      `json:"repeatIntervalMinutes,omitempty"`
	Deduplicate           bool     `json:"deduplicate,omitempty"`
}

// AlertOccurrence captures a rolled-up firing instance of an alert rule.
type AlertOccurrence struct {
	ID              string            `json:"id"`
	Instance        string            `json:"instance"`
	Labels          map[string]string `json:"labels"`
	State           string            `json:"state"`
	Value           float64           `json:"value"`
	Count           int               `json:"count"`
	SuppressedCount int               `json:"suppressedCount,omitempty"`
	FirstSeenAt     string            `json:"firstSeenAt"`
	LastSeenAt      string            `json:"lastSeenAt"`
}

// AlertHistoryEntry captures a chronological alert rule state transition.
type AlertHistoryEntry struct {
	ID              string   `json:"id"`
	Timestamp       string   `json:"timestamp"`
	FromState       string   `json:"fromState"`
	ToState         string   `json:"toState"`
	Value           *float64 `json:"value,omitempty"`
	DurationMinutes int      `json:"durationMinutes,omitempty"`
	Summary         string   `json:"summary"`
	Actor           string   `json:"actor,omitempty"`
}

// AlertRule is a persisted Insights alert rule definition and its latest evaluation state.
type AlertRule struct {
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Description      string               `json:"description,omitempty"`
	ProviderID       string               `json:"providerId"`
	Query            string               `json:"query"`
	Kind             string               `json:"kind"`
	Operator         string               `json:"operator"`
	Threshold        float64              `json:"threshold"`
	Unit             string               `json:"unit,omitempty"`
	ForMinutes       int                  `json:"forMinutes"`
	Severity         string               `json:"severity"`
	Channels         []string             `json:"channels"`
	EmitChartEvents  bool                 `json:"emitChartEvents"`
	Enabled          bool                 `json:"enabled"`
	State            string               `json:"state"`
	Application      *AlertApplicationRef `json:"application,omitempty"`
	DashboardID      string               `json:"dashboardId,omitempty"`
	DashboardPanelID string               `json:"dashboardPanelId,omitempty"`
	Service          string               `json:"service,omitempty"`
	Owner            string               `json:"owner,omitempty"`
	Tags             []string             `json:"tags,omitempty"`
	Visual           *AlertVisualConfig   `json:"visual,omitempty"`
	RunbookURL       string               `json:"runbookUrl,omitempty"`
	RunbookSteps     []string             `json:"runbookSteps,omitempty"`
	Grouping         *AlertGroupingConfig `json:"grouping,omitempty"`
	Occurrences      []AlertOccurrence    `json:"occurrences,omitempty"`
	History          []AlertHistoryEntry  `json:"history,omitempty"`
	Labels           map[string]string    `json:"labels"`
	SilencedUntil    string               `json:"silencedUntil,omitempty"`
	LastValue        *float64             `json:"lastValue,omitempty"`
	LastSeries       string               `json:"lastSeries,omitempty"`
	LastEvaluatedAt  string               `json:"lastEvaluatedAt,omitempty"`
	FiringSince      string               `json:"firingSince,omitempty"`
	LastError        string               `json:"lastError,omitempty"`
}

type alertRuleStore struct {
	mu     sync.RWMutex
	dir    string
	path   string
	rules  map[string]AlertRule
	mirror ObjectMirror
}

func openAlertRuleStore(dataDir string) (*alertRuleStore, error) {
	dir, path, list, err := loadJSONCollection[AlertRule](dataDir, "alert-rules", "rules.json", "alert rules store")
	if err != nil {
		return nil, err
	}
	s := &alertRuleStore{
		dir:   dir,
		path:  path,
		rules: make(map[string]AlertRule, len(list)),
	}
	for i := range list {
		rule := list[i]
		if validEventIDPattern.MatchString(rule.ID) {
			s.rules[rule.ID] = rule
		}
	}
	return s, nil
}

func (s *alertRuleStore) list() []AlertRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AlertRule, 0, len(s.rules))
	for id := range s.rules {
		out = append(out, s.rules[id])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *alertRuleStore) get(id string) (AlertRule, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.rules[id]
	return r, ok
}

func (s *alertRuleStore) upsert(rule *AlertRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[rule.ID]; !exists && len(s.rules) >= maxStoredAlertRules {
		return fmt.Errorf("alert rule limit reached (max %d)", maxStoredAlertRules)
	}
	next := make(map[string]AlertRule, len(s.rules)+1)
	for id := range s.rules {
		next[id] = s.rules[id]
	}
	next[rule.ID] = *rule
	if err := s.persistRules(next); err != nil {
		return err
	}
	s.rules = next
	return nil
}

func (s *alertRuleStore) remove(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rules[id]; !ok {
		return false, nil
	}
	next := make(map[string]AlertRule, len(s.rules)-1)
	for existingID := range s.rules {
		if existingID != id {
			next[existingID] = s.rules[existingID]
		}
	}
	if err := s.persistRules(next); err != nil {
		return false, err
	}
	s.rules = next
	return true, nil
}

func (s *alertRuleStore) persistRules(rules map[string]AlertRule) error {
	all := make([]AlertRule, 0, len(rules))
	for id := range rules {
		all = append(all, rules[id])
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("encode alert rules: %w", err)
	}
	if s.mirror != nil {
		if err := s.mirror.PutAlertRules(data); err != nil {
			return fmt.Errorf("mirror alert rules: %w", err)
		}
	}
	return writeAtomicFile(s.dir, s.path, ".alert-rules-*.tmp", 0o600, data, false)
}

func normalizeAlertRule(in *AlertRule, pathID string) (AlertRule, error) {
	rule := *in
	rule.ID = firstNonEmptyTrimmed(pathID, rule.ID)
	rule.Name = strings.TrimSpace(rule.Name)
	rule.ProviderID = strings.TrimSpace(rule.ProviderID)
	rule.Query = strings.TrimSpace(rule.Query)
	if err := validateAlertRuleCore(&rule); err != nil {
		return AlertRule{}, err
	}
	if err := normalizeAlertRuleEnums(&rule); err != nil {
		return AlertRule{}, err
	}
	rule.ForMinutes = max(0, rule.ForMinutes)
	if rule.Channels == nil {
		rule.Channels = []string{}
	}
	if rule.Labels == nil {
		rule.Labels = map[string]string{}
	}
	return rule, nil
}

func firstNonEmptyTrimmed(primary, fallback string) string {
	if s := strings.TrimSpace(primary); s != "" {
		return s
	}
	return strings.TrimSpace(fallback)
}

func validateAlertRuleCore(rule *AlertRule) error {
	if !validEventIDPattern.MatchString(rule.ID) {
		return errors.New("alert rule id must be 1-80 alphanumeric, dot, underscore or hyphen characters")
	}
	if rule.Name == "" {
		return errors.New("alert rule name is required")
	}
	if rule.Query == "" {
		return errors.New("alert rule query is required")
	}
	if math.IsNaN(rule.Threshold) || math.IsInf(rule.Threshold, 0) {
		return errors.New("alert rule threshold must be finite")
	}
	return nil
}

func normalizeEnumField(val *string, fallback string, allowed map[string]bool, errMsg string) error {
	if *val == "" {
		*val = fallback
	}
	if !allowed[*val] {
		return errors.New(errMsg)
	}
	return nil
}

func normalizeAlertRuleEnums(rule *AlertRule) error {
	checks := []struct {
		target   *string
		fallback string
		allowed  map[string]bool
		errMsg   string
	}{
		{&rule.Kind, "metrics", validAlertRuleKinds, "alert rule kind must be metrics or records"},
		{&rule.Operator, ">", validAlertRuleOperators, "alert rule operator must be >, >=, <, or <="},
		{&rule.Severity, "warning", validAlertRuleSeverity, "alert rule severity must be info, warning, or critical"},
		{&rule.State, "normal", validAlertRuleStates, "alert rule state must be normal, pending, firing, or silenced"},
	}
	for _, c := range checks {
		if err := normalizeEnumField(c.target, c.fallback, c.allowed, c.errMsg); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) listAlertRules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"rules": s.alertRules.list()})
}

func (s *Server) putAlertRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validEventIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid alert rule id")
		return
	}
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAlertRuleBytes))
	if readErr != nil {
		writeError(w, http.StatusBadRequest, "alert rule payload is too large or unreadable")
		return
	}
	var in AlertRule
	if unmarshalErr := json.Unmarshal(body, &in); unmarshalErr != nil {
		writeError(w, http.StatusBadRequest, "alert rule payload must be valid JSON")
		return
	}
	rule, normErr := normalizeAlertRule(&in, id)
	if normErr != nil {
		writeError(w, http.StatusBadRequest, normErr.Error())
		return
	}
	if saveErr := s.alertRules.upsert(&rule); saveErr != nil {
		writeError(w, http.StatusBadRequest, saveErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) deleteAlertRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validEventIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid alert rule id")
		return
	}
	removed, err := s.alertRules.remove(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete alert rule")
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "alert rule not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
