package compare

import (
	"maps"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const readyAt = 1000

func fileOf(uid int, mode, modified int64) engine.File {
	return engine.File{UID: uid, Mode: mode, Modified: time.Unix(modified, 0)}
}

func folderOf(uid int, mode, modified int64) engine.File {
	folder := fileOf(uid, mode, modified)
	folder.Folder = true

	return folder
}

func TestJudgeWritingToOldData(t *testing.T) {
	t.Parallel()

	const (
		reads  = "the new image reads data written by the old one"
		folder = "runs as uid 999 and cannot write to /data (uid 1, mode 0755)"
	)

	cases := []judgeCase{
		{"owned by another uid", func(*situation) {}, Break, folder},
		{"nothing was read back", func(seen *situation) { seen.result.read = Probe{} }, Break, folder},
		{"the data is not seen either", func(seen *situation) {
			seen.result.read = answered("")
		}, Break, "does not see data"},
		{"the old image does not restart", func(seen *situation) {
			seen.oldFacts.Restarted = false
		}, Skip, "the old image does not restart"},
		{"the new image changed the owner", func(seen *situation) {
			seen.result.files["/data"] = folderOf(999, 0o755, 1)
		}, OK, reads},
		{"the folder is open to others", func(seen *situation) {
			seen.result.files["/data"] = folderOf(1, 0o777, 1)
		}, OK, reads},
		{"the file is open to its group", func(seen *situation) {
			seen.result.files["/data/value"] = fileOf(1, 0o664, 1)
		}, OK, reads},
		{"changed in place", func(seen *situation) {
			seen.newFacts.FilesAtReady["/data/value"] = fileOf(999, 0o644, readyAt-1)
			seen.newFacts.Files["/data"] = folderOf(999, 0o755, readyAt-1)
		}, Break, "cannot write to /data/value (uid 1, mode 0644)"},
		{"written only before it was ready", func(seen *situation) {
			seen.newFacts.FilesAtReady["/data/value"] = fileOf(999, 0o644, readyAt-1)
			seen.newFacts.Files["/data/value"] = fileOf(999, 0o644, readyAt-1)
		}, OK, reads},
		{"written by another user of the container", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(5, 0o644, readyAt)
		}, OK, reads},
		{"written in a folder that the old image does not have", func(seen *situation) {
			seen.newFacts.Files = map[string]engine.File{"/data/sub/value": fileOf(999, 0o644, readyAt)}
		}, Break, folder},
		{"runs as root", func(seen *situation) { seen.newFacts.UIDs = []string{"0", "999"} }, OK, reads},
		{"the uid is not known", func(seen *situation) { seen.newFacts.UIDs = nil }, OK, reads},
	}

	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.newFacts.FilesAtReady = map[string]engine.File{"/data": folderOf(999, 0o755, readyAt-1)}
			seen.newFacts.Files = map[string]engine.File{
				"/data": folderOf(999, 0o755, readyAt), "/data/value": fileOf(999, 0o644, readyAt),
			}
			seen.result.files = map[string]engine.File{
				"/data": folderOf(1, 0o755, 1), "/data/value": fileOf(1, 0o644, 1),
			}

			test.change(seen)
		}
	}

	expectCases(t, checkOldData, cases)
}

func TestJudgeWritingInTheSecondOfReady(t *testing.T) {
	t.Parallel()

	const reads = "the new image reads data written by the old one"

	grown := fileOf(999, 0o644, readyAt)
	grown.Bytes = 2

	open := folderOf(1, 0o777, 1)

	cases := []judgeCase{
		{"before it was ready", func(*situation) {}, OK, reads},
		{"a new file after it was ready", func(seen *situation) {
			delete(seen.newFacts.FilesAtReady, "/data/value")
		}, Break, "cannot write to /data (uid 1, mode 0755)"},
		{"another size after it was ready", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = grown
		}, Break, "cannot write to /data (uid 1, mode 0755)"},
		{"a new file in a folder open to others", func(seen *situation) {
			delete(seen.newFacts.FilesAtReady, "/data/value")
			seen.result.files["/data"] = open
		}, OK, reads},
		{"perhaps replaced, in a folder open to others", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = grown
			seen.result.files["/data"] = open
		}, OK, reads},
		{"next to a new file, in a folder open to others", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(999, 0o644, readyAt+1)
			seen.newFacts.Files["/data/other"] = fileOf(999, 0o644, readyAt)
			seen.result.files["/data"] = open
		}, OK, reads},
		{"next to a removed file, in a folder open to others", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(999, 0o644, readyAt+1)
			seen.newFacts.FilesAtReady["/data/other"] = fileOf(999, 0o644, readyAt)
			seen.result.files["/data"] = open
		}, OK, reads},
		{"changed in place later, in a folder open to others", func(seen *situation) {
			seen.newFacts.Files["/data/value"] = fileOf(999, 0o644, readyAt+1)
			seen.result.files["/data"] = open
		}, Break, "cannot write to /data/value (uid 1, mode 0644)"},
	}

	for i, test := range cases {
		cases[i].change = func(seen *situation) {
			seen.newFacts.FilesAtReady = map[string]engine.File{
				"/data": folderOf(999, 0o755, readyAt), "/data/value": fileOf(999, 0o644, readyAt),
			}
			seen.newFacts.Files = maps.Clone(seen.newFacts.FilesAtReady)
			seen.result.files = map[string]engine.File{
				"/data": folderOf(1, 0o755, 1), "/data/value": fileOf(1, 0o644, 1),
			}

			test.change(seen)
		}
	}

	expectCases(t, checkOldData, cases)
}

