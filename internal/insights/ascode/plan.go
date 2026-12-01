package ascode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
)

// Action is what applying a source would do to one document.
type Action string

const (
	ActionCreate    Action = "create"
	ActionUpdate    Action = "update"
	ActionUnchanged Action = "unchanged"
	ActionDelete    Action = "delete"
)

// RemoteItem is one saved document as the server holds it, with the ETag a write must
// name and the ownership record, if any.
type RemoteItem struct {
	Document json.RawMessage
	ETag     string
	Manager  string
	Source   string
}

// Remote is the server's documents, keyed by id.
type Remote struct {
	Dashboards   map[string]RemoteItem
	SavedQueries map[string]RemoteItem
}

// Change is the planned action for one document. Kind is "dashboard" or "savedQuery".
// ETag is the remote version the change was planned against: empty for a create.
type Change struct {
	Kind        string   `json:"kind"`
	ID          string   `json:"id"`
	Action      Action   `json:"action"`
	Origin      string   `json:"origin,omitempty"`
	ETag        string   `json:"etag,omitempty"`
	Differences []string `json:"differences,omitempty"`
}

// Prune names the remote documents that may be planned for deletion: those whose
// manager and source are exactly these.
type Prune struct{ Manager, Source string }

const (
	kindDashboard  = "dashboard"
	kindSavedQuery = "savedQuery"
	// maxDifferences is the most difference lines one change carries before "and N more".
	maxDifferences = 20
)

// Plan compares the local documents with the server's. Saved queries come first, then
// dashboards, each in id order and including unchanged documents; deletes come last,
// dashboards before saved queries. Deletes are planned only when prune is not nil.
func Plan(local Set, remote Remote, prune *Prune) []Change {
	var changes []Change
	changes = append(changes, planGroup(kindSavedQuery, local.SavedQueries, remote.SavedQueries, savedQueryDiffs)...)
	changes = append(changes, planGroup(kindDashboard, local.Dashboards, remote.Dashboards, dashboardDiffs)...)
	if prune != nil {
		changes = append(changes, pruneGroup(kindDashboard, local.Dashboards, remote.Dashboards, *prune)...)
		changes = append(changes, pruneGroup(kindSavedQuery, local.SavedQueries, remote.SavedQueries, *prune)...)
	}
	return changes
}

func planGroup(kind string, local []Item, remote map[string]RemoteItem, diffs func(local, remote json.RawMessage) []string) []Change {
	items := sortedItems(local)
	out := make([]Change, 0, len(items))
	for _, item := range items {
		change := Change{Kind: kind, ID: item.ID, Origin: item.Origin}
		current, exists := remote[item.ID]
		switch {
		case !exists:
			change.Action = ActionCreate
		case jsonEqual(item.Document, current.Document):
			change.Action = ActionUnchanged
			change.ETag = current.ETag
		default:
			change.Action = ActionUpdate
			change.ETag = current.ETag
			change.Differences = diffs(item.Document, current.Document)
		}
		out = append(out, change)
	}
	return out
}

func pruneGroup(kind string, local []Item, remote map[string]RemoteItem, prune Prune) []Change {
	present := make(map[string]bool, len(local))
	for _, item := range local {
		present[item.ID] = true
	}
	var out []Change
	for _, id := range sortedRemoteIDs(remote) {
		item := remote[id]
		if present[id] || item.Manager != prune.Manager || item.Source != prune.Source {
			continue
		}
		out = append(out, Change{Kind: kind, ID: id, Action: ActionDelete, ETag: item.ETag})
	}
	return out
}

func sortedItems(items []Item) []Item {
	sorted := make([]Item, len(items))
	copy(sorted, items)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	return sorted
}

