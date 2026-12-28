package compare

import (
	"strings"
	"testing"
)

func failOnWarning(seen *situation) { seen.options.FailOnWarning = true }

func answersOnStderr(seen *situation) {
	before := onlyWarned("user alice\nuser bob")
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = before, before
	seen.newFacts.Read, seen.newFacts.ReadAgain = before, before
	seen.result.read = onlyWarned("user alice")
}

func losesALineAtRecreate(seen *situation) {
	answersOnStderr(seen)
	seen.newFacts.Read, seen.newFacts.ReadAgain = onlyWarned("user alice"), onlyWarned("user alice")
}

func noWriteGiven(seen *situation) {
	seen.oldFacts.Write, seen.newFacts.Write = Probe{}, Probe{}
}

func emptiedAfterAFailedWrite(outsideBefore, outsideNow []Stray) func(seen *situation) {
	return all(writeFailedAtFirst, func(seen *situation) {
		seen.newFacts.Volumes = nil
		seen.oldFacts.Strays, seen.newFacts.Strays = outsideBefore, outsideNow
	})
}

const secret = "hunter2secret"

func padding() string { return strings.Repeat("a", 95) }

func hiddenLine() string { return "this line of the old answer is missing: " + padding() + masked }

func losesASecretLine(seen *situation) {
	seen.options.Env = []string{"PASSWORD=" + secret}
	before := onlyWarned("user alice\n" + padding() + secret)
	seen.oldFacts.Read, seen.oldFacts.ReadAgain = before, before
	after := onlyWarned("user alice")
	seen.newFacts.Read, seen.newFacts.ReadAgain, seen.result.read = after, after, after
}

func TestJudgePlacementWhereAGuessMeetsMovedData(t *testing.T) {
	t.Parallel()

	const (
		lost    = "the old image wrote 3 files to /data, the new one wrote none there"
		deleted = " instead, which is deleted with the container"
		failed  = "; the -write command failed on the new image"
	)

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }

	expectGuesses(t, checkPlacement, []guessCase{
		sameFor("a known place grew a lot", emptiedAfterAFailedWrite(
			strayOf("/var/db", megabyte), strayOf("/var/db", 3*megabyte),
		), broke(lost+"; it wrote to /var/db (1 files, 3.0 MB; 1.0 MB on the old image)"+deleted)),
		unsureWhenNewGuessed("a known place grew by less than counts as moved", emptiedAfterAFailedWrite(
			strayOf("/var/db", megabyte), strayOf("/var/db", megabyte+kilobyte),
		), broke(lost), Check{Status: Skip, Detail: lost + failed + mayNotHaveStarted}),
		sameFor("a large place grew, but did not double", emptiedAfterAFailedWrite(
			strayOf("/var/db", 10*megabyte), strayOf("/var/db", 12*megabyte),
		), broke(lost+"; it wrote to /var/db (1 files, 12.0 MB; 10.0 MB on the old image)"+deleted)),
		sameFor("moved by size, and no place grew by 1 MB", all(writeFailedAtFirst, func(seen *situation) {
			seen.oldFacts.Volumes = map[string]Tally{"/data": sized(3 * megabyte / 2)}
			seen.newFacts.Volumes = map[string]Tally{"/data": sized(megabyte / 2)}
			seen.oldFacts.Strays = strayOf("/var/db", 10*kilobyte)
			seen.newFacts.Strays = strayOf("/var/db", 624*kilobyte)
		}), broke("the old image kept 1.5 MB in /data, the new one only 512.0 KB; "+
			"it wrote to /var/db (1 files, 624.0 KB; 10.0 KB on the old image)"+deleted)),
		sameFor("the volume kept a small file", all(writeFailedAtFirst, func(seen *situation) {
			seen.oldFacts.Volumes = map[string]Tally{"/data": {Files: 3, Bytes: 4 * megabyte}}
			seen.newFacts.Strays = strayOf("/var/db", 4*megabyte)
		}), broke("the old image kept 4.0 MB in /data, the new one only 10 B; "+
			"it wrote to /var/db (1 files, 4.0 MB)"+deleted)),
	})
}

