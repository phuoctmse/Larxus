package compare

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

const (
	checkStart     = "start"
	checkPlacement = "data placement"
	checkRecreate  = "recreate"
	checkOldData   = "old data"
	checkHealth    = "health command"
	checkPorts     = "ports"
	checkUser      = "user"
	checkShutdown  = "shutdown"
)

const maxListedPlaces = 4

const maybeNotStarted = ", but it may not have finished starting; add -ready to be sure"

const notKeptBack = "both start again, but -read printed nothing on standard output; add -write"

const notReadBack = "the new image starts on the old data, but -read printed nothing on standard output; add -write"

const (
	kilobyte = 1 << 10
	megabyte = 1 << 20
)

func checkf(name string, status Status, format string, args ...any) Check {
	return Check{Name: name, Status: status, Detail: fmt.Sprintf(format, args...)}
}

func judge(oldFacts, newFacts Facts, result upgrade, options Options) []Check {
	if !newFacts.Started {
		checks := []Check{
			checkf(checkStart, Break, "the new image %s", newFacts.StartError),
			judgeOldData(oldFacts, newFacts, result, options),
		}

		for _, name := range []string{
			checkPlacement, checkRecreate, checkHealth, checkPorts, checkUser, checkShutdown,
		} {
			checks = append(checks, checkf(name, Skip, "the new image did not stay up"))
		}

		return checks
	}

	return []Check{
		checkf(checkStart, OK, "both start"),
		judgePlacement(oldFacts, newFacts, options),
		judgeRecreate(oldFacts, newFacts, options),
		judgeOldData(oldFacts, newFacts, result, options),
		judgeHealth(oldFacts, newFacts, options),
		judgePorts(oldFacts, newFacts, options),
		judgeUser(oldFacts, newFacts),
		judgeShutdown(oldFacts, newFacts, options),
	}
}

func judgePlacement(oldFacts, newFacts Facts, options Options) Check {
	volumes := options.Volumes
	if len(volumes) == 0 {
		return checkf(checkPlacement, Skip, "no volumes; name one with -v")
	}

	places := placesOutside(oldFacts.Strays, newFacts.Strays)
	emptied := emptiedVolumes(oldFacts, newFacts, volumes)
	moved := volumesMovedOut(oldFacts, newFacts, volumes)

	if len(emptied)+len(moved) > 0 {
		check := checkf(checkPlacement, Break, "%s", describeLoss(emptied, moved, places))
		if len(moved) == 0 && !slices.ContainsFunc(places, place.mayHoldMovedData) {
			return judgeLostData(check, oldFacts, newFacts, options)
		}

		return check
	}

	return judgeKeptPlacement(oldFacts, volumes, places)
}

func judgeKeptPlacement(oldFacts Facts, volumes []string, places []place) Check {
	var unused []string

	for _, volume := range volumes {
		if oldFacts.Volumes[volume].Files == 0 {
			unused = append(unused, volume)
		}
	}

	isListed := place.isWorthANote
	if len(unused) == len(volumes) {
		isListed = place.isNew
	}

	elsewhere := listPlaces(places, isListed)

	switch {
	case len(elsewhere) > 0:
		check := checkf(checkPlacement, Note, "the new image also writes outside the volumes: %s",
			strings.Join(elsewhere, ", "))
		check.Unchecked = len(unused) == len(volumes)

		return check
	case len(unused) == len(volumes) && len(oldFacts.Strays) > 0:
		return checkf(checkPlacement, Skip,
			"the old image wrote nothing to %s, but to %s; name the right folder with -v, or add -write",
			strings.Join(unused, ", "), strings.Join(newPlaces(nil, oldFacts.Strays), ", "))
	case len(unused) == len(volumes):
		return checkf(checkPlacement, Skip, "the old image wrote nothing to %s; add -write", strings.Join(unused, ", "))
	case len(unused) > 0:
		return checkf(checkPlacement, OK, "both write to %s; the old image wrote nothing to %s",
			strings.Join(minus(volumes, unused), ", "), strings.Join(unused, ", "))
	default:
		return checkf(checkPlacement, OK, "both write to %s", strings.Join(volumes, ", "))
	}
}

