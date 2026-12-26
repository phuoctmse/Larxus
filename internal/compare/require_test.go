package compare

import (
	"slices"
	"testing"
)

func TestCheckNamesAreTheOnesInTheReport(t *testing.T) {
	t.Parallel()

	want := slices.Sorted(slices.Values(CheckNames()))

	for name, newFacts := range map[string]Facts{
		"the new image starts":         healthyFacts(),
		"the new image does not start": {StartError: "exited"},
	} {
		var got []string
		for _, check := range judge(healthyFacts(), newFacts, upgrade{}, Options{}) {
			got = append(got, check.Name)
		}

		slices.Sort(got)

		if !slices.Equal(got, want) {
			t.Errorf("%s: the report has %q, CheckNames has %q", name, got, want)
		}
	}
}

func TestSkippedNamesOnlyTheAskedChecks(t *testing.T) {
	t.Parallel()

	report := Report{Checks: []Check{
		{checkStart, OK, ""},
		{checkRecreate, Skip, ""},
		{checkOldData, Skip, ""},
		{checkHealth, Skip, ""},
		{checkPorts, Note, ""},
		{checkShutdown, Break, ""},
	}}

	for _, test := range []struct {
		name        string
		asked, want []string
	}{
		{"nothing asked", nil, nil},
		{"all of them ran", []string{checkStart, checkPorts, checkShutdown}, nil},
		{
			"in the order of the report",
			[]string{checkOldData, checkStart, checkRecreate},
			[]string{checkRecreate, checkOldData},
		},
		{"asked twice", []string{checkHealth, checkHealth}, []string{checkHealth}},
	} {
		if got := report.Skipped(test.asked); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}
