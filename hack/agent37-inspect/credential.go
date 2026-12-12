package main

import (
	"bufio"
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Read only literal single-line assignments. Never source shell code or
// interpolate other settings from a shared file into a provider credential.
var literal = regexp.MustCompile(`^(?:export[ \t]+)?(?:AGENT37_API_KEY|AGENT37_API_TOKEN)[ \t]*=[ \t]*(?:"([^"]*)"|'([^']*)'|([^ \t#'"]*))(?:[ \t]+#.*)?$`)

func credential(path string) (string, error) {
	if path == "" {
		key := strings.TrimSpace(os.Getenv("AGENT37_API_KEY"))
		if key != "" {
			return key, nil
		}
		return strings.TrimSpace(os.Getenv("AGENT37_API_TOKEN")), nil
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", errors.New("cannot open Agent37 environment file")
	}
	key, readErr := parseCredential(f)
	if closeErr := f.Close(); closeErr != nil && readErr == nil {
		return "", errors.New("cannot close Agent37 environment file")
	}
	return key, readErr
}

func parseCredential(r io.Reader) (string, error) {
	scanner := bufio.NewScanner(r)
	var key string
	for scanner.Scan() {
		parts := literal.FindStringSubmatch(strings.TrimSpace(scanner.Text()))
		if parts == nil {
			continue
		}
		v := cmp.Or(parts[1], parts[2], parts[3])
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, "$`\\\"' \t\r\n") {
			return "", errors.New("expected a literal Agent37 credential")
		}
		if key != "" && key != v {
			return "", errors.New("conflicting Agent37 credentials in environment file")
		}
		key = v
	}
	if scanner.Err() != nil {
		return "", errors.New("cannot read Agent37 environment file")
	}
	return key, nil
}
