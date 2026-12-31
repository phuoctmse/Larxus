package compare

import "testing"

const (
	writeRefused = "the -write command fails on the new image: refused"
	readRefused  = "the -read command fails on the new image: refused"
)

func oldDoesNotRestart(seen *situation) {
	seen.oldFacts.Restarted, seen.oldFacts.RestartError = false, "exited with code 1"
	seen.oldFacts.ReadAgain = Probe{}
}

func oldForgets(seen *situation) { seen.oldFacts.ReadAgain = answered("0") }

func oldWriteFailed(seen *situation) { seen.oldFacts.Write = failed("refused") }

func oldReadFailed(seen *situation) {
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = failed("refused"), failed("refused")
}

func TestJudgeRecreateNamesACommandThatFailsAtFirst(t *testing.T) {
	t.Parallel()

	const (
		noRestartEither = "the old image does not restart on its own data either; " +
			"if it stores data under its host name, set one with -hostname"
		noKeptWrite = "the old image does not keep the -write data either; " +
			"if it stores data under its host name, set one with -hostname"
		noKeptRead = "the old image does not read the same from its own data either; " +
			"if it stores data under its host name, set one with -hostname"
		notReadAgain = "both start again, but the data was not read back; add -write and -read"
	)

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	skipped := func(detail string) Check { return Check{Status: Skip, Detail: detail} }
	named := func(name string, change func(seen *situation), detail string) guessCase {
		return unsureWhenNewGuessed(name, change, broke(detail), skipped(detail+mayNotHaveStarted))
	}
	writeMissing := func(seen *situation) { seen.newFacts.Write, seen.newFacts.Read = missing(), failed("refused") }
	readMissing := func(seen *situation) { seen.newFacts.Write, seen.newFacts.Read = failed("refused"), missing() }

	expectGuesses(t, checkRecreate, []guessCase{
		named("write, no restart", all(oldDoesNotRestart, writeFailedAtFirst), writeRefused),
		named("read, no restart", all(oldDoesNotRestart, readFailedAtFirst), readRefused),
		named("write, data not kept", all(oldForgets, writeFailedAtFirst), writeRefused),
		named("read, data not kept", all(oldForgets, readFailedAtFirst), readRefused),
		named("write, no -read", all(noReadGiven, writeFailedAtFirst), writeRefused),
		named("read, no -write", all(noWriteGiven, oldDoesNotRestart, readFailedAtFirst), readRefused),
		named("both fail", all(oldDoesNotRestart, writeFailedAtFirst, readFailedAtFirst), writeRefused),
		named("write failed on both, read only on the new one",
			all(oldDoesNotRestart, oldWriteFailed, writeFailedAtFirst, readFailedAtFirst), readRefused),
		sameFor("write failed on both", all(oldDoesNotRestart, oldWriteFailed, writeFailedAtFirst),
			skipped(noRestartEither)),
		sameFor("read failed on both", all(oldDoesNotRestart, oldReadFailed, readFailedAtFirst),
			skipped(noRestartEither)),
		sameFor("-write missing", all(oldDoesNotRestart, writeMissing), skipped(noRestartEither)),
		sameFor("-read missing", all(oldDoesNotRestart, readMissing), skipped(noRestartEither)),
		sameFor("-write missing, data not kept", all(oldForgets, writeMissing), skipped(noKeptWrite)),
		sameFor("both work, no restart", oldDoesNotRestart, skipped(noRestartEither)),
		sameFor("both work, data not kept", oldForgets, skipped(noKeptWrite)),
		sameFor("both work, data not kept and no -write", all(noWriteGiven, oldForgets), skipped(noKeptRead)),
		sameFor("both work, no -read", noReadGiven, skipped(notReadAgain)),
		sameFor("-read fails only after the restart", all(oldDoesNotRestart, func(seen *situation) {
			seen.newFacts.ReadAgain, seen.newFacts.WriteAgain = failed("refused"), failed("refused")
		}), skipped(noRestartEither)),
		sameFor("-read fails only after the restart, data not kept", all(oldForgets, func(seen *situation) {
			seen.newFacts.ReadAgain = failed("refused")
		}), skipped(noKeptWrite)),
		named("write, neither restarts", all(oldDoesNotRestart, doesNotRestart, writeFailedAtFirst), writeRefused),
		sameFor("write, data not kept and the new image does not restart",
			all(oldForgets, doesNotRestart, writeFailedAtFirst), broke(noRestart)),
		sameFor("read, data not kept and the new image does not restart",
			all(oldForgets, doesNotRestart, readFailedAtFirst), broke(noRestart)),
		sameFor("write, the old image keeps its data and the new one does not restart",
			all(doesNotRestart, writeFailedAtFirst), broke(noRestart)),
	})
}
