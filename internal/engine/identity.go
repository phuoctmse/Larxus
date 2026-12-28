package engine

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

type PullIdentity struct {
	Repository string `json:"Repository"`
}

type Identity struct {
	Pull []PullIdentity `json:"Pull"`
}

func (i Image) RepoDigest(ref string) string {
	wanted, first := repository(ref), ""

	for _, digest := range i.RepoDigests {
		name, hash, _ := strings.Cut(digest, "@")

		switch {
		case hash == i.ID && !i.pulledFrom(name):
		case name == wanted:
			return digest
		case first == "":
			first = digest
		default:
		}
	}

	return first
}

func (i Image) pulledFrom(name string) bool {
	return i.Identity != nil && slices.ContainsFunc(i.Identity.Pull, func(pull PullIdentity) bool {
		return shortName(pull.Repository) == name
	})
}

func repository(ref string) string {
	name, _, _ := strings.Cut(ref, "@")
	if colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") {
		name = name[:colon]
	}

	return shortName(name)
}

func shortName(repository string) string {
	name, onDockerHub := strings.CutPrefix(repository, "docker.io/")
	if onDockerHub {
		name = strings.TrimPrefix(name, "library/")
	}

	return name
}

type serverVersion struct {
	Version string `json:"Version"`
}

func (c *Client) Version(ctx context.Context) (string, error) {
	var server serverVersion

	err := c.call(ctx, http.MethodGet, "/version", nil, nil, &server)

	return server.Version, err
}
