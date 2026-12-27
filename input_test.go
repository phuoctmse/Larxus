package main

import (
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

func TestFailOnWarningNeedsRead(t *testing.T) {
	t.Parallel()

	_, err := parseOptions(t, "-fail-on-warning")
	if err == nil || !strings.Contains(err.Error(), "-fail-on-warning needs -read") {
		t.Errorf("err = %v, want advice to add -read", err)
	}
}