func sortedRemoteIDs(remote map[string]RemoteItem) []string {
	ids := make([]string, 0, len(remote))
	for id := range remote {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func savedQueryDiffs(_, _ json.RawMessage) []string {
	return []string{"changed"}
}

// dashboardDiffs names what differs: each top-level field other than widgets, then
// the widgets added or changed in the local order, then the widgets removed in the
// remote order. The list is capped at maxDifferences lines and a count of the rest.
func dashboardDiffs(local, remote json.RawMessage) []string {
	localFields, order, okLocal := planFields(local)
	remoteFields, _, okRemote := planFields(remote)
	if !okLocal || !okRemote {
		return []string{"document changed"}
	}
	var lines []string
	for _, key := range order {
		if key != "widgets" && !jsonEqual(localFields[key], remoteFields[key]) {
			lines = append(lines, key+" changed")
		}
	}
	for _, key := range sortedKeysOf(remoteFields) {
		if _, inLocal := localFields[key]; !inLocal && key != "widgets" {
			lines = append(lines, key+" changed")
		}
	}
	lines = append(lines, widgetDiffs(localFields["widgets"], remoteFields["widgets"])...)
	return capDifferences(lines)
}

func capDifferences(lines []string) []string {
	if len(lines) <= maxDifferences {
		return lines
	}
	out := make([]string, 0, maxDifferences+1)
	out = append(out, lines[:maxDifferences]...)
	return append(out, fmt.Sprintf("and %d more", len(lines)-maxDifferences))
}

type widgetEntry struct {
	id  string
	raw json.RawMessage
}

func widgetDiffs(local, remote json.RawMessage) []string {
	localWidgets := widgetList(local)
	remoteWidgets := widgetList(remote)
	remoteByID := make(map[string]json.RawMessage, len(remoteWidgets))
	for _, w := range remoteWidgets {
		remoteByID[w.id] = w.raw
	}
	localIDs := make(map[string]bool, len(localWidgets))
	var lines []string
	for _, w := range localWidgets {
		localIDs[w.id] = true
		current, exists := remoteByID[w.id]
		switch {
		case !exists:
			lines = append(lines, fmt.Sprintf("widget %q added", w.id))
		case !jsonEqual(w.raw, current):
			lines = append(lines, fmt.Sprintf("widget %q changed", w.id))
		}
	}
	for _, w := range remoteWidgets {
		if !localIDs[w.id] {
			lines = append(lines, fmt.Sprintf("widget %q removed", w.id))
		}
	}
	return lines
}

// widgetList reads a widgets array in its order. A value that is not an array holds no widgets.
func widgetList(raw json.RawMessage) []widgetEntry {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	out := make([]widgetEntry, 0, len(items))
	for _, item := range items {
		var head struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &head); err != nil {
			head.ID = "" // a widget without a readable id is compared under the empty id
		}
		out = append(out, widgetEntry{id: head.ID, raw: item})
	}
	return out
}

// planFields reads an object's members, and the order its keys have in the source.
func planFields(raw json.RawMessage) (fields map[string]json.RawMessage, order []string, ok bool) {
	if json.Unmarshal(raw, &fields) != nil {
		return nil, nil, false
	}
	return fields, planKeyOrder(raw), true
}

func planKeyOrder(raw json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		key, ok := tok.(string)
		if !ok {
			break
		}
		keys = append(keys, key)
		var skipped json.RawMessage
		if dec.Decode(&skipped) != nil {
			break
		}
	}
	return keys
}

func sortedKeysOf(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// jsonEqual reports whether two documents are equal as JSON values: key order is
// ignored, array order is not, and numbers compare by value, so 1.0 equals 1.
func jsonEqual(a, b json.RawMessage) bool {
	va, okA := planDecodeValue(a)
	vb, okB := planDecodeValue(b)
	return okA && okB && planValuesEqual(va, vb)
}

func planDecodeValue(raw json.RawMessage) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

func planValuesEqual(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && planObjectsEqual(x, y)
	case []any:
		y, ok := b.([]any)
		return ok && planArraysEqual(x, y)
	}
	if x, ok := a.(json.Number); ok {
		y, isNumber := b.(json.Number)
		return isNumber && planNumbersEqual(x, y)
	}
	return a == b
}

// planNumbersEqual compares two JSON numbers by value. The same text is the same number; otherwise both are read
// exactly, so 1.0 equals 1 and 1e2 equals 100, and a number too long to read exactly is equal only to its own text.
func planNumbersEqual(x, y json.Number) bool {
	if x == y {
		return true
	}
	if len(x) > 64 || len(y) > 64 {
		return false
	}
	a, okA := new(big.Rat).SetString(string(x))
	b, okB := new(big.Rat).SetString(string(y))
	return okA && okB && a.Cmp(b) == 0
}

func planObjectsEqual(x, y map[string]any) bool {
	if len(x) != len(y) {
		return false
	}
	for key, v := range x {
		w, present := y[key]
		if !present || !planValuesEqual(v, w) {
			return false
		}
	}
	return true
}

func planArraysEqual(x, y []any) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if !planValuesEqual(x[i], y[i]) {
			return false
		}
	}
	return true
}
