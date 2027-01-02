package compare

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type situation struct {
	oldFacts, newFacts Facts
	result             upgrade
	options            Options
}

type judgeCase struct {
	name   string
	change func(seen *situation)
	want   Status
	detail string
}

func answered(output string) Probe {
	return Probe{Ran: true, OK: true, Output: output, Stdout: output}
}

func answeredWithWarning(output, warning string) Probe {
	return Probe{Ran: true, OK: true, Output: warning + "\n" + output, Stdout: output, Stderr: warning}
}

func onlyWarned(warning string) Probe {
	return Probe{Ran: true, OK: true, Output: warning, Stderr: warning}
}

func failed(output string) Probe {
	return Probe{Ran: true, Output: output}
}

func missing() Probe {
	return Probe{Ran: true, CommandMissing: true, Output: "not found"}
}

func wrote(files int) Tally {
	return Tally{Files: files, Bytes: 10}
}

func healthyFacts() Facts {
	return Facts{
		Started:   true,
		Write:     answered(""),
		Read:      answered("42"),
		Health:    answered(""),
		UIDs:      []string{"999"},
		Ports:     []string{"80"},
		Volumes:   map[string]Tally{"/data": wrote(3)},
		StopTime:  500 * time.Millisecond,
		Restarted: true,
		ReadAgain: answered("42"),
	}
}

func healthy() situation {
	return situation{
		oldFacts: healthyFacts(),
		newFacts: healthyFacts(),
		result:   upgrade{ran: true, read: answered("42")},
		options:  Options{Volumes: []string{"/data"}, Ready: []string{"ping"}, StopGrace: 10 * time.Second},
	}
}

func (seen *situation) judge() []Check {
	return judge(seen.oldFacts, seen.newFacts, seen.result, seen.options)
}

func expectCheck(t *testing.T, checks []Check, name string, want judgeCase) {
	t.Helper()

	at := slices.IndexFunc(checks, func(check Check) bool { return check.Name == name })
	if at < 0 {
		t.Errorf("%s: there is no %q check", want.name, name)

		return
	}

	if got := checks[at]; got.Status != want.want || !strings.Contains(got.Detail, want.detail) {
		t.Errorf("%s: got %+v, want %s with %q", want.name, got, want.want, want.detail)
	}
}

func expectCases(t *testing.T, check string, cases []judgeCase) {
	t.Helper()

	for _, test := range cases {
		seen := healthy()
		test.change(&seen)
		expectCheck(t, seen.judge(), check, test)
	}
}

func whenAllRead(output string, cases []judgeCase) []judgeCase {
	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(output), answered(output)
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(output), answered(output)
			seen.result.read = answered(output)

			test.change(seen)
		}
	}

	return cases
}

func expectEveryCheckOnce(t *testing.T, checks []Check) {
	t.Helper()

	var got []string
	for _, check := range checks {
		got = append(got, check.Name)
	}

	want := []string{
		checkStart, checkPlacement, checkRecreate, checkOldData, checkHealth, checkPorts, checkUser, checkShutdown,
	}

	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("got the checks %q, want %q", got, want)
	}
}

func TestJudgeHealthy(t *testing.T) {
	t.Parallel()

	seen := healthy()
	checks := seen.judge()
	expectEveryCheckOnce(t, checks)

	for name, detail := range map[string]string{
		checkStart:     "both start",
		checkPlacement: "both write to /data",
		checkRecreate:  "data survives in both",
		checkOldData:   "reads data written by the old one",
		checkHealth:    "works on both",
		checkPorts:     "both listen on 80",
		checkUser:      "both run as uid 999",
		checkShutdown:  "both stop on their own with exit code 0",
	} {
		expectCheck(t, checks, name, judgeCase{name: "healthy", want: OK, detail: detail})
	}
}

func TestJudgeNewImageDoesNotStart(t *testing.T) {
	t.Parallel()

	seen := healthy()
	seen.newFacts = Facts{StartError: "exited with code 1"}
	seen.result = upgrade{ran: true, startError: "exited with code 2"}

	checks := seen.judge()
	expectEveryCheckOnce(t, checks)
	expectCheck(t, checks, checkStart, judgeCase{
		name: "no start", want: Break, detail: "the new image exited with code 1",
	})
	expectCheck(t, checks, checkOldData, judgeCase{
		name: "no start on old data", want: Break, detail: "the new image exited with code 2",
	})

	for _, name := range []string{
		checkPlacement, checkRecreate, checkHealth, checkPorts, checkUser, checkShutdown,
	} {
		expectCheck(t, checks, name, judgeCase{
			name: "not checked", want: Skip, detail: "the new image did not stay up",
		})
	}

	seen.result = upgrade{ran: true, read: answered("42")}
	expectCheck(t, seen.judge(), checkOldData, judgeCase{
		name: "starts on old data only", want: OK, detail: "reads data written by the old one",
	})
}

func TestJudgePlacement(t *testing.T) {
	t.Parallel()

	stray := []Stray{{Path: "/var/db", Tally: wrote(2)}}

	expectCases(t, checkPlacement, []judgeCase{
		{"no volumes", func(seen *situation) {
			seen.options.Volumes = nil
			seen.newFacts.Strays = stray
		}, Skip, "no volumes"},
		{"the new image writes nothing to the volume", func(seen *situation) {
			seen.newFacts.Volumes = nil
		}, Break, "the old image wrote 3 files to /data, the new one wrote none there"},
		{"the new image writes elsewhere instead", func(seen *situation) {
			seen.newFacts.Volumes = nil
			seen.newFacts.Strays = stray
		}, Break, "it wrote to /var/db (2 files, 10 B) instead"},
		{"one of two volumes is lost", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
			seen.oldFacts.Volumes["/more"] = wrote(7)
		}, Break, "wrote 7 files to /more"},
		{"the new image also writes elsewhere", func(seen *situation) {
			seen.newFacts.Strays = stray
		}, Note, "also writes outside the volumes: /var/db (2 files, 10 B)"},
		{"both images write elsewhere", func(seen *situation) {
			seen.oldFacts.Strays = stray
			seen.newFacts.Strays = stray
		}, OK, "both write to /data"},
		{"the old image wrote to no volume", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
			seen.oldFacts.Volumes = nil
		}, Skip, "the old image wrote nothing to /data, /more; add -write"},
		{"the old image wrote only elsewhere", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.oldFacts.Strays = stray
		}, Skip, "wrote nothing to /data, but to /var/db (2 files, 10 B); name the right folder with -v"},
		{"the old image wrote only elsewhere, the new one much more", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.oldFacts.Strays = strayOf("/var/db", 5*megabyte)
			seen.newFacts.Strays = strayOf("/var/db", 12*megabyte)
		}, Skip, "wrote nothing to /data, but to /var/db (1 files, 5.0 MB); name the right folder with -v"},
		{"unused volumes and data elsewhere", func(seen *situation) {
			seen.oldFacts.Volumes = nil
			seen.newFacts.Strays = stray
		}, Note, "also writes outside the volumes"},
		{"the old image wrote to one of two volumes", func(seen *situation) {
			seen.options.Volumes = []string{"/data", "/more"}
		}, OK, "both write to /data; the old image wrote nothing to /more"},
	})
}

