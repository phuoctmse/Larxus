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
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/compare"
)

const (
	everyName  = "start, data placement, recreate, old data, health command, ports, user, shutdown"
	validNames = "valid names: " + everyName + ", or all"
)

func parseRequire(t *testing.T, args ...string) ([]string, error) {
	t.Helper()

	var in input
	if err := in.flagSet(io.Discard).Parse(args); err != nil {
		t.Fatal(err)
	}

	return in.requiredChecks()
}

func TestRequireTakesNamesOfChecks(t *testing.T) {
	t.Parallel()

	both := []string{"recreate", "old data"}

	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"not given", nil, nil},
		{"one name", []string{"-require", "old data"}, []string{"old data"}},
		{"two names", []string{"-require", "recreate,old data"}, both},
		{"white space around names", []string{"-require", " recreate ,\told data\n"}, both},
		{"given twice", []string{"-require", "recreate", "-require", "old data"}, both},
		{"all", []string{"-require", "all"}, strings.Split(everyName, ", ")},
		{"white space around all", []string{"-require", " all "}, strings.Split(everyName, ", ")},
	} {
		got, err := parseRequire(t, test.args...)
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q (%v), want %q", test.name, got, err, test.want)
		}
	}
}

func TestRequireRefusesOtherNamesBeforeDockerIsAsked(t *testing.T) {
	t.Parallel()

	const empty, unknown = "empty name; ", "unknown name; "

	for value, want := range map[string]string{
		"": empty, "  ": empty, ",": empty, "recreate,": empty, "recreate,,old data": empty,
		"olddata": unknown, "recreate,data": unknown, "Recreate": unknown, "all,nothing": unknown,
		"s3cr3t": unknown,
	} {
		var stdout, stderr bytes.Buffer

		code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), []string{"-require", value, "old", "new"})
		message := stderr.String()

		if code != exitCouldNotCompare || stdout.Len() > 0 || message != "larxus: -require: "+want+validNames+"\n" {
			t.Errorf("-require %q: exit code %d, stdout %q, stderr %q", value, code, stdout.String(), message)
		}
	}
}

func reportWith(shutdown compare.Status) compare.Report {
	return reportOf(
		compare.Check{Name: "start", Status: compare.OK, Detail: "both start"},
		compare.Check{Name: "recreate", Status: compare.Skip, Detail: "no volumes"},
		compare.Check{Name: "old data", Status: compare.Skip, Detail: "no data"},
		compare.Check{Name: "shutdown", Status: shutdown, Detail: "stops"},
	)
}

func reportOf(checks ...compare.Check) compare.Report {
	return compare.Report{
		Old: "a:1", New: "a:2", Seconds: 1.5, Checks: checks,
		Larxus: compare.Build{Version: "v1.2.3"}, DockerVersion: "29.9.3",
		OldImage: compare.Image{ID: "sha256:111111111111"}, NewImage: compare.Image{ID: "sha256:222222222222"},
	}
}

const (
	textWithoutBreak = `
a:1 -> a:2
old: 111111111111, new: 222222222222
larxus v1.2.3 (commit unknown), Docker 29.9.3

ok     start           both start
-      recreate        no volumes
-      old data        no data
ok     shutdown        stops

No break found in 2 checks. This does not prove the swap is safe. Not checked: 2. (1.5s)
`
	textWithBreak = `
a:1 -> a:2
old: 111111111111, new: 222222222222
larxus v1.2.3 (commit unknown), Docker 29.9.3

ok     start           both start
-      recreate        no volumes
-      old data        no data
BREAK  shutdown        stops

1 of 2 checks found a break. Not checked: 2. (1.5s)
`
)

func TestSkippedRequiredCheckDecidesTheExitCode(t *testing.T) {
	t.Parallel()

	const lastLine = "Required but not checked: recreate, old data\n"

	both := []string{"old data", "recreate"}

	for _, test := range []struct {
		name     string
		shutdown compare.Status
		required []string
		code     int
		text     string
	}{
		{"no flag", compare.OK, nil, exitNothingBroke, textWithoutBreak},
		{"no flag and a break", compare.Break, nil, exitSomethingBroke, textWithBreak},
		{"required checks ran", compare.OK, []string{"start", "shutdown"}, exitNothingBroke, textWithoutBreak},
		{"required check broke", compare.Break, []string{"shutdown"}, exitSomethingBroke, textWithBreak},
		{"skipped", compare.OK, both, exitCouldNotCompare, textWithoutBreak + lastLine},
		{"skipped and a break", compare.Break, both, exitSomethingBroke, textWithBreak + lastLine},
	} {
		var stdout, stderr bytes.Buffer

		code := app{stdout: &stdout, stderr: &stderr}.report(reportWith(test.shutdown), test.required, false)
		if code != test.code || stdout.String() != test.text || stderr.Len() > 0 {
			t.Errorf("%s: exit code %d, want %d; stderr %q; stdout:\n%s\nwant:\n%s",
				test.name, code, test.code, stderr.String(), stdout.String(), test.text)
		}
	}
}

