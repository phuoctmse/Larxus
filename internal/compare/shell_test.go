package compare

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type shellCase struct {
	argv   []string
	code   int
	stderr string
	want   bool
}

func expectShellCases(t *testing.T, cases []shellCase) {
	t.Helper()

	for _, test := range cases {
		result := engine.ExecResult{Code: test.code, Output: test.stderr, Stderr: test.stderr}
		if got := missingInShell(test.argv, result); got != test.want {
			t.Errorf("%q exits with %d and prints %q: got %t, want %t",
				test.argv, test.code, test.stderr, got, test.want)
		}
	}
}

func TestShellSaysThatACommandIsMissing(t *testing.T) {
	t.Parallel()

	const put = "client put"

	expectShellCases(t, []shellCase{
		{[]string{"sh", "-c", put}, 127, "sh: client: not found", true},
		{[]string{"sh", "-c", put}, 127, "sh: line 0: client: not found", true},
		{[]string{"/bin/sh", "-c", put}, 127, "/bin/sh: line 0: client: not found", true},
		{[]string{"ash", "-c", put}, 127, "ash: line 0: client: not found", true},
		{[]string{"sh", "-c", put}, 127, "sh: 1: client: not found", true},
		{[]string{"/bin/dash", "-c", put}, 127, "/bin/dash: 1: client: not found", true},
		{[]string{"bash", "-c", put}, 127, "bash: line 1: client: command not found", true},
		{[]string{"/bin/bash", "-c", put}, 127, "/bin/bash: line 1: client: command not found", true},
		{[]string{"sh", "-c", put}, 127, "sh: line 1: client: command not found", true},
		{[]string{"sh", "-c", "exec client put"}, 127, "sh: exec: line 0: client: not found", true},
		{[]string{"sh", "-c", "exec client put"}, 127, "sh: 1: exec: client: not found", true},
		{[]string{"bash", "-c", "exec client put"}, 127, "bash: line 1: exec: client: not found", true},
		{[]string{"sh", "-c", "/opt/client put"}, 127, "sh: 1: /opt/client: not found", true},
		{[]string{"sh", "-c", "cd /data&&client put"}, 127, "sh: 1: client: not found", true},
		{[]string{"sh", "-c", "echo a\nclient put"}, 127, "sh: 2: client: not found", true},
		{[]string{"sh", "-c", put, "name", "v"}, 127, "name: 1: client: not found", true},
		{[]string{"sh", "-ec", put}, 127, "sh: 1: client: not found", true},
		{[]string{"sh", "-c", "-e", put}, 127, "sh: 1: client: not found", true},
		{[]string{"sh", "-lc", put}, 127, "sh: 1: client: not found", true},
		{[]string{"bash", "-o", "pipefail", "-c", put}, 127, "bash: line 1: client: command not found", true},
		{[]string{"bash", "-c", "-o", "pipefail", put}, 127, "bash: line 1: client: command not found", true},
		{[]string{"bash", "-Eeuo", "pipefail", "-c", put}, 127, "bash: line 1: client: command not found", true},
		{[]string{"bash", "+o", "posix", "+e", "-c", put}, 127, "bash: line 1: client: command not found", true},
		{[]string{"sh", "-c", put}, 127, "a warning\r\nsh: 1: client: not found\n", true},
	})

	redirected := engine.ExecResult{Code: 127, Output: "sh: 1: client: not found", Stdout: "sh: 1: client: not found"}
	if !missingInShell([]string{"sh", "-c", "client put 2>&1"}, redirected) {
		t.Error("the message is on standard output, but it was not seen")
	}
}

