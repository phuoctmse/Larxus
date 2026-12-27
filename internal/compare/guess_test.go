package compare

import (
	"slices"
	"testing"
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
