package packaging

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/python"
)

// Fetcher downloads one dependency into dest and returns the absolute paths
// of the files it wrote. The zero value uses pip and mvn, which honor
// PIP_INDEX_URL, pip's configuration, and Maven settings.xml, so a private
// index such as Artifactory or Nexus is used when the developer already
// points those tools at it.
type Fetcher struct {
	PyPI  func(ctx context.Context, requirement, repo, dest string) ([]string, error)
	Maven func(ctx context.Context, coordinates, repo string, exclusions []string, dest string) ([]string, error)
}

func (f Fetcher) pypi(ctx context.Context, requirement, repo, dest string) ([]string, error) {
	if f.PyPI != nil {
		return f.PyPI(ctx, requirement, repo, dest)
	}
	return downloadPyPI(ctx, requirement, repo, dest)
}

func (f Fetcher) maven(ctx context.Context, coordinates, repo string, exclusions []string, dest string) ([]string, error) {
	if f.Maven != nil {
		return f.Maven(ctx, coordinates, repo, exclusions, dest)
	}
	return downloadMaven(ctx, coordinates, repo, exclusions, dest)
}

func downloadPyPI(ctx context.Context, requirement, repo, dest string) ([]string, error) {
	exe := python.GetExecutable()
	if _, err := exec.LookPath(exe); err != nil {
		return nil, fmt.Errorf("cannot download %q: %s is not on PATH", requirement, exe)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	before, err := dirSet(dest)
	if err != nil {
		return nil, err
	}
	args := []string{"-m", "pip", "download", "--disable-pip-version-check", "--no-cache-dir", "--dest", dest}
	if repo != "" {
		// A repo on the library is that library's index, not an extra one.
		args = append(args, "--index-url", repo)
	}
	args = append(args, requirement)
	cmd := exec.CommandContext(ctx, exe, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("pip download %q: %w\n%s", requirement, err, out)
	}
	created, err := newFiles(dest, before)
	if err != nil {
		return nil, err
	}
	if len(created) == 0 {
		return nil, fmt.Errorf("pip download %q produced no files", requirement)
	}
	return created, nil
}

func downloadMaven(ctx context.Context, coordinates, repo string, exclusions []string, dest string) ([]string, error) {
	if _, err := exec.LookPath("mvn"); err != nil {
		return nil, fmt.Errorf("cannot download Maven artifact %q: mvn is not on PATH", coordinates)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "dab-maven-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	pom, err := mavenPOM(coordinates, repo, exclusions)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(pom), 0o644); err != nil {
		return nil, err
	}

	before, err := dirSet(dest)
	if err != nil {
		return nil, err
	}
	// settings.xml mirrors (Artifactory, Nexus) apply because the POM does not
	// pin Maven Central when the library names no repository.
	cmd := exec.CommandContext(ctx, "mvn",
		"-f", filepath.Join(dir, "pom.xml"),
		"-q",
		"dependency:copy-dependencies",
		"-DoutputDirectory="+dest,
		"-DincludeScope=runtime",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("mvn dependency:copy-dependencies %q: %w\n%s", coordinates, err, out)
	}
	created, err := newFiles(dest, before)
	if err != nil {
		return nil, err
	}
	var jars []string
	for _, path := range created {
		if strings.EqualFold(filepath.Ext(path), ".jar") {
			jars = append(jars, path)
		}
	}
	if len(jars) == 0 {
		return nil, fmt.Errorf("mvn dependency:copy-dependencies %q produced no jars", coordinates)
	}
	return jars, nil
}

func mavenPOM(coordinates, repo string, exclusions []string) (string, error) {
	group, artifact, packaging, classifier, version, err := parseMavenCoordinates(coordinates)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<project xmlns="http://maven.apache.org/POM/4.0.0">` + "\n")
	b.WriteString("  <modelVersion>4.0.0</modelVersion>\n")
	b.WriteString("  <groupId>dabs.package</groupId>\n")
	b.WriteString("  <artifactId>vendor</artifactId>\n")
	b.WriteString("  <version>1</version>\n")
	if repo != "" {
		b.WriteString("  <repositories>\n")
		b.WriteString("    <repository>\n")
		b.WriteString("      <id>package</id>\n")
		b.WriteString("      <url>" + xmlEscape(repo) + "</url>\n")
		b.WriteString("    </repository>\n")
		b.WriteString("  </repositories>\n")
	}
	b.WriteString("  <dependencies>\n")
	b.WriteString("    <dependency>\n")
	b.WriteString("      <groupId>" + xmlEscape(group) + "</groupId>\n")
	b.WriteString("      <artifactId>" + xmlEscape(artifact) + "</artifactId>\n")
	b.WriteString("      <version>" + xmlEscape(version) + "</version>\n")
	if packaging != "" && packaging != "jar" {
		b.WriteString("      <type>" + xmlEscape(packaging) + "</type>\n")
	}
	if classifier != "" {
		b.WriteString("      <classifier>" + xmlEscape(classifier) + "</classifier>\n")
	}
	if len(exclusions) > 0 {
		b.WriteString("      <exclusions>\n")
		for _, exclusion := range exclusions {
			g, a, err := parseMavenExclusion(exclusion)
			if err != nil {
				return "", fmt.Errorf("maven coordinates %q: %w", coordinates, err)
			}
			b.WriteString("        <exclusion>\n")
			b.WriteString("          <groupId>" + xmlEscape(g) + "</groupId>\n")
			b.WriteString("          <artifactId>" + xmlEscape(a) + "</artifactId>\n")
			b.WriteString("        </exclusion>\n")
		}
		b.WriteString("      </exclusions>\n")
	}
	b.WriteString("    </dependency>\n")
	b.WriteString("  </dependencies>\n")
	b.WriteString("</project>\n")
	return b.String(), nil
}

// parseMavenCoordinates accepts the Gradle-style forms the Jobs API documents:
// group:artifact:version, group:artifact:packaging:version, and
// group:artifact:packaging:classifier:version.
func parseMavenCoordinates(s string) (group, artifact, packaging, classifier, version string, err error) {
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 3:
		group, artifact, version = parts[0], parts[1], parts[2]
		packaging = "jar"
	case 4:
		group, artifact, packaging, version = parts[0], parts[1], parts[2], parts[3]
	case 5:
		group, artifact, packaging, classifier, version = parts[0], parts[1], parts[2], parts[3], parts[4]
	default:
		return "", "", "", "", "", fmt.Errorf("maven coordinates %q must be group:artifact:version", s)
	}
	if group == "" || artifact == "" || version == "" {
		return "", "", "", "", "", fmt.Errorf("maven coordinates %q must be group:artifact:version", s)
	}
	return group, artifact, packaging, classifier, version, nil
}

func parseMavenExclusion(s string) (string, string, error) {
	group, artifact, ok := strings.Cut(s, ":")
	if !ok || group == "" || artifact == "" || strings.Contains(artifact, ":") {
		return "", "", fmt.Errorf("exclusion %q must be group:artifact", s)
	}
	return group, artifact, nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

func dirSet(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names[entry.Name()] = true
		}
	}
	return names, nil
}

func newFiles(dir string, before map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var created []string
	for _, entry := range entries {
		if entry.IsDir() || before[entry.Name()] {
			continue
		}
		created = append(created, filepath.Join(dir, entry.Name()))
	}
	slices.Sort(created)
	return created, nil
}
