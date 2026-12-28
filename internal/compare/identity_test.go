package compare

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

func reply(res http.ResponseWriter, body any) {
	if err := json.NewEncoder(res).Encode(body); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

type movingTags struct {
	next     http.Handler
	version  func(http.ResponseWriter)
	mutex    sync.Mutex
	lookedUp map[string]int
	ran      map[string]int
}

func newMovingTags(next http.Handler, version func(http.ResponseWriter)) *movingTags {
	return &movingTags{next: next, version: version, lookedUp: map[string]int{}, ran: map[string]int{}}
}

func (f *movingTags) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	name, isImage := strings.CutPrefix(path.Dir(req.URL.Path), "/v1.47/images/")

	switch {
	case isImage:
		f.lookUp(res, name)
	case path.Base(req.URL.Path) == "version":
		f.version(res)
	case strings.HasSuffix(req.URL.Path, "/containers/create"):
		f.create(res, req)
	default:
		f.next.ServeHTTP(res, req)
	}
}

func (f *movingTags) lookUp(res http.ResponseWriter, name string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.lookedUp[name]++

	reply(res, engine.Image{
		ID:          fmt.Sprintf("sha256:%s%d", name, f.lookedUp[name]),
		RepoDigests: []string{"registry/" + name + "@sha256:abc"}, Architecture: "amd64",
	})
}

func (f *movingTags) create(res http.ResponseWriter, req *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	var body creation
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(res, err.Error(), http.StatusBadRequest)

		return
	}

	f.ran[body.Image]++

	_, id, _ := strings.Cut(strings.TrimPrefix(req.URL.Query().Get("name"), "larxus-"), "-")
	reply(res, engine.Container{ID: id})
}

func runOnce(t *testing.T, options Options) Report {
	t.Helper()

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options.Old, options.New, options.Timeout = "old", "new", time.Minute

	report, err := Run(t.Context(), client, options, t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	return report
}

func saying(text string) func(http.ResponseWriter) {
	return func(res http.ResponseWriter) {
		fmt.Fprint(res, text)
	}
}

func TestReportsWhatRan(t *testing.T) {
	docker := newMovingTags(&dyingDocker{created: map[string]int{}}, saying(`{"Version":"29.9.3"}`))
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	larxus := Build{Version: "v1.2.3", Commit: "0123456"}
	report := runOnce(t, Options{Larxus: larxus, Volumes: []string{"/data"}})

	if report.Old != "old" || report.New != "new" {
		t.Errorf("names = %q and %q, want them as they were typed", report.Old, report.New)
	}

	if want := (Image{ID: "sha256:old1", Digest: "registry/old@sha256:abc"}); report.OldImage != want {
		t.Errorf("old image = %+v, want %+v", report.OldImage, want)
	}

	if want := (Image{ID: "sha256:new1", Digest: "registry/new@sha256:abc"}); report.NewImage != want {
		t.Errorf("new image = %+v, want %+v", report.NewImage, want)
	}

	if report.Larxus != larxus || report.DockerVersion != "29.9.3" {
		t.Errorf("larxus = %+v, Docker = %q", report.Larxus, report.DockerVersion)
	}

	if want := map[string]int{"sha256:old1": 3, "sha256:new1": 4}; !maps.Equal(docker.ran, want) {
		t.Errorf("containers were made from %v, want %v", docker.ran, want)
	}
}

func TestStartAgainUsesTheSameImage(t *testing.T) {
	ports := &portsDocker{open: map[string][]string{"old": {"53/udp"}, oldAgain: {"53/udp"}, "new": {""}}}
	docker := newMovingTags(ports, saying("{}"))
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	runOnce(t, Options{})

	if want := map[string]int{"sha256:old1": 4, "sha256:new1": 2}; !maps.Equal(docker.ran, want) {
		t.Errorf("containers were made from %v, want %v", docker.ran, want)
	}
}

func TestExtraRunUsesTheSameImage(t *testing.T) {
	mortal := newMortalDocker(map[string]time.Duration{"new-1": time.Millisecond})
	docker := newMovingTags(mortal, saying("{}"))
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	runOnce(t, Options{})

	if want := map[string]int{"sha256:old1": 3, "sha256:new1": 1}; !maps.Equal(docker.ran, want) {
		t.Errorf("containers were made from %v, want %v", docker.ran, want)
	}

	if _, ran := mortal.started["old-longer"]; !ran {
		t.Error("the old image did not run once more, so this proves nothing")
	}
}

func TestUnknownDockerVersion(t *testing.T) {
	docker := newMovingTags(&dyingDocker{}, nil)
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	refuse := func(res http.ResponseWriter) { http.Error(res, "no", http.StatusForbidden) }

	for name, version := range map[string]func(http.ResponseWriter){
		"refused": refuse, "empty": saying(""), "without a version": saying("{}"), "not JSON": saying("29"),
	} {
		docker.version = version

		if report := runOnce(t, Options{}); report.DockerVersion != "" {
			t.Errorf("%s: Docker = %q, want nothing", name, report.DockerVersion)
		}
	}
}

func TestMasksWhatRan(t *testing.T) {
	t.Setenv("DOCKER_HOST", serveAsDocker(t, newMovingTags(&dyingDocker{}, saying(`{"Version":"29.9.3"}`))))

	report := runOnce(t, Options{
		Env:    []string{"A_TOKEN=registry", "B_TOKEN=v1.2.3", "C_TOKEN=0123456", "D_TOKEN=29.9.3", "E_TOKEN=new1"},
		Larxus: Build{Version: "v1.2.3", Commit: "0123456"},
	})

	want := Report{
		Larxus: Build{Version: masked, Commit: masked}, DockerVersion: masked,
		OldImage: Image{ID: "sha256:old1", Digest: masked + "/old@sha256:abc"},
		NewImage: Image{ID: "sha256:" + masked, Digest: masked + "/new@sha256:abc"},
	}

	if report.Larxus != want.Larxus || report.DockerVersion != want.DockerVersion ||
		report.OldImage != want.OldImage || report.NewImage != want.NewImage {
		t.Errorf("got %+v, want %+v", report, want)
	}
}
