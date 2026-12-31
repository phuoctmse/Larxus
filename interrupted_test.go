package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	allRemoved = "larxus: interrupted; temporary containers and volumes were removed\n"
	someLeft   = "larxus: interrupted; some temporary containers or volumes may be left; run: larxus clean\n"
)

type interruptedDocker struct {
	interrupt     context.CancelFunc
	interruptedAt string
	stuck         string
	failures      int
	uncreatable   string

	mutex  sync.Mutex
	failed int
	gone   map[string]bool
}

func (f *interruptedDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	if req.Method == http.MethodDelete {
		f.remove(res, req.URL.Path)

		return
	}

	switch path.Base(req.URL.Path) {
	case "create":
		f.create(res, req.URL.Query().Get("name"))
	case "start":
		if f.interruptedAt != "" && strings.HasSuffix(path.Dir(req.URL.Path), f.interruptedAt) {
			f.interrupt()
		}
	case "json":
		fmt.Fprint(res, `{"Id":"sha256:0","State":{"Running":true}}`)
	case "top":
		fmt.Fprint(res, `{"Processes":[["1","0"]]}`)
	case "changes":
		fmt.Fprint(res, `[]`)
	case "archive":
		header := &tar.Header{Name: "value", Typeflag: tar.TypeReg}
		if err := tar.NewWriter(res).WriteHeader(header); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}
	case "wait":
		fmt.Fprint(res, `{"StatusCode":0}`)
	case "logs", "stop", "pause", "unpause":
	default:
		fmt.Fprint(res, `{}`)
	}
}

func (f *interruptedDocker) create(res http.ResponseWriter, name string) {
	if f.uncreatable != "" && strings.HasSuffix(name, f.uncreatable) {
		http.Error(res, `{"message":"no space left on device"}`, http.StatusInternalServerError)

		return
	}

	if err := json.NewEncoder(res).Encode(engine.Container{ID: name}); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

func (f *interruptedDocker) remove(res http.ResponseWriter, target string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if f.stuck != "" && strings.Contains(target, f.stuck) && (f.failures == 0 || f.failed < f.failures) {
		f.failed++

		http.Error(res, `{"message":"volume is in use"}`, http.StatusConflict)

		return
	}

	if f.gone[target] {
		http.Error(res, `{"message":"no such object"}`, http.StatusNotFound)

		return
	}

	if f.gone == nil {
		f.gone = map[string]bool{}
	}

	f.gone[target] = true

	res.WriteHeader(http.StatusNoContent)
}

type outcome struct {
	code           int
	stdout, stderr string
}

func serveInterrupted(t *testing.T, docker *interruptedDocker) string {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	config := &http.Server{Handler: docker, ReadHeaderTimeout: time.Minute}
	server := &httptest.Server{Listener: listener, Config: config}
	server.Start()
	t.Cleanup(server.Close)

	return "unix://" + socket
}

func runAgainst(t *testing.T, docker *interruptedDocker) outcome {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	docker.interrupt = cancel

	var (
		stdout bytes.Buffer
		stderr lockedBuffer
	)

	args := []string{"-v", "/data", "-settle", "10ms", "-timeout", "10s", "old", "new"}
	code := app{stdout: &stdout, stderr: &stderr}.run(ctx, args)

	return outcome{code, stdout.String(), stderr.String()}
}

func TestLeftLine(t *testing.T) {
	const (
		atStart = "-old-1"
		later   = "-old-2"
	)

	t.Setenv("DOCKER_HOST", "")

	for _, test := range []*struct {
		name   string
		docker interruptedDocker
		last   string
	}{
		{"everything removed", interruptedDocker{interruptedAt: atStart}, allRemoved},
		{"removed again, then not found", interruptedDocker{interruptedAt: later}, allRemoved},
		{"a container stays", interruptedDocker{interruptedAt: atStart, stuck: "/containers/"}, someLeft},
		{"a volume stays", interruptedDocker{interruptedAt: atStart, stuck: "/volumes/"}, someLeft},
		{"only the old container stays", interruptedDocker{interruptedAt: atStart, stuck: "-old-1"}, someLeft},
		{"only the new volume stays", interruptedDocker{interruptedAt: atStart, stuck: "-new-0"}, someLeft},
		{"an early failure", interruptedDocker{interruptedAt: later, stuck: "-new-1"}, someLeft},
		{
			"a second removal succeeds",
			interruptedDocker{interruptedAt: later, stuck: "-old-1", failures: 1},
			allRemoved,
		},
	} {
		t.Setenv("DOCKER_HOST", serveInterrupted(t, &test.docker))

		got := runAgainst(t, &test.docker)

		if got.code != exitCouldNotCompare || !strings.HasSuffix(got.stderr, test.last) {
			t.Errorf("%s: exit code %d, want %d; stderr %q, want it to end with %q",
				test.name, got.code, exitCouldNotCompare, got.stderr, test.last)
		}

		if test.docker.stuck != "" && !strings.Contains(got.stderr, "could not remove ") {
			t.Errorf("%s: stderr does not name what was not removed: %q", test.name, got.stderr)
		}
	}
}

func TestNoLeftLine(t *testing.T) {
	docker := &interruptedDocker{stuck: "/volumes/"}
	t.Setenv("DOCKER_HOST", serveInterrupted(t, docker))

	got := runAgainst(t, docker)

	if got.code != exitNothingBroke || !strings.Contains(got.stdout, "No break found") {
		t.Errorf("exit code %d, want %d; stdout %q", got.code, exitNothingBroke, got.stdout)
	}

	if !strings.Contains(got.stderr, "could not remove volume ") || strings.Contains(got.stderr, "may be left") {
		t.Errorf("stderr %q", got.stderr)
	}
}

func TestFailedRunLeftLine(t *testing.T) {
	const failed = "larxus: no space left on device\n"

	docker := &interruptedDocker{stuck: "/volumes/", uncreatable: "-new-1"}
	t.Setenv("DOCKER_HOST", serveInterrupted(t, docker))

	got := runAgainst(t, docker)

	if got.code != exitCouldNotCompare || !strings.HasSuffix(got.stderr, failed) || got.stdout != "" {
		t.Errorf("exit code %d, want %d; stderr %q, want it to end with %q; stdout %q",
			got.code, exitCouldNotCompare, got.stderr, failed, got.stdout)
	}

	if !strings.Contains(got.stderr, "could not remove volume ") || strings.Contains(got.stderr, "may be left") {
		t.Errorf("stderr %q", got.stderr)
	}
}