func judgeLostData(check Check, oldFacts, newFacts Facts, options Options) Check {
	if !newFacts.Write.Ran || newFacts.Write.OK {
		return check
	}

	hint := readinessHint(newFacts, options)

	switch {
	case newFacts.Write.missing() && (hint != "" || !wroteOnItsOwn(oldFacts, newFacts, options.Volumes)):
		return checkf(checkPlacement, Skip,
			"the -write command is not in the new image; use one that both images have")
	case hint != "":
		check.Detail += "; the -write command failed on the new image"
	}

	return unsure(check, hint)
}

func wroteOnItsOwn(oldFacts, newFacts Facts, volumes []string) bool {
	return slices.ContainsFunc(volumes, func(volume string) bool {
		return newFacts.Volumes[volume].Files == 0 && oldFacts.KeptFromReady[volume].Files > 0
	})
}

func shorten(places []string) []string {
	if hidden := len(places) - maxListedPlaces; hidden > 0 {
		return append(slices.Clip(places[:maxListedPlaces]), fmt.Sprintf("%d more", hidden))
	}

	return places
}

func unsure(check Check, hint string) Check {
	if hint != "" {
		check.Status, check.Detail = Skip, check.Detail+hint
	}

	return check
}

func judgeRecreate(oldFacts, newFacts Facts, options Options) Check {
	if len(options.Volumes) == 0 {
		return checkf(checkRecreate, Skip, "no volumes; name one with -v")
	}

	onlyNewStopped := oldFacts.Restarted && !newFacts.Restarted
	if !onlyNewStopped && (!oldFacts.Restarted || !oldFacts.keepsData()) {
		if check, failed := judgeFailedAtFirst(oldFacts, newFacts, options); failed {
			return check
		}
	}

	switch {
	case !oldFacts.Restarted:
		return checkf(checkRecreate, Skip, "the old image does not restart on its own data either%s",
			hostnameAdvice(options))
	case !newFacts.Restarted:
		return judgeNoRestart(newFacts, options)
	case !oldFacts.Read.Ran:
		return checkf(checkRecreate, Skip,
			"both start again, but the data was not read back; add -write and -read")
	case !oldFacts.keepsData() && !oldFacts.Write.Ran:
		return checkf(checkRecreate, Skip, "the old image does not read the same from its own data either%s",
			hostnameAdvice(options))
	case !oldFacts.keepsData():
		return checkf(checkRecreate, Skip, "the old image does not keep the -write data either%s",
			hostnameAdvice(options))
	default:
		return judgeKeptData(oldFacts, newFacts, options).
			notingEmptyAnswers(oldFacts.Read, newFacts.Read, newFacts.ReadAgain)
	}
}

func judgeNoRestart(newFacts Facts, options Options) Check {
	check := checkf(checkRecreate, Break, "after recreating the container, the new image %s", newFacts.RestartError)
	guessed := readinessHint(newFacts, options) != ""
	proven := newFacts.answeredAtFirst() || newFacts.keepsData()

	if newFacts.Killed && guessed && !proven && newFacts.volumeFiles() > 0 {
		return checkf(checkRecreate, Skip, "the new image was killed at its first stop, "+
			"and it may not have finished starting; add -ready to be sure; %s", check.Detail)
	}

	return check
}

func hostnameAdvice(options Options) string {
	if options.Hostname != "" {
		return ""
	}

	return "; if it stores data under its host name, set one with -hostname"
}

