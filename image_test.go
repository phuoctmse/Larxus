package main

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

func readText(t *testing.T, name string) string {
	t.Helper()

	text, err := fs.ReadFile(os.DirFS("."), name)
	if err != nil {
		t.Fatal(err)
	}

	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

func TestImageIsBuiltLikeTheReleaseBinaries(t *testing.T) {
	t.Parallel()

	dockerfile, release := readText(t, "Dockerfile"), readText(t, ".goreleaser.yaml")

	for _, shared := range []string{"CGO_ENABLED=0", "-trimpath", "-s -w -X main.version="} {
		if !strings.Contains(release, shared) || !strings.Contains(dockerfile, shared) {
			t.Errorf("%q is not in both .goreleaser.yaml and the Dockerfile", shared)
		}
	}

	toolchain := regexp.MustCompile(`(?m)^toolchain go(\S+)$`).FindStringSubmatch(readText(t, "go.mod"))
	if toolchain == nil {
		t.Fatal("go.mod names no toolchain")
	}

	builder := regexp.MustCompile(`(?m)^FROM \S+ golang:` + regexp.QuoteMeta(toolchain[1]) + `@sha256:[0-9a-f]{64} `)
	if !builder.MatchString(dockerfile) {
		t.Errorf("the Dockerfile does not build with golang:%s pinned by digest, as go.mod asks", toolchain[1])
	}

	stages := strings.Split(dockerfile, "\nFROM ")
	if last := stages[len(stages)-1]; !strings.HasPrefix(last, "scratch\n") {
		t.Error("the last stage of the Dockerfile is not FROM scratch")
	}
}

func TestOnlyTheImageJobMayWritePackages(t *testing.T) {
	t.Parallel()

	release := readText(t, ".github/workflows/release.yml")
	_, image, found := strings.Cut(release, "\n  image:\n")

	if next := regexp.MustCompile(`(?m)^  \S`).FindStringIndex(image); next != nil {
		image = image[:next[0]]
	}

	if !found || !strings.Contains(image, "packages: write") || strings.Count(release, "packages:") != 1 {
		t.Fatal(`release.yml needs an image job, and only it may write packages`)
	}

	if strings.Contains(release, "write-all") {
		t.Error("no job may have write-all, which writes packages too")
	}

	if !strings.Contains(image, "needs: release\n") {
		t.Error("the image must be published only after the release")
	}

	if strings.Contains(image, ":latest") {
		t.Error("the image gets no latest tag")
	}
}

func TestReleaseRefusesPlusTag(t *testing.T) {
	t.Parallel()

	release := readText(t, ".github/workflows/release.yml")
	_, first, _ := strings.Cut(release, "\n  on-master:\n")
	first, _, _ = strings.Cut(first, "\n  test:\n")

	refusal := regexp.MustCompile(`if \[\[ "\$GITHUB_REF_NAME" == \*\+\* \]\]; then\n(?: +echo .*\n)* +exit 1\n +fi\n`)
	if !refusal.MatchString(first + "\n") {
		t.Error(`on-master must refuse a tag with "+", which Docker refuses`)
	}
}
