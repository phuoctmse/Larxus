package engine

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	imageID       = "sha256:1111"
	otherManifest = "sha256:2222"
)

func pulledFrom(repositories ...string) *Identity {
	identity := &Identity{}
	for _, repository := range repositories {
		identity.Pull = append(identity.Pull, PullIdentity{repository})
	}

	return identity
}

func TestRepoDigest(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		ref      string
		digests  []string
		identity *Identity
		want     string
	}{
		{"built, nothing listed", "app:1", nil, nil, ""},
		{"built, only the ID repeated", "app:1", []string{"app@" + imageID}, &Identity{}, ""},
		{"origin not told, only the ID repeated", "app:1", []string{"app@" + imageID}, nil, ""},
		{"manifest of its own", "app:1", []string{"app@" + otherManifest}, nil, "app@" + otherManifest},
		{
			"pulled from Docker Hub", "redis:8",
			[]string{"redis@" + imageID},
			pulledFrom("docker.io/library/redis"), "redis@" + imageID,
		},
		{
			"pulled from another registry", "localhost:5000/team/app",
			[]string{"localhost:5000/team/app@" + imageID},
			pulledFrom("localhost:5000/team/app"),
			"localhost:5000/team/app@" + imageID,
		},
		{
			"tagged again after the pull", "mine:1",
			[]string{"mine@" + imageID, "valkey/valkey@" + imageID},
			pulledFrom("docker.io/valkey/valkey"),
			"valkey/valkey@" + imageID,
		},
		{
			"in two repositories, by tag", "localhost:5000/app:1",
			[]string{"app@" + otherManifest, "localhost:5000/app@" + otherManifest},
			nil,
			"localhost:5000/app@" + otherManifest,
		},
		{
			"in two repositories, by digest and full name", "docker.io/library/app:1@" + otherManifest,
			[]string{"localhost:5000/app@" + otherManifest, "app@" + otherManifest},
			nil,
			"app@" + otherManifest,
		},
		{
			"in two repositories, by ID", imageID,
			[]string{"one@" + otherManifest, "two@" + otherManifest},
			nil, "one@" + otherManifest,
		},
	} {
		image := Image{ID: imageID, RepoDigests: test.digests, Identity: test.identity}
		if got := image.RepoDigest(test.ref); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

type answeringDocker struct {
	status int
	body   string
}

func (f answeringDocker) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: f.status, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestVersion(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name   string
		docker answeringDocker
		want   string
		fails  bool
	}{
		{"told", answeringDocker{http.StatusOK, `{"Version":"29.9.3"}`}, "29.9.3", false},
		{"refused", answeringDocker{http.StatusForbidden, "no"}, "", true},
	} {
		got, err := (&Client{http: &http.Client{Transport: test.docker}}).Version(t.Context())
		if got != test.want || (err != nil) != test.fails {
			t.Errorf("%s: got %q, %v", test.name, got, err)
		}
	}
}
