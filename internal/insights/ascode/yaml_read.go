// Package ascode reads dashboards and saved queries from YAML and JSON sources, prints
// them back in either form, and compiles rows into layouts. It depends on
// internal/insights for checking and on nothing in the server.
package ascode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"

	"gopkg.in/yaml.v3"
)

// The YAML 1.2 core schema's patterns for plain scalars. yaml.v3 resolves plain
// scalars with YAML 1.1 rules (0777 is octal, 2026-12-01 is a timestamp), so the
// types below are decided here, from the node's text, and yaml.v3's tags are ignored.
var (
	coreIntPattern       = regexp.MustCompile(`^[-+]?\d+$`)
	coreOctalPattern     = regexp.MustCompile(`^0o[0-7]+$`)
	coreHexPattern       = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	coreFloatPattern     = regexp.MustCompile(`^[-+]?(\.\d+|\d+(\.\d*)?)([eE][-+]?\d+)?$`)
	coreNonFinitePattern = regexp.MustCompile(`^[-+]?\.(inf|Inf|INF)$|^\.(nan|NaN|NAN)$`)
)

// Kinds of resolved scalar. 'i' and 'f' are numbers, whose text is already a JSON number.
const (
	kindNull   = 'z'
	kindBool   = 'b'
	kindInt    = 'i'
	kindFloat  = 'f'
	kindString = 's'
)

type scalar struct {
	kind byte
	text string // the JSON number or bool text, or the string value
}

// YAMLToJSON reads every document in a YAML stream and returns each as compact JSON
// with its keys in source order. An empty stream is one null document, as the
// console's reader gives.
func YAMLToJSON(data []byte) ([]json.RawMessage, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []json.RawMessage
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("yaml: %w", err)
		}
		var buf bytes.Buffer
		if err := writeNode(&buf, &doc); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(buf.Bytes()))
	}
	if len(out) == 0 {
		out = append(out, json.RawMessage("null"))
	}
	return out, nil
}

// YAMLDocumentToJSON reads a YAML source that holds exactly one document.
func YAMLDocumentToJSON(data []byte) (json.RawMessage, error) {
	docs, err := YAMLToJSON(data)
	if err != nil {
		return nil, err
	}
	if len(docs) != 1 {
		return nil, fmt.Errorf("yaml: expected one document, found %d", len(docs))
	}
	return docs[0], nil
}

func writeNode(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			buf.WriteString("null")
			return nil
		}
		return writeNode(buf, n.Content[0])
	case yaml.AliasNode:
		return fmt.Errorf("yaml: line %d: aliases are not allowed", n.Line)
	case yaml.ScalarNode:
		v, err := scalarValue(n)
		if err != nil {
			return err
		}
		writeScalar(buf, v)
		return nil
	case yaml.SequenceNode:
		return writeSequence(buf, n)
	case yaml.MappingNode:
		return writeMapping(buf, n)
	}
	return fmt.Errorf("yaml: line %d: unsupported node", n.Line)
}

func writeSequence(buf *bytes.Buffer, n *yaml.Node) error {
	if n.Style&yaml.TaggedStyle != 0 && n.Tag != "!!seq" {
		return fmt.Errorf("yaml: line %d: tag %s is not supported", n.Line, n.Tag)
	}
	buf.WriteByte('[')
	for i, c := range n.Content {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := writeNode(buf, c); err != nil {
			return err
		}
	}
	buf.WriteByte(']')
	return nil
}

