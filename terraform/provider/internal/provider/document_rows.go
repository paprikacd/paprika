package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

const (
	rowsColumns       = 12
	rowsMinHeight     = 1
	rowsMaxHeight     = 24
	rowsDefaultHeight = 4
)

// CompileRows turns a dashboard written with rows into one with layouts. A
// source with no rows key is returned unchanged, byte for byte. Otherwise
// rows is replaced, at its own position, by widgets: each widget keeps its
// keys in source order without span and h, and gains layout as its last key.
func CompileRows(source json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(source) {
		return nil, errors.New("rows: the source is not valid JSON")
	}
	root, err := rowsParse(&rowsScanner{data: source})
	if err != nil {
		return nil, err
	}
	if root.kind != '{' {
		return source, nil
	}
	rowsAt := rowsIndexOf(root.names, "rows")
	if rowsAt < 0 {
		return source, nil
	}
	widgets, err := rowsCompileDashboard(root, rowsAt)
	if err != nil {
		return nil, err
	}
	return rowsReplaceMember(root, rowsAt, widgets), nil
}

// rowsCompileDashboard checks the dashboard's rows member and lays it out.
func rowsCompileDashboard(root *rowsNode, rowsAt int) ([]byte, error) {
	if rowsIndexOf(root.names, "widgets") >= 0 {
		return nil, errors.New("a dashboard has rows or widgets, not both")
	}
	rows := root.vals[rowsAt]
	if rows.kind != '[' {
		return nil, errors.New("rows must be a list")
	}
	return rowsCompileList(rows)
}

// rowsReplaceMember writes the dashboard with the member at rowsAt replaced
// by a widgets member holding the compiled widgets.
func rowsReplaceMember(root *rowsNode, rowsAt int, widgets []byte) json.RawMessage {
	var out bytes.Buffer
	out.WriteByte('{')
	for i := range root.names {
		if i > 0 {
			out.WriteByte(',')
		}
		if i == rowsAt {
			out.WriteString(`"widgets":`)
			out.Write(widgets)
			continue
		}
		out.Write(root.keys[i])
		out.WriteByte(':')
		out.Write(root.vals[i].raw)
	}
	out.WriteByte('}')
	return out.Bytes()
}

// rowsCompileList lays out every row top to bottom and returns the widgets
// of all rows as one JSON array.
func rowsCompileList(rows *rowsNode) ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('[')
	y := 0
	written := 0
	for ri, row := range rows.vals {
		placed, tallest, err := rowsCompileRow(ri+1, row)
		if err != nil {
			return nil, err
		}
		x := 0
		for _, p := range placed {
			if written > 0 {
				out.WriteByte(',')
			}
			written++
			rowsWriteWidget(&out, p.widget, rowsLayout{x: x, y: y, w: p.width, h: p.height})
			x += p.width
		}
		y += tallest
	}
	out.WriteByte(']')
	return out.Bytes(), nil
}

// rowsCompileRow checks one row and places its widgets. It returns the row's
// height: the tallest widget.
func rowsCompileRow(number int, row *rowsNode) ([]rowsPlaced, int, error) {
	if row.kind != '{' {
		return nil, 0, fmt.Errorf("row %d is not an object", number)
	}
	rowHeight, list, err := rowsRowFields(number, row)
	if err != nil {
		return nil, 0, err
	}
	if list == nil || len(list.vals) == 0 {
		return nil, 0, fmt.Errorf("row %d has no widgets", number)
	}
	return rowsPlace(number, list, rowHeight)
}

// rowsRowFields reads a row's own members: its widgets and its height.
func rowsRowFields(number int, row *rowsNode) (int, *rowsNode, error) {
	height := rowsDefaultHeight
	var list *rowsNode
	for i, name := range row.names {
		switch name {
		case "widgets":
			list = row.vals[i]
		case "h":
			h, ok := rowsIntIn(row.vals[i], rowsMinHeight, rowsMaxHeight)
			if !ok {
				return 0, nil, fmt.Errorf("row %d h must be an integer from %d to %d", number, rowsMinHeight, rowsMaxHeight)
			}
			height = h
		default:
			return 0, nil, fmt.Errorf("row %d has an unknown key %q", number, name)
		}
	}
	if list != nil && list.kind != '[' {
		return 0, nil, fmt.Errorf("row %d widgets must be a list", number)
	}
	return height, list, nil
}

type rowsLayout struct{ x, y, w, h int }

