package provider

import (
	"strings"
	"testing"
)

func TestCanonicalTextIgnoresFormatting(t *testing.T) {
	same := []string{
		`{"id":"a","schemaVersion":1,"refreshInterval":30}`,
		"{\n  \"refreshInterval\": 30.0,\n  \"schemaVersion\": 1,\n  \"id\": \"a\"\n}\n",
		"schemaVersion: 1\nid: a\nrefreshInterval: 30.0\n",
	}
	want, id, err := canonicalText(same[0])
	if err != nil {
		t.Fatal(err)
	}
	if id != "a" {
		t.Fatalf("id = %q, want a", id)
	}
	if want != `{"id":"a","refreshInterval":30,"schemaVersion":1}` {
		t.Fatalf("canonical = %s", want)
	}
	for _, text := range same[1:] {
		got, _, err := canonicalText(text)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if got != want {
			t.Fatalf("%q: canonical %s, want %s", text, got, want)
		}
	}
}

func TestCanonicalNumbersCompareByValue(t *testing.T) {
	cases := map[string]string{
		`1.0`:                  `1`,
		`1e3`:                  `1000`,
		`-0.0015`:              `-0.0015`,
		`12345678901234567890`: `12345678901234567890`,
		`0.5`:                  `0.5`,
	}
	for in, want := range cases {
		got, err := decodeNumbersForTest(in)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s normalised to %s, want %s", in, got, want)
		}
	}
}

func decodeNumbersForTest(number string) (string, error) {
	raw, err := canonicalBytes([]byte("[" + number + "]"))
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimPrefix(string(raw), "["), "]"), nil
}

func TestCanonicalTextRefusesDocumentsWithoutAnID(t *testing.T) {
	for _, text := range []string{`{"schemaVersion":1}`, `{"id":""}`, `[1]`} {
		if _, _, err := canonicalText(text); err == nil {
			t.Fatalf("%q: want a refusal", text)
		}
	}
}

func TestDifferentDocumentsDiffer(t *testing.T) {
	a, _, err := canonicalText(`{"id":"a","title":"One"}`)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := canonicalText(`{"id":"a","title":"Two"}`)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("documents with different titles compare equal")
	}
}

func TestIndentedDocumentIsReadBackToTheSameCanonicalForm(t *testing.T) {
	canonical, _, err := canonicalText(`{"id":"a","widgets":[{"id":"w","layout":{"x":0,"y":0,"w":6,"h":2}}],"refreshInterval":30.0}`)
	if err != nil {
		t.Fatal(err)
	}
	text, err := indentedDocument([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	back, _, err := canonicalText(text)
	if err != nil {
		t.Fatal(err)
	}
	if back != canonical {
		t.Fatalf("indent changed the document: %s vs %s", back, canonical)
	}
}

func TestCheckSource(t *testing.T) {
	for _, ok := range []string{"a", "github.com/acme/dashboards", strings.Repeat("x", 200)} {
		if err := checkSource(ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", strings.Repeat("x", 201), "café", "tab\there"} {
		if err := checkSource(bad); err == nil {
			t.Fatalf("%q: want a refusal", bad)
		}
	}
}