func TestNewPlaces(t *testing.T) {
	t.Parallel()

	strays := []Stray{
		{Path: "/a", Files: 1, Bytes: kilobyte - 1},
		{Path: "/b", Files: 2, Bytes: kilobyte},
		{Path: "/c", Files: 3, Bytes: megabyte - kilobyte},
		{Path: "/d", Files: 4, Bytes: megabyte + megabyte/2},
		{Path: "/e", Tally: wrote(5)},
		{Path: "/f", Tally: wrote(6)},
	}
	listed := []string{
		"/a (1 files, 1023 B)", "/b (2 files, 1.0 KB)", "/c (3 files, 1023.0 KB)", "/d (4 files, 1.5 MB)",
	}

	for _, test := range []struct {
		name                 string
		oldStrays, newStrays []Stray
		want                 []string
	}{
		{"none", nil, nil, nil},
		{"all known", strays, strays, nil},
		{"the most that is listed", nil, strays[:4], listed},
		{"one too many", nil, strays[:5], append(slices.Clone(listed), "1 more")},
		{"two too many", nil, strays, append(slices.Clone(listed), "2 more")},
		{"known ones do not count", strays[4:], strays, listed},
	} {
		if got := newPlaces(test.oldStrays, test.newStrays); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestJudgeRecreate(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, []judgeCase{
		{"no volumes", func(seen *situation) {
			seen.options.Volumes = nil
		}, Skip, "no volumes"},
		{"neither image restarts", func(seen *situation) {
			seen.oldFacts.Restarted = false
			seen.newFacts.Restarted = false
		}, Skip, "the old image does not restart"},
		{"only the new image does not restart", func(seen *situation) {
			seen.newFacts.Restarted = false
			seen.newFacts.RestartError = "exited with code 3"
		}, Break, "after recreating the container, the new image exited with code 3"},
		{"nothing was read", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = Probe{}, Probe{}
			seen.newFacts.Read, seen.newFacts.ReadAgain = Probe{}, Probe{}
		}, Skip, "the data was not read back"},
		{"neither image keeps the data", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("")
			seen.newFacts.ReadAgain = answered("")
		}, Skip, "the old image does not keep the -write data either"},
		{"the old image cannot read again", func(seen *situation) {
			seen.oldFacts.ReadAgain = failed("42")
		}, Skip, "the old image does not keep the -write data either"},
	})
}

func TestJudgeKeptData(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, []judgeCase{
		{"the write command is missing", func(seen *situation) {
			seen.newFacts.Write = missing()
		}, Skip, "the -write or -read command is not in the new image"},
		{"the read command is missing", func(seen *situation) {
			seen.newFacts.Read = missing()
		}, Skip, "the -write or -read command is not in the new image"},
		{"the write command fails", func(seen *situation) {
			seen.newFacts.Write = failed("read-only\nmore")
			seen.newFacts.Read = failed("no table")
		}, Break, "the -write command fails on the new image: read-only"},
		{"the read command fails", func(seen *situation) {
			seen.newFacts.Read = failed("no table\nmore")
		}, Break, "the -read command fails on the new image: no table"},
		{"the read command fails without a word", func(seen *situation) {
			seen.newFacts.Read = failed("")
		}, Break, "the -read command fails on the new image: no output"},
		{"the data changed", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("\n0\nrows")
		}, Break, "DATA LOST: it was readable, then gone once the container was recreated (0)"},
		{"the data cannot be read again", func(seen *situation) {
			seen.newFacts.ReadAgain = failed("42")
		}, Break, "DATA LOST"},
		{"the data is gone without a word", func(seen *situation) {
			seen.newFacts.ReadAgain = answered(" \n")
		}, Break, "(no output)"},
		{"the new image never shows the data", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
		}, Break, "the -read command prints no data on the new image (no output), but 42 on the old one"},
		{"the new image only warns", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("no such key"), onlyWarned("no such key")
		}, Break, "prints no data on the new image (no such key), but 42 on the old one"},
		{"a warning appears after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = answeredWithWarning("42", "recovered")
		}, OK, "data survives in both"},
		{"the new image shows something else", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("0\nrows"), answered("0\nrows")
		}, Note, "each keeps what it shows, but the -read command prints 42 on the old image and 0 on the new one"},
		{"neither image shows anything", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
		}, OK, "data survives in both"},
		{"there was no write command", func(seen *situation) {
			seen.oldFacts.Write = Probe{}
			seen.newFacts.Write = Probe{}
		}, OK, "data survives in both"},
	})
}

func TestJudgeSaysWhenReadPrintedNothing(t *testing.T) {
	t.Parallel()

	const added = "; -read printed nothing, so only its exit code was compared"

	expectCases(t, checkRecreate, whenAllRead("", []judgeCase{
		{"both print nothing", func(*situation) {}, OK, "data survives in both" + added},
	}))

	expectCases(t, checkOldData, whenAllRead("", []judgeCase{
		{"both print nothing", func(*situation) {}, OK, "the new image reads data written by the old one" + added},
		{"the new image does not stop", func(seen *situation) {
			seen.result.ending = Ending{Killed: true}
		}, Note, "on its own data it stops in 0.5s" + added},
	}))
}

func TestJudgeSaysOnlyOnceThatReadPrintedNothing(t *testing.T) {
	t.Parallel()

	const (
		starts   = "the new image starts on the old data, but -read printed nothing on standard output; add -write"
		compared = "; -read printed nothing, so only its exit code was compared"
		kill     = "; it did not stop on that data and was killed after 10s; on its own data it stops in 0.5s"
	)

	for _, test := range []struct {
		name          string
		write         Probe
		killed        bool
		kept, oldData Check
	}{
		{
			"with -write", answered(""), false,
			Check{Name: checkRecreate, Status: OK, Detail: "data survives in both" + compared},
			Check{Name: checkOldData, Status: OK, Detail: "the new image reads data written by the old one" + compared},
		},
		{
			"without -write",
			Probe{},
			false,
			Check{
				Name: checkRecreate, Status: Skip,
				Detail: "both start again, but -read printed nothing on standard output; add -write",
			},
			Check{Name: checkOldData, Status: Skip, Detail: starts},
		},
		{
			"without -write, and killed on the old data",
			Probe{},
			true,
			Check{
				Name: checkRecreate, Status: Skip,
				Detail: "both start again, but -read printed nothing on standard output; add -write",
			},
			Check{Name: checkOldData, Status: Skip, Detail: starts + kill},
		},
	} {
		seen := healthy()
		whenAllRead("", []judgeCase{{change: func(*situation) {}}})[0].change(&seen)
		seen.oldFacts.Write, seen.newFacts.Write = test.write, test.write
		seen.result.ending.Killed = test.killed

		checks := seen.judge()
		for _, want := range []Check{test.kept, test.oldData} {
			if !slices.Contains(checks, want) {
				t.Errorf("%s: want %+v in %+v", test.name, want, checks)
			}
		}
	}
}

