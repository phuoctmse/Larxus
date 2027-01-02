package compare

import "testing"

const (
	mysqlWarning = "mysql: [Warning] Using a password on the command line interface can be insecure."
	redisWarning = "Warning: Using a password with '-a' or '-u' option on the command line interface may not be safe."
)

func warnedThenFailed(warning, reason string) Probe {
	return failed(warning + "\n" + reason)
}

func warnsOnEveryRun(warning string) func(seen *situation) {
	return func(seen *situation) {
		read := answeredWithWarning("42", warning)
		seen.oldFacts.Read, seen.oldFacts.ReadAgain = read, read
		seen.newFacts.Read, seen.newFacts.ReadAgain = read, read
		seen.result.read = read

		for _, probe := range []*Probe{
			&seen.oldFacts.Write, &seen.newFacts.Write, &seen.oldFacts.Health, &seen.newFacts.Health,
		} {
			*probe = onlyWarned(warning)
		}
	}
}

const missingTable = "ERROR 1146 (42S02) at line 1: Table 'qa.t1' doesn't exist"

type reasonCase struct {
	name, check string
	change      func(seen *situation)
	status      Status
	detail      string
}

func firstRunReasons() []reasonCase {
	const reason = missingTable

	broken := warnedThenFailed(mysqlWarning, reason)

	return []reasonCase{
		{
			"-write after the restart", checkRecreate,
			func(seen *situation) { seen.newFacts.Write = broken },
			Break, "the -write command fails on the new image: " + reason,
		},
		{
			"-read after the first start", checkRecreate,
			func(seen *situation) { seen.newFacts.Read = broken },
			Break, "the -read command fails on the new image: " + reason,
		},
		{
			"-read once recreated", checkRecreate,
			func(seen *situation) { seen.newFacts.ReadAgain = broken },
			Break, "DATA LOST: it was readable, then gone once the container was recreated (" + reason + ")",
		},
		{
			"-health", checkHealth,
			func(seen *situation) { seen.newFacts.Health = broken },
			Break, "works on the old image, fails on the new one: " + reason,
		},
	}
}

func oldDataReasons() []reasonCase {
	const reason = missingTable

	broken := warnedThenFailed(mysqlWarning, reason)

	return []reasonCase{
		{
			"-read on old data", checkOldData,
			func(seen *situation) { seen.result.read = broken },
			Break, "the new image starts but does not see data written by the old one (" + reason + ")",
		},
		{
			"-write on old data", checkOldData,
			func(seen *situation) { seen.newFacts.WriteAgain, seen.result.write = onlyWarned(mysqlWarning), broken },
			Break, "the -write command fails on data written by the old image, " +
				"but not on the new image's own data: " + reason,
		},
		{
			"-read on old data after a guess", checkOldData,
			func(seen *situation) {
				seen.options.Ready = nil
				seen.newFacts.Read, seen.result.read = broken, broken
			},
			Skip, "the -read command fails on data written by the old image: " + reason + mayNotHaveStarted,
		},
		{
			"-write on old data after a guess", checkOldData,
			func(seen *situation) {
				seen.options.Ready = nil
				seen.newFacts.Write, seen.result.write = broken, broken
				seen.newFacts.WriteAgain = onlyWarned(mysqlWarning)
			},
			Skip, "the -write command fails on data written by the old image: " + reason + mayNotHaveStarted,
		},
		{
			"-write on old data after a killed old image", checkOldData,
			func(seen *situation) {
				seen.options.Ready = nil
				seen.oldFacts.Ending = Ending{Killed: true, ExitCode: exitKilled}
				seen.oldFacts.Read, seen.oldFacts.ReadAgain, seen.newFacts.Read, seen.result.read = Probe{},
					Probe{}, Probe{}, Probe{}
				seen.newFacts.WriteAgain, seen.result.write = onlyWarned(mysqlWarning), broken
			},
			Skip, "the old image was killed when it stopped, and it may not have finished starting; " +
				"add -ready to be sure; on its data the -write command fails: " + reason,
		},
	}
}

func TestShowsTheLineThatSaysWhy(t *testing.T) {
	t.Parallel()

	for _, test := range append(firstRunReasons(), oldDataReasons()...) {
		seen := healthy()
		warnsOnEveryRun(mysqlWarning)(&seen)
		test.change(&seen)
		expectCheck(t, seen.judge(), test.check,
			judgeCase{name: test.name, want: test.status, detail: test.detail})
	}
}

func TestLeavesOutWhatTheCommandAlsoPrintsWhenItWorks(t *testing.T) {
	t.Parallel()

	const connect = `psql: error: connection to server on socket "/tmp/.s.PGSQL.5432" failed: refused`

	for _, test := range []struct {
		name    string
		failure Probe
		worked  []Probe
		want    string
	}{
		{
			"mysql names a missing table",
			warnedThenFailed(mysqlWarning, "ERROR 1146 (42S02) at line 1: Table 'qa.t1' doesn't exist"),
			[]Probe{answeredWithWarning("42", mysqlWarning)},
			"ERROR 1146 (42S02) at line 1: Table 'qa.t1' doesn't exist",
		},
		{
			"psql prints the reason first",
			failed(connect + "\n\tIs the server running locally and accepting connections on that socket?"),
			[]Probe{answered("42")},
			connect,
		},
		{
			"psql prints the query below the reason",
			failed("ERROR:  relation \"nothere\" does not exist\r\nLINE 1: select v from nothere\r\n    ^"),
			[]Probe{answered("42")},
			`ERROR:  relation "nothere" does not exist`,
		},
		{
			"redis-cli warns and then refuses",
			warnedThenFailed(redisWarning, "AUTH failed: WRONGPASS invalid username-password pair or user is disabled."+
				"\nNOAUTH Authentication required."),
			[]Probe{answeredWithWarning("42", redisWarning)},
			"AUTH failed: WRONGPASS invalid username-password pair or user is disabled.",
		},
		{
			"an empty line and the data come before the reason",
			failed(mysqlWarning + "\n\n  42  \n  lost connection  "),
			[]Probe{answeredWithWarning("42", mysqlWarning)},
			"lost connection",
		},
		{
			"only lines that it also prints when it works",
			warnedThenFailed(mysqlWarning, "42"),
			[]Probe{answeredWithWarning("42", mysqlWarning)},
			mysqlWarning,
		},
		{
			"a run that failed says nothing about the lines",
			warnedThenFailed("starting", "refused"),
			[]Probe{failed("starting")},
			"starting",
		},
		{"nothing is printed", failed(""), nil, "no output"},
		{"the command worked", answeredWithWarning("42", mysqlWarning), nil, "42"},
	} {
		if got := why(test.failure, test.worked...); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestOldDataSaysThatReadMayHaveRunTooEarly(t *testing.T) {
	t.Parallel()

	const broke = "the new image starts but does not see data written by the old one (refused)"

	for _, test := range []struct {
		name           string
		ready          []string
		newHealthcheck bool
		want           string
	}{
		{"-ready", []string{"ping"}, false, broke},
		{"HEALTHCHECK", nil, true, broke},
		{"a guess", nil, false, broke + mayNotHaveStarted},
	} {
		seen := healthy()
		seen.options.Ready, seen.newFacts.HasHealthcheck = test.ready, test.newHealthcheck
		seen.result.read = failed("refused")

		got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
		if got.Status != Break || got.Detail != test.want {
			t.Errorf("%s: got %+v, want a break that says %q", test.name, got, test.want)
		}
	}
}