func judgeKeptData(oldFacts, newFacts Facts, options Options) Check {
	mask := newMasker(options.Env)

	switch {
	case newFacts.commandMissing():
		return checkf(checkRecreate, Skip,
			"the -write or -read command is not in the new image; use one that both images have")
	case newFacts.Write.Ran && !newFacts.Write.OK:
		return judgeFailedWrite(oldFacts, newFacts, options)
	case !newFacts.Read.OK:
		return judgeFailedRead(oldFacts, newFacts, options)
	case !newFacts.keepsData():
		return judgeChangedData(oldFacts, newFacts, mask)
	case !newFacts.Read.showsSameAs(oldFacts.Read) && newFacts.Read.showsNothing(oldFacts.Read):
		return checkf(checkRecreate, Break,
			"the -read command prints no data on the new image (%s), but %s on the old one",
			said(newFacts.Read), said(oldFacts.Read))
	case oldFacts.hadNothingToRead(newFacts.Read):
		return checkf(checkRecreate, Skip, "%s%s", notKeptBack, lostOnStderr(oldFacts.Read, newFacts.Read, mask))
	default:
		return compareKeptData(oldFacts.Read, newFacts.Read, newFacts.ReadAgain, mask)
	}
}

func judgeFailedAtFirst(oldFacts, newFacts Facts, options Options) (Check, bool) {
	switch {
	case newFacts.commandMissing():
		return Check{}, false
	case oldFacts.Write.OK && newFacts.Write.Ran && !newFacts.Write.OK:
		return judgeFailedWrite(oldFacts, newFacts, options), true
	case oldFacts.Read.OK && !newFacts.Read.OK:
		return judgeFailedRead(oldFacts, newFacts, options), true
	default:
		return Check{}, false
	}
}

func judgeFailedWrite(oldFacts, newFacts Facts, options Options) Check {
	return unsure(checkf(checkRecreate, Break, "the -write command fails on the new image: %s",
		whyWriteFailed(newFacts.Write, oldFacts, newFacts)), readinessHint(newFacts, options))
}

func judgeFailedRead(oldFacts, newFacts Facts, options Options) Check {
	return unsure(checkf(checkRecreate, Break, "the -read command fails on the new image: %s",
		whyReadFailed(newFacts.Read, oldFacts, newFacts)), readinessHint(newFacts, options))
}

func judgeChangedData(oldFacts, newFacts Facts, mask func(string) string) Check {
	read, again := newFacts.Read, newFacts.ReadAgain
	before, after := read.linesLike(read), again.linesLike(read)
	missing, added := withoutEach(before, after), withoutEach(after, before)

	switch {
	case again.OK && len(missing) == 0 && read.Output == "":
		return checkf(checkRecreate, Break,
			"the -read command prints nothing at first, and %s once the container was recreated", said(again))
	case again.OK && len(missing) == 0 && read.Stdout != "":
		return checkf(checkRecreate, Break,
			"after the container was recreated, the -read command prints on standard output "+
				"every line it printed there before, and also: %s", shown(added[0]))
	case again.OK && len(missing) == 0:
		return checkf(checkRecreate, Break,
			"after the container was recreated, the -read command prints every line it printed before, and also: %s",
			shown(added[0]))
	case again.OK && read.Stdout == "" && again.Output != "" && len(added) > 0:
		return checkf(checkRecreate, Break,
			"the -read command printed nothing on standard output before the container was recreated, "+
				"and other lines afterwards: %s; %s", shown(added[0]), lostLine(before, after, firstAnswer, mask))
	default:
		return checkf(checkRecreate, Break,
			"DATA LOST: it was readable, then gone once the container was recreated (%s)",
			whyReadFailed(again, oldFacts, newFacts))
	}
}

func compareKeptData(oldRead, newRead, newReadAgain Probe, mask func(string) string) Check {
	between, afterwards := newRead.rearranged(oldRead), newReadAgain.rearranged(newRead)
	if afterwards != "" {
		afterwards = "the new image prints its lines " + afterwards + " after the container is recreated"
	}

	switch {
	case !newRead.showsSameLinesAs(oldRead):
		detail := fmt.Sprintf(
			"each keeps what it shows, but the -read command prints %s on the old image and %s on the new one",
			said(oldRead), said(newRead)) + lostOnStderr(oldRead, newRead, mask)
		if afterwards != "" {
			detail += "; " + afterwards
		}

		return checkf(checkRecreate, Note, "%s", detail)
	case between != "":
		return checkf(checkRecreate, Note,
			"data survives in both, but the new image prints the lines of the old one %s", between)
	case afterwards != "":
		return checkf(checkRecreate, Note, "data survives in both, but %s", afterwards)
	default:
		return checkf(checkRecreate, OK, "data survives in both")
	}
}

