package main

import "testing"

func TestHostnameFlag(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"not given", nil, ""},
		{"empty", []string{"-hostname", ""}, ""},
		{"given", []string{"-hostname", "db1.example"}, "db1.example"},
		{"left for Docker to judge", []string{"-hostname", " a/b "}, " a/b "},
	} {
		options, err := parseOptions(t, test.args...)
		if err != nil || options.Hostname != test.want {
			t.Errorf("%s: got %q (%v), want %q", test.name, options.Hostname, err, test.want)
		}
	}
}