func TestJudgeDoesNotSayThatOnlyTheExitCodeWasCompared(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name   string
		output string
		change func(seen *situation)
	}{
		{"both print the data", "42", func(*situation) {}},
		{"the old image answers on standard error", "", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("42"), onlyWarned("42")
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("42"), onlyWarned("42")
			seen.result.read = onlyWarned("42")
		}},
		{"only the new image prints something", "", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("0"), answered("0")
			seen.result.read = answered("0")
		}},
		{"the new image prints something after the restart", "", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("0")
			seen.result.read = answered("0")
		}},
		{"only the new image prints nothing", "42", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
			seen.result.read = answered("")
		}},
		{"the checks are skipped", "", func(seen *situation) {
			seen.newFacts.Read, seen.result.read = missing(), missing()
		}},
		{"there was no read command", "", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = Probe{}, Probe{}
			seen.newFacts.Read, seen.newFacts.ReadAgain = Probe{}, Probe{}
			seen.result.read = Probe{}
		}},
		{"the read command fails without a word", "", func(seen *situation) {
			seen.newFacts.Read, seen.result.read = failed(""), failed("")
		}},
		{"the write command fails", "", func(seen *situation) {
			seen.newFacts.Write, seen.newFacts.WriteAgain = failed("read-only"), answered("")
			seen.result.write = failed("read-only")
		}},
		{"the new image became ready, then exited", "", func(seen *situation) {
			seen.newFacts.Restarted, seen.newFacts.RestartError = false, "became ready, then exited with code 1"
			seen.result.startError = "became ready, then exited with code 1; last log lines:\ncannot save"
		}},
		{"the new image does not start again", "", func(seen *situation) {
			seen.newFacts.Restarted, seen.newFacts.ReadAgain = false, Probe{}
			seen.result = upgrade{ran: true, startError: "exited"}
		}},
	} {
		seen := healthy()
		whenAllRead(test.output, []judgeCase{{change: test.change}})[0].change(&seen)

		for _, check := range seen.judge() {
			if strings.Contains(check.Detail, "exit code was compared") {
				t.Errorf("%s: %+v", test.name, check)
			}
		}
	}
}

func TestJudgeDataFromTheOldImage(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, []judgeCase{
		{"there was no data", func(seen *situation) {
			seen.result = upgrade{}
		}, Skip, "the old image left no data to try"},
		{"the new image does not start on it", func(seen *situation) {
			seen.result = upgrade{ran: true, startError: "exited with code 1"}
		}, Break, "on data written by the old image, the new image exited with code 1"},
		{"nothing was read", func(seen *situation) {
			seen.result.read = Probe{}
		}, Skip, "the new image starts on the old data, but it was not read back"},
		{"the read command is missing", func(seen *situation) {
			seen.result.read = missing()
		}, Skip, "the -read command is not in the new image"},
		{"the read command fails", func(seen *situation) {
			seen.result.read = failed("42")
		}, Break, "does not see data written by the old one (42)"},
		{"the new image reads something else", func(seen *situation) {
			seen.result.read = answered("0\nrows")
		}, Break, "does not see data written by the old one (0)"},
		{"the new image reads the same and warns", func(seen *situation) {
			seen.result.read = answeredWithWarning("42", "collation changed\nHINT")
		}, Note, "the new image reads data written by the old one, but also prints: collation changed"},
		{"both images warn", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("42", "deprecated")
			seen.oldFacts.ReadAgain = seen.oldFacts.Read
			seen.result.read = answeredWithWarning("42", "deprecated")
		}, OK, "the new image reads data written by the old one"},
		{"the new image warns and reads something else", func(seen *situation) {
			seen.result.read = answeredWithWarning("0", "collation changed")
		}, Break, "does not see data written by the old one (0)"},
		{"the new image only warns", func(seen *situation) {
			seen.result.read = onlyWarned("no such key")
		}, Break, "does not see data written by the old one (no such key)"},
		{"the old image answers on standard error, the new one differs", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("42"), onlyWarned("42")
			seen.result.read = onlyWarned("0")
		}, Note, "-read prints nothing on standard output and 0 on standard error; " +
			"this line of the old answer is missing: 42"},
		{"the new image reads nothing", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "does not see data written by the old one (no output)"},
	})
}

func TestJudgeOldDataInAnotherOrder(t *testing.T) {
	t.Parallel()

	const inAnotherOrder = "reads data written by the old one, but prints its lines in another order"

	expectCases(t, checkOldData, whenAllRead("a\nb\nc", []judgeCase{
		{"another order", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
		}, Note, inAnotherOrder},
		{"another order and a new warning", func(seen *situation) {
			seen.result.read = answeredWithWarning("c\nb\na", "collation changed\nHINT")
		}, Note, inAnotherOrder + "; it also prints: collation changed"},
		{"another order and a known warning", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("a\nb\nc", "deprecated")
			seen.result.read = answeredWithWarning("c\nb\na", "deprecated")
		}, Note, inAnotherOrder},
		{"another order on standard error alone", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("a\nb\nc"), onlyWarned("a\nb\nc")
			seen.result.read = onlyWarned("c\nb\na")
		}, Note, inAnotherOrder},
		{"indented lines in another order", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\n  b\n  c"), answered("a\n  b\n  c")
			seen.result.read = answered("c\n  b\n  a")
		}, Note, inAnotherOrder},
		{"only the indent changed", func(seen *situation) {
			seen.result.read = answered("a\n  b\nc")
		}, Note, "but prints its lines with other white space around them"},
		{"the old image changes its own order", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na\nc")
		}, OK, "the new image reads data written by the old one"},
		{"another order, but killed when it stops", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.result.ending = Ending{Killed: true}
		}, Note, inAnotherOrder + "; it did not stop on that data and was killed after 10s"},
		{"another order, but the command fails", func(seen *situation) {
			seen.result.read = failed("c\nb\na")
		}, Break, "does not see data written by the old one (c)"},
		{"another order, but the data is not writable", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.newFacts.FilesAtReady = map[string]engine.File{"/data/value": fileOf(999, 0o600, readyAt-1)}
			seen.newFacts.Files = map[string]engine.File{"/data/value": fileOf(999, 0o600, readyAt)}
			seen.result.files = map[string]engine.File{"/data/value": fileOf(0, 0o600, 1)}
		}, Break, "cannot write to /data/value"},
		{"another order, but the write command fails", func(seen *situation) {
			seen.result.read = answered("c\nb\na")
			seen.newFacts.WriteAgain = answered("")
			seen.result.write = failed("read-only")
		}, Break, "the -write command fails on data written by the old image"},
	}))
}

func TestJudgeAnotherOrderShowsOnlyNewWarnings(t *testing.T) {
	t.Parallel()

	const want = "the new image reads data written by the old one, but prints its lines in another order"

	for _, test := range []struct {
		name             string
		oldRead, newRead Probe
	}{
		{"both warn", answeredWithWarning("a\nb", "deprecated"), answeredWithWarning("b\na", "deprecated")},
		{"the answer is on standard error", onlyWarned("a\nb"), onlyWarned("b\na")},
	} {
		seen := healthy()
		seen.oldFacts.Read, seen.oldFacts.ReadAgain, seen.result.read = test.oldRead, test.oldRead, test.newRead

		got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
		if got.Status != Note || got.Detail != want {
			t.Errorf("%s: got %+v, want a note that says only %q", test.name, got, want)
		}
	}
}

