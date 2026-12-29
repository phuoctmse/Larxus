package compare

import (
	"archive/tar"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type mortalDocker struct {
	others      dyingDocker
	mutex       sync.Mutex
	lives       map[string]time.Duration
	brokenLists map[string]int
	started     map[string]time.Time
	firstAsked  map[string]time.Duration
}

func (f *mortalDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	id := path.Base(path.Dir(req.URL.Path))
	life, mortal := f.lives[id]
	age := time.Since(f.started[id])

	switch call := path.Base(req.URL.Path); {
	case call == "start":
		f.started[id] = time.Now()
	case call == "json" && mortal:
		fmt.Fprintf(res, `{"State":{"Running":%t,"ExitCode":1,"StartedAt":%q,"FinishedAt":%q}}`, age < life,
			f.started[id].Format(time.RFC3339Nano), f.started[id].Add(life).Format(time.RFC3339Nano))
	case (call == "exec" || call == "top") && mortal && age >= life:
		http.Error(res, `{"message":"container `+id+` is not running"}`, http.StatusConflict)
	case call == "archive" && f.brokenLists[id] > 0:
		f.brokenLists[id]--

		if err := tar.NewWriter(res).WriteHeader(&tar.Header{Name: "value", Size: 10}); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}
	default:
		if _, asked := f.firstAsked[id]; call == "exec" && !asked {
			f.firstAsked[id] = age
		}

		f.others.ServeHTTP(res, req)
	}
}

func (f *mortalDocker) isDead(id string) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	life, mortal := f.lives[id]

	return mortal && time.Since(f.started[id]) >= life
}

func (f *mortalDocker) die(id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.lives[id] = time.Since(f.started[id])
}

func newMortalDocker(lives map[string]time.Duration) *mortalDocker {
	return &mortalDocker{
		others: dyingDocker{created: map[string]int{}}, lives: lives, brokenLists: map[string]int{},
		started: map[string]time.Time{}, firstAsked: map[string]time.Duration{},
	}
}

func runOldAndNew(t *testing.T) (Report, error) {
	t.Helper()

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return Run(t.Context(), client, Options{
		Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute,
		Write: []string{"put"}, Read: []string{"get"},
	}, t.Logf)
}

func TestExitOfBothBlamesNoNewImage(t *testing.T) {
	docker := newMortalDocker(map[string]time.Duration{"new-1": time.Second, "old-3": time.Second})
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runOldAndNew(t)
	if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), "exited with code 1") {
		t.Errorf("err = %v, want a baseline error with the exit code\n%+v", err, report.Checks)
	}
}

func TestExitOfBothBeforeReady(t *testing.T) {
	docker := newMortalDocker(map[string]time.Duration{"new-1": time.Millisecond, "old-2": time.Millisecond})
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	report, err := Run(t.Context(), client, Options{Old: "old", New: "new", Timeout: time.Minute}, t.Logf)
	if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), "exited with code 1") {
		t.Errorf("err = %v, want a baseline error with the exit code\n%+v", err, report.Checks)
	}

	if runs := docker.others.created["old"]; runs != 2 {
		t.Errorf("the old image ran %d times, want one more than usual", runs)
	}
}

func TestExitOfTheNewImageOnly(t *testing.T) {
	docker := newMortalDocker(map[string]time.Duration{"new-1": time.Second})
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runOldAndNew(t)
	if err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report.Checks, checkStart, judgeCase{
		name: "the old image lasts", want: Break, detail: "became ready, then exited with code 1",
	})

	if runs := docker.others.created["old"]; runs != 3 {
		t.Errorf("the old image ran %d times, want one more than usual", runs)
	}
}

func TestBothWaitBeforeCommands(t *testing.T) {
	docker := newMortalDocker(nil)
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	if _, err := runOldAndNew(t); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"old-1", "new-1"} {
		if docker.firstAsked[id] < pauseAfterListing {
			t.Errorf("%s got a command after %s, want at least %s", id, docker.firstAsked[id], pauseAfterListing)
		}
	}

	if runs := docker.others.created["old"]; runs != 2 {
		t.Errorf("the old image ran %d times, want 2", runs)
	}
}

func TestBrokenListOfOldImage(t *testing.T) {
	docker := newMortalDocker(nil)
	docker.brokenLists["old-1"] = listingAttempts
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runOldAndNew(t)
	if err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report.Checks, checkOldData, judgeCase{
		name: "the old list breaks off", want: OK, detail: "reads data written by the old one",
	})
}

func TestExtraRunSeesALateExit(t *testing.T) {
	t.Setenv("DOCKER_HOST", exitCase{dies: "old-1", during: "get", lateLooks: 1}.serve(t, processGone))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client, options: Options{Read: []string{"get"}, Timeout: time.Minute}}

	failure, err := run.runFor(t.Context(), subject{image: "old", id: "old"}, 0, 0)
	if want := "became ready, then " + exitedAsked; err != nil || failure != want {
		t.Errorf("failure = %q, %v, want %q", failure, err, want)
	}
}

func TestExtraRunGetsTheHostname(t *testing.T) {
	fake := &creationRecorder{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, fake))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client, options: Options{Hostname: "db1", Timeout: time.Minute}}

	failure, err := run.runFor(t.Context(), subject{image: "old", id: "old"}, 0, 0)
	if err != nil || failure != "" || len(fake.created) != 1 || fake.created[0].Hostname != "db1" {
		t.Errorf("created %+v, failure = %q, %v, want one container with the host name", fake.created, failure, err)
	}
}
