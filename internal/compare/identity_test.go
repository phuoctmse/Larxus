package compare

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

func reply(res http.ResponseWriter, body any) {
	if err := json.NewEncoder(res).Encode(body); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

type movingTags struct {
	dyingDocker

	version  func(http.ResponseWriter)
	lookedUp map[string]int
	ran      map[string]int
}

func newMovingTags(version func(http.ResponseWriter)) *movingTags {
	docker := &movingTags{version: version, lookedUp: map[string]int{}, ran: map[string]int{}}
	docker.created = map[string]int{}

	return docker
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
		f.dyingDocker.ServeHTTP(res, req)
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

	reply(res, engine.Container{ID: req.URL.Query().Get("name")})
}

func runOnce(t *testing.T, options Options) Report {
	t.Helper()

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options.Old, options.New = "old", "new"
	options.Volumes, options.Timeout = []string{"/data"}, time.Minute

	report, err := Run(t.Context(), client, options, t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	return report
}

func answer(text string) func(http.ResponseWriter) {
	return func(res http.ResponseWriter) {
		fmt.Fprint(res, text)
	}
}

func TestReportsWhatRan(t *testing.T) {
	docker := newMovingTags(answer(`{"Version":"29.9.3"}`))
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	momus := Build{Version: "v1.2.3", Commit: "0123456"}
	report := runOnce(t, Options{Momus: momus})

	if report.Old != "old" || report.New != "new" {
		t.Errorf("names = %q and %q, want them as they were typed", report.Old, report.New)
	}

	if want := (Image{ID: "sha256:old1", Digest: "registry/old@sha256:abc"}); report.OldImage != want {
		t.Errorf("old image = %+v, want %+v", report.OldImage, want)
	}

	if want := (Image{ID: "sha256:new1", Digest: "registry/new@sha256:abc"}); report.NewImage != want {
		t.Errorf("new image = %+v, want %+v", report.NewImage, want)
	}

	if report.Momus != momus || report.DockerVersion != "29.9.3" {
		t.Errorf("momus = %+v, Docker = %q", report.Momus, report.DockerVersion)
	}

	if want := map[string]int{"sha256:old1": 3, "sha256:new1": 4}; !maps.Equal(docker.ran, want) {
		t.Errorf("containers were made from %v, want %v", docker.ran, want)
	}
}

func TestUnknownDockerVersion(t *testing.T) {
	docker := newMovingTags(nil)
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	refuse := func(res http.ResponseWriter) { http.Error(res, "no", http.StatusForbidden) }

	for name, version := range map[string]func(http.ResponseWriter){
		"refused": refuse, "empty": answer(""), "without a version": answer("{}"), "not JSON": answer("29"),
	} {
		docker.version = version

		if report := runOnce(t, Options{}); report.DockerVersion != "" {
			t.Errorf("%s: Docker = %q, want nothing", name, report.DockerVersion)
		}
	}
}

func TestMasksWhatRan(t *testing.T) {
	t.Setenv("DOCKER_HOST", serveAsDocker(t, newMovingTags(answer(`{"Version":"29.9.3"}`))))

	report := runOnce(t, Options{
		Env:   []string{"A_TOKEN=registry", "B_TOKEN=v1.2.3", "C_TOKEN=0123456", "D_TOKEN=29.9.3", "E_TOKEN=new1"},
		Momus: Build{Version: "v1.2.3", Commit: "0123456"},
	})

	want := Report{
		Momus: Build{Version: masked, Commit: masked}, DockerVersion: masked,
		OldImage: Image{ID: "sha256:old1", Digest: masked + "/old@sha256:abc"},
		NewImage: Image{ID: "sha256:" + masked, Digest: masked + "/new@sha256:abc"},
	}

	if report.Momus != want.Momus || report.DockerVersion != want.DockerVersion ||
		report.OldImage != want.OldImage || report.NewImage != want.NewImage {
		t.Errorf("got %+v, want %+v", report, want)
	}
}