func TestJudgeANewWarningOnOldData(t *testing.T) {
	t.Parallel()

	const reads = "the new image reads data written by the old one"

	warned := answeredWithWarning("a\nb", "collation changed\nHINT")

	for _, test := range []struct {
		name                string
		change              func(seen *situation)
		byDefault, withFlag Status
		detail              string
	}{
		{"no warning", func(*situation) {}, OK, OK, reads},
		{"a new warning", func(seen *situation) {
			seen.result.read = warned
		}, Note, Break, reads + ", but also prints: collation changed"},
		{"a new warning and another order", func(seen *situation) {
			seen.result.read = answeredWithWarning("b\na", "collation changed\nHINT")
		}, Note, Break, reads + ", but prints its lines in another order; it also prints: collation changed"},
		{"another order alone", func(seen *situation) {
			seen.result.read = answered("b\na")
		}, Note, Note, reads + ", but prints its lines in another order"},
		{"a known warning", func(seen *situation) {
			seen.oldFacts.Read, seen.result.read = warned, warned
		}, OK, OK, reads},
		{"a known warning and another order", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("b\na", "collation changed\nHINT")
			seen.result.read = warned
		}, Note, Note, reads + ", but prints its lines in another order"},
		{"a new warning, then killed when it stops", func(seen *situation) {
			seen.result.read, seen.result.ending = warned, Ending{Killed: true}
		}, Note, Break, reads + ", but also prints: collation changed; " +
			"it did not stop on that data and was killed after 10s; on its own data it stops in 0.5s"},
		{"no warning, but killed when it stops", func(seen *situation) {
			seen.result.ending = Ending{Killed: true}
		}, Note, Note, reads + ", but did not stop on it and was killed after 10s; on its own data it stops in 0.5s"},
		{"a new warning, and the write command fails", func(seen *situation) {
			seen.result.read, seen.result.write = warned, failed("read-only")
			seen.newFacts.WriteAgain = answered("")
		}, Break, Break, "the -write command fails on data written by the old image, " +
			"but not on the new image's own data: read-only"},
		{"a new warning, but the old image does not keep its data", func(seen *situation) {
			seen.oldFacts.ReadAgain, seen.result.read = answered("c"), warned
		}, Skip, Skip, "the old image does not read the same from its own data either; " +
			"if it stores data under its host name, set one with -hostname"},
	} {
		for failOnWarning, want := range map[bool]Status{false: test.byDefault, true: test.withFlag} {
			seen := healthy()
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\nb"), answered("a\nb")
			seen.result.read = answered("a\nb")
			seen.options.FailOnWarning = failOnWarning
			test.change(&seen)

			got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
			if got.Status != want || got.Detail != test.detail {
				t.Errorf("%s, FailOnWarning %t: got %+v, want %s %q", test.name, failOnWarning, got, want, test.detail)
			}
		}
	}
}

func TestFailOnWarningLooksForAWarningThatTheOldImageNeverPrinted(t *testing.T) {
	t.Parallel()

	const alsoPrints = "the new image reads data written by the old one, but also prints: "

	for _, test := range []struct {
		name                           string
		oldRead, oldReadAgain, newRead string
		withFlag                       Status
		byDefaultNames, withFlagNames  string
	}{
		{"known from the restart of the old image", "", "recovered", "recovered", Note, "recovered", "recovered"},
		{"one of two known warnings", "one\ntwo", "one\ntwo", "one", Note, "one", "one"},
		{"known warnings in another order", "one\ntwo", "one\ntwo", "two\none", Note, "two", "two"},
		{"a known warning more often", "one\ntwo", "one\ntwo", "one\ntwo\none\ntwo\none", Note, "one", "one"},
		{"known, with other white space", "one\n  two", "one\n  two", "two\n\n  one", Note, "two", "two"},
		{"a new warning after a known one", "one", "one", "one\nindex damaged", Break, "one", "index damaged"},
		{
			"a new warning after one from the restart", "", "recovered", "recovered\nindex damaged\nHINT",
			Break, "recovered", "index damaged",
		},
	} {
		for failOnWarning, want := range map[bool]Check{
			false: {Name: checkOldData, Status: Note, Detail: alsoPrints + test.byDefaultNames},
			true:  {Name: checkOldData, Status: test.withFlag, Detail: alsoPrints + test.withFlagNames},
		} {
			seen := healthy()
			seen.oldFacts.Read = answeredWithWarning("42", test.oldRead)
			seen.oldFacts.ReadAgain = answeredWithWarning("42", test.oldReadAgain)
			seen.result.read = answeredWithWarning("42", test.newRead)
			seen.options.FailOnWarning = failOnWarning

			got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
			if got != want {
				t.Errorf("%s, FailOnWarning %t: got %+v, want %+v", test.name, failOnWarning, got, want)
			}
		}
	}
}

type flagCase struct {
	name                           string
	oldRead, oldReadAgain, newRead Probe
	byDefault, withFlag            Check
}

func flagCasesWithoutAnAnswer() []flagCase {
	const (
		reads    = "the new image reads data written by the old one"
		onData   = "on data written by the old image, "
		noOutput = onData + "-read prints nothing on standard output"
		onlyNew  = onData + "the -read command prints index damaged on the new image, but nothing on the old one"
		more     = noOutput + "; on standard error it also prints: index damaged"
		gone     = "; this line of the old answer is missing: gone"
	)

	return []flagCase{
		{
			"nothing at all", answered(""), answered(""), answered(""),
			Check{Status: OK, Detail: reads + "; -read printed nothing, so only its exit code was compared"},
			Check{Status: OK, Detail: reads + "; -read printed nothing, so only its exit code was compared"},
		},
		{
			"only the new image warns", answered(""), answered(""), onlyWarned("index damaged"),
			Check{Status: Note, Detail: onlyNew},
			Check{Status: Break, Detail: onlyNew},
		},
		{
			"the new image warns more", onlyWarned("one"), onlyWarned("one"), onlyWarned("one\nindex damaged"),
			Check{Status: Note, Detail: more},
			Check{Status: Break, Detail: more},
		},
		{
			"a new warning replaces one", onlyWarned("one\ngone"), onlyWarned("one\ngone"),
			onlyWarned("one\nindex damaged"),
			Check{Status: Note, Detail: noOutput + " and one on standard error" + gone},
			Check{Status: Break, Detail: noOutput + " and index damaged on standard error" + gone},
		},
		{
			"a warning is gone", onlyWarned("one\ngone"), onlyWarned("one\ngone"), onlyWarned("one"),
			Check{Status: Note, Detail: noOutput + " and one on standard error" + gone},
			Check{Status: Break, Detail: noOutput + " and one on standard error" + gone},
		},
		{
			"the old image warns only after a restart",
			answered(""), onlyWarned("recovered"), onlyWarned("index damaged"),
			Check{Status: Skip, Detail: "the old image does not read the same from its own data either; " +
				"if it stores data under its host name, set one with -hostname"},
			Check{Status: Skip, Detail: "the old image does not read the same from its own data either; " +
				"if it stores data under its host name, set one with -hostname"},
		},
	}
}

func TestFailOnWarningWhenReadPrintsNoAnswer(t *testing.T) {
	t.Parallel()

	for _, test := range flagCasesWithoutAnAnswer() {
		for failOnWarning, want := range map[bool]Check{false: test.byDefault, true: test.withFlag} {
			seen := healthy()
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = test.oldRead, test.oldReadAgain
			seen.result.read = test.newRead
			seen.options.FailOnWarning = failOnWarning
			want.Name = checkOldData

			if got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options); got != want {
				t.Errorf("%s, FailOnWarning %t: got %+v, want %+v", test.name, failOnWarning, got, want)
			}
		}
	}
}

