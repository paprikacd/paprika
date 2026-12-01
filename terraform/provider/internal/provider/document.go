package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
)

var integerNumber = regexp.MustCompile(`^-?\d+$`)

// ParseDocument reads a dashboard or saved query written as JSON or YAML and returns it as JSON, with its rows
// compiled into layouts.
func ParseDocument(text string) (json.RawMessage, error) {
	data := []byte(text)
	var raw json.RawMessage
	if json.Valid(data) {
		raw = json.RawMessage(bytes.TrimSpace(data))
	} else {
		v, err := YAMLDocumentToJSON(data)
		if err != nil {
			return nil, err
		}
		raw = v
	}
	if !isObject(raw) {
		return nil, errors.New("the document must be an object")
	}
	return CompileRows(raw)
}

func isObject(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// canonicalBytes returns the document as compact JSON with its keys sorted and each number in its plain form, so
// two documents that are equal as JSON values have equal bytes. 30.0 and 30 are the same number.
func canonicalBytes(raw []byte) ([]byte, error) {
	value, err := decodeNumbers(raw)
	if err != nil {
		return nil, fmt.Errorf("the document is not JSON: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(normalizeNumbers(value)); err != nil {
		return nil, fmt.Errorf("encode the document: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// indentedDocument is the document as two-space indented JSON, the form import writes into the configuration.
func indentedDocument(raw []byte) (string, error) {
	value, err := decodeNumbers(raw)
	if err != nil {
		return "", fmt.Errorf("the document is not JSON: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(normalizeNumbers(value)); err != nil {
		return "", fmt.Errorf("encode the document: %w", err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// decodeNumbers decodes one JSON value, keeping each number as its text until it is normalised.
func decodeNumbers(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if dec.More() {
		return nil, errors.New("the document holds more than one JSON value")
	}
	return v, nil
}

func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalizeNumbers(x)
		}
		return t
	case []any:
		for i := range t {
			t[i] = normalizeNumbers(t[i])
		}
		return t
	case json.Number:
		return json.Number(normalizeNumber(t.String()))
	}
	return v
}

// normalizeNumber writes an integer exactly, and any other number as the shortest float that reads back to it.
func normalizeNumber(text string) string {
	if integerNumber.MatchString(text) {
		if n, ok := new(big.Int).SetString(text, 10); ok {
			return n.String()
		}
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return jsonNumber(f)
}

// documentID reads the id a canonical document names. A document without one is refused.
func documentID(canonical []byte) (string, error) {
	var head struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(canonical, &head); err != nil {
		return "", fmt.Errorf("the document is not an object: %w", err)
	}
	if head.ID == "" {
		return "", errors.New("the document needs a non-empty id")
	}
	return head.ID, nil
}

// canonicalText parses a document from its text and returns its canonical form and its id.
func canonicalText(text string) (canonical, id string, err error) {
	raw, err := ParseDocument(text)
	if err != nil {
		return "", "", err
	}
	bytesOut, err := canonicalBytes(raw)
	if err != nil {
		return "", "", err
	}
	id, err = documentID(bytesOut)
	if err != nil {
		return "", "", err
	}
	return string(bytesOut), id, nil
}
