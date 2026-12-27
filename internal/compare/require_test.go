package compare

import (
	"encoding/json"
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

func TestUncheckedNamesOnlyTheAskedChecks(t *testing.T) {
	t.Parallel()

	report := Report{Checks: []Check{
		{Name: checkStart, Status: OK},
		{Name: checkRecreate, Status: Skip},
		{Name: checkOldData, Status: Skip},
		{Name: checkHealth, Status: Skip},
		{Name: checkPorts, Status: Note},
		{Name: checkShutdown, Status: Break},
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
		if got := report.Unchecked(test.asked); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestANoteWithoutTheCheckItselfIsUnchecked(t *testing.T) {
	t.Parallel()

	elsewhere := []Stray{{Path: "/var/db", Tally: wrote(2)}}

	for _, test := range []struct {
		name   string
		change func(seen *situation)
		status Status
		want   []string
	}{
		{"everything ran", func(*situation) {}, OK, nil},
		{"the built-in health check is gone and no command ran", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
			seen.oldFacts.HasHealthcheck = true
		}, Note, []string{checkHealth}},
		{"the built-in health check is gone, but the command ran", func(seen *situation) {
			seen.oldFacts.HasHealthcheck = true
		}, OK, nil},
		{"the old image wrote to no volume, the new one elsewhere", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.newFacts.Strays = elsewhere
		}, Note, []string{checkPlacement}},
		{"both wrote to the volume, the new one also elsewhere", func(seen *situation) {
			seen.newFacts.Strays = elsewhere
		}, Note, nil},
		{"the old image wrote to one of two volumes, the new one also elsewhere", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
			seen.newFacts.Strays = elsewhere
		}, Note, nil},
	} {
		seen := healthy()
		test.change(&seen)

		report := Report{Checks: seen.judge()}
		if got := report.Unchecked(CheckNames()); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}

		if report.Count(Skip) > 0 || (report.Count(Note) > 0) != (test.status == Note) {
			t.Errorf("%s: want no skip and the status %s: %+v", test.name, test.status, report.Checks)
		}
	}
}

func TestDataChecksWithoutWriteAndWithoutAnAnswerAreUnchecked(t *testing.T) {
	t.Parallel()

	both := []string{checkRecreate, checkOldData}

	for _, test := range []struct {
		name   string
		read   Probe
		killed bool
		want   []string
	}{
		{"nothing printed", answered(""), false, both},
		{"only the same warning", onlyWarned("insecure"), false, both},
		{"nothing printed, and killed on the old data", answered(""), true, both},
		{"data printed", answered("42"), false, nil},
	} {
		seen := healthy()
		seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}
		seen.oldFacts.Read, seen.oldFacts.ReadAgain = test.read, test.read
		seen.newFacts.Read, seen.newFacts.ReadAgain = test.read, test.read
		seen.result.read, seen.result.ending.Killed = test.read, test.killed

		report := Report{Checks: seen.judge()}
		if got := report.Unchecked(CheckNames()); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q: %+v", test.name, got, test.want, report.Checks)
		}
	}
}

func TestUncheckedDoesNotShowInTheJSON(t *testing.T) {
	t.Parallel()

	const want = `{"name":"health command","status":"note","detail":"none"}`

	got, err := json.Marshal(Check{Name: checkHealth, Status: Note, Detail: "none", Unchecked: true})
	if err != nil || string(got) != want {
		t.Errorf("got %s (%v), want %s", got, err, want)
	}
}