func TestJudgeKeptDataIgnoresFailOnWarning(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, []judgeCase{
		{"the new image warns on its own data", func(seen *situation) {
			seen.options.FailOnWarning = true
			seen.newFacts.Read = answeredWithWarning("42", "deprecated")
			seen.newFacts.ReadAgain = answeredWithWarning("42", "recovered")
		}, OK, "data survives in both"},
	})
}

func TestJudgeOldDataWithOtherLines(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, whenAllRead("a\nb\nc", []judgeCase{
		{"a line is missing", func(seen *situation) {
			seen.result.read = answered("c\na")
		}, Break, "does not see data written by the old one (c); this line of the old answer is missing: b"},
		{"one value changed", func(seen *situation) {
			seen.result.read = answered("a\nb\nd")
		}, Break, "does not see data written by the old one (a); this line of the old answer is missing: c"},
		{"one of two equal lines is lost", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\nb\na"), answered("a\nb\na")
			seen.result.read = answered("b\na")
		}, Break, "(b); it prints this line of the old answer less often, 1 instead of 2 times: a"},
		{"an equal line replaces another one", func(seen *situation) {
			seen.result.read = answered("a\nb\nb")
		}, Break, "this line of the old answer is missing: c"},
		{"an empty line is missing", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("a\n\nb"), answered("a\n\nb")
			seen.result.read = answered("a\nb")
		}, Break, "this line of the old answer is missing: (an empty line)"},
		{"no output", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "(no output); these lines of the old answer are missing: a | b | c"},
		{"a line too many", func(seen *situation) {
			seen.result.read = answered("d\na\nb\nc")
		}, Break, "prints all data written by the old image, but also more than the old one did: d"},
		{"a line twice", func(seen *situation) {
			seen.result.read = answered("a\nb\nc\nb")
		}, Break, "prints all data written by the old image, but also more than the old one did: b"},
		{"only the new image prints something", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
		}, Break, "on data written by the old image, " +
			"the -read command prints a on the new image, but nothing on the old one"},
		{"only the new image prints something, a warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered(""), answered("")
			seen.result.read = onlyWarned("no such key\nHINT")
		}, Note, "the -read command prints no such key on the new image, but nothing on the old one"},
	}))
}

type stderrCase struct {
	name             string
	oldRead, newRead Probe
	kept, oldData    Check
	keptNoWrite      Check
	oldDataNoWrite   Check
	flagBreaks       bool
}

type stderrRun struct {
	write, killed, failOnWarning bool
}

func stderrCases() []stderrCase {
	const (
		onData   = "on data written by the old image, "
		noOutput = onData + "-read prints nothing on standard output"
		notRead  = "the new image starts on the old data, but -read printed nothing on standard output; add -write"
		notKept  = "both start again, but -read printed nothing on standard output; add -write"
	)

	silent := answered("")
	keptGone := Check{Status: Break, Detail: "the -read command prints no data on the new image (no output), " +
		"but w1 on the old one"}
	dataGone := Check{Status: Break, Detail: "the new image starts but does not see data written by the old one " +
		"(no output); this line of the old answer is missing: w1"}

	return []stderrCase{
		{
			"only the new image warns", silent, onlyWarned("deprecated\nHINT"),
			Check{Status: Note, Detail: "each keeps what it shows, but the -read command prints " +
				"no output on the old image and deprecated on the new one"},
			Check{Status: Note, Detail: onData + "the -read command prints deprecated on the new image, " +
				"but nothing on the old one"},
			Check{Status: Skip, Detail: notKept},
			Check{Status: Skip, Detail: notRead},
			true,
		},
		{
			"each prints another warning", onlyWarned("w1"), onlyWarned("w2"),
			Check{Status: Note, Detail: "each keeps what it shows, but the -read command prints " +
				"w1 on the old image and w2 on the new one; " +
				"this line of the old answer is missing: w1"},
			Check{Status: Note, Detail: noOutput + " and w2 on standard error; " +
				"this line of the old answer is missing: w1"},
			Check{Status: Skip, Detail: notKept + "; this line of the old answer is missing: w1"},
			Check{Status: Skip, Detail: notRead + "; this line of the old answer is missing: w1"},
			true,
		},
		{
			"a line comes less often", onlyWarned(strings.Repeat("w1\n", 2)), onlyWarned("w1"),
			Check{Status: Note, Detail: "each keeps what it shows, but the -read command prints " +
				"w1 on the old image and w1 on the new one; " +
				"it prints this line of the old answer less often, 1 instead of 2 times: w1"},
			Check{Status: Note, Detail: noOutput + " and w1 on standard error; " +
				"it prints this line of the old answer less often, 1 instead of 2 times: w1"},
			Check{Status: Skip, Detail: notKept +
				"; it prints this line of the old answer less often, 1 instead of 2 times: w1"},
			Check{Status: Skip, Detail: notRead +
				"; it prints this line of the old answer less often, 1 instead of 2 times: w1"},
			true,
		},
		{
			"the new image prints one line more", onlyWarned("w1"), onlyWarned("w1\nw2"),
			Check{Status: Note, Detail: "each keeps what it shows, but the -read command prints " +
				"w1 on the old image and w1 on the new one"},
			Check{Status: Note, Detail: noOutput + "; on standard error it also prints: w2"},
			Check{Status: Skip, Detail: notKept},
			Check{Status: Skip, Detail: notRead},
			true,
		},
		{"the whole answer is gone", onlyWarned("w1"), silent, keptGone, dataGone, keptGone, dataGone, false},
	}
}

func (test stderrCase) judge(run stderrRun) []Check {
	seen := healthy()
	seen.options.FailOnWarning = run.failOnWarning
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = test.oldRead, test.oldRead
	seen.newFacts.Read, seen.newFacts.ReadAgain = test.newRead, test.newRead
	seen.result.read, seen.result.ending.Killed = test.newRead, run.killed

	if !run.write {
		seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}
	}

	return seen.judge()
}

func (test stderrCase) wanted(run stderrRun) []Check {
	const kill = "; it did not stop on that data and was killed after 10s; on its own data it stops in 0.5s"

	kept, oldData := test.kept, test.oldData
	if !run.write {
		kept, oldData = test.keptNoWrite, test.oldDataNoWrite
	}

	if run.killed && oldData.Status != Break {
		oldData.Detail += kill
	}

	if run.failOnWarning && test.flagBreaks && oldData.Status == Note {
		oldData.Status = Break
	}

	kept.Name, oldData.Name = checkRecreate, checkOldData

	return []Check{kept, oldData}
}

func (test stderrCase) expect(t *testing.T, run stderrRun) {
	t.Helper()

	report := Report{Checks: test.judge(run)}

	var unchecked []string

	for _, want := range test.wanted(run) {
		if !slices.Contains(report.Checks, want) {
			t.Errorf("%s, %+v: want %+v in %+v", test.name, run, want, report.Checks)
		}

		if want.Status == Skip {
			unchecked = append(unchecked, want.Name)
		}
	}

	if got := report.Unchecked([]string{checkRecreate, checkOldData}); !slices.Equal(got, unchecked) {
		t.Errorf("%s, %+v: -require finds %q, want %q", test.name, run, got, unchecked)
	}
}

