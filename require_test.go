package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/phuoctmse/momus/internal/compare"
)

const everyName = "start, data placement, recreate, old data, health command, ports, user, shutdown"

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

	const empty = "empty name"

	for value, want := range map[string]string{
		"": empty, "  ": empty, ",": empty, "recreate,": empty, "recreate,,old data": empty,
		"olddata": `unknown check "olddata"`, "recreate,data": `unknown check "data"`,
		"Recreate": `unknown check "Recreate"`, "all,nothing": `unknown check "nothing"`,
	} {
		var stdout, stderr bytes.Buffer

		code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), []string{"-require", value, "old", "new"})
		message := stderr.String()

		if code != exitCouldNotCompare || stdout.Len() > 0 || !strings.HasPrefix(message, "momus: -require: "+want) {
			t.Errorf("-require %q: exit code %d, stdout %q, stderr %q", value, code, stdout.String(), message)
		}

		if !strings.Contains(message, everyName+", or all") {
			t.Errorf("-require %q: the message does not list the valid names: %q", value, message)
		}
	}
}

func reportWith(shutdown compare.Status) compare.Report {
	return compare.Report{Old: "a:1", New: "a:2", Seconds: 1.5, Checks: []compare.Check{
		{Name: "start", Status: compare.OK, Detail: "both start"},
		{Name: "recreate", Status: compare.Skip, Detail: "no volumes"},
		{Name: "old data", Status: compare.Skip, Detail: "no data"},
		{Name: "shutdown", Status: shutdown, Detail: "stops"},
	}}
}

const (
	textWithoutBreak = `
a:1 -> a:2

ok     start           both start
-      recreate        no volumes
-      old data        no data
ok     shutdown        stops

No break found in 2 checks. This does not prove the swap is safe. Not checked: 2. (1.5s)
`
	textWithBreak = `
a:1 -> a:2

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

	const warning = "momus: required but not checked: recreate\n"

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
