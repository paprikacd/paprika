package provider

import (
	"bytes"
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// JSONType is a string attribute that holds one JSON value, written with jsonencode(). Two values are equal when their
// canonical forms are equal: key order, whitespace, and 30.0 against 30 never plan a change. The jsontypes.Normalized
// type is not used because it compares numbers as their text, so 30.0 and 30 would differ.
type JSONType struct {
	basetypes.StringType
}

var _ basetypes.StringTypable = JSONType{}

// String returns the name of the type.
func (t JSONType) String() string { return "provider.JSONType" }

// ValueType returns the value type of JSONType.
func (t JSONType) ValueType(context.Context) attr.Value { return JSONValue{} }

// Equal reports whether o is a JSONType.
func (t JSONType) Equal(o attr.Type) bool {
	other, ok := o.(JSONType)
	return ok && t.StringType.Equal(other.StringType)
}

// ValueFromString wraps a string value as a JSON value.
func (t JSONType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return JSONValue{StringValue: in}, nil
}

// ValueFromTerraform converts a Terraform string into a JSON value.
func (t JSONType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	attrValue, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("read the string: %w", err)
	}
	stringValue, ok := attrValue.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type of %T", attrValue)
	}
	v, diags := t.ValueFromString(ctx, stringValue)
	if diags.HasError() {
		return nil, fmt.Errorf("convert string value: %v", diags)
	}
	return v, nil
}

// JSONValue is a string value holding one JSON value.
type JSONValue struct {
	basetypes.StringValue
}

var _ basetypes.StringValuableWithSemanticEquals = JSONValue{}

// NewJSONValue returns a known JSON value.
func NewJSONValue(s string) JSONValue {
	return JSONValue{StringValue: basetypes.NewStringValue(s)}
}

// NewJSONNull returns a null JSON value.
func NewJSONNull() JSONValue {
	return JSONValue{StringValue: basetypes.NewStringNull()}
}

// Type returns JSONType.
func (v JSONValue) Type(context.Context) attr.Type { return JSONType{} }

// Equal reports whether o is a JSON value with the same text.
func (v JSONValue) Equal(o attr.Value) bool {
	other, ok := o.(JSONValue)
	return ok && v.StringValue.Equal(other.StringValue)
}

// StringSemanticEquals compares two known JSON values by their canonical forms.
func (v JSONValue) StringSemanticEquals(_ context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	newValue, ok := newValuable.(JSONValue)
	if !ok {
		diags.AddError("Semantic Equality Check Error",
			fmt.Sprintf("expected a JSON value, got %T. Please report this to the provider developers.", newValuable))
		return false, diags
	}
	if v.IsNull() || v.IsUnknown() || newValue.IsNull() || newValue.IsUnknown() {
		return v.Equal(newValue), diags
	}
	a, err := canonicalBytes([]byte(v.ValueString()))
	if err != nil {
		diags.AddError("Semantic Equality Check Error", err.Error())
		return false, diags
	}
	b, err := canonicalBytes([]byte(newValue.ValueString()))
	if err != nil {
		diags.AddError("Semantic Equality Check Error", err.Error())
		return false, diags
	}
	return bytes.Equal(a, b), diags
}
