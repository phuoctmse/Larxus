package compare

import (
	"slices"
	"testing"

	"github.com/phuoctmse/momus/internal/engine"
)

type guessCase struct {
	name                                       string
	change                                     func(seen *situation)
	known, oldGuessed, newGuessed, bothGuessed Check
}

func sameFor(name string, change func(seen *situation), want Check) guessCase {
	return guessCase{name, change, want, want, want, want}
}

func expectGuesses(t *testing.T, check string, cases []guessCase) {
	t.Helper()

	for _, test := range cases {
		for _, asked := range []struct {
			name                           string
			ready                          []string
			oldHealthcheck, newHealthcheck bool
			want                           Check
		}{
			{"-ready", []string{"ping"}, false, false, test.known},
			{"-ready and one HEALTHCHECK", []string{"ping"}, false, true, test.known},
			{"HEALTHCHECK in both", nil, true, true, test.known},
			{"HEALTHCHECK only in the new image", nil, false, true, test.oldGuessed},
			{"HEALTHCHECK only in the old image", nil, true, false, test.newGuessed},
			{"nothing to ask", nil, false, false, test.bothGuessed},
		} {
			seen := healthy()
			seen.options.Ready = asked.ready
			seen.oldFacts.HasHealthcheck, seen.newFacts.HasHealthcheck = asked.oldHealthcheck, asked.newHealthcheck
			test.change(&seen)

			asked.want.Name = check
			if checks := seen.judge(); !slices.Contains(checks, asked.want) {
				t.Errorf("%s, %s: want %+v in %+v", test.name, asked.name, asked.want, checks)
			}
		}
	}
}

func TestJudgePortsWhenReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	neither := Check{Status: OK, Detail: "neither listens on a reachable port"}
	opened := Check{Status: Note, Detail: "the new image also listens on 80"}
	closed := Check{Status: Break, Detail: "the new image no longer listens on 80"}
	unsure := Check{Status: Skip, Detail: "the old image listens on no reachable port, " +
		"but it may not have finished starting; add -ready to be sure"}
	closedOrSlow := Check{Status: Break, Detail: "the new image no longer listens on 80, " +
		"but it may not have finished starting; add -ready to be sure"}

	expectGuesses(t, checkPorts, []guessCase{
		{"neither has a port", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports = nil, nil
		}, neither, unsure, neither, unsure},
		{"only the new image has a port", func(seen *situation) {
			seen.oldFacts.Ports = nil
		}, opened, unsure, opened, unsure},
		{"only the old image has a port", func(seen *situation) {
			seen.newFacts.Ports = nil
		}, closed, closed, closedOrSlow, closedOrSlow},
		{"the port moved", func(seen *situation) {
			seen.newFacts.Ports = []string{"8080"}
		}, closed, closed, closedOrSlow, closedOrSlow},
		sameFor("both have the port", func(*situation) {}, Check{Status: OK, Detail: "both listen on 80"}),
		sameFor("the new image has one more", func(seen *situation) {
			seen.newFacts.Ports = []string{"80", "443"}
		}, Check{Status: Note, Detail: "the new image also listens on 443"}),
		sameFor("the old ports are unknown", func(seen *situation) {
			seen.oldFacts.Ports, seen.oldFacts.PortsError = nil, "no program for riscv64"
		}, Check{Status: Skip, Detail: "no program for riscv64"}),
		sameFor("the new ports are unknown and the old image has none", func(seen *situation) {
			seen.oldFacts.Ports, seen.newFacts.Ports, seen.newFacts.PortsError = nil, nil, "exit code 1"
		}, Check{Status: Skip, Detail: "exit code 1"}),
	})
}

func TestJudgeShutdownWhenReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	killed := Ending{Killed: true, ExitCode: exitKilled}
	both := Check{Status: Note, Detail: "both ignore the stop signal and get killed"}
	onlyOld := Check{
		Status: Note,
		Detail: "the old image ignores the stop signal and gets killed; the new one stops with exit code 0",
	}
	onlyNew := Check{
		Status: Break,
		Detail: "the old image stops in 0.5s; the new one ignores the stop signal and is killed after 10s",
	}
	unsure := Check{Status: Skip, Detail: "the old image ignores the stop signal and gets killed, " +
		"but it may not have finished starting; add -ready to be sure"}
	onlyNewOrSlow := Check{
		Status: Break,
		Detail: onlyNew.Detail + ", but it may not have finished starting; add -ready to be sure",
	}

	expectGuesses(t, checkShutdown, []guessCase{
		{"both are killed", func(seen *situation) {
			seen.oldFacts.Ending, seen.newFacts.Ending = killed, killed
		}, both, unsure, both, unsure},
		{"only the old image is killed", func(seen *situation) {
			seen.oldFacts.Ending = killed
		}, onlyOld, unsure, onlyOld, unsure},
		{"only the new image is killed", func(seen *situation) {
			seen.newFacts.Ending = killed
		}, onlyNew, onlyNew, onlyNewOrSlow, onlyNewOrSlow},
		sameFor("neither is killed", func(*situation) {}, Check{
			Status: OK, Detail: "both stop on their own with exit code 0",
		}),
		sameFor("another exit code", func(seen *situation) {
			seen.newFacts.ExitCode = 143
		}, Check{Status: Note, Detail: "exit code 0 became 143"}),
	})
}

const mayNotHaveStarted = ", but it may not have finished starting; add -ready to be sure"

func unsureWhenNewGuessed(name string, change func(seen *situation), known, unsure Check) guessCase {
	return guessCase{name, change, known, known, unsure, unsure}
}

func unsureWhenOldGuessed(name string, change func(seen *situation), known, unsure Check) guessCase {
	return guessCase{name, change, known, unsure, known, unsure}
}

func TestJudgeRecreateWhenReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	unsure := func(detail string) Check { return Check{Status: Skip, Detail: detail + mayNotHaveStarted} }

	expectGuesses(t, checkRecreate, []guessCase{
		unsureWhenNewGuessed("the write command fails", func(seen *situation) {
			seen.newFacts.Write = failed("refused")
		}, broke("the -write command fails on the new image: refused"),
			unsure("the -write command fails on the new image: refused")),
		unsureWhenNewGuessed("the read command fails", func(seen *situation) {
			seen.newFacts.Read = failed("refused")
		}, broke("the -read command fails on the new image: refused"),
			unsure("the -read command fails on the new image: refused")),
		unsureWhenNewGuessed("the read command fails after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = failed("refused")
		}, broke("DATA LOST: it was readable, then gone once the container was recreated (refused)"),
			unsure("the -read command fails once the new image's container is recreated: refused")),
		sameFor("the data is gone after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("0")
		}, broke("DATA LOST: it was readable, then gone once the container was recreated (0)")),
		sameFor("the new image does not restart", func(seen *situation) {
			seen.newFacts.Restarted, seen.newFacts.RestartError = false, "exited with code 3"
		}, broke("after recreating the container, the new image exited with code 3")),
	})
}

func TestJudgeHealthWhenReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	const fails = "works on the old image, fails on the new one: "

	expectGuesses(t, checkHealth, []guessCase{
		unsureWhenNewGuessed("the command fails", func(seen *situation) {
			seen.newFacts.Health = failed("refused")
		}, Check{Status: Break, Detail: fails + "refused"},
			Check{Status: Skip, Detail: fails + "refused" + mayNotHaveStarted}),
		sameFor("the command is missing", func(seen *situation) {
			seen.newFacts.Health = missing()
		}, Check{Status: Break, Detail: fails + "not found"}),
		sameFor("the command works", func(*situation) {}, Check{Status: OK, Detail: "works on both"}),
	})
}

func leftUnwritable(seen *situation) {
	seen.newFacts.Files = map[string]engine.File{"/data/value": fileOf(999, 0o644, readyAt)}
	seen.result.files = map[string]engine.File{"/data": folderOf(1, 0o755, 1)}
}