func judgeOldData(oldFacts, newFacts Facts, result upgrade, options Options) Check {
	warning, failure := result.read.newWarning(oldFacts.Read), ""
	if options.FailOnWarning {
		failure = oldFacts.warningNeverPrinted(result.read)
	}

	flagged := failure != "" || options.FailOnWarning && oldFacts.lostOnStderrAlone(result.read)
	check := judgeUsingOldData(oldFacts, newFacts, result, options, cmp.Or(failure, warning), flagged)

	return breakIfFlagged(check, flagged).notingEmptyAnswers(oldFacts.Read, result.read)
}

func breakIfFlagged(check Check, flagged bool) Check {
	if flagged && check.Status == Note {
		check.Status = Break
	}

	return check
}

func judgeUsingOldData(
	oldFacts, newFacts Facts, result upgrade, options Options, warning string, flagged bool,
) Check {
	check := judgeReadingOldData(oldFacts, newFacts, result, options, warning)
	unsureCheck, explained := explainByGuess(breakIfFlagged(check, flagged), oldFacts, newFacts, result, options)

	if check.Status == Break && !explained || !result.ran || !oldFacts.Restarted {
		return check
	}

	places := unwritable(newFacts, result.files)

	switch {
	case len(places) > 0:
		return checkf(checkOldData, Break, "the new image runs as uid %s and cannot write to %s, left by the old one",
			strings.Join(newFacts.UIDs, ","), strings.Join(places, ", "))
	case explained:
		return unsureCheck
	case newFacts.WriteAgain.OK && !result.write.OK:
		return checkf(checkOldData, Break,
			"the -write command fails on data written by the old image, but not on the new image's own data: %s",
			whyWriteFailed(result.write, oldFacts, newFacts))
	default:
		return judgeStoppingOnOldData(check, oldFacts, newFacts, result, options)
	}
}

func judgeStoppingOnOldData(check Check, oldFacts, newFacts Facts, result upgrade, options Options) Check {
	switch {
	case (check.Status == Note || oldFacts.hadNothingToRead(result.read)) && result.ending.Killed && !newFacts.Killed:
		return checkf(checkOldData, check.Status,
			"%s; it did not stop on that data and was killed after %s; on its own data it stops in %.1fs",
			check.Detail, options.StopGrace, newFacts.StopTime.Seconds())
	case check.Status == OK && result.ending.Killed && !newFacts.Killed:
		return checkf(checkOldData, Note,
			"the new image reads data written by the old one, but did not stop on it and was killed after %s; "+
				"on its own data it stops in %.1fs", options.StopGrace, newFacts.StopTime.Seconds())
	default:
		return skipUnknownWrites(check, newFacts)
	}
}

func skipUnknownWrites(check Check, newFacts Facts) Check {
	if check.Status == Note || newFacts.FilesError == "" || !newFacts.runsWithoutRoot() {
		return check
	}

	return checkf(checkOldData, Skip, "%s; whether it can write there is not known: %s",
		check.Detail, newFacts.FilesError)
}

type oldDataFailures struct{ start, read, write bool }

func failuresOnOldData(check Check, newFacts Facts, result upgrade) oldDataFailures {
	if check.Status == Break {
		start := result.startError != ""

		return oldDataFailures{start: start, read: !start && result.read.Ran && !result.read.OK}
	}

	return oldDataFailures{write: newFacts.WriteAgain.OK && result.write.Ran && !result.write.OK}
}

func (f oldDataFailures) reason(oldFacts, newFacts Facts, result upgrade) string {
	if f.start {
		return "the new image " + result.startError
	}

	return "the -write command fails: " + whyWriteFailed(result.write, oldFacts, newFacts)
}

