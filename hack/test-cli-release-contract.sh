#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

cat >"$tmp_dir/release_contract.go" <<'EOF'
package main

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type config struct {
	Version int `yaml:"version"`
	Dist string `yaml:"dist"`
	Before struct { Hooks []string `yaml:"hooks"` } `yaml:"before"`
	Builds []build `yaml:"builds"`
	Archives []archive `yaml:"archives"`
	Dockers []docker `yaml:"dockers"`
	Changelog struct {
		Use     string `yaml:"use"`
		Filters struct {
			Include []string `yaml:"include"`
			Exclude []string `yaml:"exclude"`
		} `yaml:"filters"`
		Groups []struct {
			Title  string `yaml:"title"`
			Regexp string `yaml:"regexp"`
			Order  int    `yaml:"order"`
		} `yaml:"groups"`
	} `yaml:"changelog"`
	Release struct {
		Draft            bool `yaml:"draft"`
		UseExistingDraft bool `yaml:"use_existing_draft"`
		Header           string `yaml:"header"`
	} `yaml:"release"`
}

type build struct {
	ID string `yaml:"id"`
	Main string `yaml:"main"`
	Binary string `yaml:"binary"`
	Goos []string `yaml:"goos"`
	Goarch []string `yaml:"goarch"`
	Flags []string `yaml:"flags"`
	Ldflags []string `yaml:"ldflags"`
}

type archive struct {
	IDs []string `yaml:"ids"`
	Formats []string `yaml:"formats"`
	NameTemplate string `yaml:"name_template"`
	Files []string `yaml:"files"`
}

type docker struct {
	IDs []string `yaml:"ids"`
	Goos string `yaml:"goos"`
	Goarch string `yaml:"goarch"`
	Dockerfile string `yaml:"dockerfile"`
	ImageTemplates []string `yaml:"image_templates"`
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "release contract: "+format+"\n", args...)
	os.Exit(1)
}

func findBuild(builds []build, id string) build {
	for _, candidate := range builds {
		if candidate.ID == id { return candidate }
	}
	fail("missing build %q", id)
	return build{}
}

