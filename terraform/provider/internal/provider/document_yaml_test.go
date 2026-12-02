package provider

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
)

const conformanceDir = "../../../../docs/design/insights/conformance"

type yamlCase struct {
	Name    string          `json:"name"`
	YAML    string          `json:"yaml"`
	JSON    json.RawMessage `json:"json"`
	Refused bool            `json:"refused"`
}

func TestYAMLConformance(t *testing.T) {
	data, err := os.ReadFile(conformanceDir + "/yaml.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []yamlCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := YAMLDocumentToJSON([]byte(c.YAML))
			if c.Refused {
				if err == nil {
					t.Fatalf("want a refusal, got %s", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected refusal: %v", err)
			}
			assertSameJSON(t, got, c.JSON)
		})
	}
}

func TestYAMLToJSONStream(t *testing.T) {
	docs, err := YAMLToJSON([]byte("a: 1\n---\nb: 2\n---\n[3]\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`{"a":1}`, `{"b":2}`, `[3]`}
	if len(docs) != len(want) {
		t.Fatalf("got %d documents, want %d", len(docs), len(want))
	}
	for i := range want {
		if string(docs[i]) != want[i] {
			t.Fatalf("document %d = %s, want %s", i+1, docs[i], want[i])
		}
	}
}

func TestYAMLRefusesWhatJSONCannotHold(t *testing.T) {
	for _, source := range []string{
		"a: .inf\n",
		"a: .nan\n",
		"a: !thing x\n",
		"? [1]\n: x\n",
	} {
		if got, err := YAMLDocumentToJSON([]byte(source)); err == nil {
			t.Fatalf("%q: want a refusal, got %s", source, got)
		}
	}
}

func TestYAMLDuplicateKeyNamesKeyAndLine(t *testing.T) {
	_, err := YAMLDocumentToJSON([]byte("a: 1\nb: 2\na: 3\n"))
	if err == nil {
		t.Fatal("want a duplicate key refusal")
	}
	for _, want := range []string{`"a"`, "line 3"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
}

func TestYAMLKeepsKeyOrder(t *testing.T) {
	got, err := YAMLDocumentToJSON([]byte("{b: 1, a: 2}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"b":1,"a":2}` {
		t.Fatalf("got %s, want {\"b\":1,\"a\":2}", got)
	}
}

// assertSameJSON compares two JSON values, not their bytes: key order is compared
// by the caller, numbers by their exact decimal value.
func assertSameJSON(t *testing.T, got json.RawMessage, want json.RawMessage) {
	t.Helper()
	g, err := decodeValue(got)
	if err != nil {
		t.Fatalf("got is not JSON: %v (%s)", err, got)
	}
	w, err := decodeValue(want)
	if err != nil {
		t.Fatalf("want is not JSON: %v (%s)", err, want)
	}
	if !equalValues(g, w) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func decodeValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func equalValues(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		return equalNumbers(x, b)
	case []any:
		return equalSlices(x, b)
	case map[string]any:
		return equalMaps(x, b)
	}
	return a == b
}

func equalNumbers(x json.Number, b any) bool {
	y, ok := b.(json.Number)
	if !ok {
		return false
	}
	rx, okX := new(big.Rat).SetString(string(x))
	ry, okY := new(big.Rat).SetString(string(y))
	return okX && okY && rx.Cmp(ry) == 0
}

func equalSlices(x []any, b any) bool {
	y, ok := b.([]any)
	if !ok || len(x) != len(y) {
		return false
	}
	for i := range x {
		if !equalValues(x[i], y[i]) {
			return false
		}
	}
	return true
}

func equalMaps(x map[string]any, b any) bool {
	y, ok := b.(map[string]any)
	if !ok || len(x) != len(y) {
		return false
	}
	for k, v := range x {
		w, found := y[k]
		if !found || !equalValues(v, w) {
			return false
		}
	}
	return true
}

func TestYAMLWritesLargeAndSmallFloatsWithAnExponent(t *testing.T) {
	for source, want := range map[string]string{"1e300": "1e+300", "1.5e-9": "1.5e-09", "1e21": "1e+21", "1e20": "100000000000000000000", "0.000001": "0.000001", "-0.0": "-0", "2.50": "2.5"} {
		got, err := YAMLDocumentToJSON([]byte(source))
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if string(got) != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
		if !json.Valid(got) {
			t.Errorf("%s: %s is not valid JSON", source, got)
		}
	}
}
