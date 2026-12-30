package compare

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	lastWords   = "wrong volume"
	exitedAsked = "exited with code 3; last log lines:\n" + lastWords
	processGone = "exec failed: namespace path: lstat /proc/4242/ns/ipc: no such file or directory"
	notFound    = "unable to start container process: exec: executable file not found in $PATH"
)

type leavingDocker struct {
	dyingDocker

	during    string
	answer    string
	exitCode  int
	lateLooks int
	leaving   bool
}

func (f *leavingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "exec":
		var command creation

		err := json.NewDecoder(req.Body).Decode(&command)
		if err == nil {
			err = json.NewEncoder(res).Encode(engine.Container{ID: id + "." + command.Cmd[0]})
		}

		if err != nil {
			http.Error(res, err.Error(), http.StatusBadRequest)
		}

		return
	case "start":
		if id == f.dies+"."+f.during {
			f.leave()

			if f.exitCode != 0 {
				return
			}

			http.Error(res, `{"message":"`+f.answer+`"}`, http.StatusBadRequest)

			return
		}
	case "json":
		if id == f.dies+"."+f.during && f.exitCode != 0 {
			fmt.Fprintf(res, `{"ExitCode":%d}`, f.exitCode)

			return
		}

		if id == f.dies {
			f.look()
		}
	case "top":
		fmt.Fprint(res, `{"Processes":[["1","0"]]}`)

		return
	case "logs":
		header := binary.BigEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(lastWords)))
		fmt.Fprintf(res, "%s%s", header, lastWords)

		return
	default:
	}

	f.dyingDocker.ServeHTTP(res, req)
}

func (f *leavingDocker) leave() {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.leaving = true
}

func (f *leavingDocker) look() {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	switch {
	case !f.leaving:
	case f.lateLooks > 0:
		f.lateLooks--
	default:
		f.dead = true
	}
}

type exitCase struct {
	dies, during, check, detail string
	lateLooks, exitCode         int
}

func (test exitCase) String() string {
	return fmt.Sprintf("%s exits during %s, %d late looks", test.dies, test.during, test.lateLooks)
}

func alsoSeenLate(cases []exitCase) []exitCase {
	late := slices.Clone(cases)
	for i := range late {
		late[i].lateLooks = 1
	}

	return append(cases, late...)
}

func (test exitCase) serve(t *testing.T, answer string) string {
	t.Helper()

	docker := &leavingDocker{during: test.during, answer: answer, exitCode: test.exitCode, lateLooks: test.lateLooks}
	docker.dies, docker.created = test.dies, map[string]int{}

	return serveAsDocker(t, docker)
}

func startRun(t *testing.T, all *sync.WaitGroup, check func(report Report, err error)) {
	t.Helper()

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	all.Go(func() {
		check(Run(t.Context(), client, Options{
			Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute,
			Ready: []string{"ping"}, Write: []string{"set"}, Read: []string{"get"}, Health: []string{"check"},
		}, t.Logf))
	})
}

func TestNewImageExitsWhileAsked(t *testing.T) {
	const (
		onOwnData = "after recreating the container, the new image "
		onOldData = "on data written by the old image, the new image "
		wasReady  = "became ready, then "
	)

	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range alsoSeenLate([]exitCase{
		{dies: "new-1", during: "ping", check: checkStart, detail: "the new image " + exitedAsked},
		{dies: "new-1", during: "set", check: checkStart, detail: "the new image " + wasReady + exitedAsked},
		{dies: "new-1", during: "get", check: checkStart, detail: "the new image " + wasReady + exitedAsked},
		{dies: "new-1", during: "check", check: checkStart, detail: "the new image " + wasReady + exitedAsked},
		{dies: "new-2", during: "ping", check: checkRecreate, detail: onOwnData + exitedAsked},
		{dies: "new-2", during: "get", check: checkRecreate, detail: onOwnData + wasReady + exitedAsked},
		{dies: "new-3", during: "ping", check: checkOldData, detail: onOldData + exitedAsked},
		{dies: "new-3", during: "get", check: checkOldData, detail: onOldData + wasReady + exitedAsked},
	}) {
		t.Setenv("DOCKER_HOST", test.serve(t, processGone))
		startRun(t, &all, func(report Report, err error) {
			if err != nil {
				t.Errorf("%s: %v", test, err)

				return
			}

			expectCheck(t, report.Checks, test.check, judgeCase{name: test.String(), want: Break, detail: test.detail})
		})
	}
}

func TestOldImageExitsWhileAsked(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range alsoSeenLate([]exitCase{
		{dies: "old-1", during: "ping"},
		{dies: "old-1", during: "set"},
		{dies: "old-1", during: "get"},
		{dies: "old-1", during: "check"},
	}) {
		t.Setenv("DOCKER_HOST", test.serve(t, processGone))
		startRun(t, &all, func(_ Report, err error) {
			if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), exitedAsked) {
				t.Errorf("%s: err = %v, want a baseline error with the log", test, err)
			}
		})
	}
}

func TestMissingReadyCommandThenExit(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range alsoSeenLate([]exitCase{
		{dies: "old-1", during: "ping"},
		{dies: "new-1", during: "ping"},
	}) {
		t.Setenv("DOCKER_HOST", test.serve(t, notFound))
		startRun(t, &all, func(report Report, err error) {
			if _, ok := errors.AsType[*BaselineError](err); ok || err == nil ||
				!strings.Contains(err.Error(), "the -ready command is not in ") {
				t.Errorf("%s: err = %v in %+v, want a missing command", test, err, report.Checks)
			}
		})
	}
}

func TestMissingCommandIsNotAwaited(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, during := range []string{"set", "get", "check"} {
		test := exitCase{dies: "new-1", during: during, lateLooks: 1}

		t.Setenv("DOCKER_HOST", test.serve(t, notFound))
		startRun(t, &all, func(report Report, err error) {
			if err != nil {
				t.Errorf("%s: %v", test, err)

				return
			}

			expectCheck(t, report.Checks, checkStart, judgeCase{name: test.String(), want: OK, detail: "both start"})
		})
	}
}
