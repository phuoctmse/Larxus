package compare

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	notReceived = "OCI runtime exec failed: procReady not received"
	setnsFailed = "OCI runtime exec failed: error executing setns process: exit status 1"
	neverSeen   = 1 << 30
)

type failedAnswer struct {
	name, text string
	exitCode   int
}

func failedAnswers() []failedAnswer {
	return []failedAnswer{
		{name: "procReady", text: notReceived},
		{name: "setns", text: setnsFailed},
		{name: "exit code without text", exitCode: 126},
	}
}

func TestNewImageSeenLateAfterAFailure(t *testing.T) {
	const (
		firstRun  = "the new image became ready, then " + exitedAsked
		onOwnData = "after recreating the container, the new image became ready, then " + exitedAsked
		onOldData = "on data written by the old image, the new image became ready, then " + exitedAsked
	)

	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, answer := range failedAnswers() {
		for _, test := range []exitCase{
			{dies: "new-1", during: "set", check: checkStart, detail: firstRun},
			{dies: "new-1", during: "get", check: checkStart, detail: firstRun},
			{dies: "new-1", during: "check", check: checkStart, detail: firstRun},
			{dies: "new-2", during: "set", check: checkRecreate, detail: onOwnData},
			{dies: "new-2", during: "get", check: checkRecreate, detail: onOwnData},
			{dies: "new-3", during: "set", check: checkOldData, detail: onOldData},
			{dies: "new-3", during: "get", check: checkOldData, detail: onOldData},
		} {
			if answer.exitCode != 0 && test.dies == "new-2" && test.during == "set" {
				continue
			}

			test.lateLooks, test.exitCode = 1, answer.exitCode
			name := answer.name + ": " + test.String()

			t.Setenv("DOCKER_HOST", test.serve(t, answer.text))
			startRun(t, &all, func(report Report, err error) {
				if err != nil {
					t.Errorf("%s: %v", name, err)

					return
				}

				expectCheck(t, report.Checks, test.check, judgeCase{name: name, want: Break, detail: test.detail})
			})
		}
	}
}

func TestOldImageSeenLateAfterAFailure(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, answer := range failedAnswers() {
		for _, during := range []string{"set", "get", "check"} {
			test := exitCase{dies: "old-1", during: during, lateLooks: 1, exitCode: answer.exitCode}
			name := answer.name + ": " + test.String()

			t.Setenv("DOCKER_HOST", test.serve(t, answer.text))
			startRun(t, &all, func(_ Report, err error) {
				if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), exitedAsked) {
					t.Errorf("%s: err = %v, want a baseline error with the log", name, err)
				}
			})
		}
	}
}

func TestFailureInARunningContainer(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range []struct{ during, check, detail string }{
		{"set", checkRecreate, "the -write command fails on the new image"},
		{"get", checkRecreate, "the -read command fails on the new image: no output"},
		{"check", checkHealth, "works on the old image, fails on the new one: no output"},
	} {
		running := exitCase{dies: "new-1", during: test.during, lateLooks: neverSeen, exitCode: 1}

		t.Setenv("DOCKER_HOST", running.serve(t, ""))
		startRun(t, &all, func(report Report, err error) {
			if err != nil {
				t.Errorf("%s fails: %v", test.during, err)

				return
			}

			name := test.during + " fails"
			expectCheck(t, report.Checks, checkStart, judgeCase{name: name, want: OK, detail: "both start"})
			expectCheck(t, report.Checks, test.check, judgeCase{name: name, want: Break, detail: test.detail})
		})
	}

	refused := exitCase{dies: "new-1", during: "get", lateLooks: neverSeen}

	t.Setenv("DOCKER_HOST", refused.serve(t, notReceived))
	startRun(t, &all, func(report Report, err error) {
		if err == nil || !strings.Contains(err.Error(), notReceived) {
			t.Errorf("err = %v in %+v, want Docker's own error", err, report.Checks)
		}
	})
}

type lookCounter struct {
	looks     atomic.Int32
	exitsFrom int32
}

func (f *lookCounter) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	if path.Base(req.URL.Path) == "json" {
		running := f.looks.Add(1) != f.exitsFrom
		reply(res, engine.Container{State: engine.ContainerState{Running: running}})
	}
}