func TestSkippedRequiredCheckLeavesTheJSONWhole(t *testing.T) {
	t.Parallel()

	const warning = "larxus: required but not checked: recreate\n"

	for _, test := range []struct {
		name     string
		shutdown compare.Status
		required []string
		code     int
		stderr   string
	}{
		{"no flag", compare.OK, nil, exitNothingBroke, ""},
		{"skipped", compare.OK, []string{"recreate"}, exitCouldNotCompare, warning},
		{"skipped and a break", compare.Break, []string{"recreate"}, exitSomethingBroke, warning},
	} {
		var stdout, stderr bytes.Buffer

		want := reportWith(test.shutdown)

		code := app{stdout: &stdout, stderr: &stderr}.report(want, test.required, true)
		if code != test.code || stderr.String() != test.stderr {
			t.Errorf("%s: exit code %d, want %d; stderr %q", test.name, code, test.code, stderr.String())
		}

		var got compare.Report
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("%s: %v in %s", test.name, err, stdout.String())
		}

		if got.Old != want.Old || got.New != want.New || !slices.Equal(got.Checks, want.Checks) {
			t.Errorf("%s: got %+v, want %+v", test.name, got, want)
		}
	}
}

func TestRequiredNoteWithoutACheckDecidesTheExitCode(t *testing.T) {
	t.Parallel()

	const text = `
a:1 -> a:2
old: 111111111111, new: 222222222222
larxus v1.2.3 (commit unknown), Docker 29.9.3

ok     start           both start
note   health command  the new one has none
%s  shutdown        stops

%s. Not checked: 0. (1.5s)
`

	noBreak := fmt.Sprintf(text, "ok   ", "No break found in 3 checks. This does not prove the swap is safe")
	withBreak := fmt.Sprintf(text, "BREAK", "1 of 3 checks found a break")

	const lastLine = "Required but not checked: health command\n"

	health := []string{"health command"}

	for _, test := range []struct {
		name     string
		shutdown compare.Status
		required []string
		code     int
		text     string
	}{
		{"no flag", compare.OK, nil, exitNothingBroke, noBreak},
		{"another check is required", compare.OK, []string{"start"}, exitNothingBroke, noBreak},
		{"required", compare.OK, health, exitCouldNotCompare, noBreak + lastLine},
		{"required and a break", compare.Break, health, exitSomethingBroke, withBreak + lastLine},
	} {
		var stdout, stderr bytes.Buffer

		report := reportOf(
			compare.Check{Name: "start", Status: compare.OK, Detail: "both start"},
			compare.Check{
				Name: "health command", Status: compare.Note, Detail: "the new one has none", Unchecked: true,
			},
			compare.Check{Name: "shutdown", Status: test.shutdown, Detail: "stops"},
		)

		code := app{stdout: &stdout, stderr: &stderr}.report(report, test.required, false)
		if code != test.code || stdout.String() != test.text || stderr.Len() > 0 {
			t.Errorf("%s: exit code %d, want %d; stderr %q; stdout:\n%s\nwant:\n%s",
				test.name, code, test.code, stderr.String(), stdout.String(), test.text)
		}
	}
}

func serveIdleDocker(t *testing.T) string {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "s")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	answer := http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
		res.Header().Set("Api-Version", "1.47")

		if path.Base(req.URL.Path) == "changes" {
			fmt.Fprint(res, `[]`)
		} else {
			fmt.Fprint(res, `{"State":{"Running":true}}`)
		}
	})

	server := &httptest.Server{
		Listener: listener, Config: &http.Server{Handler: answer, ReadHeaderTimeout: time.Minute},
	}
	server.Start()
	t.Cleanup(server.Close)

	return "unix://" + socket
}

func TestRequireInAWholeRun(t *testing.T) {
	t.Setenv("DOCKER_HOST", serveIdleDocker(t))

	for _, test := range []struct {
		name, lastLine string
		args           []string
		code           int
	}{
		{"no flag", "", nil, exitNothingBroke},
		{"required and it ran", "", []string{"-require", "start"}, exitNothingBroke},
		{
			"required and skipped", "Required but not checked: recreate, old data\n",
			[]string{"-require", "recreate,old data"},
			exitCouldNotCompare,
		},
	} {
		var stdout bytes.Buffer

		args := slices.Concat([]string{"-settle", "0s"}, test.args, []string{"old", "new"})
		code := app{stdout: &stdout, stderr: t.Output()}.run(t.Context(), args)
		_, end, reported := strings.Cut(stdout.String(), "Not checked: ")
		_, lastLine, _ := strings.Cut(end, "\n")

		if code != test.code || !reported || lastLine != test.lastLine {
			t.Errorf("%s: exit code %d, want %d; last line %q, want %q\n%s",
				test.name, code, test.code, lastLine, test.lastLine, stdout.String())
		}
	}
}