func TestJudgeRecreateWhereAGuessMeetsAnswersOnStderr(t *testing.T) {
	t.Parallel()

	note := Check{Status: Note, Detail: "each keeps what it shows, but the -read command prints " +
		"user alice on the old image and user alice on the new one; " +
		"this line of the old answer is missing: user bob"}
	skipped := Check{Status: Skip, Detail: notKeptBack + "; this line of the old answer is missing: user bob"}

	expectGuesses(t, checkRecreate, []guessCase{
		sameFor("a lost line with -write", losesALineAtRecreate, note),
		sameFor("a lost line with -write and -fail-on-warning", all(losesALineAtRecreate, failOnWarning), note),
		sameFor("a lost line without -write", all(losesALineAtRecreate, noWriteGiven), skipped),
		sameFor("a secret across the cut", all(losesASecretLine, noWriteGiven),
			Check{Status: Skip, Detail: notKeptBack + "; " + hiddenLine()}),
		sameFor("-read succeeds and prints nothing", func(seen *situation) {
			seen.newFacts.Read, seen.newFacts.ReadAgain = answered(""), answered("")
		}, Check{Status: Break, Detail: "the -read command prints no data on the new image (no output), " +
			"but 42 on the old one"}),
		sameFor("more lines after the restart", func(seen *situation) {
			seen.newFacts.ReadAgain = answered("42\n43")
		}, Check{Status: Break, Detail: "after the container was recreated, the -read command prints on standard " +
			"output every line it printed there before, and also: 43"}),
		unsureWhenNewGuessed("the write command fails and -read answers on standard error",
			all(losesALineAtRecreate, func(seen *situation) { seen.newFacts.Write = failed("refused") }),
			Check{Status: Break, Detail: "the -write command fails on the new image: refused"},
			Check{Status: Skip, Detail: "the -write command fails on the new image: refused" + mayNotHaveStarted}),
	})
}

func TestJudgeOldDataWhereAGuessMeetsAnswersOnStderr(t *testing.T) {
	t.Parallel()

	const lost = "on data written by the old image, -read prints nothing on standard output " +
		"and user alice on standard error; this line of the old answer is missing: user bob"

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	note := Check{Status: Note, Detail: lost}
	skipped := Check{Status: Skip, Detail: notReadBack + "; this line of the old answer is missing: user bob"}
	writeUnsure := Check{
		Status: Skip,
		Detail: "the -write command fails on data written by the old image: refused" + mayNotHaveStarted,
	}
	failsAtFirstAndOnOldData := all(answersOnStderr, writeFailedAtFirst, writeFailsOnOldData)

	expectGuesses(t, checkOldData, []guessCase{
		sameFor("a lost line", answersOnStderr, note),
		sameFor("a lost line with -fail-on-warning", all(answersOnStderr, failOnWarning), broke(lost)),
		sameFor("a lost line without -write", all(answersOnStderr, noWriteGiven), skipped),
		sameFor("a lost line without -write, with -fail-on-warning",
			all(answersOnStderr, noWriteGiven, failOnWarning), skipped),
		unsureWhenNewGuessed("a lost line and a failing write", failsAtFirstAndOnOldData,
			broke(writeBroke), Check{
				Status: Skip,
				Detail: writeUnsure.Detail + "; this line of the old answer is missing: user bob",
			}),
		unsureWhenNewGuessed("a lost secret and a failing write",
			all(losesASecretLine, writeFailedAtFirst, writeFailsOnOldData),
			broke(writeBroke), Check{Status: Skip, Detail: writeUnsure.Detail + "; " + hiddenLine()}),
		unsureWhenNewGuessed("a failing write and no -read on the new image",
			all(failsAtFirstAndOnOldData, func(seen *situation) { seen.result.read = missing() }),
			broke(writeBroke), writeUnsure),
		unsureWhenNewGuessed("a failing write, and the old image did not read its own data back",
			all(failsAtFirstAndOnOldData, func(seen *situation) { seen.oldFacts.ReadAgain = onlyWarned("user carol") }),
			broke(writeBroke), writeUnsure),
		sameFor("a lost line and a failing write, with -fail-on-warning",
			all(failsAtFirstAndOnOldData, failOnWarning), broke(writeBroke)),
		sameFor("a new warning and a failing write, with -fail-on-warning",
			all(writeFailedAtFirst, writeFailsOnOldData, failOnWarning, func(seen *situation) {
				seen.result.read = answeredWithWarning("42", "table is corrupt")
			}), broke(writeBroke)),
	})
}
