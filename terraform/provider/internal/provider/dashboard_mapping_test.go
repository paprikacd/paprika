package provider

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
)

// memAttrs is an attribute map that stands in for a plan or state in the mapping tests. Each value is stored as the
// framework type the typed form reads and writes.
type memAttrs map[string]any

func (m memAttrs) GetAttribute(_ context.Context, p path.Path, target any) diag.Diagnostics {
	for name, v := range m {
		if p.Equal(path.Root(name)) {
			reflect.ValueOf(target).Elem().Set(reflect.ValueOf(v))
			return nil
		}
	}
	return diag.Diagnostics{diag.NewErrorDiagnostic("missing attribute", p.String())}
}

func (m memAttrs) SetAttribute(_ context.Context, p path.Path, value any) diag.Diagnostics {
	for name := range m {
		if p.Equal(path.Root(name)) {
			m[name] = value
			return nil
		}
	}
	return diag.Diagnostics{diag.NewErrorDiagnostic("unknown attribute", p.String())}
}

// TestTypedMappingRoundTripsADocument reads a document into the typed attributes and builds it back: the result is
// the same document as JSON values, with every key where it was, and nothing added or lost.
func TestTypedMappingRoundTripsADocument(t *testing.T) {
	documents := map[string]string{
		"the example":                        `{"schemaVersion":1,"id":"checkout-health","title":"Checkout health","timeRange":"6h","refreshInterval":30,"widgets":[{"id":"requests","title":"Request rate","type":"stat","providerId":"prom-main","query":"sum(rate(http_requests_total[5m]))","unit":"req/s","options":{"decimals":1,"showSparkline":true},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`,
		"keys no typed attribute covers":     `{"schemaVersion":1,"id":"d","customKey":{"a":[1,2.50,"x"]},"widgets":[{"id":"w","shape":"round","options":{"big":123456789012345678901234567890}}]}`,
		"every typed attribute":              `{"schemaVersion":1,"id":"d","title":"T","description":"D","folder":"F","timeRange":"1h","timeZone":"UTC","refreshInterval":60,"customTimeRange":{"from":"now-1h"},"variables":[{"name":"env","default":"prod"}],"annotationSource":{"kind":"deploys"},"covers":[],"widgets":[{"id":"a","title":"A","type":"table","providerId":"p","query":"q","unit":"ms","description":"desc","pluginId":"plug","dataKind":"traces","layout":{"x":0,"y":0,"w":12,"h":4},"queryRef":{"id":"saved"},"options":{"n":1},"config":{"z":false},"drilldowns":[],"selectionBindings":[{"from":"x"}],"extra":"not-an-object-key"}]}`,
		"a widget without layout or options": `{"schemaVersion":1,"id":"d","widgets":[{"id":"bare","type":"stat"}]}`,
		"no widgets":                         `{"schemaVersion":1,"id":"d","widgets":[]}`,
	}
	for name, text := range documents {
		t.Run(name, func(t *testing.T) {
			want, _, err := canonicalText(text)
			if err != nil {
				t.Fatal(err)
			}
			attrs := memAttrs{}
			for _, n := range typedAttributeNames() {
				attrs[n] = nil
			}
			if readErr := setTypedFromDocument(context.Background(), attrs, []byte(text)); readErr != nil {
				t.Fatalf("read the document into the typed form: %v", readErr)
			}
			got, err := buildTypedDocument(context.Background(), attrs)
			if err != nil {
				t.Fatalf("build the document: %v", err)
			}
			gotCanonical, _, err := canonicalText(got)
			if err != nil {
				t.Fatal(err)
			}
			if gotCanonical != want {
				t.Fatalf("round trip changed the document\n got: %s\nwant: %s", gotCanonical, want)
			}
		})
	}
}

// TestTypedFormRefusesAnExtraKeyTheTypedFormWrites: a key a typed attribute covers is never written twice.
func TestTypedFormRefusesAnExtraKeyTheTypedFormWrites(t *testing.T) {
	attrs := memAttrs{}
	for _, n := range typedAttributeNames() {
		attrs[n] = nil
	}
	if err := setTypedFromDocument(context.Background(), attrs, []byte(`{"schemaVersion":1,"id":"d","widgets":[]}`)); err != nil {
		t.Fatal(err)
	}
	attrs[extraAttribute] = NewJSONValue(`{"timeRange":"9h"}`)
	if _, err := buildTypedDocument(context.Background(), attrs); err == nil {
		t.Fatal("want a refusal: extra writes timeRange, which the typed attribute time_range writes")
	}
}

// typedAttributeNames lists every typed top-level attribute and the widget block.
func typedAttributeNames() []string {
	names := make([]string, 0, 2+len(topStringAttrs)+len(topIntAttrs)+len(topJSONAttrs))
	names = append(names, extraAttribute, widgetBlock)
	for n := range topStringAttrs {
		names = append(names, n)
	}
	for n := range topIntAttrs {
		names = append(names, n)
	}
	for n := range topJSONAttrs {
		names = append(names, n)
	}
	return names
}
