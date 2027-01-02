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
	patience                map[string]time.Duration
	lateLooks               int
	diesAtPause             string

	mutex            sync.Mutex
	paused           map[string]bool
	pausedAt         map[string]time.Time
	stoodStill       map[string]time.Duration
	pauses           map[string]int
	listedPaused     map[string]bool
	askedWhilePaused []string
}

func newPausingDocker(lives map[string]time.Duration) *pausingDocker {
	return &pausingDocker{
		others: newMortalDocker(lives), paused: map[string]bool{}, pauses: map[string]int{},
		listedPaused: map[string]bool{}, pausedAt: map[string]time.Time{}, stoodStill: map[string]time.Duration{},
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
		if f.isPaused(id) || f.seemsPaused(id) {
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

	if id == f.diesAtPause {
		f.others.die(id)
		http.Error(res, `{"message":"container `+id+` is not running"}`, http.StatusConflict)

		return
	}

	f.paused[id], f.pausedAt[id] = true, time.Now()
	f.pauses[id]++

	res.WriteHeader(http.StatusNoContent)
}

func (f *pausingDocker) unpause(res http.ResponseWriter, id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if f.others.isDead(id) {
		f.paused[id] = false
	}

	if f.unpauseFail || !f.paused[id] {
		http.Error(res, `{"message":"cannot unpause this container"}`, http.StatusInternalServerError)

		return
	}

	f.paused[id], f.stoodStill[id] = false, time.Since(f.pausedAt[id])
	if patience, limited := f.patience[id]; limited && f.stoodStill[id] > patience {
		f.others.die(id)
	}

	res.WriteHeader(http.StatusNoContent)
}

func (f *pausingDocker) isPaused(id string) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	return f.paused[id] && !f.others.isDead(id)
}

func (f *pausingDocker) seemsPaused(id string) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if f.lateLooks == 0 || !f.others.isDead(id) {
		return false
	}

	f.lateLooks--

	return true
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

func TestStuckPauseStopsTheRun(t *testing.T) {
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

func TestExitOverThePause(t *testing.T) {
	const (
		listing  = 1500 * time.Millisecond
		patience = time.Second
		reason   = "became ready, was paused by larxus for 2s, then exited with code 1"
	)

	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range []struct {
		name     string
		patience map[string]time.Duration
		blamed   bool
	}{
		{"both", map[string]time.Duration{"new-1": patience, "old-3": patience}, false},
		{"only new", map[string]time.Duration{"new-1": patience}, true},
	} {
		docker := newPausingDocker(map[string]time.Duration{})
		docker.listingTakes, docker.patience = map[string]time.Duration{"new-1": listing}, test.patience

		t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))
		startRun(t, &all, func(report Report, err error) {
			if still := docker.stoodStill["old-3"]; still < listing || still > 2*listing {
				t.Errorf("%s: the old image stood still for %s, want about %s", test.name, still, listing)
			}

			if test.blamed && err == nil {
				expectCheck(t, report.Checks, checkStart, judgeCase{name: test.name, want: Break, detail: reason})

				return
			}

			_, baseline := errors.AsType[*BaselineError](err)
			if test.blamed || !baseline || !strings.Contains(err.Error(), reason) {
				t.Errorf("%s: err = %v, checks %+v", test.name, err, report.Checks)
			}
		})
	}
}

func TestExitBeforePause(t *testing.T) {
	docker := newPausingDocker(map[string]time.Duration{})
	docker.listingTakes = map[string]time.Duration{"new-1": 100 * time.Millisecond}
	docker.patience = map[string]time.Duration{"new-1": time.Millisecond}
	docker.diesAtPause = "old-3"
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runPausing(t, docker, t.Logf)

	_, baseline := errors.AsType[*BaselineError](err)
	if !baseline || !strings.Contains(err.Error(), "became ready, then exited with code 1") {
		t.Errorf("err = %v, want a baseline error with the exit code\n%+v", err, report.Checks)
	}
}

func TestExitDuringThePause(t *testing.T) {
	const (
		life    = time.Second
		listing = 2 * time.Second
	)

	docker := newPausingDocker(map[string]time.Duration{"new-1": life})
	docker.listingTakes, docker.lateLooks = map[string]time.Duration{"new-1": listing}, 2
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	report, err := runPausing(t, docker, t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report.Checks, checkStart, judgeCase{
		name: "exit in the pause", want: Break, detail: "became ready, then exited with code 1",
	})

	if still := docker.stoodStill["old-3"]; docker.pauses["old-3"] != 1 || still >= life {
		t.Errorf("the old image was paused %d times, for %s, want once and less than %s",
			docker.pauses["old-3"], still, life)
	}
}

func TestFrozenOnlyWhenPaused(t *testing.T) {
	docker := newPausingDocker(nil)
	docker.pauseFails = true
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client, logf: t.Logf, options: Options{Volumes: []string{"/data"}, Timeout: time.Minute}}

	var facts Facts
	if err = run.listFilesAtReady(t.Context(), "new-1", &facts); err != nil || facts.Frozen != 0 {
		t.Errorf("frozen for %s, %v, want no pause", facts.Frozen, err)
	}

	failure, err := run.runFor(t.Context(), subject{image: "old", id: "old"}, 0, time.Second)
	if err == nil || failure != "" || !strings.Contains(err.Error(), "cannot pause") {
		t.Errorf("failure = %q, %v, want the error of Docker", failure, err)
	}
}

func TestExtraRunNeedsAsLongAPause(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	for _, test := range []struct {
		name      string
		oldFrozen time.Duration
		started   bool
	}{
		{"shorter", 0, false},
		{"as long", 300 * time.Millisecond, true},
	} {
		docker := newPausingDocker(map[string]time.Duration{})
		docker.patience = map[string]time.Duration{"old-1": 100 * time.Millisecond}
		t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

		client, err := engine.New(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		run := &runner{docker: client, logf: t.Logf, options: Options{Timeout: time.Minute}}
		seen := observations{
			oldImage: Facts{Started: true, Lived: time.Minute, Frozen: test.oldFrozen},
			newImage: Facts{Lived: time.Second, Frozen: 300 * time.Millisecond},
		}

		err = run.outlast(t.Context(), subject{image: "old", id: "old"}, &seen)
		if err != nil || seen.oldImage.Started != test.started {
			t.Errorf("%s: started = %t, %v, want %t", test.name, seen.oldImage.Started, err, test.started)
		}
	}
}
