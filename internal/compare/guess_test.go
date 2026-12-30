package compare

import (
	"slices"
	"testing"

	"github.com/phuoctmse/larxus/internal/engine"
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
		sameFor("the read command fails after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = failed("refused")
		}, broke("DATA LOST: it was readable, then gone once the container was recreated (refused)")),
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

func readFailedAtFirst(seen *situation) { seen.newFacts.Read = failed("refused") }

func writeFailedAtFirst(seen *situation) { seen.newFacts.Write = failed("refused") }

func noReadGiven(seen *situation) {
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = Probe{}, Probe{}
	seen.newFacts.Read, seen.newFacts.ReadAgain = Probe{}, Probe{}
	seen.result.read = Probe{}
}

func writeFailsOnOldData(seen *situation) {
	seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("refused")
}

func readFailsOnOldData(seen *situation) { seen.result.read = failed("refused") }

func exitsOnOldData(seen *situation) {
	seen.result = upgrade{ran: true, startError: "exited with code 1; last log lines:\ncannot load"}
}

func all(changes ...func(seen *situation)) func(seen *situation) {
	return func(seen *situation) {
		for _, change := range changes {
			change(seen)
		}
	}
}

const (
	readBroke  = "the new image starts but does not see data written by the old one (refused)"
	writeBroke = "the -write command fails on data written by the old image, " +
		"but not on the new image's own data: refused"
	exitBroke = "on data written by the old image, the new image exited with code 1; last log lines:\ncannot load"
)

func TestJudgeOldDataWhenTheNewReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	readUnsure := Check{
		Status: Skip,
		Detail: "the -read command fails on data written by the old image: refused" + mayNotHaveStarted,
	}
	writeUnsure := Check{
		Status: Skip,
		Detail: "the -write command fails on data written by the old image: refused" + mayNotHaveStarted,
	}

	expectGuesses(t, checkOldData, []guessCase{
		unsureWhenNewGuessed("the read command fails after a good first run", readFailsOnOldData,
			broke(readBroke), broke(readBroke+mayNotHaveStarted)),
		sameFor("the write command fails after a good first run", writeFailsOnOldData, broke(writeBroke)),
		unsureWhenNewGuessed("the read command fails, also in the first run",
			all(readFailsOnOldData, readFailedAtFirst),
			broke(readBroke), readUnsure),
		unsureWhenNewGuessed("the read command fails, the first write failed",
			all(readFailsOnOldData, writeFailedAtFirst),
			broke(readBroke), readUnsure),
		unsureWhenNewGuessed("the write command fails, also in the first run",
			all(writeFailsOnOldData, writeFailedAtFirst),
			broke(writeBroke), writeUnsure),
		unsureWhenNewGuessed("the write command fails and there is no -read", all(noReadGiven, writeFailsOnOldData),
			broke(writeBroke), writeUnsure),
		sameFor("the new image does not start", exitsOnOldData, broke(exitBroke)),
		unsureWhenNewGuessed("the read command fails and the data cannot be written",
			all(leftUnwritable, readFailsOnOldData, readFailedAtFirst), broke(readBroke), broke(cannotWrite)),
		sameFor("the new image reads it", func(*situation) {},
			Check{Status: OK, Detail: "the new image reads data written by the old one"}),
	})
}