func explainByGuess(check Check, oldFacts, newFacts Facts, result upgrade, options Options) (Check, bool) {
	failed := failuresOnOldData(check, newFacts, result)
	hint := readinessHint(newFacts, options)

	switch {
	case failed == oldDataFailures{}:
		return Check{}, false
	case oldFacts.Killed && readinessHint(oldFacts, options) != "" && !oldFacts.keepsData():
		return checkf(checkOldData, Skip, "the old image was killed when it stopped, "+
			"and it may not have finished starting; add -ready to be sure; on its data %s",
			failed.reason(oldFacts, newFacts, result)), true
	case failed.start || hint == "" || newFacts.answeredAtFirst():
		return Check{}, false
	case failed.read:
		return checkf(checkOldData, Skip, "the -read command fails on data written by the old image: %s%s",
			whyReadFailed(result.read, oldFacts, newFacts), hint), true
	default:
		return checkf(checkOldData, Skip, "the -write command fails on data written by the old image: %s%s%s",
			whyWriteFailed(result.write, oldFacts, newFacts), hint, lostOnOldData(oldFacts, result.read, options)), true
	}
}

func lostOnOldData(oldFacts Facts, read Probe, options Options) string {
	if !read.OK || !oldFacts.keepsData() {
		return ""
	}

	return lostOnStderr(oldFacts.Read, read, newMasker(options.Env))
}

func judgeReadingOldData(oldFacts, newFacts Facts, result upgrade, options Options, warning string) Check {
	switch {
	case !result.ran:
		return checkf(checkOldData, Skip, "the old image left no data to try")
	case !oldFacts.Restarted:
		return checkf(checkOldData, Skip, "the old image does not restart on its own data either%s",
			hostnameAdvice(options))
	case result.startError != "":
		return checkf(checkOldData, Break, "on data written by the old image, the new image %s", result.startError)
	case !result.read.Ran:
		return checkf(checkOldData, Skip,
			"the new image starts on the old data, but it was not read back; add -write and -read")
	case result.read.CommandMissing || result.read.MissingInShell && !newFacts.Read.OK:
		return checkf(checkOldData, Skip, "the -read command is not in the new image; use one that both images have")
	case !oldFacts.keepsData():
		return checkf(checkOldData, Skip, "the old image does not read the same from its own data either%s",
			hostnameAdvice(options))
	case !result.read.OK:
		return checkf(checkOldData, Break,
			"the new image starts but does not see data written by the old one (%s)%s",
			whyReadFailed(result.read, oldFacts, newFacts), readinessHint(newFacts, options))
	case !result.read.showsSameLinesAs(oldFacts.Read) && result.read.printsOnlyStderr(oldFacts.Read):
		return judgeOtherStderr(oldFacts, result.read, warning, newMasker(options.Env))
	case !result.read.showsSameLinesAs(oldFacts.Read):
		return judgeOtherLines(oldFacts.Read, result.read, newMasker(options.Env))
	case oldFacts.hadNothingToRead(result.read):
		return checkf(checkOldData, Skip, "%s", notReadBack)
	default:
		return judgeSameLines(result.read.rearranged(oldFacts.Read), warning)
	}
}

func judgeOtherLines(oldRead, newRead Probe, mask func(string) string) Check {
	oldLines, newLines := oldRead.linesLike(oldRead), newRead.linesLike(oldRead)
	if len(oldLines) == 0 {
		return checkf(checkOldData, Break, "on data written by the old image, "+
			"the -read command prints %s on the new image, but nothing on the old one", said(newRead))
	}

	loss := lostLine(oldLines, newLines, oldAnswer, mask)
	if loss == "" {
		return checkf(checkOldData, Break,
			"the new image prints all data written by the old image, but also more than the old one did: %s",
			shown(withoutEach(newLines, oldLines)[0]))
	}

	return checkf(checkOldData, Break,
		"the new image starts but does not see data written by the old one (%s); %s", said(newRead), loss)
}

