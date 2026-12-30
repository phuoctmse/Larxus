package compare

import (
	"slices"
	"testing"
)

const noRestart = "after recreating the container, the new image exited with code 1"

func doesNotRestart(seen *situation) {
	seen.newFacts.Restarted, seen.newFacts.RestartError = false, "exited with code 1"
	seen.newFacts.ReadAgain = Probe{}
}

func newKilled(seen *situation) { seen.newFacts.Ending = Ending{Killed: true, ExitCode: exitKilled} }

func wroteNoFile(seen *situation) { seen.newFacts.Volumes = map[string]Tally{"/data": {}} }

func killedAndGone(changes ...func(seen *situation)) func(seen *situation) {
	return all(append([]func(seen *situation){doesNotRestart, newKilled}, changes...)...)
}

func TestJudgeRecreateAfterAKillOfTheNewImage(t *testing.T) {
	t.Parallel()

	const unsure = "the new image was killed at its first stop, and it may not have finished starting; " +
		"add -ready to be sure; " + noRestart

	broke := Check{Status: Break, Detail: noRestart}
	skipped := Check{Status: Skip, Detail: unsure}
	explained := func(name string, change func(seen *situation)) guessCase {
		return unsureWhenNewGuessed(name, change, broke, skipped)
	}

	expectGuesses(t, checkRecreate, []guessCase{
		explained("no -write and no -read", killedAndGone(noReadGiven, noWriteGiven)),
		explained("there is no -read", killedAndGone(noReadGiven)),
		explained("the read command failed at first", killedAndGone(readFailedAtFirst)),
		explained("the write command failed at first", killedAndGone(writeFailedAtFirst)),
		explained("with -fail-on-warning", killedAndGone(noReadGiven, failOnWarning)),
		explained("the old image was killed too", killedAndGone(noReadGiven, func(seen *situation) {
			seen.oldFacts.Ending = Ending{Killed: true, ExitCode: exitKilled}
		})),
		sameFor("the read command answered at first", killedAndGone(), broke),
		sameFor("the data was read back before the exit", killedAndGone(writeFailedAtFirst, func(seen *situation) {
			seen.newFacts.ReadAgain = answered("42")
		}), broke),
		sameFor("no file in the volume", killedAndGone(noReadGiven, wroteNoFile), broke),
		sameFor("only the old image was killed", all(doesNotRestart, noReadGiven, func(seen *situation) {
			seen.oldFacts.Ending = Ending{Killed: true, ExitCode: exitKilled}
		}), broke),
		sameFor("the new image was not killed", all(doesNotRestart, noReadGiven), broke),
		sameFor("the data is gone after the restart", all(newKilled, func(seen *situation) {
			seen.newFacts.ReadAgain = answered("0")
		}), Check{Status: Break, Detail: "DATA LOST: it was readable, then gone once the container was recreated (0)"}),
		sameFor("the old image does not restart either", killedAndGone(noReadGiven, func(seen *situation) {
			seen.oldFacts.Restarted = false
		}), Check{Status: Skip, Detail: "the old image does not restart on its own data either; " +
			"if it stores data under its host name, set one with -hostname"}),
	})
}

func TestRequireSeesARecreateThatAKillSkipped(t *testing.T) {
	t.Parallel()

	seen := healthy()
	seen.options.Ready = nil
	killedAndGone(noReadGiven)(&seen)

	report := Report{Checks: seen.judge()}
	if got := report.Unchecked([]string{checkRecreate}); !slices.Equal(got, []string{checkRecreate}) {
		t.Errorf("-require sees %q as not checked", got)
	}
}
