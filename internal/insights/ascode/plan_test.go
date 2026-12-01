package ascode

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func planItem(id, document string) Item {
	return Item{ID: id, Origin: id + ".json", Document: json.RawMessage(document)}
}

func planRemote(id, document, etag, manager, source string) RemoteItem {
	return RemoteItem{Document: json.RawMessage(document), ETag: etag, Manager: manager, Source: source}
}

func TestPlanCreateUpdateUnchanged(t *testing.T) {
	local := Set{Dashboards: []Item{
		planItem("a", `{"id":"a","title":"A"}`),
		planItem("b", `{"id":"b","title":"B"}`),
		planItem("c", `{"id":"c","title":"C2"}`),
	}}
	remote := Remote{Dashboards: map[string]RemoteItem{
		"b": planRemote("b", `{"id":"b","title":"B"}`, "etag-b", "", ""),
		"c": planRemote("c", `{"id":"c","title":"C"}`, "etag-c", "", ""),
	}}

	changes := Plan(local, remote, nil)

	require.Equal(t, []Change{
		{Kind: "dashboard", ID: "a", Action: ActionCreate, Origin: "a.json"},
		{Kind: "dashboard", ID: "b", Action: ActionUnchanged, Origin: "b.json", ETag: "etag-b"},
		{Kind: "dashboard", ID: "c", Action: ActionUpdate, Origin: "c.json", ETag: "etag-c", Differences: []string{"title changed"}},
	}, changes)
}

func TestPlanIgnoresKeyOrder(t *testing.T) {
	local := Set{Dashboards: []Item{planItem("a", `{"title":"A","id":"a","widgets":[{"type":"stat","id":"w"}]}`)}}
	remote := Remote{Dashboards: map[string]RemoteItem{
		"a": planRemote("a", `{"id":"a","widgets":[{"id":"w","type":"stat"}],"title":"A"}`, "etag-a", "", ""),
	}}

	changes := Plan(local, remote, nil)

	require.Len(t, changes, 1)
	require.Equal(t, ActionUnchanged, changes[0].Action)
	require.Empty(t, changes[0].Differences)
}

func TestPlanOrdersSavedQueriesFirst(t *testing.T) {
	local := Set{
		Dashboards:   []Item{planItem("b", `{"id":"b"}`), planItem("a", `{"id":"a"}`)},
		SavedQueries: []Item{planItem("z", `{"id":"z"}`), planItem("y", `{"id":"y"}`)},
	}

	changes := Plan(local, Remote{}, nil)

	order := make([]string, 0, len(changes))
	for _, c := range changes {
		order = append(order, c.Kind+"/"+c.ID)
	}
	require.Equal(t, []string{"savedQuery/y", "savedQuery/z", "dashboard/a", "dashboard/b"}, order)
}

func TestPlanPruneOnlyMatchingManagerAndSource(t *testing.T) {
	local := Set{
		Dashboards:   []Item{planItem("kept", `{"id":"kept"}`)},
		SavedQueries: []Item{},
	}
	remote := Remote{
		Dashboards: map[string]RemoteItem{
			"kept":      planRemote("kept", `{"id":"kept"}`, "e1", "cli", "repo-a"),
			"gone":      planRemote("gone", `{"id":"gone"}`, "e2", "cli", "repo-a"),
			"otherSrc":  planRemote("otherSrc", `{"id":"otherSrc"}`, "e3", "cli", "repo-b"),
			"otherMgr":  planRemote("otherMgr", `{"id":"otherMgr"}`, "e4", "terraform", "repo-a"),
			"unmanaged": planRemote("unmanaged", `{"id":"unmanaged"}`, "e5", "", ""),
		},
		SavedQueries: map[string]RemoteItem{
			"sq": planRemote("sq", `{"id":"sq"}`, "e6", "cli", "repo-a"),
		},
	}

	changes := Plan(local, remote, &Prune{Manager: "cli", Source: "repo-a"})

	var deletes []string
	for _, c := range changes {
		if c.Action == ActionDelete {
			deletes = append(deletes, c.Kind+"/"+c.ID+"@"+c.ETag)
		}
	}
	require.Equal(t, []string{"dashboard/gone@e2", "savedQuery/sq@e6"}, deletes)
	for _, c := range Plan(local, remote, nil) {
		require.NotEqual(t, ActionDelete, c.Action, "no prune, no deletes")
	}
}

func TestPlanDifferencesNameWidgets(t *testing.T) {
	local := Set{Dashboards: []Item{planItem("a", `{"id":"a","title":"New","widgets":[`+
		`{"id":"w1","type":"stat","title":"Changed"},`+
		`{"id":"w2","type":"stat"}]}`)}}
	remote := Remote{Dashboards: map[string]RemoteItem{
		"a": planRemote("a", `{"id":"a","title":"Old","widgets":[`+
			`{"id":"w1","type":"stat","title":"Same"},`+
			`{"id":"w3","type":"stat"}]}`, "etag-a", "", ""),
	}}

	changes := Plan(local, remote, nil)

	require.Equal(t, []string{
		"title changed",
		`widget "w1" changed`,
		`widget "w2" added`,
		`widget "w3" removed`,
	}, changes[0].Differences)
}

func TestPlanCapsDifferences(t *testing.T) {
	widgets := make([]string, 0, 25)
	for i := range 25 {
		widgets = append(widgets, fmt.Sprintf(`{"id":"w%02d","type":"stat"}`, i))
	}
	local := Set{Dashboards: []Item{planItem("a", `{"id":"a","widgets":[`+strings.Join(widgets, ",")+`]}`)}}
	remote := Remote{Dashboards: map[string]RemoteItem{"a": planRemote("a", `{"id":"a","widgets":[]}`, "etag-a", "", "")}}

	changes := Plan(local, remote, nil)

	diffs := changes[0].Differences
	require.Len(t, diffs, maxDifferences+1)
	require.Equal(t, `widget "w00" added`, diffs[0])
	require.Equal(t, "and 5 more", diffs[maxDifferences])
}

func TestPlanComparesNumbersByValue(t *testing.T) {
	local := Set{Dashboards: []Item{{ID: "d", Document: json.RawMessage(`{"id":"d","refreshInterval":30.0,"scale":1e2,"widgets":[]}`)}}}
	remote := Remote{Dashboards: map[string]RemoteItem{"d": {Document: json.RawMessage(`{"id":"d","refreshInterval":30,"scale":100,"widgets":[]}`), ETag: `"1"`}}}
	changes := Plan(local, remote, nil)
	if len(changes) != 1 || changes[0].Action != ActionUnchanged {
		t.Fatalf("equal numbers written differently: %+v", changes)
	}
	remote.Dashboards["d"] = RemoteItem{Document: json.RawMessage(`{"id":"d","refreshInterval":31,"scale":100,"widgets":[]}`), ETag: `"1"`}
	if changes := Plan(local, remote, nil); len(changes) != 1 || changes[0].Action != ActionUpdate {
		t.Fatalf("different numbers: %+v", changes)
	}
}