func TestNoWaitWithoutASignOfAnExit(t *testing.T) {
	fake := &lookCounter{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, fake))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client}

	for _, test := range []struct {
		name  string
		probe Probe
	}{
		{"not run", Probe{}},
		{"passed", Probe{Ran: true, OK: true}},
		{"executable file not found", Probe{Ran: true, CommandMissing: true, Output: notFound}},
	} {
		fake.looks.Store(0)

		if _, err = run.inspectAfter(t.Context(), "id", nil, test.probe); err != nil {
			t.Fatal(err)
		}

		if looks := fake.looks.Load(); looks != 1 {
			t.Errorf("%s: %d looks, want 1", test.name, looks)
		}
	}
}

func TestWaitsWhenTheCommandItselfSaysNotFound(t *testing.T) {
	fake := &lookCounter{exitsFrom: 2}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, fake))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client}
	said := Probe{Ran: true, Output: notFound}

	container, err := run.inspectAfter(t.Context(), "id", nil, said)
	if err != nil || container.State.Running || fake.looks.Load() != 2 {
		t.Errorf("running = %t after %d looks, %v, want the exit", container.State.Running, fake.looks.Load(), err)
	}
}

func TestLivedLeavesOutTheLongerLook(t *testing.T) {
	test := exitCase{dies: "new-1", during: "get", lateLooks: neverSeen, exitCode: 1}
	t.Setenv("DOCKER_HOST", test.serve(t, ""))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client, options: Options{Read: []string{"get"}, Timeout: time.Minute}, logf: t.Logf}

	var facts Facts

	_, err = run.lookAtRunning(t.Context(), "new-1", subject{image: "new", id: "new"}, &facts)
	if err != nil || !facts.Started || facts.Lived >= exitNoticeTime {
		t.Errorf("started = %t, lived %s, %v, want less than %s", facts.Started, facts.Lived, err, exitNoticeTime)
	}
}

type secondWriteFails struct{ mortal *mortalDocker }

func (f secondWriteFails) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	id, call := path.Base(path.Dir(req.URL.Path)), path.Base(req.URL.Path)

	switch {
	case call == "exec" && (id == "new-2" || id == "new-3"):
		var command creation
		if err := json.NewDecoder(req.Body).Decode(&command); err == nil && command.Cmd[0] == "put" {
			fmt.Fprint(res, `{"Id":"refused"}`)

			return
		}
	case call == "start" && id == "refused":
		return
	case call == "json" && id == "refused":
		fmt.Fprint(res, `{"ExitCode":1}`)

		return
	default:
	}

	f.mortal.ServeHTTP(res, req)
}

func TestSecondWriteFailsAndBothExitSoon(t *testing.T) {
	const life = 1500 * time.Millisecond

	mortal := newMortalDocker(map[string]time.Duration{"old-2": life, "new-2": life, "new-3": life})
	t.Setenv("DOCKER_HOST", serveAsDocker(t, secondWriteFails{mortal}))

	report, err := runOldAndNew(t)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(Break) != 0 {
		t.Errorf("want no break: %+v", report.Checks)
	}
}

type refusingDocker struct {
	mortal *mortalDocker
	id     string
}

func (f refusingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	if strings.HasSuffix(req.URL.Path, "/containers/"+f.id+"/exec") {
		http.Error(res, `{"message":"`+notReceived+`"}`, http.StatusBadRequest)

		return
	}

	f.mortal.ServeHTTP(res, req)
}

func TestLateExitOfBothBlamesNoNewImage(t *testing.T) {
	const life = 2500 * time.Millisecond

	mortal := newMortalDocker(map[string]time.Duration{"new-1": life, "old-3": life})
	t.Setenv("DOCKER_HOST", serveAsDocker(t, refusingDocker{mortal, "new-1"}))

	report, err := runOldAndNew(t)
	if _, ok := errors.AsType[*BaselineError](err); !ok || !strings.Contains(err.Error(), "exited with code 1") {
		t.Errorf("err = %v, want a baseline error with the exit code\n%+v", err, report.Checks)
	}
}

func TestExtraRunSeesAnyLateExit(t *testing.T) {
	test := exitCase{dies: "old-1", during: "get", lateLooks: 1}
	t.Setenv("DOCKER_HOST", test.serve(t, notReceived))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: client, options: Options{Read: []string{"get"}, Timeout: time.Minute}}

	failure, err := run.runFor(t.Context(), subject{image: "old", id: "old"}, 0)
	if want := "became ready, then " + exitedAsked; err != nil || failure != want {
		t.Errorf("failure = %q, %v, want %q", failure, err, want)
	}
}
