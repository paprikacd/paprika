package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/insights/ascode"
)

// synthRunner runs a TypeScript source under Node and writes its documents as JSON. See synth_runner.mjs.
//
//go:embed synth_runner.mjs
var synthRunner []byte

const (
	// synthMinNodeMajor and synthMinNodeMinor are the oldest Node that runs TypeScript without a flag.
	synthMinNodeMajor = 22
	synthMinNodeMinor = 18
	// synthTimeLimit bounds one run of a source. A test replaces synthTimeout.
	synthTimeLimit = 30 * time.Second
	// synthNodeEnv names the Node binary to use, ahead of the one on PATH.
	synthNodeEnv = "PAPRIKA_NODE"
	// synthVersionTimeout bounds the one call that reads a Node binary's version.
	synthVersionTimeout = 10 * time.Second
	// synthPackageName is the package a TypeScript source imports its builders from.
	synthPackageName = "@paprika/insights"
	// synthPackageEnv names the directory holding the package, when the flag is not given.
	synthPackageEnv = "PAPRIKA_INSIGHTS_PACKAGE"
)

// synthTimeout is the time a source may take. It is a variable so a test can shorten it.
var synthTimeout = synthTimeLimit

// synthStderr receives the standard output and standard error of a source. It is a variable so a test can read it.
var synthStderr io.Writer = os.Stderr

// runSynth implements `paprika-insights synth`. It runs one TypeScript source, checks each document it
// exports as convert does, and writes the documents in the form asked for. Exit codes are as convert's:
// findings exit 1, and a usage, Node or source error exits 2.
func runSynth(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("synth", flag.ContinueOnError)
	flags.SetOutput(stderr)
	to := flags.String("to", "json", "output form: json, yaml, typescript or terraform")
	out := flags.String("out", "", "write the output to this file instead of standard output")
	pkg := flags.String("package", os.Getenv(synthPackageEnv), "directory holding the "+synthPackageName+" package, for a checkout that has not installed it")
	paths, err := parseFlagsAnywhere(flags, args)
	if err != nil {
		return exitUsage
	}
	errOut := &lineWriter{w: stderr}
	if len(paths) != 1 {
		errOut.linef("usage: paprika-insights synth [--to json|yaml|typescript|terraform] [--out FILE] [--package DIR] FILE.ts")
		return exitUsage
	}
	target, err := ascode.ParseFormat(*to)
	if err != nil {
		errOut.linef("paprika-insights synth: --to: %v", err)
		return exitUsage
	}
	path := paths[0]
	set, err := synthesise(context.Background(), path, *pkg)
	if err != nil {
		errOut.linef("paprika-insights synth: %v", err)
		return exitUsage
	}
	if len(set.Dashboards)+len(set.SavedQueries) == 0 {
		errOut.linef("paprika-insights synth: no dashboards or saved queries in %s", path)
		return exitUsage
	}
	if checkSetFindings(set, errOut) > 0 {
		return exitFindings
	}
	if errOut.err != nil {
		return exitUsage
	}
	return emitConvert(set, target, convertDestination{input: path, out: *out}, stdout, errOut)
}

// synthesise runs one TypeScript source with Node and reads the documents it exports. A non-empty pkg names
// the directory holding @paprika/insights; without it the package is found as an installed copy is. The
// source's standard output and standard error go to synthStderr. A source that does not finish within
// synthTimeout is stopped.
func synthesise(ctx context.Context, path, pkg string) (ascode.Set, error) {
	source, err := filepath.Abs(path)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("%s: %w", path, err)
	}
	if _, err = os.Stat(source); err != nil {
		return ascode.Set{}, fmt.Errorf("read %s: %w", path, err)
	}
	entry := ""
	if pkg != "" {
		if entry, err = synthPackageEntry(pkg); err != nil {
			return ascode.Set{}, err
		}
	}
	node, err := synthNode(ctx)
	if err != nil {
		return ascode.Set{}, err
	}
	dir, err := os.MkdirTemp("", "paprika-synth-")
	if err != nil {
		return ascode.Set{}, fmt.Errorf("synth: %w", err)
	}
	defer removeSynthDir(dir)
	runner := filepath.Join(dir, "synth_runner.mjs")
	if err = os.WriteFile(runner, synthRunner, 0o600); err != nil {
		return ascode.Set{}, fmt.Errorf("synth: %w", err)
	}
	result := filepath.Join(dir, "result.json")
	if err = runSynthNode(ctx, node, runner, source, result, entry); err != nil {
		return ascode.Set{}, err
	}
	return readSynthResult(source, result)
}

