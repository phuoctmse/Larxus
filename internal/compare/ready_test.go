package compare

import (
	"archive/tar"
	"fmt"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

type busyDocker struct {
	broken, listed int
}

func (f *busyDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	if path.Base(req.URL.Path) != "archive" {
		fmt.Fprint(res, `{"State":{"Running":true}}`)

		return
	}

	f.listed++

	header := &tar.Header{Name: "value", Typeflag: tar.TypeReg}
	if f.listed <= f.broken {
		header.Size = 10
	}

	if err := tar.NewWriter(res).WriteHeader(header); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

func TestListFilesThatChangeMeanwhile(t *testing.T) {
	docker := &busyDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		broken, listed, found int
		reason                string
	}{
		{0, 1, 1, ""},
		{listingAttempts - 1, listingAttempts, 1, ""},
		{listingAttempts, listingAttempts, 0, "kept changing"},
	} {
		docker.broken, docker.listed = test.broken, 0

		var facts Facts

		run := &runner{docker: client, options: Options{Volumes: []string{"/data"}}}
		if err = run.listFilesAtReady(t.Context(), "id", &facts); err != nil {
			t.Fatalf("%d broken lists stopped the run: %v", test.broken, err)
		}

		if docker.listed != test.listed || len(facts.FilesAtReady) != test.found ||
			!strings.Contains(facts.FilesError, test.reason) || (test.reason == "") != (facts.FilesError == "") {
			t.Errorf("%d broken: listed %d times, got %v and %q", test.broken, docker.listed,
				facts.FilesAtReady, facts.FilesError)
		}
	}
}