func TestSomethingElseThanAMissingCommandInTheShell(t *testing.T) {
	t.Parallel()

	const (
		put     = "client put"
		message = "sh: 1: client: not found"
	)

	expectShellCases(t, []shellCase{
		{[]string{"sh", "-c", put}, 127, "", false},
		{[]string{"sh", "-c", put}, 127, "client: cannot load the library", false},
		{[]string{"sh", "-c", put}, 127, "key: not found", false},
		{[]string{"sh", "-c", put}, 127, "client: not found", false},
		{[]string{"sh", "-c", put}, 127, "client: table client: not found", false},
		{[]string{"sh", "-c", put}, 127, "sh: client: not found in the table", false},
		{[]string{"sh", "-c", put}, 1, message, false},
		{[]string{"sh", "-c", put}, 126, message, false},
		{[]string{"sh", "-c", put}, 0, message, false},
		{[]string{"sh", "-c", put}, 127, "/bin/client: 2: helper: not found", false},
		{[]string{"sh", "-c", put}, 127, "/bin/client: line 1: helper: command not found", false},
		{[]string{"sh", "-c", put}, 127, "sh: 1: helper: not found", false},
		{[]string{"sh", "-c", put}, 127, "sh: 1: cli: not found", false},
		{[]string{"sh", "-c", ". /lib.sh"}, 127, "sh: 1: /lib.sh: helper: not found", false},
		{[]string{"sh", "-c", ". /lib.sh"}, 127, "sh: /lib.sh: line 1: helper: not found", false},
		{[]string{"sh", "-c", "warm; client put"}, 127, "sh: 1: warm: not found\nclient: no space left", false},
		{[]string{"sh", "-c", "$CLIENT put"}, 127, message, false},
		{[]string{"bash", "-c", "/client"}, 127, "bash: line 1: /client: No such file or directory", false},
		{[]string{"bash", "-c", "/c"}, 127, "bash: line 1: /c: cannot execute: required file not found", false},
		{[]string{"bash", "-c", put}, 127, message, false},
		{[]string{"client", "put"}, 127, message, false},
		{[]string{"client", "-c", "put"}, 127, "client: put: not found", false},
		{[]string{"sh", "/client", "put"}, 127, message, false},
		{[]string{"sh", "-c"}, 127, message, false},
		{[]string{"sh"}, 127, message, false},
	})
}

func TestACommandLineWithMoreThanAShellAndItsScript(t *testing.T) {
	t.Parallel()

	const (
		put     = "client put"
		message = "sh: 1: client: not found"
	)

	expectShellCases(t, []shellCase{
		{[]string{"/wrap", "sh", "-c", put}, 127, message, false},
		{[]string{"env", "A=1", "sh", "-c", put}, 127, message, false},
		{[]string{"timeout", "5", "sh", "-c", put}, 127, message, false},
		{[]string{"busybox", "sh", "-c", put}, 127, "sh: line 0: client: not found", false},
		{[]string{"sh", "/store.sh", "-c", put}, 127, message, false},
		{[]string{"sh", "-e", "/store.sh", "-c", put}, 127, message, false},
		{[]string{"sh", "-o", "/store.sh", "-c", put}, 127, message, false},
		{[]string{"sh", "-e", "pipefail", "-c", put}, 127, message, false},
		{[]string{"sh", "+c", put}, 127, message, false},
		{[]string{"sh", "-c", "--", put}, 127, message, false},
		{[]string{"sh", "-ic", put}, 127, message, false},
		{[]string{"sh", "-o", "interactive", "-c", put}, 127, message, false},
		{[]string{"bash", "--rcfile", "/x", "-c", put}, 127, "bash: line 1: client: command not found", false},
		{[]string{"bash", "--posix", "-c", put}, 127, "bash: line 1: client: command not found", false},
		{[]string{"bash", "-kc", put}, 127, "bash: line 1: client: command not found", false},
		{[]string{"bash", "-o", "keyword", "-c", put}, 127, "bash: line 1: client: command not found", false},
		{[]string{"bash", "-o", "history", "-c", put}, 127, "bash: line 1: client: command not found", false},
		{[]string{"sh", "-c", "-e"}, 127, message, false},
		{nil, 127, message, false},
	})
}

func shellMissed() Probe {
	return Probe{Ran: true, MissingInShell: true, Output: "sh: 1: put: not found"}
}

func shellMissesWrite(seen *situation) { seen.newFacts.Write = shellMissed() }

func shellMissesRead(seen *situation) {
	seen.newFacts.Read, seen.newFacts.ReadAgain, seen.result.read = shellMissed(), shellMissed(), shellMissed()
}

func newWroteNothing(seen *situation) { seen.newFacts.Volumes = nil }

