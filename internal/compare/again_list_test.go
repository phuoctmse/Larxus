package compare

import (
	"archive/tar"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type listingDocker struct {
	portsDocker

	mutex     sync.Mutex
	listed    map[string]time.Time
	portsRead map[string]time.Time
}

func (f *listingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "archive":
		f.note(f.listed, id)

		header := &tar.Header{Name: "value", Typeflag: tar.TypeReg}
		if id == newAgain {
			header.Size = 10
		}

		if err := tar.NewWriter(res).WriteHeader(header); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}

		return
	case "top":
		fmt.Fprint(res, `{"Processes":[["1","1002"]]}`)

		return
	case "start":
		if start, isReader := strings.CutSuffix(id, readerSuffix); isReader {
			f.note(f.portsRead, start)
		}
	default:
	}

	f.portsDocker.ServeHTTP(res, req)
}

func (f *listingDocker) note(times map[string]time.Time, id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if _, known := times[id]; !known {
		times[id] = time.Now()
	}
}

func TestOtherStartsListButDoNotCount(t *testing.T) {
	docker := &listingDocker{listed: map[string]time.Time{}, portsRead: map[string]time.Time{}}
	docker.open = map[string][]string{
		"old": {"53/udp 1161/udp"}, oldAgain: {"53/udp"}, "new": {"53/udp 2222/udp"}, newAgain: {"53/udp"},
	}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute}

	report, err := Run(t.Context(), client, options, t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	if waited := docker.portsRead[oldAgain].Sub(docker.listed[oldAgain]); waited < pauseAfterListing {
		t.Errorf("the ports of the other start were read %s after its list, want %s", waited, pauseAfterListing)
	}

	if _, listed := docker.listed[newAgain]; !listed {
		t.Error("the files of the other start of the new image were not listed")
	}

	for _, check := range report.Checks {
		if strings.Contains(check.Detail, "kept changing") {
			t.Errorf("the list of another start counts: %+v", check)
		}
	}
}