func judgeOtherStderr(oldFacts Facts, newRead Probe, warning string, mask func(string) string) Check {
	const onData = "on data written by the old image, "

	oldLines, newLines := oldFacts.Read.linesLike(oldFacts.Read), newRead.linesLike(oldFacts.Read)
	loss := lostLine(oldLines, newLines, oldAnswer, mask)

	switch {
	case oldFacts.hadNothingToRead(newRead) && loss != "":
		return checkf(checkOldData, Skip, "%s; %s", notReadBack, loss)
	case oldFacts.hadNothingToRead(newRead):
		return checkf(checkOldData, Skip, "%s", notReadBack)
	case len(oldLines) == 0:
		return checkf(checkOldData, Note,
			onData+"the -read command prints %s on the new image, but nothing on the old one", said(newRead))
	case loss == "":
		return checkf(checkOldData, Note,
			onData+"-read prints nothing on standard output; on standard error it also prints: %s",
			cmp.Or(warning, shown(withoutEach(newLines, oldLines)[0])))
	default:
		return checkf(checkOldData, Note, onData+"-read prints nothing on standard output and %s on standard error; %s",
			cmp.Or(warning, said(newRead)), loss)
	}
}

func judgeSameLines(change, warning string) Check {
	const reads = "the new image reads data written by the old one"

	switch {
	case change != "" && warning != "":
		return checkf(checkOldData, Note, "%s, but prints its lines %s; it also prints: %s", reads, change, warning)
	case change != "":
		return checkf(checkOldData, Note, "%s, but prints its lines %s", reads, change)
	case warning != "":
		return checkf(checkOldData, Note, "%s, but also prints: %s", reads, warning)
	default:
		return checkf(checkOldData, OK, "%s", reads)
	}
}

func shown(line string) string {
	return cmp.Or(line, "(an empty line)")
}

func judgeHealth(oldFacts, newFacts Facts, options Options) Check {
	switch {
	case oldFacts.Health.Ran && !newFacts.Health.OK:
		check := checkf(checkHealth, Break, "works on the old image, fails on the new one: %s",
			why(newFacts.Health, oldFacts.Health))
		if newFacts.Health.CommandMissing {
			return check
		}

		return unsure(check, readinessHint(newFacts, options))
	case oldFacts.Health.Ran:
		return checkf(checkHealth, OK, "works on both")
	case oldFacts.HasHealthcheck && !newFacts.HasHealthcheck:
		check := checkf(checkHealth, Note, "the old image has a built-in HEALTHCHECK, the new one has none")
		check.Unchecked = true

		return check
	default:
		return checkf(checkHealth, Skip, "add -health with the command from your Compose file")
	}
}

func readinessHint(facts Facts, options Options) string {
	if len(options.Ready) > 0 || facts.HasHealthcheck {
		return ""
	}

	return maybeNotStarted
}

func mayStillOpenPorts(facts Facts, options Options) bool {
	return len(facts.Ports) == 0 && readinessHint(facts, options) != ""
}

func judgePorts(oldFacts, newFacts Facts, options Options) Check {
	if reason := cmp.Or(oldFacts.PortsError, newFacts.PortsError); reason != "" {
		return checkf(checkPorts, Skip, "%s", reason)
	}

	unsure := cmp.Or(oldFacts.PortsUnsure, newFacts.PortsUnsure)
	passing := slices.Concat(oldFacts.PassingPorts, newFacts.PassingPorts)
	remark := portsRemark(passing, unsure)

	if unsure == "" && mayStillOpenPorts(oldFacts, options) {
		return checkf(checkPorts, Skip, "the old image listens on no reachable port%s%s",
			readinessHint(oldFacts, options), remark)
	}

	closed := minus(oldFacts.Ports, newFacts.Ports)
	opened := minus(newFacts.Ports, oldFacts.Ports)

	switch {
	case len(closed) > 0:
		return checkf(checkPorts, Break, "the new image no longer listens on %s%s%s",
			strings.Join(closed, ", "), readinessHint(newFacts, options), remark)
	case unsure != "":
		return checkf(checkPorts, Skip, "%s%s", unsure, portsRemark(passing, ""))
	case len(opened) > 0:
		return checkf(checkPorts, Note, "the new image also listens on %s%s", strings.Join(opened, ", "), remark)
	case len(oldFacts.Ports) == 0:
		return checkf(checkPorts, OK, "neither listens on a reachable port%s", remark)
	default:
		return checkf(checkPorts, OK, "both listen on %s%s", strings.Join(oldFacts.Ports, ", "), remark)
	}
}