// synthPackageEntry finds the entry file of @paprika/insights in dir, a checkout's sdk/typescript for
// example. It refuses a directory that does not hold that package, and names the path it was given.
func synthPackageEntry(dir string) (string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("--package %s: %w", dir, err)
	}
	notPackage := fmt.Errorf("--package %s is not a directory holding %s", dir, synthPackageName)
	if info, statErr := os.Stat(root); statErr != nil || !info.IsDir() { //nolint:gosec // The operator names the package directory.
		return "", notPackage
	}
	manifest, err := readSynthManifest(root)
	if err != nil {
		return "", fmt.Errorf("--package %s holds no readable package.json: %w", dir, err)
	}
	if manifest.Name != synthPackageName {
		return "", notPackage
	}
	entry := manifestEntry(manifest)
	file := filepath.Join(root, entry)
	if info, statErr := os.Stat(file); statErr != nil || info.IsDir() { //nolint:gosec // The file is inside the package the operator named.
		return "", fmt.Errorf("--package %s: the package names no entry file %s", dir, entry)
	}
	return file, nil
}

// synthManifest is the part of a package.json that names the package and its entry file.
type synthManifest struct {
	Name    string          `json:"name"`
	Main    string          `json:"main"`
	Exports json.RawMessage `json:"exports"`
}

// readSynthManifest reads the package.json in dir.
func readSynthManifest(dir string) (synthManifest, error) {
	var manifest synthManifest
	data, err := os.ReadFile(filepath.Join(dir, "package.json")) //nolint:gosec // The operator names the package directory.
	if err != nil {
		return manifest, fmt.Errorf("read: %w", err)
	}
	if err = json.Unmarshal(data, &manifest); err != nil {
		return manifest, fmt.Errorf("parse: %w", err)
	}
	return manifest, nil
}

// manifestEntry is the file the package's "." export names: a string exports field, else the "." key of an
// exports map, else main, else index.js.
func manifestEntry(manifest synthManifest) string {
	var single string
	var conditional map[string]string
	switch {
	case json.Unmarshal(manifest.Exports, &single) == nil && single != "":
		return single
	case json.Unmarshal(manifest.Exports, &conditional) == nil && conditional["."] != "":
		return conditional["."]
	case manifest.Main != "":
		return manifest.Main
	}
	return "index.js"
}

// removeSynthDir deletes the run's scratch directory, and reports a failure without stopping the command.
func removeSynthDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		slog.Warn("remove synth scratch directory", "error", err)
	}
}

// runSynthNode starts the runner on the source. Its result is written to the result path. A non-empty entry
// is the package's entry file, which the runner resolves the package name to.
func runSynthNode(ctx context.Context, node, runner, source, result, entry string) error {
	ctx, cancel := context.WithTimeout(ctx, synthTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, runner, source, result, entry) //nolint:gosec // The operator names the source; node is the operator's own binary.
	cmd.Stdout = synthStderr
	cmd.Stderr = synthStderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s: the source did not finish in %s", source, synthTimeout)
	}
	if err != nil {
		return fmt.Errorf("%s: node stopped before it wrote a result: %w", source, err)
	}
	return nil
}

// synthResult is what the runner writes: the documents, or the reason there are none.
type synthResult struct {
	Items []json.RawMessage `json:"items"`
	Error string            `json:"error"`
	Kind  string            `json:"kind"`
	At    string            `json:"at"`
}

// readSynthResult reads the runner's result and turns it into one source for ascode.ParseSource.
func readSynthResult(source, result string) (ascode.Set, error) {
	data, err := os.ReadFile(result) //nolint:gosec // The file is the one this process created for the run.
	if err != nil {
		return ascode.Set{}, fmt.Errorf("%s: the source wrote no result: %w", source, err)
	}
	var decoded synthResult
	if err = json.Unmarshal(data, &decoded); err != nil {
		return ascode.Set{}, fmt.Errorf("%s: the result is not JSON: %w", source, err)
	}
	if decoded.Error != "" {
		return ascode.Set{}, synthFailure(source, decoded)
	}
	combined, err := combineSynthItems(decoded.Items)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("%s: %w", source, err)
	}
	set, err := ascode.ParseSource(source, combined, ascode.FormatJSON)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("%s: %w", source, err)
	}
	return set, nil
}

// synthFailure names what the runner reported. A throw carries the source's own stack line.
func synthFailure(source string, decoded synthResult) error {
	if decoded.Kind == "throw" {
		if decoded.At != "" {
			return fmt.Errorf("%s: the source threw: %s; at %s", source, decoded.Error, decoded.At)
		}
		return fmt.Errorf("%s: the source threw: %s", source, decoded.Error)
	}
	return fmt.Errorf("%s: %s", source, decoded.Error)
}