const cannotWrite = "the new image runs as uid 999 and cannot write to /data (uid 1, mode 0755), left by the old one"

func TestJudgeOldDataWhenTheNewReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	reads := Check{Status: OK, Detail: "the new image reads data written by the old one"}

	expectGuesses(t, checkOldData, []guessCase{
		unsureWhenNewGuessed("the read command fails", func(seen *situation) {
			seen.result.read = failed("refused")
		}, Check{Status: Break, Detail: "the new image starts but does not see data written by the old one (refused)"},
			Check{Status: Skip, Detail: "the -read command fails on data written by the old image: refused" +
				mayNotHaveStarted}),
		unsureWhenNewGuessed("the write command fails", func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("refused")
		}, Check{Status: Break, Detail: "the -write command fails on data written by the old image, " +
			"but not on the new image's own data: refused"},
			Check{Status: Skip, Detail: "the -write command fails on data written by the old image: refused" +
				mayNotHaveStarted}),
		sameFor("the new image does not start", func(seen *situation) {
			seen.result = upgrade{ran: true, startError: "exited with code 1"}
		}, Check{Status: Break, Detail: "on data written by the old image, the new image exited with code 1"}),
		unsureWhenNewGuessed("the read command fails and the data cannot be written", func(seen *situation) {
			leftUnwritable(seen)
			seen.result.read = failed("permission denied")
		}, Check{Status: Break, Detail: "the new image starts but does not see data written by the old one " +
			"(permission denied)"}, Check{Status: Break, Detail: cannotWrite}),
		sameFor("the new image reads it", func(*situation) {}, reads),
	})
}

func TestJudgeOldDataAfterAKillWithAGuess(t *testing.T) {
	t.Parallel()

	const (
		unsure = "the new image fails on data written by the old one, but the old image was killed " +
			"when it stopped, and it may not have finished starting; add -ready to be sure"
		startFails = "on data written by the old image, the new image exited with code 1: permission denied"
		noRead     = "the new image starts but does not see data written by the old one (0); " +
			"this line of the old answer is missing: 42"
	)

	kill := func(change func(seen *situation)) func(seen *situation) {
		return func(seen *situation) {
			seen.oldFacts.Ending = Ending{Killed: true, ExitCode: exitKilled}
			change(seen)
		}
	}
	unsureCheck := Check{Status: Skip, Detail: unsure}

	expectGuesses(t, checkOldData, []guessCase{
		unsureWhenOldGuessed("the new image does not start", kill(func(seen *situation) {
			seen.result = upgrade{ran: true, startError: "exited with code 1: permission denied"}
		}), Check{Status: Break, Detail: startFails}, unsureCheck),
		{
			"the write command fails", kill(func(seen *situation) {
				seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("refused")
			}),
			Check{Status: Break, Detail: "the -write command fails on data written by the old image, " +
				"but not on the new image's own data: refused"},
			unsureCheck,
			Check{Status: Skip, Detail: "the -write command fails on data written by the old image: refused" +
				mayNotHaveStarted},
			unsureCheck,
		},
		sameFor("other data, and the old image read its own back", kill(func(seen *situation) {
			seen.result.read = answered("0")
		}), Check{Status: Break, Detail: noRead}),
		sameFor("other data, and the old image did not read its own back", kill(func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("0")
			seen.result.read = answered("0")
		}), Check{Status: Skip, Detail: "the old image does not read the same from its own data either"}),
		sameFor("the files cannot be written", kill(leftUnwritable), Check{Status: Break, Detail: cannotWrite}),
		{
			"the files cannot be written and the read fails", kill(func(seen *situation) {
				leftUnwritable(seen)
				seen.result.read = failed("permission denied")
			}),
			Check{Status: Break, Detail: "the new image starts but does not see data written by the old one " +
				"(permission denied)"},
			Check{Status: Break, Detail: cannotWrite},
			Check{Status: Break, Detail: cannotWrite},
			Check{Status: Break, Detail: cannotWrite},
		},
	})
}
