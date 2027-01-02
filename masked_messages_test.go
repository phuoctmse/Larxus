package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
)

const (
	refusedCommand = "refused"
	missingProgram = "missing"
	forgottenData  = "forgotten"
)

type quotingDocker struct {
	interruptedDocker

	forgets bool
}

func (f *quotingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	owner, action := path.Base(path.Dir(req.URL.Path)), path.Base(req.URL.Path)
	isCommand := strings.Contains(req.URL.Path, "/exec/")

	switch {
	case req.Method == http.MethodDelete:
		http.Error(res, `{"message":"`+printedSecret+` is in use"}`, http.StatusConflict)
	case action == "pause":
		http.Error(res, `{"message":"cannot pause `+printedSecret+`"}`, http.StatusInternalServerError)
	case action == "exec":
		f.startCommand(res, req, owner)
	case isCommand && action == "start":
		line := map[string]string{
			refusedCommand: "cannot log in with " + printedSecret,
			missingProgram: "sh: 1: " + printedSecret + ": not found",
			forgottenData:  "0",
		}[owner]
		fmt.Fprintf(res, "\x02\x00\x00\x00\x00\x00\x00%c%s", len(line), line)
	case isCommand:
		code := map[string]int{refusedCommand: 1, missingProgram: 127}[owner]
		fmt.Fprintf(res, `{"ExitCode":%d}`, code)
	default:
		f.interruptedDocker.ServeHTTP(res, req)
	}
}

func (f *quotingDocker) startCommand(res http.ResponseWriter, req *http.Request, container string) {
	command, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(res, err.Error(), http.StatusBadRequest)

		return
	}

	id := "worked"

	switch writes := bytes.Contains(command, []byte("put")); {
	case writes && !strings.Contains(container, "-old-") && bytes.Contains(command, []byte(`"sh"`)):
		id = missingProgram
	case writes && !strings.Contains(container, "-old-"):
		id = refusedCommand
	case !writes && f.forgets && strings.HasSuffix(container, "-old-2"):
		id = forgottenData
	default:
	}

	fmt.Fprintf(res, `{"Id":%q}`, id)
}

func runWithPassword(t *testing.T, docker *quotingDocker, write string) outcome {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	docker.interrupt = cancel

	var (
		stdout bytes.Buffer
		stderr lockedBuffer
	)

	code := app{stdout: &stdout, stderr: &stderr}.run(ctx, []string{
		"-settle", "0s", "-e", "DB_PASSWORD=" + printedSecret, "-v", "/data",
		"-ready", "ping", "-write", write, "-read", "get", "old", "new",
	})

	return outcome{code, stdout.String(), stderr.String()}
}

func TestHidesAPasswordInWhatACommandOrDockerSays(t *testing.T) {
	const failed = "the -write command fails on the new image: "

	t.Setenv("DOCKER_HOST", "")

	for _, test := range []*struct {
		name, write string
		docker      quotingDocker
		code        int
		want, last  string
	}{
		{
			"a command that fails before the recreate", "put -p" + printedSecret,
			quotingDocker{forgets: true},
			exitSomethingBroke, failed + "cannot log in with ***\n", "",
		},
		{
			"a program that the shell misses", "sh -c '" + printedSecret + " put'",
			quotingDocker{},
			exitNothingBroke, "the -write or -read command is not in the new image", "",
		},
		{
			"a script that is not simple", "sh -c 'false || " + printedSecret + " put'",
			quotingDocker{},
			exitSomethingBroke, failed + "sh: 1: ***: not found\n", "",
		},
		{
			"an interrupted run", "put -p" + printedSecret,
			quotingDocker{interruptedAt: "-old-1"},
			exitCouldNotCompare, "", someLeft,
		},
	} {
		t.Setenv("DOCKER_HOST", serveInterrupted(t, &test.docker))

		got := runWithPassword(t, &test.docker, test.write)

		if got.code != test.code || !strings.Contains(got.stdout, test.want) ||
			!strings.HasSuffix(got.stderr, test.last) {
			t.Errorf("%s: exit code %d, want %d; want %q in %q and %q at the end of %q",
				test.name, got.code, test.code, test.want, got.stdout, test.last, got.stderr)
		}

		if printed := got.stdout + got.stderr; strings.Contains(printed, "hunter2") {
			t.Errorf("%s: the password is in %q", test.name, printed)
		}

		if !strings.Contains(got.stderr, ": *** is in use (run: larxus clean)") ||
			test.last == "" && !strings.Contains(got.stderr, "while it runs: cannot pause ***") {
			t.Errorf("%s: what Docker refused is not in %q", test.name, got.stderr)
		}
	}
}