type rowsPlaced struct {
	widget *rowsNode
	id     string
	width  int // columns; 0 until a span or the shared columns give one
	height int
}

// rowsPlace checks one row's widgets and gives each its width in columns and
// its height. It returns the row's height: the tallest widget.
func rowsPlace(number int, list *rowsNode, rowHeight int) ([]rowsPlaced, int, error) {
	placed := make([]rowsPlaced, 0, len(list.vals))
	for wi, w := range list.vals {
		p, err := rowsPlaceWidget(number, wi+1, w, rowHeight)
		if err != nil {
			return nil, 0, err
		}
		placed = append(placed, p)
	}
	spanned := 0
	tallest := 0
	var unspannedIDs []string
	for _, p := range placed {
		if p.width != 0 {
			spanned += p.width
		} else {
			unspannedIDs = append(unspannedIDs, p.id)
		}
		if p.height > tallest {
			tallest = p.height
		}
	}
	if spanned > rowsColumns {
		return nil, 0, fmt.Errorf("row %d: spans add up to %d columns, more than %d", number, spanned, rowsColumns)
	}
	left := rowsColumns - spanned
	if len(unspannedIDs) > left {
		return nil, 0, fmt.Errorf("row %d: %d widgets without span but only %d columns left (no column for widget %q)", number, len(unspannedIDs), left, unspannedIDs[left])
	}
	rowsShareColumns(placed, left, len(unspannedIDs))
	return placed, tallest, nil
}

// rowsPlaceWidget reads one widget's span and h, and refuses a layout.
func rowsPlaceWidget(number, index int, w *rowsNode, rowHeight int) (rowsPlaced, error) {
	if w.kind != '{' {
		return rowsPlaced{}, fmt.Errorf("row %d widget %d is not an object", number, index)
	}
	p := rowsPlaced{widget: w, id: rowsWidgetID(w), height: rowHeight}
	for i, name := range w.names {
		switch name {
		case "layout":
			return rowsPlaced{}, fmt.Errorf("row %d widget %q carries layout", number, p.id)
		case "span":
			span, ok := rowsIntIn(w.vals[i], 1, rowsColumns)
			if !ok {
				return rowsPlaced{}, fmt.Errorf("row %d widget %q span must be an integer from 1 to %d", number, p.id, rowsColumns)
			}
			p.width = span
		case "h":
			h, ok := rowsIntIn(w.vals[i], rowsMinHeight, rowsMaxHeight)
			if !ok {
				return rowsPlaced{}, fmt.Errorf("row %d widget %q h must be an integer from %d to %d", number, p.id, rowsMinHeight, rowsMaxHeight)
			}
			p.height = h
		}
	}
	return p, nil
}

// rowsShareColumns gives the widgets without a span the columns the spans
// leave, as whole columns; the leftmost take one more when they do not
// divide evenly.
func rowsShareColumns(placed []rowsPlaced, left, unspanned int) {
	if unspanned == 0 {
		return
	}
	base := left / unspanned
	extra := left % unspanned
	seen := 0
	for i := range placed {
		if placed[i].width != 0 {
			continue
		}
		placed[i].width = base
		if seen < extra {
			placed[i].width++
		}
		seen++
	}
}