func TestJudgeACommandThatTheShellMisses(t *testing.T) {
	t.Parallel()

	const (
		either = "the -write or -read command is not in the new image; use one that both images have"
		lost   = "the old image wrote 3 files to /data, the new one wrote none there"
		noKept = "the old image does not keep the -write data either; " +
			"if it stores data under its host name, set one with -hostname"
		noRestartEither = "the old image does not restart on its own data either; " +
			"if it stores data under its host name, set one with -hostname"
	)

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	skipped := func(detail string) Check { return Check{Status: Skip, Detail: detail} }
	noWrite := skipped("the -write command is not in the new image; use one that both images have")
	both := all(newWroteNothing, shellMissesWrite, shellMissesRead)

	expectGuesses(t, checkPlacement, []guessCase{
		sameFor("both", both, noWrite),
		sameFor("only -write", all(newWroteNothing, shellMissesWrite), noWrite),
		sameFor("only -read", shellMissesRead, Check{Status: OK, Detail: "both write to /data"}),
		unsureWhenNewGuessed("the old image wrote there on its own", all(both, func(seen *situation) {
			seen.oldFacts.KeptFromReady = map[string]Tally{"/data": wrote(1)}
		}), broke(lost), noWrite),
		sameFor("the data went elsewhere", all(both, func(seen *situation) {
			seen.newFacts.Strays = strayOf("/var/db", megabyte)
		}), broke(lost+"; it wrote to /var/db (1 files, 1.0 MB) instead, which is deleted with the container")),
	})

	expectGuesses(t, checkRecreate, []guessCase{
		sameFor("both", both, skipped(either)),
		sameFor("only -write", shellMissesWrite, skipped(either)),
		sameFor("only -write, and -read finds nothing", all(shellMissesWrite, readFailedAtFirst), skipped(either)),
		sameFor("only -read", shellMissesRead, skipped(either)),
		sameFor("only -read, without -write", all(noWriteGiven, shellMissesRead), skipped(either)),
		sameFor("the old image does not restart", all(both, oldDoesNotRestart), skipped(noRestartEither)),
		sameFor("the old image does not keep its data", all(both, oldForgets), skipped(noKept)),
		sameFor("the new image does not restart", all(both, doesNotRestart), broke(noRestart)),
		unsureWhenNewGuessed("-write fails on its own", all(writeFailedAtFirst, shellMissesRead),
			broke(writeRefused), skipped(writeRefused+mayNotHaveStarted)),
		unsureWhenNewGuessed("-write fails on its own, and the old image does not restart",
			all(writeFailedAtFirst, shellMissesRead, oldDoesNotRestart),
			broke(writeRefused), skipped(writeRefused+mayNotHaveStarted)),
		sameFor("only after the restart", func(seen *situation) { seen.newFacts.ReadAgain = shellMissed() },
			broke("DATA LOST: it was readable, then gone once the container was recreated (sh: 1: put: not found)")),
	})
}

func TestJudgeOldDataWhenTheShellMissesACommand(t *testing.T) {
	t.Parallel()

	const unseen = "the new image starts but does not see data written by the old one (sh: 1: put: not found)"

	broke := func(detail string) Check { return Check{Status: Break, Detail: detail} }
	noRead := Check{Status: Skip, Detail: "the -read command is not in the new image; use one that both images have"}
	both := all(newWroteNothing, shellMissesWrite, shellMissesRead)

	expectGuesses(t, checkOldData, []guessCase{
		sameFor("both", both, noRead),
		sameFor("both, with -fail-on-warning", all(both, failOnWarning), noRead),
		sameFor("only -read", shellMissesRead, noRead),
		sameFor("-read fails in the first run, and is not found on the old data", func(seen *situation) {
			seen.newFacts.Read, seen.result.read = failed("refused"), shellMissed()
		}, noRead),
		unsureWhenNewGuessed("only on the old data", func(seen *situation) { seen.result.read = shellMissed() },
			broke(unseen), broke(unseen+mayNotHaveStarted)),
		sameFor("without a shell, only on the old data", func(seen *situation) {
			seen.result.read = Probe{Ran: true, CommandMissing: true, Output: "no such program"}
		}, noRead),
		sameFor("only -write", all(newWroteNothing, shellMissesWrite), Check{
			Status: OK, Detail: "the new image reads data written by the old one",
		}),
		sameFor("the new image does not start on it", all(both, exitsOnOldData), broke(exitBroke)),
		sameFor("the files cannot be written", all(both, leftUnwritable), broke(cannotWrite)),
	})
}

func TestJudgeHealthThatTheShellMissesAsAFailure(t *testing.T) {
	t.Parallel()

	const fails = "works on the old image, fails on the new one: sh: 1: put: not found"

	expectGuesses(t, checkHealth, []guessCase{
		unsureWhenNewGuessed("the shell misses it", func(seen *situation) {
			seen.newFacts.Health = shellMissed()
		}, Check{Status: Break, Detail: fails}, Check{Status: Skip, Detail: fails + mayNotHaveStarted}),
	})
}

