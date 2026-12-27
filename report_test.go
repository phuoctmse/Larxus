package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/compare"
)

const (
	oldHash  = "aaaaaaaaaaaabbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	newHash  = "ccccccccccccdddddddddddddddddddddddddddddddddddddddddddddddddddd"
	manifest = "eeeeeeeeeeeeffffffffffffffffffffffffffffffffffffffffffffffffffff"
	commit   = "0123456789abcdef0123456789abcdef01234567"
)

func fullReport() compare.Report {
	return compare.Report{
		Old: "app:1", New: "app:2",
		Larxus: compare.Build{Version: "v1.2.3", Commit: commit}, DockerVersion: "29.9.3",
		OldImage: compare.Image{ID: "sha256:" + oldHash, Digest: "team/app@sha256:" + manifest},
		NewImage: compare.Image{ID: "sha256:" + newHash},
		Checks:   []compare.Check{{Name: "start", Status: compare.OK, Detail: "both start"}},
		Seconds:  1.5,
	}
}

func TestTextReport(t *testing.T) {
	t.Parallel()

	const checks = "\n\nok     start           both start\n\n" +
		"No break found in 1 checks. This does not prove the swap is safe. Not checked: 0. (1.5s)\n"

	unknown := fullReport()
	unknown.OldImage.Digest, unknown.DockerVersion, unknown.Larxus.Commit = "", "", ""

	for _, test := range []struct {
		name   string
		report compare.Report
		want   string
	}{
		{
			"everything is known", fullReport(),
			"\napp:1 -> app:2\n" +
				"old: aaaaaaaaaaaa (team/app@sha256:eeeeeeeeeeee...), new: cccccccccccc\n" +
				"larxus v1.2.3 (commit 0123456789ab), Docker 29.9.3" + checks,
		},
		{
			"as little as possible is known", unknown,
			"\napp:1 -> app:2\n" +
				"old: aaaaaaaaaaaa, new: cccccccccccc\n" +
				"larxus v1.2.3 (commit unknown), Docker version unknown" + checks,
		},
	} {
		var stdout bytes.Buffer

		app{stdout: &stdout}.printText(test.report)

		if stdout.String() != test.want {
			t.Errorf("%s:\ngot  %q\nwant %q", test.name, stdout.String(), test.want)
		}
	}
}

func TestJSONReport(t *testing.T) {
	t.Parallel()

	const (
		start = `{
  "old": "app:1",
  "new": "app:2",
  "checks": [
    {
      "name": "start",
      "status": "ok",
      "detail": "both start"
    }
  ],
  "seconds": 1.5,
`
		full = start + `  "larxus": {
    "version": "v1.2.3",
    "commit": "` + commit + `"
  },
  "dockerVersion": "29.9.3",
  "oldImage": {
    "id": "sha256:` + oldHash + `",
    "digest": "team/app@sha256:` + manifest + `"
  },
  "newImage": {
    "id": "sha256:` + newHash + `"
  }
}
`
		little = start + `  "larxus": {
    "version": "v1.2.3"
  },
  "oldImage": {
    "id": "sha256:` + oldHash + `"
  },
  "newImage": {
    "id": "sha256:` + newHash + `"
  }
}
`
	)

	unknown := fullReport()
	unknown.OldImage.Digest, unknown.DockerVersion, unknown.Larxus.Commit = "", "", ""

	for want, report := range map[string]compare.Report{full: fullReport(), little: unknown} {
		var stdout bytes.Buffer

		if err := (app{stdout: &stdout}).printJSON(report); err != nil {
			t.Fatal(err)
		}

		if stdout.String() != want {
			t.Errorf("got  %s\nwant %s", stdout.String(), want)
		}
	}
}

func calmDocker(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	switch path.Base(req.URL.Path) {
	case "changes":
		fmt.Fprint(res, `[]`)
	case "logs":
	default:
		hash := oldHash
		if strings.Contains(req.URL.Path, "app:2") {
			hash = newHash
		}

		fmt.Fprintf(res, `{"Id":"sha256:%s","Version":"29.9.3","State":{"Running":true}}`, hash)
	}
}

func TestRunSaysWhatItUsed(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	config := &http.Server{Handler: http.HandlerFunc(calmDocker), ReadHeaderTimeout: time.Minute}
	server := &httptest.Server{Listener: listener, Config: config}
	server.Start()
	t.Cleanup(server.Close)
	t.Setenv("DOCKER_HOST", "unix://"+socket)

	larxus := larxusBuild()
	if larxus.Version == "" {
		t.Fatal("larxus does not know its version")
	}

	for _, test := range []struct {
		flags []string
		want  []string
	}{
		{nil, []string{
			"old: aaaaaaaaaaaa, new: cccccccccccc\n", "larxus " + larxus.Version + " (commit ", "Docker 29.9.3\n",
		}},
		{[]string{"-json"}, []string{
			oldHash, newHash, `"version": "` + larxus.Version + `"`, `"dockerVersion": "29.9.3"`,
		}},
	} {
		var stdout bytes.Buffer

		args := slices.Concat([]string{"-settle", "0s"}, test.flags, []string{"app:1", "app:2"})
		if code := (app{stdout: &stdout, stderr: t.Output()}).run(t.Context(), args); code != 0 {
			t.Fatalf("exit code %d", code)
		}

		for _, want := range test.want {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("%q does not mention %q", stdout.String(), want)
			}
		}
	}
}
