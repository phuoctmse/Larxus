package compare

import (
	"context"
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

type pausingDocker struct {
	others                  *mortalDocker
	pauseFails, unpauseFail bool
	listingTakes            map[string]time.Duration
	interrupts              bool
	interrupt               context.CancelFunc

	mutex            sync.Mutex
	paused           map[string]bool
	pauses           map[string]int
	listedPaused     map[string]bool
	askedWhilePaused []string
}

func newPausingDocker(lives map[string]time.Duration) *pausingDocker {
	return &pausingDocker{
		others: newMortalDocker(lives), paused: map[string]bool{}, pauses: map[string]int{},
		listedPaused: map[string]bool{},
	}
}

func (f *pausingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "pause":
		f.pause(res, id)

		return
	case "unpause":
		f.unpause(res, id)

		return
	case "json":
		if f.isPaused(id) {
			reply(res, engine.Container{ID: id, State: engine.ContainerState{Running: true, Paused: true}})

			return
		}
	case "exec", "top", "stop":
		if f.isPaused(id) {
			f.mutex.Lock()
			f.askedWhilePaused = append(f.askedWhilePaused, path.Base(req.URL.Path)+" "+id)
			f.mutex.Unlock()
		}
	case "archive":
		f.list(id)
	default:
	}

	f.others.ServeHTTP(res, req)
}

func (f *pausingDocker) pause(res http.ResponseWriter, id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if f.pauseFails {
		http.Error(res, `{"message":"cannot pause this container"}`, http.StatusInternalServerError)

		return
	}

	f.paused[id] = true
	f.pauses[id]++

	res.WriteHeader(http.StatusNoContent)
}

func (f *pausingDocker) unpause(res http.ResponseWriter, id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if f.unpauseFail || !f.paused[id] {
		http.Error(res, `{"message":"cannot unpause this container"}`, http.StatusInternalServerError)

		return
	}

	f.paused[id] = false

	res.WriteHeader(http.StatusNoContent)
}

func (f *pausingDocker) isPaused(id string) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	return f.paused[id]
}

func (f *pausingDocker) list(id string) {
	if f.isPaused(id) {
		f.mutex.Lock()
		f.listedPaused[id] = true
		f.mutex.Unlock()

		time.Sleep(f.listingTakes[id])

		if f.interrupts {
			f.interrupt()
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func (f *pausingDocker) stillPaused() []string {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	var ids []string

	for id, paused := range f.paused {
		if paused {
			ids = append(ids, id)
		}
	}

	return ids
}

func runPausing(t *testing.T, docker *pausingDocker, logf func(string, ...any)) (Report, error) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	docker.interrupt = cancel

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options := Options{
		Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute,
		Write: []string{"put"}, Read: []string{"get"},
	}

	return Run(ctx, client, options, logf)
}

func TestFilesAreListedWhilePaused(t *testing.T) {
	docker := newPausingDocker(nil)
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	if _, err := runPausing(t, docker, t.Logf); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"old-1", "new-1"} {
		if !docker.listedPaused[id] || docker.pauses[id] != 1 {
			t.Errorf("%s: listed while paused %t, paused %d times", id, docker.listedPaused[id], docker.pauses[id])
		}
	}

	if left := docker.stillPaused(); len(left) > 0 || len(docker.askedWhilePaused) > 0 {
		t.Errorf("still paused %q, asked while paused %q", left, docker.askedWhilePaused)
	}
}

func TestListsWhileRunningWhenPauseFails(t *testing.T) {
	docker := newPausingDocker(nil)
	docker.pauseFails = true

	var (
		mutex sync.Mutex
		said  int
	)

	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runPausing(t, docker, func(_ string, args ...any) {
		mutex.Lock()
		defer mutex.Unlock()

		if strings.Contains(fmt.Sprint(args...), "could not pause") {
			said++
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report.Checks, checkStart, judgeCase{name: "no pause", want: OK, detail: "both start"})

	if said != 2 {
		t.Errorf("said %d times that it could not pause, want 2", said)
	}
}

func TestAContainerThatStaysPausedStopsTheRun(t *testing.T) {
	docker := newPausingDocker(nil)
	docker.unpauseFail = true
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	_, err := runPausing(t, docker, t.Logf)
	if err == nil || !strings.Contains(err.Error(), "could not unpause") {
		t.Errorf("err = %v, want one about the pause", err)
	}
}

func TestInterruptedListingUnpauses(t *testing.T) {
	docker := newPausingDocker(nil)
	docker.interrupts = true
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	_, err := runPausing(t, docker, t.Logf)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the interruption", err)
	}

	if left := docker.stillPaused(); len(left) > 0 || len(docker.pauses) == 0 {
		t.Errorf("paused %v, still paused %q", docker.pauses, left)
	}
}

func TestTimePausedIsNotTimeLived(t *testing.T) {
	docker := newPausingDocker(map[string]time.Duration{"new-1": time.Millisecond})
	docker.listingTakes = map[string]time.Duration{"old-1": 1500 * time.Millisecond}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	if _, err := runPausing(t, docker, t.Logf); err != nil {
		t.Log(err)
	}

	if runs := docker.others.others.created["old"]; runs != 3 {
		t.Errorf("the old image ran %d times, want one more than usual", runs)
	}
}