func writeMapping(buf *bytes.Buffer, n *yaml.Node) error {
	if n.Style&yaml.TaggedStyle != 0 && n.Tag != "!!map" {
		return fmt.Errorf("yaml: line %d: tag %s is not supported", n.Line, n.Tag)
	}
	buf.WriteByte('{')
	firstLine := map[string]int{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		key, err := keyText(k)
		if err != nil {
			return err
		}
		if first, dup := firstLine[key]; dup {
			return fmt.Errorf("yaml: line %d: duplicate key %q (first at line %d)", k.Line, key, first)
		}
		firstLine[key] = k.Line
		if i > 0 {
			buf.WriteByte(',')
		}
		writeString(buf, key)
		buf.WriteByte(':')
		if err := writeNode(buf, v); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

// keyText is the string a mapping key takes. A plain key that is not a string takes
// its JavaScript string form, as the console's reader gives it.
func keyText(k *yaml.Node) (string, error) {
	if k.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("yaml: line %d: a mapping key must be a scalar", k.Line)
	}
	v, err := scalarValue(k)
	if err != nil {
		return "", err
	}
	if v.kind == kindNull {
		return "", nil
	}
	return v.text, nil
}

// scalarValue decides a scalar's JSON type. Quoted and block scalars are strings.
// Plain scalars follow the core schema. Explicit tags are accepted for the core types.
func scalarValue(n *yaml.Node) (scalar, error) {
	if n.Style&yaml.TaggedStyle != 0 {
		return taggedValue(n)
	}
	if isQuotedOrBlock(n) {
		return scalar{kind: kindString, text: n.Value}, nil
	}
	return plainValue(n.Line, n.Value)
}

func isQuotedOrBlock(n *yaml.Node) bool {
	return n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

// taggedWant maps the explicit core tags to the kind they require.
var taggedWant = map[string]byte{"!!int": kindInt, "!!float": kindFloat, "!!bool": kindBool, "!!null": kindNull}

func taggedValue(n *yaml.Node) (scalar, error) {
	if n.Tag == "!!str" {
		return scalar{kind: kindString, text: n.Value}, nil
	}
	want, known := taggedWant[n.Tag]
	if !known {
		return scalar{}, fmt.Errorf("yaml: line %d: tag %s is not supported", n.Line, n.Tag)
	}
	if isQuotedOrBlock(n) {
		return scalar{}, fmt.Errorf("yaml: line %d: tag %s needs a plain scalar", n.Line, n.Tag)
	}
	v, err := plainValue(n.Line, n.Value)
	if err != nil {
		return scalar{}, err
	}
	if v.kind != want && (want != kindFloat || v.kind != kindInt) {
		return scalar{}, fmt.Errorf("yaml: line %d: %q is not a %s", n.Line, n.Value, n.Tag)
	}
	return v, nil
}

// plainValue resolves an unquoted scalar by the YAML 1.2 core schema.
func plainValue(line int, text string) (scalar, error) {
	if v, ok := plainWord(text); ok {
		return v, nil
	}
	if coreNonFinitePattern.MatchString(text) {
		return scalar{}, fmt.Errorf("yaml: line %d: %s has no JSON form", line, text)
	}
	if v, ok := plainInteger(text); ok {
		return v, nil
	}
	if coreFloatPattern.MatchString(text) {
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return scalar{}, fmt.Errorf("yaml: line %d: %q is out of range", line, text)
		}
		return scalar{kind: kindFloat, text: jsonNumber(f)}, nil
	}
	return scalar{kind: kindString, text: text}, nil
}

// jsonNumber writes a float as JSON does in JavaScript: plain digits for ordinary
// magnitudes, an exponent beyond them, so 1e300 is not three hundred digits long.
func jsonNumber(f float64) string {
	if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// plainWord resolves the null and boolean words of the core schema.
func plainWord(text string) (scalar, bool) {
	switch text {
	case "", "~", "null", "Null", "NULL":
		return scalar{kind: kindNull, text: "null"}, true
	case "true", "True", "TRUE":
		return scalar{kind: kindBool, text: "true"}, true
	case "false", "False", "FALSE":
		return scalar{kind: kindBool, text: "false"}, true
	}
	return scalar{}, false
}

// plainInteger resolves decimal, 0o octal and 0x hexadecimal integers. Decimal
// leading zeros are not octal: 0777 is 777.
func plainInteger(text string) (scalar, bool) {
	var n *big.Int
	var ok bool
	switch {
	case coreIntPattern.MatchString(text):
		n, ok = new(big.Int).SetString(text, 10)
	case coreOctalPattern.MatchString(text):
		n, ok = new(big.Int).SetString(text[2:], 8)
	case coreHexPattern.MatchString(text):
		n, ok = new(big.Int).SetString(text[2:], 16)
	}
	if !ok {
		return scalar{}, false
	}
	return scalar{kind: kindInt, text: n.String()}, true
}

func writeScalar(buf *bytes.Buffer, v scalar) {
	if v.kind == kindString {
		writeString(buf, v.text)
		return
	}
	buf.WriteString(v.text)
}

// writeString writes a JSON string. Quotes, backslashes and control characters are
// escaped; HTML characters are not, so a query's < and & stay readable.
func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r == '\n':
			buf.WriteString(`\n`)
		case r == '\r':
			buf.WriteString(`\r`)
		case r == '\t':
			buf.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(buf, `\u%04x`, r)
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
}