// rowsWriteWidget writes a widget with its kept members in source order and
// layout last.
func rowsWriteWidget(out *bytes.Buffer, w *rowsNode, l rowsLayout) {
	out.WriteByte('{')
	first := true
	for i := range w.names {
		if w.names[i] == "span" || w.names[i] == "h" {
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		out.Write(w.keys[i])
		out.WriteByte(':')
		out.Write(w.vals[i].raw)
	}
	if !first {
		out.WriteByte(',')
	}
	fmt.Fprintf(out, `"layout":{"x":%d,"y":%d,"w":%d,"h":%d}}`, l.x, l.y, l.w, l.h)
}

// rowsWidgetID returns the widget's id when it is a string, for messages.
func rowsWidgetID(w *rowsNode) string {
	for i, name := range w.names {
		if name != "id" {
			continue
		}
		var id string
		if err := json.Unmarshal(w.vals[i].raw, &id); err == nil {
			return id
		}
	}
	return ""
}

// rowsIntIn reads a JSON number that is an integer from lo to hi.
func rowsIntIn(n *rowsNode, lo, hi int) (int, bool) {
	if n.kind != 0 || len(n.raw) == 0 {
		return 0, false
	}
	if c := n.raw[0]; c != '-' && (c < '0' || c > '9') {
		return 0, false
	}
	v, err := strconv.Atoi(string(n.raw))
	if err != nil || v < lo || v > hi {
		return 0, false
	}
	return v, true
}

func rowsIndexOf(names []string, want string) int {
	for i, name := range names {
		if name == want {
			return i
		}
	}
	return -1
}

// rowsNode is a parsed JSON value that keeps its source text. An object keeps
// its members in source order, with each key's raw text and decoded name.
type rowsNode struct {
	raw   []byte
	kind  byte // '{' or '[' for a container, 0 for a scalar
	keys  [][]byte
	names []string
	vals  []*rowsNode
}

type rowsScanner struct {
	data []byte
	pos  int
}

func (s *rowsScanner) skipSpace() {
	for s.pos < len(s.data) && (s.data[s.pos] == ' ' || s.data[s.pos] == '\t' || s.data[s.pos] == '\n' || s.data[s.pos] == '\r') {
		s.pos++
	}
}

func (s *rowsScanner) skipString() error {
	if s.pos >= len(s.data) || s.data[s.pos] != '"' {
		return errors.New("rows: expected a string")
	}
	s.pos++
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case '\\':
			s.pos += 2
		case '"':
			s.pos++
			return nil
		default:
			s.pos++
		}
	}
	return errors.New("rows: unterminated string")
}

// rowsParse reads one JSON value at the scanner's position. The source has
// already been checked with json.Valid, so the structure is trusted.
func rowsParse(s *rowsScanner) (*rowsNode, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return nil, errors.New("rows: unexpected end of JSON")
	}
	start := s.pos
	switch s.data[start] {
	case '{', '[':
		n, err := rowsParseContainer(s)
		if err != nil {
			return nil, err
		}
		n.raw = s.data[start:s.pos]
		return n, nil
	case '"':
		if err := s.skipString(); err != nil {
			return nil, err
		}
	default:
		for s.pos < len(s.data) && !rowsIsDelimiter(s.data[s.pos]) {
			s.pos++
		}
		if s.pos == start {
			return nil, fmt.Errorf("rows: unexpected %q in JSON", s.data[s.pos])
		}
	}
	return &rowsNode{raw: s.data[start:s.pos]}, nil
}

// rowsParseContainer reads an object or an array whose opening bracket is at
// the scanner's position.
func rowsParseContainer(s *rowsScanner) (*rowsNode, error) {
	n := &rowsNode{kind: s.data[s.pos]}
	closer := byte('}')
	if n.kind == '[' {
		closer = ']'
	}
	s.pos++
	s.skipSpace()
	if s.pos < len(s.data) && s.data[s.pos] == closer {
		s.pos++
		return n, nil
	}
	for {
		if err := rowsParseMember(s, n); err != nil {
			return nil, err
		}
		s.skipSpace()
		if s.pos >= len(s.data) {
			return nil, errors.New("rows: unexpected end of JSON")
		}
		switch s.data[s.pos] {
		case ',':
			s.pos++
		case closer:
			s.pos++
			return n, nil
		default:
			return nil, fmt.Errorf("rows: unexpected %q in JSON", s.data[s.pos])
		}
	}
}

// rowsParseMember reads one array element, or one object member's key and
// value.
func rowsParseMember(s *rowsScanner, n *rowsNode) error {
	if n.kind == '{' {
		if err := rowsParseKey(s, n); err != nil {
			return err
		}
	}
	v, err := rowsParse(s)
	if err != nil {
		return err
	}
	n.vals = append(n.vals, v)
	return nil
}

// rowsParseKey reads an object key and the colon after it.
func rowsParseKey(s *rowsScanner, n *rowsNode) error {
	s.skipSpace()
	keyStart := s.pos
	if err := s.skipString(); err != nil {
		return err
	}
	key := s.data[keyStart:s.pos]
	var name string
	if err := json.Unmarshal(key, &name); err != nil {
		return fmt.Errorf("rows: %w", err)
	}
	n.keys = append(n.keys, key)
	n.names = append(n.names, name)
	s.skipSpace()
	if s.pos >= len(s.data) || s.data[s.pos] != ':' {
		return errors.New("rows: expected a colon")
	}
	s.pos++
	return nil
}

func rowsIsDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', ',', ':', ']', '}':
		return true
	}
	return false
}
