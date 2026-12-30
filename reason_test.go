package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	printedSecret = "hunter2-hunter2"
	everyRun      = "warning: the password is on the command line"
)

type lockedBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	return b.buffer.String()
}

func refusingDocker(res http.ResponseWriter, req *http.Request) {
	var body struct {
		Image string `json:"image"`
	}

	side := path.Base(path.Dir(req.URL.Path))

	switch {
	case strings.HasSuffix(req.URL.Path, "/containers/create"):
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			res.WriteHeader(http.StatusBadRequest)

			return
		}

		fmt.Fprintf(res, `{"Id":%q}`, strings.TrimPrefix(body.Image, "sha256:"))
	case strings.HasSuffix(req.URL.Path, "/exec"):
		command, err := io.ReadAll(req.Body)
		if err != nil {
			res.WriteHeader(http.StatusBadRequest)

			return
		}

		if bytes.Contains(command, []byte("check")) && side == newHash {
			fmt.Fprint(res, `{"Id":"refused"}`)

			return
		}

		fmt.Fprint(res, `{"Id":"worked"}`)
	case strings.Contains(req.URL.Path, "/exec/") && path.Base(req.URL.Path) == "start":
		lines := everyRun + "\n"
		if side == "refused" {
			lines += "cannot log in with " + printedSecret + "\n"
		}

		for _, char := range lines {
			fmt.Fprintf(res, "\x02\x00\x00\x00\x00\x00\x00\x01%c", char)
		}
	case strings.Contains(req.URL.Path, "/exec/"):
		code := 0
		if side == "refused" {
			code = 1
		}

		fmt.Fprintf(res, `{"ExitCode":%d}`, code)
	default:
		calmDocker(res, req)
	}
}

func TestRunMasksTheLineThatSaysWhy(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	config := &http.Server{Handler: http.HandlerFunc(refusingDocker), ReadHeaderTimeout: time.Minute}
	server := &httptest.Server{Listener: listener, Config: config}
	server.Start()
	t.Cleanup(server.Close)
	t.Setenv("DOCKER_HOST", "unix://"+socket)

	const want = "works on the old image, fails on the new one: cannot log in with ***"

	for _, flags := range [][]string{nil, {"-json"}} {
		var (
			stdout bytes.Buffer
			stderr lockedBuffer
		)

		args := slices.Concat([]string{
			"-settle", "0s", "-e", "DB_PASSWORD=" + printedSecret, "-ready", "ping", "-health", "check",
		}, flags, []string{"app:1", "app:2"})

		if code := (app{stdout: &stdout, stderr: &stderr}).run(t.Context(), args); code != 1 {
			t.Fatalf("exit code %d: %s", code, stderr.String())
		}

		printed := stdout.String() + stderr.String()
		if !strings.Contains(stdout.String(), want) || strings.Contains(printed, printedSecret) {
			t.Errorf("want %q and no secret in %q", want, printed)
		}
	}
}
