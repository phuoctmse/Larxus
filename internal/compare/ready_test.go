package compare

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

type overwritingDocker struct {
	others   dyingDocker
	mutex    sync.Mutex
	listedAt time.Time
	modified time.Time
}

func (f *overwritingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	switch path.Base(req.URL.Path) {
	case "archive":
		if f.listedAt.IsZero() {
			f.listedAt, f.modified = time.Now(), time.Unix(readyAt, 0)
		}

		header := &tar.Header{Name: "value", Typeflag: tar.TypeReg, Uid: 1002, Mode: 0o644, ModTime: f.modified}
		if err := tar.NewWriter(res).WriteHeader(header); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}
	case "exec":
		f.modified = time.Unix(readyAt, 0).Add(time.Since(f.listedAt).Truncate(time.Second))
		f.others.ServeHTTP(res, req)
	case "top":
		fmt.Fprint(res, `{"Processes":[["1","1002"]]}`)
	default:
		f.others.ServeHTTP(res, req)
	}
}

func TestFindsAnOverwriteOfEqualSizeRightAfterReady(t *testing.T) {
	docker := &overwritingDocker{others: dyingDocker{created: map[string]int{}}}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	facts := Facts{Volumes: map[string]Tally{}}
	run := &runner{docker: client, logf: t.Logf, options: Options{
		Volumes: []string{"/data"}, Write: []string{"put"}, Timeout: time.Minute,
	}}

	if err = run.runFromEmpty(t.Context(), "new", subject{side: newSide, image: "new"}, &facts); err != nil {
		t.Fatal(err)
	}

	got := unwritable(facts, map[string]engine.File{"/data/value": fileOf(1001, 0o644, 1)})
	if want := []string{"/data/value (uid 1001, mode 0644)"}; !slices.Equal(got, want) {
		t.Errorf("places = %q, want %q; at ready %v, at the end %v", got, want, facts.FilesAtReady, facts.Files)
	}
}

func TestInterruptedWhileWaitingAfterTheList(t *testing.T) {
	docker := &busyDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second/2)
	defer cancel()

	run := &runner{docker: client, options: Options{Volumes: []string{"/data"}}}

	err = run.listFilesAtReady(ctx, "id", &Facts{})
	if !errors.Is(err, context.DeadlineExceeded) || docker.listed != 1 {
		t.Errorf("listed %d times, err = %v, want the interruption after one list", docker.listed, err)
	}
}