func main() {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil { fail("read config: %v", err) }
	var cfg config
	if err := yaml.Unmarshal(raw, &cfg); err != nil { fail("parse config: %v", err) }

	if cfg.Version != 2 { fail("version = %d, want 2", cfg.Version) }
	if cfg.Dist != ".goreleaser-dist" { fail("dist = %q, want .goreleaser-dist", cfg.Dist) }
	if len(cfg.Before.Hooks) != 0 { fail("before hooks write outside the isolated release dist: %v", cfg.Before.Hooks) }
	for _, hook := range cfg.Before.Hooks {
		if strings.Contains(hook, "go mod tidy") { fail("before hook mutates go.mod: %q", hook) }
	}

	if len(cfg.Builds) != 3 { fail("builds count = %d, want cli, server, and insights", len(cfg.Builds)) }
	cli := findBuild(cfg.Builds, "cli")
	if cli.Main != "./cmd/paprika" || cli.Binary != "paprika" {
		fail("cli build main/binary = %q/%q", cli.Main, cli.Binary)
	}
	if !reflect.DeepEqual(cli.Goos, []string{"darwin", "linux"}) {
		fail("cli goos = %v, want [darwin linux]", cli.Goos)
	}
	if !reflect.DeepEqual(cli.Goarch, []string{"amd64", "arm64"}) {
		fail("cli goarch = %v, want [amd64 arm64]", cli.Goarch)
	}
	for _, target := range []string{"internal/version.Version", "internal/version.Commit", "internal/version.Date"} {
		found := false
		for _, flag := range cli.Ldflags { found = found || strings.Contains(flag, "-X github.com/benebsworth/paprika/"+target+"=") }
		if !found { fail("cli ldflags missing %s", target) }
	}

	server := findBuild(cfg.Builds, "server")
	if server.Main != "./cmd" || server.Binary != "paprika-server" {
		fail("server build main/binary = %q/%q", server.Main, server.Binary)
	}
	for _, target := range []string{"internal/version.Version", "internal/version.Commit", "internal/version.Date"} {
		found := false
		for _, flag := range server.Ldflags { found = found || strings.Contains(flag, "-X github.com/benebsworth/paprika/"+target+"=") }
		if !found { fail("server ldflags missing %s — release images must stamp the version package", target) }
	}
	if !reflect.DeepEqual(server.Goos, []string{"linux"}) || !reflect.DeepEqual(server.Goarch, []string{"amd64"}) {
		fail("server targets = %v/%v, want linux/amd64", server.Goos, server.Goarch)
	}
	hasReleaseUI := false
	for _, flag := range server.Flags {
		if flag == "-tags=release_ui" {
			hasReleaseUI = true
			break
		}
	}
	if !hasReleaseUI {
		fail("server flags = %v, must include -tags=release_ui so release images always embed freshly built UI assets", server.Flags)
	}

	insights := findBuild(cfg.Builds, "insights")
	if insights.Main != "./cmd/paprika-insights" || insights.Binary != "paprika-insights" {
		fail("insights build main/binary = %q/%q", insights.Main, insights.Binary)
	}
	if !reflect.DeepEqual(insights.Goos, []string{"linux"}) || !reflect.DeepEqual(insights.Goarch, []string{"amd64"}) {
		fail("insights targets = %v/%v, want linux/amd64", insights.Goos, insights.Goarch)
	}

	if len(cfg.Archives) != 1 { fail("archives count = %d, want 1", len(cfg.Archives)) }
	a := cfg.Archives[0]
	if !reflect.DeepEqual(a.IDs, []string{"cli"}) { fail("archive ids = %v, want [cli]", a.IDs) }
	if !reflect.DeepEqual(a.Formats, []string{"tar.gz"}) { fail("archive formats = %v, want [tar.gz]", a.Formats) }
	if a.NameTemplate != "paprika_{{ .Version }}_{{ .Os }}_{{ .Arch }}" { fail("unexpected archive name template %q", a.NameTemplate) }
	if !reflect.DeepEqual(a.Files, []string{"none*"}) {
		fail("archive files = %v, want [none*] to disable GoReleaser default README/LICENSE files", a.Files)
	}

	if len(cfg.Dockers) != 1 { fail("dockers count = %d, want 1", len(cfg.Dockers)) }
	d := cfg.Dockers[0]
	if !reflect.DeepEqual(d.IDs, []string{"server", "insights"}) || d.Goos != "linux" || d.Goarch != "amd64" {
		fail("docker artifact selection = ids %v %s/%s, want [server insights] linux/amd64", d.IDs, d.Goos, d.Goarch)
	}
	if d.Dockerfile != "Dockerfile.goreleaser" { fail("dockerfile = %q", d.Dockerfile) }
	if !reflect.DeepEqual(d.ImageTemplates, []string{"ghcr.io/paprikacd/paprika:{{ .Version }}"}) {
		fail("image templates = %v, must contain only the version tag", d.ImageTemplates)
	}
	if !cfg.Release.Draft { fail("release.draft must be true") }
	if !cfg.Release.UseExistingDraft { fail("release.use_existing_draft must be true for safe reruns") }
	if strings.Contains(cfg.Release.Header, "install.yaml") { fail("release header must not link an asset GoReleaser does not upload") }
	if !strings.Contains(cfg.Release.Header, "https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh") { fail("release header must document the canonical CLI installer") }
	if !strings.Contains(cfg.Release.Header, "releases/download/{{ .Tag }}/checksums.txt") { fail("release header must link the canonical checksums asset using .Tag") }
	if !strings.Contains(cfg.Release.Header, "helm install paprika oci://ghcr.io/paprikacd/charts/paprika") { fail("release header must document the canonical OCI Helm install") }
	if !strings.Contains(cfg.Release.Header, "--version {{ .Version }}") { fail("release header must pin the Helm chart version") }
	if strings.Contains(cfg.Release.Header, "helm repo add") { fail("release header must not advertise a classic Helm repository") }
	if strings.Contains(cfg.Release.Header, "{{ .ReleaseNotes }}") { fail("release header must not interpolate {{ .ReleaseNotes }} (GoReleaser appends the changelog automatically, which duplicates it)") }
	if strings.Contains(cfg.Release.Header, "{{ .Changelog }}") { fail("release header must not use the unsupported .Changelog field") }

	// Verify changelog filters/groups accept scoped Conventional Commits (e.g. feat(insights):, fix(security):)
	// and compile as valid Go regular expressions.
	for _, pat := range append(append([]string{}, cfg.Changelog.Filters.Include...), cfg.Changelog.Filters.Exclude...) {
		if _, err := regexp.Compile(pat); err != nil {
			fail("invalid changelog filter regex %q: %v", pat, err)
		}
	}
	for _, sample := range []string{
		"feat(insights): add differential profiling workbench",
		"fix(security): patch module CVE",
		"feat: install Paprika Observe via npx",
	} {
		for _, exc := range cfg.Changelog.Filters.Exclude {
			if regexp.MustCompile(exc).MatchString(sample) {
				fail("changelog exclude %q unexpectedly dropped commit %q", exc, sample)
			}
		}
		if len(cfg.Changelog.Filters.Include) > 0 {
			matched := false
			for _, inc := range cfg.Changelog.Filters.Include {
				if regexp.MustCompile(inc).MatchString(sample) {
					matched = true
					break
				}
			}
			if !matched {
				fail("changelog include filters dropped scoped/unscoped commit %q", sample)
			}
		}
	}
	if len(cfg.Changelog.Groups) == 0 {
		fail("changelog.groups must categorize release commits")
	}
	for _, g := range cfg.Changelog.Groups {
		if g.Regexp != "" {
			if _, err := regexp.Compile(g.Regexp); err != nil {
				fail("invalid changelog group %q regex %q: %v", g.Title, g.Regexp, err)
			}
		}
	}

	dockerfile, err := os.ReadFile("Dockerfile.goreleaser")
	if err != nil { fail("read Dockerfile.goreleaser: %v", err) }
	if !strings.Contains(string(dockerfile), "COPY paprika-server /manager") {
		fail("Dockerfile.goreleaser must copy paprika-server to /manager (the chart's entrypoint path)")
	}
	if !strings.Contains(string(dockerfile), "COPY paprika-insights /insights") {
		fail("Dockerfile.goreleaser must copy paprika-insights to /insights (the chart's Insights deployment path)")
	}
	if !strings.Contains(string(dockerfile), `ENTRYPOINT ["/manager"]`) {
		fail("Dockerfile.goreleaser must set ENTRYPOINT [\"/manager\"] to match the Helm deployments")
	}
	for _, base := range []string{
		"gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab",
	} {
		if !strings.Contains(string(dockerfile), "FROM "+base) { fail("Dockerfile.goreleaser base %q must retain its verified digest", base) }
	}
	// Every component mode runs fully in-process (go-git, Helm SDK, pure-Go S3
	// archive/tar+gzip, embedded static UI) on distroless/static-debian12:nonroot
	// with ca-certificates and UID/GID 65532 built in.
	for _, need := range []string{
		"COPY charts /charts",
		"USER 65532:65532",
	} {
		if !strings.Contains(string(dockerfile), need) { fail("Dockerfile.goreleaser must contain %q", need) }
	}
	if strings.Contains(string(dockerfile), "/usr/local/bin/helm") || strings.Contains(string(dockerfile), "apk add") {
		fail("Dockerfile.goreleaser must remain distroless with no shell, package manager, helm, or git binaries")
	}
}
EOF

go run "$tmp_dir/release_contract.go"

if ! git check-ignore -q .goreleaser-dist/probe; then
	echo "release contract: .goreleaser-dist/ is not ignored" >&2
	exit 1
fi

if ! git check-ignore -q internal/api/uistatic_build/probe; then
	echo "release contract: internal/api/uistatic_build/ is not ignored" >&2
	exit 1
fi

if [[ ! -f dist/install.yaml ]]; then
	echo "release contract: tracked dist/install.yaml is missing" >&2
	exit 1
fi

if git check-ignore --no-index -q dist/install.yaml; then
	echo "release contract: tracked distribution manifests must not be ignored" >&2
	exit 1
fi

if command -v goreleaser >/dev/null 2>&1; then
	goreleaser check
fi

echo "CLI release contract passed"
