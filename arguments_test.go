package main

import (
	"bytes"
	"strings"
	"testing"
)

const helpPointer = "Run larxus -h for the usage and the flags.\n"

func runWithoutDocker(t *testing.T, args ...string) (int, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer

	code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), args)
	if stdout.Len() > 0 {
		t.Errorf("%q: stdout %q, want nothing", args, stdout.String())
	}

	return code, stderr.String()
}

func TestFlagAfterTheImagesIsNamed(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"redis:7", "redis:8", "-ready", "redis-cli ping"}, "-ready"},
		{[]string{"-e", "A=b", "redis:7", "redis:8", "-ready", "redis-cli ping"}, "-ready"},
		{[]string{"redis:7", "redis:8", "--read-only"}, "-read-only"},
		{[]string{"redis:7", "redis:8", "-memory=64m", "-json"}, "-memory"},
		{[]string{"redis:7", "-ready", "redis-cli ping", "redis:8"}, "-ready"},
		{[]string{"redis:7", "-json"}, "-json"},
		{[]string{"redis:7", "redis:8", "-h"}, "-h"},
		{[]string{"redis:7", "redis:8", "--help"}, "-help"},
		{[]string{"redis:7", "redis:8", "--", "-json"}, "-json"},
	} {
		code, output := runWithoutDocker(t, test.args...)

		want := "larxus: flags go before the image names: " + test.want + " came after them\n" + helpPointer
		if code != exitCouldNotCompare || output != want {
			t.Errorf("%q: exit code %d, output %q, want %q", test.args, code, output, want)
		}
	}
}

func TestWordBeforeTheLateFlagIsNotPrinted(t *testing.T) {
	t.Parallel()

	const secret = "hunter2"

	for _, args := range [][]string{
		{"-e", "PASSWORD", secret, "-json", "old", "new"},
		{"-e", "PASSWORD=", secret, "-json", "old", "new"},
		{"-e", "DSN", "user:" + secret + "@host:5432", "-json", "old", "new"},
		{"-e", "PASSWORD=two", "words", secret, "-json", "old", "new"},
	} {
		code, output := runWithoutDocker(t, args...)

		want := "larxus: flags go before the image names: -json came after them\n" + helpPointer
		if code != exitCouldNotCompare || output != want {
			t.Errorf("%q: exit code %d, output %q, want %q", args, code, output, want)
		}
	}
}

func TestLateValuesAreNotPrinted(t *testing.T) {
	t.Parallel()

	const secret = "hunter2"

	for _, args := range [][]string{
		{"redis:7", "redis:8", "-e", "NAME=" + secret},
		{"redis:7", "redis:8", "-e=NAME=" + secret},
		{"redis:7", "redis:8", "--e", "NAME=" + secret},
		{"redis:7", "redis:8", "--e=NAME=" + secret},
		{"redis:7", "redis:8", "-eNAME=" + secret},
		{"redis:7", "redis:8", "-p" + secret},
		{"redis:7", "redis:8", "-" + secret, "-json"},
		{"redis:7", "redis:8", secret, "-json"},
		{"redis:7", "redis:8", secret},
		{"redis:7", "-e", "NAME=" + secret, "redis:8"},
		{"redis:7", "-e=NAME=" + secret},
		{"-e", "A=b", "NAME=" + secret, "-json", "redis:7", "redis:8"},
		{"-e", "A=b", "redis://user:" + secret + "@host", "-json", "redis:7", "redis:8"},
	} {
		code, output := runWithoutDocker(t, args...)
		if code != exitCouldNotCompare || strings.Contains(output, secret) || !strings.HasSuffix(output, helpPointer) {
			t.Errorf("%q: exit code %d, output %q", args, code, output)
		}
	}
}

func TestUnknownLateFlagIsNotRepeated(t *testing.T) {
	t.Parallel()

	_, output := runWithoutDocker(t, "redis:7", "redis:8", "-redy", "redis-cli ping")

	want := "larxus: flags go before the image names: an unknown flag came after them\n" + helpPointer
	if output != want {
		t.Errorf("output %q, want %q", output, want)
	}
}

func TestWrongNumberOfArgumentsIsCounted(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-json"}, "got 0 arguments"},
		{[]string{"redis:7"}, "got 1 argument"},
		{[]string{"redis:7", "redis:8", "redis:9"}, "got 3 arguments"},
		{[]string{"-e", "A=b", "C=d", "redis:7", "redis:8"}, "got 3 arguments"},
		{[]string{"redis:7", "redis:8", "-"}, "got 3 arguments"},
	} {
		code, output := runWithoutDocker(t, test.args...)
		want := "larxus: want OLD and NEW, " + test.want + "\n" + helpPointer

		if code != exitCouldNotCompare || output != want {
			t.Errorf("%q: exit code %d, output %q, want %q", test.args, code, output, want)
		}
	}
}

func TestFullUsageWithoutArgumentsAndForHelp(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		args []string
		code int
	}{
		{nil, exitCouldNotCompare},
		{[]string{"-h"}, exitNothingBroke},
		{[]string{"--help"}, exitNothingBroke},
	} {
		code, output := runWithoutDocker(t, test.args...)
		if code != test.code || !strings.HasPrefix(output, usage) || !strings.Contains(output, "-stop-timeout") {
			t.Errorf("%q: exit code %d, want %d; output %q", test.args, code, test.code, output)
		}
	}
}
