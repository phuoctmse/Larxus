package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestRepeatedVolumeIsUsedOnce(t *testing.T) {
	t.Parallel()

	in := input{volumes: list{"/data", "/data/", "/srv//db", "/srv/db", "/data/sub"}}

	options, err := in.options("old", "new")
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"/data", "/srv/db", "/data/sub"}; !slices.Equal(options.Volumes, want) {
		t.Errorf("got %q, want %q", options.Volumes, want)
	}
}

func TestRefusedValueIsNotRepeated(t *testing.T) {
	t.Parallel()

	const (
		noVariable = " -e has no = and is not the name of a variable that is set in your shell; " +
			"write NAME=value, or NAME to take it from your shell"
		colon    = " -v: must not have a colon; give only the path inside the container"
		absolute = " -v: must be an absolute path inside the container, such as /data"
	)

	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-e", "hunter2"}, "the 1st" + noVariable},
		{[]string{"-e", "PASSWORD:hunter2"}, "the 1st" + noVariable},
		{[]string{"-e", "A=1", "-e", "hunter2", "-e", "B=2"}, "the 2nd" + noVariable},
		{[]string{"-e", "A=1", "-v", "/data", "-e", "B=2", "-e", "hunter2"}, "the 3rd" + noVariable},
		{[]string{"-v", "hunter2:/data"}, "the 1st" + colon},
		{[]string{"-v", "/data", "-v", "hunter2"}, "the 2nd" + absolute},
	} {
		var stdout, stderr bytes.Buffer

		code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), append(test.args, "old", "new"))
		text := stdout.String() + stderr.String()

		if code != exitCouldNotCompare || strings.Contains(text, "hunter2") || !strings.Contains(text, test.want) {
			t.Errorf("%q: exit code %d, printed %q, want %q", test.args, code, text, test.want)
		}
	}
}

func TestFailOnWarningIsOffUnlessAsked(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		args []string
		want bool
	}{
		{[]string{"-read", "get"}, false},
		{[]string{"-read", "get", "-fail-on-warning"}, true},
	} {
		options, err := parseOptions(t, test.args...)
		if err != nil || options.FailOnWarning != test.want {
			t.Errorf("%q: got %t, %v; want %t", test.args, options.FailOnWarning, err, test.want)
		}
	}
}

func TestOrdinal(t *testing.T) {
	t.Parallel()

	for number, want := range map[int]string{
		1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 10: "10th", 11: "11th", 12: "12th", 13: "13th", 21: "21st",
	} {
		if got := ordinal(number); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestFailOnWarningNeedsRead(t *testing.T) {
	t.Parallel()

	_, err := parseOptions(t, "-fail-on-warning")
	if err == nil || !strings.Contains(err.Error(), "-fail-on-warning needs -read") {
		t.Errorf("err = %v, want advice to add -read", err)
	}
}