func TestJudgeOldDataAfterAKillWithAGuess(t *testing.T) {
	t.Parallel()

	const (
		unsure = "the old image was killed when it stopped, and it may not have finished starting; " +
			"add -ready to be sure; on its data "
		noRead = "the new image starts but does not see data written by the old one (0); " +
			"this line of the old answer is missing: 42"
	)

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	skipped := func(detail string) Check { return Check{Status: Skip, Detail: detail} }
	exitUnsure := skipped(unsure + "the new image exited with code 1; last log lines:\ncannot load")
	writeUnsure := skipped(unsure + "the -write command fails: refused")

	kill := func(changes ...func(seen *situation)) func(seen *situation) {
		return all(append(changes, func(seen *situation) {
			seen.oldFacts.Ending = Ending{Killed: true, ExitCode: exitKilled}
		})...)
	}

	expectGuesses(t, checkOldData, []guessCase{
		sameFor("the new image does not start, the old one read its data back", kill(exitsOnOldData), broke(exitBroke)),
		unsureWhenOldGuessed("the new image does not start and nothing was read", kill(noReadGiven, exitsOnOldData),
			broke(exitBroke), exitUnsure),
		unsureWhenOldGuessed("the new image does not start, the old one read other data",
			kill(exitsOnOldData, func(seen *situation) { seen.oldFacts.ReadAgain = answered("0") }),
			broke(exitBroke), exitUnsure),
		unsureWhenNewGuessed("the read command fails after a good first run", kill(readFailsOnOldData),
			broke(readBroke), broke(readBroke+mayNotHaveStarted)),
		sameFor("the write command fails after a good first run", kill(writeFailsOnOldData), broke(writeBroke)),
		{
			"the read command fails, also in the first run", kill(readFailsOnOldData, readFailedAtFirst),
			broke(readBroke), broke(readBroke),
			skipped("the -read command fails on data written by the old image: refused" + mayNotHaveStarted),
			skipped("the -read command fails on data written by the old image: refused" + mayNotHaveStarted),
		},
		{
			"the write command fails and there is no -read", kill(noReadGiven, writeFailsOnOldData),
			broke(writeBroke), writeUnsure,
			skipped("the -write command fails on data written by the old image: refused" + mayNotHaveStarted),
			writeUnsure,
		},
		sameFor("other data, and the old image read its own back",
			kill(func(seen *situation) { seen.result.read = answered("0") }), broke(noRead)),
		sameFor("other data, and the old image did not read its own back", kill(func(seen *situation) {
			seen.oldFacts.ReadAgain = answered("0")
			seen.result.read = answered("0")
		}), skipped("the old image does not read the same from its own data either; "+
			"if it stores data under its host name, set one with -hostname")),
		sameFor("the files cannot be written", kill(leftUnwritable), broke(cannotWrite)),
		{
			"the files cannot be written and nothing was read", kill(leftUnwritable, noReadGiven, exitsOnOldData),
			broke(exitBroke), exitUnsure, broke(exitBroke), exitUnsure,
		},
	})
}

func TestJudgePlacementWhenReadinessIsAGuess(t *testing.T) {
	t.Parallel()

	const lost = "the old image wrote 3 files to /data, the new one wrote none there"

	broke := Check{Status: Break, Detail: lost}
	unsure := Check{Status: Skip, Detail: lost + "; the -write command failed on the new image" + mayNotHaveStarted}
	wroteNothing := func(seen *situation) { seen.newFacts.Volumes = nil }
	writeMissing := func(seen *situation) { seen.newFacts.Write = missing() }
	notRun := Check{Status: Skip, Detail: "the -write command is not in the new image; use one that both images have"}

	expectGuesses(t, checkPlacement, []guessCase{
		unsureWhenNewGuessed("the write command failed", all(wroteNothing, writeFailedAtFirst), broke, unsure),
		sameFor("the write command succeeded", wroteNothing, broke),
		sameFor("there is no -write", all(wroteNothing, func(seen *situation) {
			seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}
		}), broke),
		sameFor("the write command is missing", all(wroteNothing, writeMissing), notRun),
		unsureWhenNewGuessed("the write command is missing, and the old image wrote there on its own",
			all(wroteNothing, writeMissing, func(seen *situation) {
				seen.oldFacts.KeptFromReady = map[string]Tally{"/data": wrote(1)}
			}), broke, notRun),
		sameFor("the write command is missing, and both wrote to another volume on their own",
			all(writeMissing, func(seen *situation) {
				seen.options.Volumes = []string{"/data", "/other"}
				seen.oldFacts.Volumes = map[string]Tally{"/data": wrote(3), "/other": wrote(1)}
				seen.newFacts.Volumes = map[string]Tally{"/other": wrote(1)}
				seen.oldFacts.KeptFromReady = map[string]Tally{"/other": wrote(1)}
			}), notRun),
		sameFor("the write command is missing, and the data went elsewhere",
			all(wroteNothing, writeMissing, func(seen *situation) {
				seen.newFacts.Strays = []Stray{{Path: "/var/db", Tally: wrote(2)}}
			}), Check{Status: Break, Detail: lost + "; it wrote to /var/db (2 files, 10 B) instead, " +
				"which is deleted with the container"}),
		sameFor("the data went elsewhere", all(wroteNothing, writeFailedAtFirst, func(seen *situation) {
			seen.newFacts.Strays = []Stray{{Path: "/var/db", Tally: wrote(2)}}
		}), Check{Status: Break, Detail: lost + "; it wrote to /var/db (2 files, 10 B) instead, " +
			"which is deleted with the container"}),
		sameFor("the new image wrote there", writeFailedAtFirst,
			Check{Status: OK, Detail: "both write to /data"}),
	})
}