func portsRemark(passing []string, unsure string) string {
	remark := ""
	if len(passing) > 0 {
		remark = "; not counted, because not every start had them open: " + strings.Join(shorten(passing), ", ")
	}

	if unsure != "" {
		remark += "; " + unsure
	}

	return remark
}

func judgeUser(oldFacts, newFacts Facts) Check {
	if reason := cmp.Or(oldFacts.UIDError, newFacts.UIDError); reason != "" {
		return checkf(checkUser, Skip, "%s", reason)
	}

	oldUIDs, newUIDs := strings.Join(oldFacts.UIDs, ","), strings.Join(newFacts.UIDs, ",")
	if len(minus(oldFacts.UIDs, newFacts.UIDs))+len(minus(newFacts.UIDs, oldFacts.UIDs)) > 0 {
		return checkf(checkUser, Note, "uid %s became %s; files owned by the old uid may not be writable",
			oldUIDs, newUIDs)
	}

	return checkf(checkUser, OK, "both run as uid %s", oldUIDs)
}

func judgeShutdown(oldFacts, newFacts Facts, options Options) Check {
	oldHint := readinessHint(oldFacts, options)

	switch {
	case oldFacts.Killed && oldHint != "":
		return checkf(checkShutdown, Skip, "the old image ignores the stop signal and gets killed%s", oldHint)
	case newFacts.Killed && !oldFacts.Killed:
		return checkf(checkShutdown, Break,
			"the old image stops in %.1fs; the new one ignores the stop signal and is killed after %s%s",
			oldFacts.StopTime.Seconds(), options.StopGrace, readinessHint(newFacts, options))
	case newFacts.Killed:
		return checkf(checkShutdown, Note, "both ignore the stop signal and get killed")
	case oldFacts.Killed:
		return checkf(checkShutdown, Note,
			"the old image ignores the stop signal and gets killed; the new one stops with exit code %d",
			newFacts.ExitCode)
	case oldFacts.ExitCode != newFacts.ExitCode:
		return checkf(checkShutdown, Note, "exit code %d became %d", oldFacts.ExitCode, newFacts.ExitCode)
	default:
		return checkf(checkShutdown, OK, "both stop on their own with exit code %d", oldFacts.ExitCode)
	}
}

func said(probe Probe) string {
	if line := firstLine(probe.Stdout); probe.OK && line != "" {
		return line
	}

	if line := firstLine(probe.Output); line != "" {
		return line
	}

	return "no output"
}

func why(probe Probe, sameCommand ...Probe) string {
	if probe.OK {
		return said(probe)
	}

	printed := map[string]bool{"": true}

	for _, run := range sameCommand {
		if run.OK {
			for _, line := range trimmedLines(run.Output) {
				printed[line] = true
			}
		}
	}

	for _, line := range trimmedLines(probe.Output) {
		if !printed[line] {
			return line
		}
	}

	return said(probe)
}

func whyReadFailed(read Probe, oldFacts, newFacts Facts) string {
	return why(read, oldFacts.Read, oldFacts.ReadAgain, newFacts.Read, newFacts.ReadAgain)
}

func whyWriteFailed(write Probe, oldFacts, newFacts Facts) string {
	return why(write, oldFacts.Write, newFacts.Write, newFacts.WriteAgain)
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")

	return line
}

func minus(values, removed []string) []string {
	drop := map[string]bool{}
	for _, value := range removed {
		drop[value] = true
	}

	var rest []string

	for _, value := range values {
		if !drop[value] {
			rest = append(rest, value)
		}
	}

	return rest
}

func formatSize(bytes int64) string {
	switch {
	case bytes >= megabyte:
		return fmt.Sprintf("%.1f MB", float64(bytes)/megabyte)
	case bytes >= kilobyte:
		return fmt.Sprintf("%.1f KB", float64(bytes)/kilobyte)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