func TestJudgeWithoutTheFilesAtReady(t *testing.T) {
	t.Parallel()

	const unknown = "whether it can write there is not known: files kept changing"

	unlisted := func(change func(seen *situation)) func(*situation) {
		return func(seen *situation) {
			seen.newFacts.FilesError = "files kept changing"
			seen.newFacts.Files = map[string]engine.File{"/data/value": fileOf(999, 0o644, readyAt)}
			seen.result.files = map[string]engine.File{"/data": folderOf(1, 0o755, 1)}

			change(seen)
		}
	}

	expectCases(t, checkOldData, []judgeCase{
		{"read", unlisted(func(*situation) {}), Skip, "the new image reads data written by the old one; " + unknown},
		{"not read", unlisted(func(seen *situation) {
			seen.result.read = Probe{}
		}), Skip, "add -write and -read; " + unknown},
		{"the second write fails", unlisted(func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("permission denied")
		}), Break, "not on the new image's own data: permission denied"},
		{"killed on the old data", unlisted(func(seen *situation) {
			seen.result.ending.Killed = true
		}), Note, "killed after 10s"},
		{"a new warning", unlisted(func(seen *situation) {
			seen.result.read = answeredWithWarning(seen.oldFacts.Read.Stdout, "this value is old")
		}), Note, "this value is old"},
		{"a new warning, with -fail-on-warning", unlisted(func(seen *situation) {
			seen.result.read = answeredWithWarning(seen.oldFacts.Read.Stdout, "this value is old")
			seen.options.FailOnWarning = true
		}), Break, "this value is old"},
		{"another answer on standard error alone", unlisted(func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("value 42"), onlyWarned("value 42")
			seen.result.read = onlyWarned("insecure")
		}), Note, "missing: value 42"},
		{"another answer on standard error alone, with -fail-on-warning", unlisted(func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("value 42"), onlyWarned("value 42")
			seen.result.read = onlyWarned("insecure")
			seen.options.FailOnWarning = true
		}), Break, "missing: value 42"},
		{"another answer on standard error alone, without -write", unlisted(func(seen *situation) {
			seen.oldFacts.Write = Probe{}
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("value 42"), onlyWarned("value 42")
			seen.result.read = onlyWarned("insecure")
			seen.options.FailOnWarning = true
		}), Skip, "missing: value 42; " + unknown},
		{"no answer where the old one was on standard error", unlisted(func(seen *situation) {
			seen.oldFacts.Read, seen.oldFacts.ReadAgain = onlyWarned("value 42"), onlyWarned("value 42")
			seen.result.read = answered("")
		}), Break, "does not see data written by the old one"},
		{"runs as root", unlisted(func(seen *situation) {
			seen.newFacts.UIDs = []string{"0"}
		}), OK, "reads data written by the old one"},
	})
}

func TestJudgeTheSecondWrite(t *testing.T) {
	t.Parallel()

	expectCases(t, checkOldData, []judgeCase{
		{"fails only on the old data", func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = answered(""), failed("permission denied")
		}, Break, "not on the new image's own data: permission denied"},
		{"fails on both", func(seen *situation) {
			seen.newFacts.WriteAgain, seen.result.write = failed("exists"), failed("exists")
		}, OK, "reads data written by the old one"},
	})
}

func TestJudgeStoppingOnOldData(t *testing.T) {
	t.Parallel()

	killed := func(seen *situation) {
		seen.result.ending.Killed = true
	}

	expectCases(t, checkOldData, []judgeCase{
		{"killed only on the old data", killed, Note, "killed after 10s; on its own data it stops in 0.5s"},
		{"killed only on the old data, after a new warning", func(seen *situation) {
			killed(seen)
			seen.result.read = answeredWithWarning("42", "collation changed\nHINT")
		}, Note, "reads data written by the old one, but also prints: collation changed; " +
			"it did not stop on that data and was killed after 10s; on its own data it stops in 0.5s"},
		{"killed on both", func(seen *situation) {
			killed(seen)
			seen.newFacts.Killed = true
		}, OK, "reads data written by the old one"},
		{"killed, but nothing was read", func(seen *situation) {
			killed(seen)
			seen.result.read = Probe{}
		}, Skip, "add -write and -read"},
	})
}
