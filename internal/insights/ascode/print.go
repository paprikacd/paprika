package ascode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Format is a data form a document can be written in.
type Format string

const (
	FormatJSON       Format = "json"
	FormatYAML       Format = "yaml"
	FormatTypeScript Format = "typescript"
	FormatTerraform  Format = "terraform"
)

// ParseFormat reads a format name as the command line gives it. TypeScript and Terraform are forms documents are
// printed in; TypeScript is read only by running it, with paprika-insights synth, and Terraform is not read.
func ParseFormat(name string) (Format, error) {
	switch name {
	case "json":
		return FormatJSON, nil
	case "yaml", "yml":
		return FormatYAML, nil
	case "typescript", "ts":
		return FormatTypeScript, nil
	case "terraform", "tf", "hcl":
		return FormatTerraform, nil
	}
	return "", fmt.Errorf("unknown format %q: use json, yaml, typescript or terraform", name)
}

// Print writes a document in a data form, as a TypeScript program, or as Terraform resources. Keys keep their order in
// every form. JSON is indented by two spaces and ends with a newline. YAML is indented by two spaces, writes each
// scalar on one line, and never wraps a line. TypeScript is described in print_typescript.go and Terraform in
// print_terraform.go.
func Print(document json.RawMessage, format Format) ([]byte, error) {
	switch format {
	case FormatJSON:
		var buf bytes.Buffer
		if err := json.Indent(&buf, document, "", "  "); err != nil {
			return nil, fmt.Errorf("print json: %w", err)
		}
		buf.WriteByte('\n')
		return buf.Bytes(), nil
	case FormatYAML:
		dec := json.NewDecoder(bytes.NewReader(document))
		dec.UseNumber()
		tree, err := readYAMLTree(dec)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		emitTop(&buf, tree)
		return buf.Bytes(), nil
	case FormatTypeScript:
		return printTypeScript(document)
	case FormatTerraform:
		return printTerraform(document)
	}
	return nil, fmt.Errorf("unknown format %q", format)
}

// yamlNode is a JSON value with its scalars already written as YAML text. Map keys
// are YAML text too, and keys keep the order they had in the JSON.
type yamlNode struct {
	scalar string
	keys   []string
	items  []*yamlNode
	isMap  bool
	isSeq  bool
}

func (n *yamlNode) isScalar() bool { return !n.isMap && !n.isSeq }
func (n *yamlNode) isEmpty() bool  { return (n.isMap || n.isSeq) && len(n.items) == 0 }

// readYAMLTree walks the JSON tokens in order and builds the tree. Numbers keep their
// literal text, which is already a YAML number.
func readYAMLTree(dec *json.Decoder) (*yamlNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("print yaml: %w", err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return readYAMLMap(dec)
		case '[':
			return readYAMLSeq(dec)
		}
		return nil, fmt.Errorf("print yaml: unexpected %s", t)
	case string:
		return &yamlNode{scalar: yamlString(t)}, nil
	case json.Number:
		return &yamlNode{scalar: t.String()}, nil
	case bool:
		if t {
			return &yamlNode{scalar: "true"}, nil
		}
		return &yamlNode{scalar: "false"}, nil
	case nil:
		return &yamlNode{scalar: "null"}, nil
	}
	return nil, fmt.Errorf("print yaml: unexpected token %v", tok)
}

func readYAMLMap(dec *json.Decoder) (*yamlNode, error) {
	n := &yamlNode{isMap: true}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("print yaml: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("print yaml: key %v is not a string", tok)
		}
		child, err := readYAMLTree(dec)
		if err != nil {
			return nil, err
		}
		n.keys = append(n.keys, yamlString(key))
		n.items = append(n.items, child)
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, fmt.Errorf("print yaml: %w", err)
	}
	return n, nil
}

func readYAMLSeq(dec *json.Decoder) (*yamlNode, error) {
	n := &yamlNode{isSeq: true}
	for dec.More() {
		child, err := readYAMLTree(dec)
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, child)
	}
	if _, err := dec.Token(); err != nil { // the closing bracket
		return nil, fmt.Errorf("print yaml: %w", err)
	}
	return n, nil
}