func TestJudgeAnswersOnStandardErrorAlone(t *testing.T) {
	t.Parallel()

	for _, test := range stderrCases() {
		for _, write := range []bool{true, false} {
			for _, killed := range []bool{false, true} {
				test.expect(t, stderrRun{write: write, killed: killed})
				test.expect(t, stderrRun{write: write, killed: killed, failOnWarning: true})
			}
		}
	}
}

func TestJudgeSaysWhatChangedAfterTheContainerWasRecreated(t *testing.T) {
	t.Parallel()

	const (
		lost  = "DATA LOST: it was readable, then gone once the container was recreated ("
		also  = "after the container was recreated, the -read command prints every line it printed before, and also: "
		first = "the -read command prints nothing at first, and x once the container was recreated"
		onOut = "after the container was recreated, the -read command prints on standard output " +
			"every line it printed there before, and also: "
		other = "the -read command printed nothing on standard output before the container was recreated, " +
			"and other lines afterwards: w2; "
		gone = other + "this line of the first answer is missing: w1"
	)

	for _, test := range []struct {
		name        string
		read, again Probe
		detail      string
	}{
		{"a line more", answered("a"), answered("a\nb"), onOut + "b"},
		{"the same line more often", answered("a"), answered("a\na"), onOut + "a"},
		{"another warning more", onlyWarned("w1"), onlyWarned("w1\nw2"), also + "w2"},
		{"nothing at first", answered(""), answered("x"), first},
		{"a warning only afterwards", answered(""), onlyWarned("x"), first},
		{"another warning", onlyWarned("w1"), onlyWarned("w2"), gone},
		{"an answer replaces a warning", onlyWarned("w1"), answered("w2"), gone},
		{
			"a warning comes less often", onlyWarned(strings.Repeat("w1\n", 2)), onlyWarned("w1\nw2"),
			other + "it prints this line of the first answer less often, 1 instead of 2 times: w1",
		},
		{"a failing read with another warning", onlyWarned("w1"), failed("w2"), lost + "w2)"},
		{"another value", answered("42"), answered("0"), lost + "0)"},
		{"a line is gone and another one comes", answered("a\nb"), answered("a\nc"), lost + "a)"},
		{"no answer", answered("42"), answered(""), lost + "no output)"},
		{"only a warning is left", answered("42"), onlyWarned("w1"), lost + "w1)"},
		{"the whole answer on standard error is gone", onlyWarned("w1"), answered(""), lost + "no output)"},
		{"a line of standard error is gone", onlyWarned("w1\nw2"), onlyWarned("w1"), lost + "w1)"},
		{"the command fails", answered("a"), failed("a\nb"), lost + "b)"},
	} {
		seen := healthy()
		seen.newFacts.Read, seen.newFacts.ReadAgain = test.read, test.again

		got := judgeRecreate(seen.oldFacts, seen.newFacts, seen.options)
		if want := (Check{Name: checkRecreate, Status: Break, Detail: test.detail}); got != want {
			t.Errorf("%s: got %+v, want %+v", test.name, got, want)
		}
	}
}

func TestJudgeNamesWriteOnlyWhenItWasGiven(t *testing.T) {
	t.Parallel()

	const advice = "; if it stores data under its host name, set one with -hostname"

	for _, test := range []struct {
		write  Probe
		detail string
	}{
		{answered(""), "the old image does not keep the -write data either" + advice},
		{Probe{}, "the old image does not read the same from its own data either" + advice},
	} {
		seen := healthy()
		seen.oldFacts.Write, seen.oldFacts.ReadAgain = test.write, answered("0")

		got := judgeRecreate(seen.oldFacts, seen.newFacts, seen.options)
		if want := (Check{Name: checkRecreate, Status: Skip, Detail: test.detail}); got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
}

func TestJudgeNamesSeveralMissingLines(t *testing.T) {
	t.Parallel()

	const (
		noOutput = "on data written by the old image, -read prints nothing on standard output and "
		notRead  = "the new image starts on the old data, but -read printed nothing on standard output; add -write; "
		keeps    = "each keeps what it shows, but the -read command prints "
		kept     = "both start again, but -read printed nothing on standard output; add -write; "
		twice    = "these lines of the old answer are missing: version 7 | 42"
		many     = "these lines of the old answer are missing: a | b | c | d | 2 more"
		often    = "these lines of the old answer are missing or come less often: a (1 instead of 2 times) | b"
	)

	long := strings.Repeat("x", 99) + "yz"

	for _, test := range []struct {
		name, oldOutput, newOutput, loss, first string
	}{
		{
			"two equal lines", strings.Repeat("w1\n", 2), "w2",
			"this line of the old answer is missing: w1", "w1 on the old image and w2",
		},
		{"two", "version 7\n42", "version 8\n0", twice, "version 7 on the old image and version 8"},
		{"more than four", "a\nb\nc\nd\ne\nf", "z", many, "a on the old image and z"},
		{"one less often and one gone", strings.Repeat("a\n", 2) + "b", "a", often, "a on the old image and a"},
		{
			"a long line", long + "\n42", "0",
			"these lines of the old answer are missing: " + long[:100] + "... | 42",
			long + " on the old image and 0",
		},
	} {
		for _, write := range []bool{true, false} {
			seen := healthy()
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned(test.oldOutput), onlyWarned(test.oldOutput)
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned(test.newOutput), onlyWarned(test.newOutput)
			seen.result.read = onlyWarned(test.newOutput)

			recreate := Check{checkRecreate, Note, keeps + test.first + " on the new one; " + test.loss, false}
			oldData := Check{checkOldData, Note, noOutput + firstLine(test.newOutput) + " on standard error; " +
				test.loss, false}

			if !write {
				seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}
				recreate.Status, recreate.Detail = Skip, kept+test.loss
				oldData.Status, oldData.Detail = Skip, notRead+test.loss
			}

			checks := seen.judge()
			for _, want := range []Check{recreate, oldData} {
				if !slices.Contains(checks, want) {
					t.Errorf("%s, -write %t: want %+v in %+v", test.name, write, want, checks)
				}
			}
		}
	}
}

func TestJudgeMasksALineBeforeItIsCut(t *testing.T) {
	t.Parallel()

	const secret = "hunter2-hunter2"

	line := strings.Repeat("x", 95) + secret
	cut := strings.Repeat("x", 95) + masked

	for answer, want := range map[string]string{
		line:          "this line of the old answer is missing: " + cut,
		line + "\n42": "these lines of the old answer are missing: " + cut + " | 42",
	} {
		seen := healthy()
		seen.options.Env = []string{"PASSWORD=" + secret}
		seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned(answer), onlyWarned(answer)
		seen.result.read = onlyWarned("0")

		got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
		if !strings.HasSuffix(got.Detail, "; "+want) {
			t.Errorf("got %+v, want %q", got, want)
		}
	}
}

func TestFailOnWarningNamesTheNewLineNotTheExtraOne(t *testing.T) {
	t.Parallel()

	const also = "on data written by the old image, -read prints nothing on standard output; " +
		"on standard error it also prints: "

	for failOnWarning, want := range map[bool]Check{
		false: {Name: checkOldData, Status: Note, Detail: also + "w1"},
		true:  {Name: checkOldData, Status: Break, Detail: also + "w2"},
	} {
		seen := healthy()
		seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("w1"), onlyWarned("w1")
		seen.result.read = onlyWarned(strings.Repeat("w1\n", 2) + "w2")
		seen.options.FailOnWarning = failOnWarning

		if got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options); got != want {
			t.Errorf("FailOnWarning %t: got %+v, want %+v", failOnWarning, got, want)
		}
	}
}