type shellDocker struct {
	dyingDocker

	misses      map[string]int
	exitsAfter  string
	missesAsked int
}

func (f *shellDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	const message = "sh: 1: client: not found"

	id, call := path.Base(path.Dir(req.URL.Path)), path.Base(req.URL.Path)

	switch {
	case call == "exec":
		var command creation
		if err := json.NewDecoder(req.Body).Decode(&command); err != nil {
			http.Error(res, err.Error(), http.StatusBadRequest)

			return
		}

		fmt.Fprintf(res, `{"Id":"%s"}`, f.start(id, strings.Join(command.Cmd, " ")))
	case call == "start" && strings.HasPrefix(id, "missed"):
		answerOnStderr(res, message)
	case call == "json" && strings.HasPrefix(id, "missed"):
		fmt.Fprint(res, `{"ExitCode":127}`)
	default:
		f.dyingDocker.ServeHTTP(res, req)
	}
}

func (f *shellDocker) start(id, command string) string {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	from, _, _ := strings.Cut(id, "-")
	if f.misses[id+" "+command] > 0 {
		from = id
	}

	if f.misses[from+" "+command] == 0 {
		return "command"
	}

	f.misses[from+" "+command]--
	f.missesAsked++
	f.dead = f.dead || f.dies == id && f.exitsAfter == command

	return "missed"
}

func answerOnStderr(res http.ResponseWriter, text string) {
	fmt.Fprintf(res, "%s%s", []byte{2, 0, 0, 0, 0, 0, 0, byte(len(text) & 0xff)}, text)
}

const (
	shellReady  = "sh -c client ready"
	shellWrite  = "sh -c client put"
	shellRead   = "sh -c client get"
	shellHealth = "/bin/sh -c client ok"
	always      = 1 << 30
)

func runInShell(t *testing.T, all *sync.WaitGroup, fake *shellDocker, check func(report Report, err error)) {
	t.Helper()

	fake.created = map[string]int{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, fake))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	all.Go(func() {
		check(Run(t.Context(), client, Options{
			Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute,
			Ready: []string{"sh", "-c", "client ready"}, Write: []string{"sh", "-c", "client put"},
			Read: []string{"sh", "-c", "client get"}, Health: []string{"/bin/sh", "-c", "client ok"},
		}, t.Logf))
	})
}

func TestRunWithACommandThatTheShellMisses(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")

	var all sync.WaitGroup
	defer all.Wait()

	for _, test := range []struct {
		name   string
		fake   *shellDocker
		check  string
		want   Status
		detail string
	}{
		{"-write", &shellDocker{misses: map[string]int{"new " + shellWrite: always}}, checkRecreate, Skip, "is not in"},
		{"-read", &shellDocker{misses: map[string]int{"new " + shellRead: always}}, checkOldData, Skip, "is not in"},
		{
			"-ready some time after the start", &shellDocker{misses: map[string]int{"new " + shellReady: 3}},
			checkStart, OK, "both start",
		},
		{
			"-health", &shellDocker{misses: map[string]int{"new " + shellHealth: always}},
			checkHealth, Break, "fails on the new one: sh: 1: client: not found",
		},
		{
			"-write, and the image exits", &shellDocker{
				dies: "new-1", exitsAfter: shellWrite,
				misses: map[string]int{"new " + shellWrite: always},
			}, checkStart, Break, "the new image became ready, then exited with code 3",
		},
		{
			"-read, only on the old data", &shellDocker{misses: map[string]int{"new-3 " + shellRead: always}},
			checkOldData, Break, "does not see data written by the old one (sh: 1: client: not found)",
		},
		{
			"-read, and the image exits on the old data", &shellDocker{
				dies: "new-3", exitsAfter: shellRead,
				misses: map[string]int{"new " + shellRead: always},
			}, checkOldData, Break, "the new image became ready, then exited with code 3",
		},
	} {
		runInShell(t, &all, test.fake, func(report Report, err error) {
			if err != nil || test.fake.missesAsked == 0 {
				t.Errorf("%s: %v after %d missed commands", test.name, err, test.fake.missesAsked)

				return
			}

			expectCheck(t, report.Checks, test.check, judgeCase{name: test.name, want: test.want, detail: test.detail})
		})
	}
}
