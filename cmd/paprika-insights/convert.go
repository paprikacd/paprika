package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/insights/ascode"
)

// runConvert implements `paprika-insights convert`. It reads one source, checks every
// dashboard and saved query as a save does, and writes the source in the other data
// form. Warnings and info go to standard error and do not stop the conversion. An error
// finding writes nothing and returns exitFindings.
func runConvert(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("convert", flag.ContinueOnError)
	flags.SetOutput(stderr)
	to := flags.String("to", "", "output form: yaml, json, typescript or terraform")
	from := flags.String("from", "", "input form: yaml or json; defaults from the file extension, and is required for -")
	out := flags.String("out", "", "write the output to this file instead of standard output")
	paths, err := parseFlagsAnywhere(flags, args)
	if err != nil {
		return exitUsage
	}
	errOut := &lineWriter{w: stderr}
	if len(paths) != 1 {
		errOut.linef("usage: paprika-insights convert --to yaml|json|typescript|terraform [--from yaml|json] [--out FILE] [PATH|-]")
		return exitUsage
	}
	target, err := ascode.ParseFormat(*to)
	if err != nil {
		errOut.linef("paprika-insights convert: --to: %v", err)
		return exitUsage
	}
	path := paths[0]
	set, err := readConvertSource(path, *from, stdin)
	if err != nil {
		errOut.linef("paprika-insights convert: %v", err)
		return exitUsage
	}
	if len(set.Dashboards)+len(set.SavedQueries) == 0 {
		errOut.linef("paprika-insights convert: no dashboards or saved queries in %s", path)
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

// parseFlagsAnywhere parses flags that stand before or after the source path, since
// `convert PATH --out FILE` is how the command is usually typed. The flag package stops at the
// first argument that is not a flag, so parsing resumes after each one.
func parseFlagsAnywhere(flags *flag.FlagSet, args []string) ([]string, error) {
	var paths []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, fmt.Errorf("parse flags: %w", err)
		}
		rest := flags.Args()
		if len(rest) == 0 {
			return paths, nil
		}
		paths = append(paths, rest[0])
		args = rest[1:]
	}
}

// convertDestination is where a convert writes: the path it read from, and --out when given.
type convertDestination struct {
	input string
	out   string
}

// emitConvert writes the converted source to --out, or to standard output.
func emitConvert(set ascode.Set, target ascode.Format, dest convertDestination, stdout io.Writer, errOut *lineWriter) int {
	document, err := convertOutput(set, target)
	if err != nil {
		errOut.linef("paprika-insights convert: %v", err)
		return exitUsage
	}
	if dest.out != "" {
		if err := writeConvertOutput(dest.out, dest.input, document); err != nil {
			errOut.linef("paprika-insights convert: %v", err)
			return exitUsage
		}
		return exitClean
	}
	if _, err := stdout.Write(document); err != nil {
		errOut.linef("paprika-insights convert: write output: %v", err)
		return exitUsage
	}
	return exitClean
}

// readConvertSource reads the one source a convert names, from a file or from standard
// input. The form is --from when given, else the file's extension.
func readConvertSource(path, from string, stdin io.Reader) (ascode.Set, error) {
	if path == "-" {
		if from == "" {
			return ascode.Set{}, errors.New("--from is required when reading standard input")
		}
		format, err := ascode.ParseFormat(from)
		if err != nil {
			return ascode.Set{}, fmt.Errorf("--from: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(stdin, maxLintFileBytes+1))
		if err != nil {
			return ascode.Set{}, fmt.Errorf("read standard input: %w", err)
		}
		if len(data) > maxLintFileBytes {
			return ascode.Set{}, errors.New("standard input exceeds the size limit")
		}
		return parseConvertSource("stdin", data, format)
	}
	format, err := fileFormat(path, from)
	if err != nil {
		return ascode.Set{}, err
	}
	data, err := readBoundedFile(path)
	if err != nil {
		return ascode.Set{}, err
	}
	return parseConvertSource(path, data, format)
}

// parseConvertSource reads a source's bytes, wrapping the reader's error with the origin's name.
func parseConvertSource(origin string, data []byte, format ascode.Format) (ascode.Set, error) {
	set, err := ascode.ParseSource(origin, data, format)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("read %s: %w", origin, err)
	}
	return set, nil
}

// fileFormat is the form a file is read in: --from when given, else its extension.
func fileFormat(path, from string) (ascode.Format, error) {
	if err := ascode.TypeScriptSourceError(path); err != nil {
		return "", fmt.Errorf("input: %w", err)
	}
	if err := ascode.TerraformSourceError(path); err != nil {
		return "", fmt.Errorf("input: %w", err)
	}
	if from != "" {
		format, err := ascode.ParseFormat(from)
		if err != nil {
			return "", fmt.Errorf("--from: %w", err)
		}
		return format, nil
	}
	format, ok := ascode.FormatForPath(path)
	if !ok {
		return "", fmt.Errorf("%s: cannot tell its form from the extension; use --from", path)
	}
	return format, nil
}

// checkSetFindings prints every finding of the set to errOut and returns how many are errors.
func checkSetFindings(set ascode.Set, errOut *lineWriter) int {
	errorCount := 0
	for _, input := range inputsOfSet(set) {
		for _, finding := range inputFindings(input) {
			if finding.GetSeverity() == insightsv1.Severity_SEVERITY_ERROR {
				errorCount++
			}
			errOut.linef("%s", formatLintFinding(input.name, finding))
		}
	}
	return errorCount
}

// convertOutput writes one dashboard alone, and anything else as the bundle envelope.
func convertOutput(set ascode.Set, format ascode.Format) ([]byte, error) {
	document := set.Envelope()
	if len(set.Dashboards) == 1 && len(set.SavedQueries) == 0 {
		document = set.Dashboards[0].Document
	}
	printed, err := ascode.Print(document, format)
	if err != nil {
		return nil, fmt.Errorf("print: %w", err)
	}
	return printed, nil
}

// writeConvertOutput writes the converted document to out, mode 0644. It refuses to
// overwrite the file it read from.
func writeConvertOutput(out, input string, document []byte) error {
	if input != "-" {
		same, err := sameFile(out, input)
		if err != nil {
			return err
		}
		if same {
			return fmt.Errorf("--out %s is the input; choose another file", out)
		}
	}
	if err := os.WriteFile(out, document, 0o644); err != nil { //nolint:gosec // The operator names the output file on the command line.
		return fmt.Errorf("write %s: %w", out, err)
	}
	return nil
}

// sameFile reports whether two paths name the same existing file. A missing out is not the input.
func sameFile(out, input string) (bool, error) {
	outInfo, err := os.Stat(out)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", out, err)
	}
	inputInfo, err := os.Stat(input)
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", input, err)
	}
	return os.SameFile(outInfo, inputInfo), nil
}