type lostCase struct {
	name, oldOutput, newOutput     string
	byDefault, withFlag            Status
	detail, withFlagDetail, unread string
}

func lostCases() []lostCase {
	const (
		reads    = "the new image reads data written by the old one"
		noOutput = "on data written by the old image, -read prints nothing on standard output and "
		notRead  = "the new image starts on the old data, but -read printed nothing on standard output; add -write"
		gone     = " on standard error; this line of the old answer is missing: 42"
		less     = "it prints this line of the old answer less often, 1 instead of 2 times: 42"

		more = "on data written by the old image, -read prints nothing on standard output; " +
			"on standard error it also prints: w1"
		reordered = reads + ", but prints its lines in another order"
	)

	answer := "warning\n42"
	twice := strings.Repeat("42\n", 2)

	return []lostCase{
		{
			"the same warning, and the answer is gone", answer, "warning", Note, Break,
			noOutput + "warning" + gone, noOutput + "warning" + gone,
			notRead + "; this line of the old answer is missing: 42",
		},
		{
			"an error line in place of the answer", answer, "warning\nERR", Note, Break,
			noOutput + "warning" + gone, noOutput + "ERR" + gone,
			notRead + "; this line of the old answer is missing: 42",
		},
		{
			"printed fewer times", twice, "42", Note, Break,
			noOutput + "42 on standard error; " + less, noOutput + "42 on standard error; " + less,
			notRead + "; " + less,
		},
		{"the same answer", answer, answer, OK, OK, reads, reads, notRead},
		{"a line comes more often", "w1", strings.Repeat("w1\n", 2), Note, Note, more, more, notRead},
		{"the lines in another order", "w1\nw2", "w2\nw1", Note, Note, reordered, reordered, notRead},
	}
}

func (test lostCase) expect(t *testing.T, failOnWarning, write bool) {
	t.Helper()

	seen := healthy()
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned(test.oldOutput), onlyWarned(test.oldOutput)
	seen.result.read = onlyWarned(test.newOutput)
	seen.options.FailOnWarning = failOnWarning

	want := Check{Name: checkOldData, Status: test.byDefault, Detail: test.detail}
	if failOnWarning {
		want.Status, want.Detail = test.withFlag, test.withFlagDetail
	}

	if !write {
		seen.oldFacts.Write = Probe{}
		want.Status, want.Detail = Skip, test.unread
	}

	if got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options); got != want {
		t.Errorf("%s, flag %t, -write %t: got %+v, want %+v", test.name, failOnWarning, write, got, want)
	}
}

func TestFailOnWarningBreaksOnALineLostOnStandardError(t *testing.T) {
	t.Parallel()

	for _, test := range lostCases() {
		for _, write := range []bool{true, false} {
			test.expect(t, false, write)
			test.expect(t, true, write)
		}
	}
}

func TestJudgeKeptDataInAnotherOrder(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, whenAllRead("a\nb\nc", []judgeCase{
		{"the new image has another order", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("c\nb\na"), answered("c\nb\na")
		}, Note, "data survives in both, but the new image prints the lines of the old one in another order"},
		{"the new image changes its own order", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("c\nb\na")
		}, Note, "data survives in both, but the new image prints its lines in another order " +
			"after the container is recreated"},
		{"the new image shows something else and changes its order", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("0\nrows"), answered("rows\n0")
		}, Note, "prints a on the old image and 0 on the new one; " +
			"the new image prints its lines in another order after the container is recreated"},
		{"the old image changes its own order", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na\nc")
		}, OK, "data survives in both"},
		{"the new image loses a line and changes its order", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("c\na")
		}, Break, "DATA LOST: it was readable, then gone once the container was recreated (c)"},
		{"the new image loses one of two equal lines", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("a\nb\na"), answered("b\na")
		}, Break, "DATA LOST"},
		{"the old image loses a line", func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("b\na")
		}, Skip, "the old image does not keep the -write data either"},
	}))
}

func withoutWriteCommand(cases []judgeCase) []judgeCase {
	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}

			test.change(seen)
		}
	}

	return cases
}

func TestJudgeKeptDataWithoutAWriteCommand(t *testing.T) {
	t.Parallel()

	expectCases(t, checkRecreate, withoutWriteCommand(whenAllRead("", []judgeCase{
		{
			"both print nothing", func(*situation) {}, Skip,
			"both start again, but -read printed nothing on standard output; add -write",
		},
		{"both print the same", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("42"), answered("42")
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("42"), answered("42")
		}, OK, "data survives in both"},
		{"both print only the same warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
		}, Skip, "-read printed nothing on standard output; add -write"},
		{"both print the same and a warning", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("42", "insecure")
			seen.oldFacts.ReadAgain = seen.oldFacts.Read
			seen.newFacts.Read, seen.newFacts.ReadAgain = seen.oldFacts.Read, seen.oldFacts.Read
		}, OK, "data survives in both"},
		{"each prints only another warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
			seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("deprecated"), onlyWarned("deprecated")
		}, Skip, "-read printed nothing on standard output; add -write; " +
			"this line of the old answer is missing: insecure"},
		{"both warn, and the new image does not restart", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
			seen.newFacts.Read = onlyWarned("insecure")
			seen.newFacts.Restarted, seen.newFacts.RestartError = false, "exited with code 3"
		}, Break, "after recreating the container, the new image exited with code 3"},
		{"only the old image prints something", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("42"), answered("42")
		}, Break, "the -read command prints no data on the new image (no output), but 42 on the old one"},
		{"only the new image prints something", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered("42"), answered("42")
		}, Note, "prints no output on the old image and 42 on the new one"},
		{"only the new image prints something, then loses it", func(seen *situation) {
			seen.newFacts.Read = answered("42")
		}, Break, "DATA LOST"},
		{"the read command fails without a word", func(seen *situation) {
			seen.newFacts.Read = failed("")
		}, Break, "the -read command fails on the new image"},
		{"the read command fails once the container is recreated", func(seen *situation) {
			seen.newFacts.ReadAgain = failed("")
		}, Break, "DATA LOST"},
		{"the new image does not restart", func(seen *situation) {
			seen.newFacts.Restarted, seen.newFacts.RestartError = false, "exited with code 3"
		}, Break, "after recreating the container, the new image exited with code 3"},
	})))
}