func emitTop(buf *bytes.Buffer, n *yamlNode) {
	switch {
	case n.isScalar():
		buf.WriteString(n.scalar + "\n")
	case n.isEmpty():
		buf.WriteString(emptyText(n) + "\n")
	default:
		emitBlock(buf, n, 0, false)
	}
}

func emitBlock(buf *bytes.Buffer, n *yamlNode, indent int, skipFirstIndent bool) {
	if n.isMap {
		emitMapping(buf, n, indent, skipFirstIndent)
		return
	}
	emitSequence(buf, n, indent, skipFirstIndent)
}

func emitMapping(buf *bytes.Buffer, n *yamlNode, indent int, skipFirstIndent bool) {
	for i, key := range n.keys {
		if i > 0 || !skipFirstIndent {
			writeIndent(buf, indent)
		}
		buf.WriteString(key + ":")
		v := n.items[i]
		switch {
		case v.isScalar():
			buf.WriteString(" " + v.scalar + "\n")
		case v.isEmpty():
			buf.WriteString(" " + emptyText(v) + "\n")
		default:
			buf.WriteByte('\n')
			emitBlock(buf, v, indent+2, false)
		}
	}
}

func emitSequence(buf *bytes.Buffer, n *yamlNode, indent int, skipFirstIndent bool) {
	for i, v := range n.items {
		if i > 0 || !skipFirstIndent {
			writeIndent(buf, indent)
		}
		buf.WriteString("-")
		switch {
		case v.isScalar():
			buf.WriteString(" " + v.scalar + "\n")
		case v.isEmpty():
			buf.WriteString(" " + emptyText(v) + "\n")
		case v.isMap:
			buf.WriteByte(' ')
			emitMapping(buf, v, indent+2, true)
		default:
			buf.WriteByte(' ')
			emitSequence(buf, v, indent+2, true)
		}
	}
}

func emptyText(n *yamlNode) string {
	if n.isMap {
		return "{}"
	}
	return "[]"
}

func writeIndent(buf *bytes.Buffer, indent int) {
	buf.WriteString(strings.Repeat(" ", indent))
}

// yamlString writes a string as YAML text: plain when a YAML reader reads it back as
// the same string, double-quoted otherwise.
func yamlString(s string) string {
	if plainSafe(s) {
		return s
	}
	var buf bytes.Buffer
	buf.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r == '\n':
			buf.WriteString(`\n`)
		case r == '\t':
			buf.WriteString(`\t`)
		case r == '\r':
			buf.WriteString(`\r`)
		case needsYAMLEscape(r):
			fmt.Fprintf(&buf, `\u%04x`, r)
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
	return buf.String()
}

// needsYAMLEscape reports the characters a double-quoted YAML string writes as an
// escape: controls, DEL, and the line and paragraph separators some readers break on.
func needsYAMLEscape(r rune) bool {
	return r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 || r == 0xfeff
}

// indicatorStart are the characters YAML reads as syntax at the start of a plain scalar.
const indicatorStart = "-?:,[]{}#&*!|>'\"%@`"

// plainSafe reports whether the string can be written plain and read back as itself
// by the core schema, with no syntax in it.
func plainSafe(s string) bool {
	if !plainShape(s) {
		return false
	}
	v, err := plainValue(0, s)
	return err == nil && v.kind == kindString && v.text == s
}

// plainShape reports whether the characters and the layout of the string leave YAML
// no syntax to read: no indicator first, no separators, no document markers.
func plainShape(s string) bool {
	return plainEdges(s) && plainCharacters(s)
}

func plainEdges(s string) bool {
	if s == "" || strings.ContainsRune(indicatorStart, rune(s[0])) {
		return false
	}
	if s[0] == ' ' || s[len(s)-1] == ' ' || strings.HasSuffix(s, ":") {
		return false
	}
	return !strings.HasPrefix(s, "---") && !strings.HasPrefix(s, "...")
}

func plainCharacters(s string) bool {
	if strings.Contains(s, ": ") || strings.Contains(s, " #") {
		return false
	}
	for _, r := range s {
		if needsYAMLEscape(r) {
			return false
		}
	}
	return true
}