// combineSynthItems makes one source from the exported documents. One dashboard, or one bundle, is passed
// as it is; several are a list. A saved query is not a list element that ParseSource recognises, so when
// any saved query is present the documents go into a bundle envelope instead.
func combineSynthItems(items []json.RawMessage) (json.RawMessage, error) {
	if len(items) == 0 {
		return nil, errors.New("the source exported no documents")
	}
	kinds := make([]synthKind, len(items))
	hasQuery := false
	for i, item := range items {
		kinds[i] = synthKindOf(item)
		hasQuery = hasQuery || kinds[i] == synthSavedQuery
	}
	if hasQuery {
		return synthEnvelope(items, kinds)
	}
	if len(items) == 1 {
		return items[0], nil
	}
	return joinJSONList(items), nil
}

// synthKind is what a synthesised document is: a dashboard, a saved query or a bundle.
type synthKind int

const (
	synthDashboard synthKind = iota
	synthSavedQuery
	synthBundle
)

// synthKindOf tells the kinds apart as ParseSource does: a bundle by its kind, a dashboard by widgets or rows, and
// anything else is a saved query.
func synthKindOf(item json.RawMessage) synthKind {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(item, &fields); err != nil {
		return synthSavedQuery
	}
	var kind string
	if json.Unmarshal(fields["kind"], &kind) == nil && kind == "PaprikaDashboardLibrary" {
		return synthBundle
	}
	if _, widgets := fields["widgets"]; widgets {
		return synthDashboard
	}
	if _, rows := fields["rows"]; rows {
		return synthDashboard
	}
	return synthSavedQuery
}

// synthEnvelope writes the documents as one bundle, splitting a bundle's own dashboards and saved queries into it.
func synthEnvelope(items []json.RawMessage, kinds []synthKind) (json.RawMessage, error) {
	var dashboards, queries []json.RawMessage
	for i, item := range items {
		switch kinds[i] {
		case synthDashboard:
			dashboards = append(dashboards, item)
		case synthSavedQuery:
			queries = append(queries, item)
		case synthBundle:
			var bundle struct {
				Dashboards   []json.RawMessage `json:"dashboards"`
				SavedQueries []json.RawMessage `json:"savedQueries"`
			}
			if err := json.Unmarshal(item, &bundle); err != nil {
				return nil, fmt.Errorf("bundle: %w", err)
			}
			dashboards = append(dashboards, bundle.Dashboards...)
			queries = append(queries, bundle.SavedQueries...)
		}
	}
	envelope := struct {
		Kind          string            `json:"kind"`
		SchemaVersion int               `json:"schemaVersion"`
		Dashboards    []json.RawMessage `json:"dashboards"`
		SavedQueries  []json.RawMessage `json:"savedQueries"`
	}{Kind: "PaprikaDashboardLibrary", SchemaVersion: 1, Dashboards: nonNilRaw(dashboards), SavedQueries: nonNilRaw(queries)}
	out, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	return out, nil
}

// nonNilRaw keeps an empty list an empty JSON array rather than null.
func nonNilRaw(items []json.RawMessage) []json.RawMessage {
	if items == nil {
		return []json.RawMessage{}
	}
	return items
}

// joinJSONList writes the items as one JSON array, in order.
func joinJSONList(items []json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(item)
	}
	buf.WriteByte(']')
	return buf.Bytes()
}

// synthNode finds the Node binary: PAPRIKA_NODE when set, else node on PATH. It refuses one older than 22.18.
func synthNode(ctx context.Context) (string, error) {
	if name := os.Getenv(synthNodeEnv); name != "" {
		return checkSynthNode(ctx, name)
	}
	path, err := exec.LookPath("node")
	if err != nil {
		return "", fmt.Errorf("synth needs node %d.%d or later on PATH; install it or set %s", synthMinNodeMajor, synthMinNodeMinor, synthNodeEnv)
	}
	return checkSynthNode(ctx, path)
}

// checkSynthNode reports the path when its version is at least 22.18.
func checkSynthNode(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, synthVersionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output() //nolint:gosec // The operator names the Node binary through PAPRIKA_NODE or PATH.
	if err != nil {
		return "", fmt.Errorf("read the version of %s: %w", path, err)
	}
	version := strings.TrimSpace(string(out))
	major, minor, ok := parseNodeVersion(version)
	if !ok {
		return "", fmt.Errorf("read the version of %s: %q is not a Node version", path, version)
	}
	if major < synthMinNodeMajor || (major == synthMinNodeMajor && minor < synthMinNodeMinor) {
		return "", fmt.Errorf("node %s at %s is too old for synth: it needs %d.%d or later", version, path, synthMinNodeMajor, synthMinNodeMinor)
	}
	return path, nil
}

// parseNodeVersion reads "v22.18.0" into its major and minor numbers.
func parseNodeVersion(version string) (major, minor int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}