func TestJudgeOldDataWithoutAWriteCommand(t *testing.T) {
	t.Parallel()

	const notChecked = "the new image starts on the old data, " +
		"but -read printed nothing on standard output; add -write"

	expectCases(t, checkOldData, withoutWriteCommand(whenAllRead("", []judgeCase{
		{"both print nothing", func(*situation) {}, Skip, notChecked},
		{"both print nothing, and the new image is killed when it stops", func(seen *situation) {
			seen.result.ending = Ending{Killed: true}
		}, Skip, notChecked + "; it did not stop on that data and was killed after 10s; " +
			"on its own data it stops in 0.5s"},
		{"both print nothing, and the new image starts only on the old data", func(seen *situation) {
			seen.newFacts = Facts{StartError: "exited with code 1"}
		}, Skip, notChecked},
		{"both print the same", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("42"), answered("42")
			seen.result.read = answered("42")
		}, OK, "the new image reads data written by the old one"},
		{"both print only the same warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
			seen.result.read = onlyWarned("insecure")
		}, Skip, notChecked},
		{"both print the same and a warning", func(seen *situation) {
			seen.oldFacts.Read = answeredWithWarning("42", "insecure")
			seen.oldFacts.ReadAgain, seen.result.read = seen.oldFacts.Read, seen.oldFacts.Read
		}, OK, "the new image reads data written by the old one"},
		{"each prints only another warning", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("insecure")
			seen.result.read = onlyWarned("deprecated")
		}, Skip, notChecked + "; this line of the old answer is missing: insecure"},
		{"only the old image prints something", func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = answered("42"), answered("42")
		}, Break, "does not see data written by the old one (no output)"},
		{"only the new image prints something", func(seen *situation) {
			seen.result.read = answered("42")
		}, Break, "the -read command prints 42 on the new image, but nothing on the old one"},
		{"the read command fails without a word", func(seen *situation) {
			seen.result.read = failed("")
		}, Break, "does not see data written by the old one (no output)"},
		{"the new image does not start on it", func(seen *situation) {
			seen.result = upgrade{ran: true, startError: "exited with code 1"}
		}, Break, "on data written by the old image, the new image exited with code 1"},
		{"the data is not writable", func(seen *situation) {
			seen.newFacts.FilesAtReady = map[string]engine.File{"/data/value": fileOf(999, 0o600, readyAt-1)}
			seen.newFacts.Files = map[string]engine.File{"/data/value": fileOf(999, 0o600, readyAt)}
			seen.result.files = map[string]engine.File{"/data/value": fileOf(0, 0o600, 1)}
		}, Break, "cannot write to /data/value"},
	})))
}

func TestJudgeDoesNotSayThatTheOldImageWasKilled(t *testing.T) {
	t.Parallel()

	const want = "the old image does not read the same from its own data either"

	seen := healthy()
	seen.options.Hostname = "db"
	seen.oldFacts.Write = Probe{}
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("insecure"), onlyWarned("deprecated")
	seen.result.read, seen.result.ending = onlyWarned("insecure"), Ending{Killed: true}

	got := judgeOldData(seen.oldFacts, seen.newFacts, seen.result, seen.options)
	if got.Status != Skip || got.Detail != want {
		t.Errorf("got %+v, want a skip that says only %q", got, want)
	}
}

func TestJudgeHealth(t *testing.T) {
	t.Parallel()

	expectCases(t, checkHealth, []judgeCase{
		{"the command fails on the new image", func(seen *situation) {
			seen.newFacts.Health = failed("refused\nmore")
		}, Break, "works on the old image, fails on the new one: refused"},
		{"the command is missing in the new image", func(seen *situation) {
			seen.newFacts.Health = missing()
		}, Break, "fails on the new one: not found"},
		{"the command works and the built-in one is gone", func(seen *situation) {
			seen.oldFacts.HasHealthcheck = true
		}, OK, "works on both"},
		{"the built-in one is gone", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
			seen.oldFacts.HasHealthcheck = true
		}, Note, "the old image has a built-in HEALTHCHECK, the new one has none"},
		{"both have a built-in one", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
			seen.oldFacts.HasHealthcheck, seen.newFacts.HasHealthcheck = true, true
		}, Skip, "add -health"},
		{"there is nothing to run", func(seen *situation) {
			seen.oldFacts.Health, seen.newFacts.Health = Probe{}, Probe{}
		}, Skip, "add -health"},
	})
}

func TestJudgePorts(t *testing.T) {
	t.Parallel()

	expectCases(t, checkPorts, []judgeCase{
		{"the old ports are unknown", func(seen *situation) {
			seen.oldFacts.Ports, seen.oldFacts.PortsError = nil, "no program for riscv64"
		}, Skip, "no program for riscv64"},
		{"the new ports are unknown", func(seen *situation) {
			seen.newFacts.Ports, seen.newFacts.PortsError = nil, "exit code 1"
		}, Skip, "exit code 1"},
		{"ports closed", func(seen *situation) {
			seen.oldFacts.Ports = []string{"80", "443", "8080"}
		}, Break, "the new image no longer listens on 443, 8080"},
		{"a port moved", func(seen *situation) {
			seen.newFacts.Ports = []string{"8080"}
		}, Break, "the new image no longer listens on 80"},
		{"a port opened", func(seen *situation) {
			seen.newFacts.Ports = []string{"80", "443"}
		}, Note, "the new image also listens on 443"},
		{"no ports", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports = nil, nil
		}, OK, "neither listens on a reachable port"},
		{"only the UDP port of a number closed", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports = []string{"53/tcp", "53/udp"}, []string{"53/tcp"}
		}, Break, "the new image no longer listens on 53/udp"},
		{"a port changed its protocol", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports = []string{"53/udp"}, []string{"53/tcp"}
		}, Break, "the new image no longer listens on 53/udp"},
		{"a UDP port opened", func(seen *situation) {
			seen.newFacts.Ports = append(seen.newFacts.Ports, "53/udp")
		}, Note, "the new image also listens on 53/udp"},
	})
}

func TestJudgeUser(t *testing.T) {
	t.Parallel()

	expectCases(t, checkUser, []judgeCase{
		{"another uid", func(seen *situation) {
			seen.newFacts.UIDs = []string{"0"}
		}, Note, "uid 999 became 0"},
		{"one uid more", func(seen *situation) {
			seen.newFacts.UIDs = []string{"0", "999"}
		}, Note, "uid 999 became 0,999"},
		{"one uid less", func(seen *situation) {
			seen.oldFacts.UIDs = []string{"0", "999"}
		}, Note, "uid 0,999 became 999"},
		{"another order", func(seen *situation) {
			seen.oldFacts.UIDs = []string{"0", "999"}
			seen.newFacts.UIDs = []string{"999", "0"}
		}, OK, "both run as uid 0,999"},
	})
}

func TestJudgeShutdown(t *testing.T) {
	t.Parallel()

	expectCases(t, checkShutdown, []judgeCase{
		{"only the new image is killed", func(seen *situation) {
			seen.newFacts.Killed, seen.newFacts.ExitCode = true, exitKilled
		}, Break, "the old image stops in 0.5s; the new one ignores the stop signal and is killed after 10s"},
		{"both are killed", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
			seen.newFacts.Killed, seen.newFacts.ExitCode = true, exitKilled
		}, Note, "both ignore the stop signal and get killed"},
		{"only the old image is killed", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
		}, Note, "the old image ignores the stop signal and gets killed; the new one stops with exit code 0"},
		{"only the old image is killed, with the same exit code", func(seen *situation) {
			seen.oldFacts.Killed, seen.oldFacts.ExitCode = true, exitKilled
			seen.newFacts.ExitCode = exitKilled
		}, Note, "the new one stops with exit code 137"},
		{"another exit code", func(seen *situation) {
			seen.newFacts.ExitCode = 143
		}, Note, "exit code 0 became 143"},
		{"the same exit code", func(seen *situation) {
			seen.oldFacts.ExitCode, seen.newFacts.ExitCode = 143, 143
		}, OK, "both stop on their own with exit code 143"},
	})
}
