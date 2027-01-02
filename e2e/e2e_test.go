//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/compare"
	"github.com/phuoctmse/larxus/internal/engine"
)

const base = `FROM scratch
COPY app /app
COPY app /bin/sh
COPY --chown=1000:1000 empty /data
COPY --chown=1000:1000 empty /other
COPY --chown=2000:2000 empty /data2000
ENV DATA=/data LISTEN=0.0.0.0:8080
USER 1000
VOLUME /data
CMD ["/app","serve"]
`

const (
	ownerVariable = "LARXUS_E2E_OWNER"
	fixtureLabel  = "larxus-fixture"
)

const (
	app       = "/app"
	placement = "data placement"
	recreate  = "recreate"
	oldData   = "old data"
	ports     = "ports"
	shutdown  = "shutdown"
)

const memoryLimit = 64 << 20

func dockerfiles() map[string]string {
	withoutVolume := strings.Replace(base, "VOLUME /data\n", "", 1)
	ownedByOther := strings.Replace(base,
		"COPY --chown=1000:1000 empty /data\n", "COPY --chown=2000:2000 empty /data\n", 1)
	nested := strings.Replace(base,
		"VOLUME /data\n", "COPY --chown=1000:1000 empty /data/deep\nENV DATA=/data/deep\nVOLUME /data/deep\n", 1)

	withoutShell := strings.Replace(ownedByOther, "COPY app /bin/sh\n", "", 1)

	images := map[string]string{
		"base":     base,
		"shared":   base + "ENV SHARED=1\n",
		"open":     base + "ENV SHARED=1 OPEN=1\n",
		"reader":   withoutShell + "ENV SHARED=1\nUSER 2000\n",
		"once":     base + "ENV ONCE=1\n",
		"bulky":    base + "ENV BULK=1\n",
		"late":     ownedByOther + "ENV BULK=1 LATE=1\nUSER 2000\n",
		"churning": ownedByOther + "ENV BULK=1 CHURN=1\nUSER 2000\n",
		"onceuid":  ownedByOther + "ENV ONCE=1\nUSER 2000\n",
		"nested":   nested,
		"around":   nested + "VOLUME /data\n",
		"moved":    withoutVolume + "ENV DATA=/other\n",
		"anon":     withoutVolume + "ENV DATA=/other\nVOLUME /other\n",
		"uid":      ownedByOther + "USER 2000\n",
		"novolume": withoutVolume,
		"noshell":  strings.Replace(base, "COPY app /bin/sh\n", "", 1),
		"stubborn": base + "ENV STUBBORN=1\n",
		"loopback": base + "ENV LISTEN=127.0.0.1:8080\n",
		"port":     base + "ENV LISTEN=0.0.0.0:9090\n",
		"crash":    base + "ENV CRASH=1\n",
		"writes":   base + "ENV ALSO_WRITE=/other/file\n",
		"root":     base + "USER 0\n",
		"large":    base + "ENV LARGE=/data/db ALSO_WRITE=/other/app/cache\n",
		"leaks":    base + "ENV LARGE=/other/app/db ALSO_WRITE=/other/app/cache\n",
		"large2":   base + "ENV LARGE=/data/db ALSO_WRITE=/other/cache\n",
		"touches":  base + "COPY --chown=1000:1000 empty /tools\nCOPY app /tools/app\nENV CHMOD=/tools\n",
		"leaks2":   base + "ENV LARGE=/other/db ALSO_WRITE=/other/index\n",
		"hungry":   base + "ENV HUNGRY=1\n",
		"fragile":  base + "ENV FRAGILE=1\n",
		"warns":    base + "ENV WARN=\"this value is old\"\n",
		"alarmed":  base + "ENV WARN=\"this value is old;this disk is full\"\n",
		"reversed": base + "ENV REVERSE=1\n",
		"drops":    base + "ENV DROP=1\n",
		"rebuilt":  base + "LABEL rebuilt=1\nENV UNRELATED=1\n",
		"wrongcmd": base + "CMD [\"/app\",\"wrong\"]\n",
		"hostname": base + "ENV BY_HOSTNAME=1\n",
		"slow":     withoutVolume + "ENV SLOW=1h\n",
		"halfway":  base + "ENV SLOW=1h HALFWAY=1\n",
		"warming":  base + "ENV WARMUP=12s\n",
		"mute":     base + "ENV WARMUP=1h\n",
		"wipes":    base + "ENV WIPE=1\n",
		"renamed":  base + "ENV FILE=v2\n",
		"entry":    base + "ENTRYPOINT [\"/app\"]\nCMD [\"serve\"]\n",
		"quiet":    base + "ENV QUIET=1\n",
		"bare":     strings.Replace(base, "COPY app /bin/sh\n", "", 1) + "ENV QUIET=1\n",
	}
	maps.Copy(images, moreDockerfiles())

	return images
}

func moreDockerfiles() map[string]string {
	client := base + "COPY app /bin/client\n"
	inVolume := strings.Replace(base, "VOLUME", "COPY --chown=1000:1000 app /data/client\nVOLUME", 1)

	return map[string]string{
		"udp":      base + "ENV LISTEN_UDP=udp4/0.0.0.0:5353\n",
		"udp6":     base + "ENV LISTEN_UDP=udp6/[::]:5353\n",
		"hidden":   base + "ENV LISTEN_UDP=\"udp4/127.0.0.1:5353 udp6/[::]:40000\"\n",
		"changing": base + "ENV LISTEN_UDP=\"udp4/0.0.0.0:5353" + strings.Repeat(" udp4/0.0.0.0:changing", 3) + "\"\n",
		"crowded":  base + "ENV LISTEN=0.0.0.0:9090 LISTEN_UDP=\"" + strings.Repeat(" udp4/127.0.0.1:0", 600) + "\"\n",
		"single":   base + "ENV SINGLEUSE=1\n",
		"noput":    base + "ENV REFUSE=put\n",
		"noget":    base + "ENV REFUSE=get\n",
		"client":   client,
		"tidy":     client + "ENV QUIET=1\n",
		"cannot":   client + "ENV QUIET=1 REFUSE=put\n",
		"forgets":  client + "ENV QUIET=1 WIPE=1\n",
		"helpless": client + "ENV QUIET=1 HELPER=helper\n",
		"flushes":  client + "COPY app /bin/flush\nENV QUIET=1\n",
		"astray":   client + "COPY --chown=1000:1000 empty /tmp\nENV QUIET=1 DATA=/tmp\n",
		"installs": inVolume + "ENV QUIET=1 PATH=/data:/bin\n",
	}
}

func owner() string { return os.Getenv(ownerVariable) }

func imageRef(name string) string { return "larxus-fixture:" + owner() + "-" + name }

func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "larxus")
	if err != nil {
		panic(err)
	}

	defer func() {
		if err := os.RemoveAll(folder); err != nil {
			panic(err)
		}
	}()

	if err := os.Setenv(ownerVariable, rand.Text()); err != nil {
		panic(err)
	}

	ctx := context.Background()

	defer removeImages(ctx)

	buildImages(ctx, folder)
	m.Run()
}

func buildImages(ctx context.Context, folder string) {
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(folder, "app"), "./fixture")

	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	mustRun(build)

	if err := os.Mkdir(filepath.Join(folder, "empty"), 0o750); err != nil {
		panic(err)
	}

	from := "FROM scratch\n"
	labelled := from + "LABEL " + fixtureLabel + "=" + owner() + "\n"

	for name, dockerfile := range dockerfiles() {
		image := exec.CommandContext(ctx, "docker", "build", "-q", "-t", imageRef(name), "-f", "-", folder)
		image.Stdin = strings.NewReader(strings.Replace(dockerfile, from, labelled, 1))
		mustRun(image)
	}
}

func removeImages(ctx context.Context) {
	args := []string{"image", "rm", "--force"}
	for name := range dockerfiles() {
		args = append(args, imageRef(name))
	}

	mustRun(exec.CommandContext(ctx, "docker", args...))
}

func mustRun(command *exec.Cmd) {
	if output, err := command.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("%v: %v\n%s", command.Args, err, output))
	}
}

func compareOptions(oldName, newName string) compare.Options {
	return compare.Options{
		Old: imageRef(oldName), New: imageRef(newName),
		Ready: []string{app, "ok"}, Write: []string{app, "put", "42"}, Read: []string{app, "get"},
		Health:  []string{"/bin/sh", "-c", "/app ok"},
		Timeout: 10 * time.Second, Settle: time.Second, StopGrace: 2 * time.Second,
	}
}

func connect(t *testing.T) *engine.Client {
	t.Helper()

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	docker.Owner = owner()

	return docker
}

func runLarxus(t *testing.T, options compare.Options) (compare.Report, error) {
	t.Helper()

	report, err := compare.Run(t.Context(), connect(t), options, t.Logf)

	checkNothingLeft(t)

	return report, err
}

func checkNothingLeft(t *testing.T) {
	t.Helper()

	if left := leftovers(t); len(left) > 0 {
		t.Errorf("left behind %q", left)
	}
}

func leftovers(t *testing.T) []string {
	t.Helper()

	var names []string

	for _, list := range [][]string{
		{"ps", "--all", "--format", "container {{.Names}}"},
		{"volume", "ls", "--format", "volume {{.Name}}"},
	} {
		args := slices.Concat(list, []string{"--filter", "label=" + engine.Label + "=" + owner()})

		output, err := exec.CommandContext(t.Context(), "docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %v: %v", args, err)
		}

		names = slices.AppendSeq(names, strings.Lines(string(output)))
	}

	return names
}

func breaksIn(report compare.Report) ([]string, string) {
	var names, details []string

	for _, check := range report.Checks {
		if check.Status == compare.Break {
			names = append(names, check.Name)
			details = append(details, check.Detail)
		}
	}

	return names, strings.Join(details, "\n")
}

func TestFindsEachBreakAndNothingElse(t *testing.T) {
	for _, test := range []struct {
		image       string
		onlyBreaks  []string
		mentionedAs string
	}{
		{"base", nil, ""},
		{"rebuilt", nil, ""},
		{"moved", []string{placement, recreate, oldData}, "/other"},
		{"anon", []string{placement, recreate, oldData}, "/other"},
		{"nested", []string{placement, recreate, oldData}, "/data/deep"},
		{"uid", []string{oldData}, "permission denied"},
		{"noshell", []string{"health command"}, "/bin/sh"},
		{"stubborn", []string{shutdown}, "ignores the stop signal"},
		{"loopback", []string{ports}, "8080"},
		{"port", []string{ports}, "8080"},
		{"crash", []string{"start", oldData}, "cannot log in"},
		{"fragile", []string{"start", oldData}, "cannot keep the value"},
	} {
		t.Run(test.image, func(t *testing.T) {
			report, err := runLarxus(t, compareOptions("base", test.image))
			if err != nil {
				t.Fatal(err)
			}

			breaks, details := breaksIn(report)
			if !slices.Equal(breaks, test.onlyBreaks) {
				t.Errorf("breaks = %q, want %q\n%+v", breaks, test.onlyBreaks, report.Checks)
			}

			if !strings.Contains(details, test.mentionedAs) {
				t.Errorf("report does not mention %q:\n%s", test.mentionedAs, details)
			}

			if len(test.onlyBreaks) == 0 && report.Count(compare.OK) != len(report.Checks) {
				t.Errorf("same behaviour, but not every check is ok: %+v", report.Checks)
			}
		})
	}
}

func TestFindsOldDataThatCanOnlyBeRead(t *testing.T) {
	options := compareOptions("shared", "reader")
	options.Health = nil
	checkBreaks(t, options, []string{oldData}, "runs as uid 2000 and cannot write to /data (uid 1000, mode 0755)")

	options.Old = imageRef("open")
	checkBreaks(t, options, []string{oldData}, "the -write command fails")

	options.Old, options.Write, options.Read = imageRef("shared"), nil, nil
	checkBreaks(t, options, []string{oldData}, "/data (uid 1000, mode 0755)")

	checkBreaks(t, compareOptions("open", "open"), nil, "")
}

func TestFileWrittenBeforeReadyIsNoBreak(t *testing.T) {
	options := compareOptions("once", "onceuid")
	options.Ready = options.Read

	checkBreaks(t, options, nil, "")
}

func TestFindsAWriteWhileTheFilesAreListed(t *testing.T) {
	options := compareOptions("bulky", "late")
	options.Ready = []string{app, "listening"}
	options.Write, options.Read, options.Health = nil, nil, nil

	checkBreaks(t, options, []string{oldData}, "cannot write to /data/zz (uid 1000")

	options.New = imageRef("churning")
	checkBreaks(t, options, []string{oldData}, "runs as uid 2000 and cannot write to /data")

	options.New = imageRef("bulky")
	checkBreaks(t, options, nil, "")
}

func TestReportsTheImagesThatRan(t *testing.T) {
	ids := map[string]string{"base": imageID(t, "base"), "rebuilt": imageID(t, "rebuilt")}
	moving := imageRef("moving")

	t.Cleanup(func() { docker(context.WithoutCancel(t.Context()), t, "image", "rm", moving) })
	docker(t.Context(), t, "tag", ids["rebuilt"], moving)

	options := compareOptions("base", "moving")

	var once sync.Once

	report, err := compare.Run(t.Context(), connect(t), options, func(format string, args ...any) {
		t.Logf(format, args...)
		once.Do(func() { docker(t.Context(), t, "tag", imageRef("crash"), moving) })
	})

	checkNothingLeft(t)

	if err != nil {
		t.Fatal(err)
	}

	if want := (compare.Image{ID: ids["base"]}); report.OldImage != want {
		t.Errorf("old image = %+v, want %+v", report.OldImage, want)
	}

	if want := (compare.Image{ID: ids["rebuilt"]}); report.NewImage != want {
		t.Errorf("new image = %+v, want %+v", report.NewImage, want)
	}

	if imageID(t, "moving") == ids["rebuilt"] {
		t.Error("the tag did not move, so this proves nothing")
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}

	if want := docker(t.Context(), t, "version", "--format", "{{.Server.Version}}"); report.DockerVersion != want {
		t.Errorf("Docker = %q, want %q", report.DockerVersion, want)
	}
}

func imageID(t *testing.T, name string) string {
	t.Helper()

	return docker(t.Context(), t, "image", "inspect", "--format", "{{.Id}}", imageRef(name))
}

func docker(ctx context.Context, t *testing.T, args ...string) string {
	t.Helper()

	output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		t.Errorf("docker %v: %v\n%s", args, err, output)
	}

	return strings.TrimSpace(string(output))
}

func TestVolumeInsideAnAnonymousOneIsAllOK(t *testing.T) {
	report, err := runLarxus(t, compareOptions("nested", "around"))
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestNamesTheVolumeThatTheOldImageUses(t *testing.T) {
	options := compareOptions("nested", "base")
	options.Volumes, options.Write, options.Read = []string{"/data"}, nil, nil

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	got := report.Checks[1]
	if got.Status != compare.Skip || !strings.Contains(got.Detail, "/data/deep") {
		t.Errorf("got %+v, want a skip that names /data/deep", got)
	}
}

func TestReadingNothingWithoutWriteIsNotChecked(t *testing.T) {
	readsNothing := []string{app, "ok"}

	for _, image := range []string{"base", "rebuilt"} {
		options := compareOptions("base", image)
		options.Write, options.Read = nil, readsNothing

		report, err := runLarxus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		for _, check := range report.Checks {
			want := compare.OK
			if check.Name == recreate || check.Name == oldData {
				want = compare.Skip
			}

			if check.Status != want {
				t.Errorf("%s: got %+v, want %s", image, check, want)
			}
		}
	}

	options := compareOptions("shared", "reader")
	options.Health, options.Write, options.Read = nil, nil, readsNothing
	checkBreaks(t, options, []string{oldData}, "/data (uid 1000, mode 0755)")
}

func TestWarningWhileReadingIsOnlyANote(t *testing.T) {
	report, err := runLarxus(t, compareOptions("base", "warns"))
	if err != nil {
		t.Fatal(err)
	}

	if breaks, _ := breaksIn(report); len(breaks) > 0 || report.Count(compare.Note) != 1 {
		t.Errorf("want one note and no break: %+v", report.Checks)
	}
}

func TestNewWarningOnOldDataFailsOnlyWhenAsked(t *testing.T) {
	options := compareOptions("base", "warns")
	checkBreaks(t, options, nil, "")

	options.FailOnWarning = true
	checkBreaks(t, options, []string{oldData}, "but also prints: this value is old")

	for _, image := range []string{"base", "rebuilt"} {
		options.New = imageRef(image)

		report, err := runLarxus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		if report.Count(compare.OK) != len(report.Checks) {
			t.Errorf("%s: not every check is ok: %+v", image, report.Checks)
		}
	}

	options.Old, options.New = imageRef("warns"), imageRef("warns")
	checkBreaks(t, options, nil, "")
}

func TestWarningsOfTheOldImageAreNotNew(t *testing.T) {
	recovers := compareOptions("base", "base")
	recovers.Env = []string{"RECOVER=1"}

	for _, test := range []struct {
		name        string
		options     compare.Options
		onlyBreaks  []string
		mentionedAs string
	}{
		{"the old image warns after a restart too", recovers, nil, "but also prints: recovered"},
		{"the old image warns more", compareOptions("alarmed", "warns"), nil, "but also prints: this value is old"},
		{
			"the new image warns more", compareOptions("warns", "alarmed"),
			[]string{oldData},
			"but also prints: this disk is full",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.options.FailOnWarning = true

			report, err := runLarxus(t, test.options)
			if err != nil {
				t.Fatal(err)
			}

			breaks, _ := breaksIn(report)
			if !slices.Equal(breaks, test.onlyBreaks) || !strings.Contains(fmt.Sprint(report), test.mentionedAs) {
				t.Errorf("breaks = %q, want %q and %q\n%+v", breaks, test.onlyBreaks, test.mentionedAs, report.Checks)
			}
		})
	}
}

func TestOtherWarningsWithoutAnAnswerAreNoBreak(t *testing.T) {
	options := compareOptions("alarmed", "warns")
	options.Write = []string{app, "put", ""}

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	const missing = "this line of the old answer is missing: this disk is full"

	if breaks, _ := breaksIn(report); len(breaks) > 0 || !strings.Contains(fmt.Sprint(report), missing) {
		t.Errorf("breaks = %q, want none and %q\n%+v", breaks, missing, report.Checks)
	}

	options.FailOnWarning = true
	checkBreaks(t, options, []string{oldData}, missing)

	options.Old, options.New = options.New, options.Old
	checkBreaks(t, options, []string{oldData}, "on standard error it also prints: this disk is full")
}

func TestAnotherOrderOfLinesIsOnlyANote(t *testing.T) {
	options := compareOptions("base", "reversed")
	options.Write = []string{app, "put", "first\nsecond\nthird"}

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if breaks, _ := breaksIn(report); len(breaks) > 0 || report.Count(compare.Note) != 2 {
		t.Errorf("want two notes and no break: %+v", report.Checks)
	}

	for _, check := range report.Checks {
		if check.Status == compare.Note && !strings.Contains(check.Detail, "in another order") {
			t.Errorf("the note does not say that the order changed: %+v", check)
		}
	}
}

func TestSaysWhenReadPrintedNothing(t *testing.T) {
	const added = "; -read printed nothing, so only its exit code was compared"

	options := compareOptions("base", "rebuilt")
	options.Write = []string{app, "put", ""}

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}

	for _, check := range report.Checks {
		if want := check.Name == recreate || check.Name == oldData; strings.HasSuffix(check.Detail, added) != want {
			t.Errorf("says that only the exit code was compared = %t, want %t: %+v", !want, want, check)
		}
	}
}

func TestFindsAMissingLine(t *testing.T) {
	options := compareOptions("base", "drops")
	options.Write = []string{app, "put", "first\nsecond\nthird"}

	checkBreaks(t, options, []string{oldData}, "missing: third")
}

func TestComparesUDPPorts(t *testing.T) {
	const (
		closed = "the new image no longer listens on 5353/udp"
		same   = "both listen on 5353/udp, 8080/tcp"
	)

	for _, test := range []struct {
		oldName, newName string
		status           compare.Status
		detail           string
	}{
		{"udp", "base", compare.Break, closed},
		{"udp", "hidden", compare.Break, closed},
		{"udp", "udp", compare.OK, same},
		{"udp", "udp6", compare.OK, same},
		{"base", "hidden", compare.OK, "both listen on 8080/tcp"},
		{"base", "crowded", compare.Break, "the new image no longer listens on 8080/tcp"},
		{"changing", "changing", compare.OK, same + "; not counted"},
		{"changing", "changing", compare.OK, same + "; not counted"},
		{"changing", "changing", compare.OK, same + "; not counted"},
		{"changing", "base", compare.Break, closed + "; not counted"},
		{"base", "changing", compare.Note, "the new image also listens on 5353/udp; not counted"},
	} {
		t.Run(test.oldName+" to "+test.newName, func(t *testing.T) {
			report, err := runLarxus(t, compareOptions(test.oldName, test.newName))
			if err != nil {
				t.Fatal(err)
			}

			got := slices.DeleteFunc(report.Checks, func(check compare.Check) bool {
				return check.Name != "ports" && check.Status == compare.OK
			})
			if len(got) != 1 || got[0].Status != test.status || !strings.HasPrefix(got[0].Detail, test.detail) {
				t.Errorf("got %+v, want only ports to be %s with %q", got, test.status, test.detail)
			}
		})
	}
}

func TestDataStoredUnderTheHostNameNeedsTheSameName(t *testing.T) {
	const (
		advice  = "set one with -hostname"
		notSeen = "does not see data written by the old one"
	)

	for _, test := range []struct {
		name, oldName, newName, hostname string
		want                             map[string]compare.Check
	}{
		{"both, not given", "hostname", "hostname", "", map[string]compare.Check{
			recreate: {Status: compare.Skip, Detail: advice}, oldData: {Status: compare.Skip, Detail: advice},
		}},
		{"both, given", "hostname", "hostname", "db1", nil},
		{"only the old image, not given", "hostname", "base", "", map[string]compare.Check{
			recreate: {Status: compare.Skip, Detail: advice}, oldData: {Status: compare.Skip, Detail: advice},
		}},
		{"only the old image, given", "hostname", "base", "db1", map[string]compare.Check{
			oldData: {Status: compare.Break, Detail: notSeen},
		}},
		{"only the new image, not given", "base", "hostname", "", map[string]compare.Check{
			recreate: {Status: compare.Break, Detail: "DATA LOST"}, oldData: {Status: compare.Break, Detail: notSeen},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			options.Hostname = test.hostname

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			expectAllOKExcept(t, report, test.want)
		})
	}
}

func expectAllOKExcept(t *testing.T, report compare.Report, others map[string]compare.Check) {
	t.Helper()

	for _, check := range report.Checks {
		want, listed := others[check.Name]
		if !listed {
			want.Status = compare.OK
		}

		if check.Status != want.Status || !strings.Contains(check.Detail, want.Detail) {
			t.Errorf("got %+v, want %s with %q", check, want.Status, want.Detail)
		}
	}
}

func TestLeftoverCheckSeesOnlyItsOwnRun(t *testing.T) {
	own, other := connect(t), connect(t)
	other.Owner = "other-than-" + owner()

	for _, docker := range []*engine.Client{own, other} {
		leaveBehind(t, docker, "larxus-"+docker.Owner)
	}

	want := []string{"container larxus-" + owner() + "\n", "volume larxus-" + owner() + "\n"}
	if left := leftovers(t); !slices.Equal(left, want) {
		t.Errorf("leftovers = %q, want %q", left, want)
	}
}

func leaveBehind(t *testing.T, docker *engine.Client, name string) {
	t.Helper()

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if err := docker.RemoveWithAnonymousVolumes(ctx, name); err != nil {
			t.Error(err)
		}

		if err := docker.RemoveVolume(ctx, name); err != nil {
			t.Error(err)
		}
	})

	if err := docker.CreateVolume(t.Context(), name); err != nil {
		t.Fatal(err)
	}

	container := engine.Spec{Name: name, Image: imageRef("base"), Network: "none"}
	if _, err := docker.Create(t.Context(), container); err != nil {
		t.Fatal(err)
	}
}

func checkBreaks(t *testing.T, options compare.Options, want []string, mentionedAs string) {
	t.Helper()

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	breaks, details := breaksIn(report)
	if !slices.Equal(breaks, want) || !strings.Contains(details, mentionedAs) {
		t.Errorf("breaks = %q, want %q that mention %q\n%+v", breaks, want, mentionedAs, report.Checks)
	}
}

func TestFindsWhatBreaksOnlyUnderALimit(t *testing.T) {
	for _, test := range []struct {
		image       string
		limit       func(*compare.Options)
		mentionedAs string
	}{
		{"writes", func(options *compare.Options) { options.ReadOnly = true }, "read-only file system"},
		{"root", func(options *compare.Options) { options.CapDrop = []string{"ALL"} }, "permission denied"},
		{"hungry", func(options *compare.Options) { options.Memory = memoryLimit }, "exited with code 137"},
	} {
		t.Run(test.image, func(t *testing.T) {
			options := compareOptions("base", test.image)
			options.Ready = nil

			checkBreaks(t, options, nil, "")

			test.limit(&options)
			checkBreaks(t, options, []string{"start", oldData}, test.mentionedAs)

			options.Old, options.New = options.New, options.Old

			_, err := runLarxus(t, options)
			if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
				t.Errorf("the old image breaks under the limit: err = %v", err)
			}
		})
	}
}

func TestSameBehaviourUnderEveryLimitIsAllOK(t *testing.T) {
	for _, image := range []string{"base", "rebuilt"} {
		t.Run(image, func(t *testing.T) {
			options := compareOptions("base", image)
			options.ReadOnly, options.CapDrop, options.Memory = true, []string{"ALL"}, memoryLimit

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			if report.Count(compare.OK) != len(report.Checks) {
				t.Errorf("not every check is ok: %+v", report.Checks)
			}
		})
	}
}

func TestFindsMovedDataWithoutAnyCommand(t *testing.T) {
	options := compareOptions("base", "moved")
	options.Ready, options.Write, options.Read, options.Health = nil, nil, nil, nil

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.Break) != 1 || report.Checks[1].Status != compare.Break {
		t.Errorf("%+v", report.Checks)
	}
}

func TestFindsDataThatLeftASmallFileInTheVolume(t *testing.T) {
	for _, test := range []struct {
		oldImage, newImage string
		want               []string
		mentionedAs        string
	}{
		{"large", "large", nil, ""},
		{"large", "leaks", []string{placement}, "it wrote to /other/app (2 files, 3.0 MB"},
		{"large2", "leaks2", []string{placement}, "it wrote to /other/db (1 files, 3.0 MB)"},
	} {
		t.Run(test.newImage, func(t *testing.T) {
			options := compareOptions(test.oldImage, test.newImage)
			options.Write, options.Read = nil, nil

			checkBreaks(t, options, test.want, test.mentionedAs)
		})
	}
}

func expectCheck(t *testing.T, report compare.Report, want compare.Check) {
	t.Helper()

	at := slices.IndexFunc(report.Checks, func(check compare.Check) bool { return check.Name == want.Name })
	if at < 0 || report.Checks[at].Status != want.Status || !strings.Contains(report.Checks[at].Detail, want.Detail) {
		t.Errorf("want %+v in %+v", want, report.Checks)
	}
}

func expected(name string, status compare.Status, detail string) compare.Check {
	return compare.Check{Name: name, Status: status, Detail: detail}
}

func TestDoesNotJudgeASlowImageBeforeItIsReady(t *testing.T) {
	const advice = "it may not have finished starting; add -ready to be sure"

	unsure := []compare.Check{expected(ports, compare.Skip, advice), expected(shutdown, compare.Skip, advice)}
	stops := expected(shutdown, compare.OK, "both stop on their own with exit code 0")
	bothListen := expected(ports, compare.OK, "both listen on 8080")

	for _, test := range []struct {
		name, oldName, newName string
		guessed, known         []compare.Check
	}{
		{
			"both are slow", "slow", "slow",
			unsure,
			[]compare.Check{bothListen, stops},
		},
		{
			"the old image is slow and the new one closes its port", "slow", "port",
			unsure,
			[]compare.Check{expected(ports, compare.Break, "no longer listens on 8080"), stops},
		},
		{
			"only the new image is slow", "novolume", "slow",
			[]compare.Check{expected(ports, compare.Break, advice), expected(shutdown, compare.Break, advice)},
			[]compare.Check{bothListen, stops},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			options.Ready, options.Write, options.Read = nil, nil, nil

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			for _, want := range test.guessed {
				expectCheck(t, report, want)
			}

			options.Ready, options.Timeout = []string{app, "listening"}, time.Minute
			options.Env = []string{"SLOW=" + (2 * options.Settle).String()}

			if report, err = runLarxus(t, options); err != nil {
				t.Fatal(err)
			}

			for _, want := range test.known {
				expectCheck(t, report, want)
			}
		})
	}
}

func TestDoesNotBlameDataDamagedByAKillAfterAGuess(t *testing.T) {
	const damaged = "the data was left half set up"

	options := compareOptions("base", "halfway")
	options.Ready, options.Write, options.Read, options.Settle = nil, nil, nil, 3*time.Second

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report, expected(recreate, compare.Skip, "add -ready to be sure"))
	expectCheck(t, report, expected(recreate, compare.Skip, damaged))

	answering := compareOptions("base", "halfway")
	answering.Ready, answering.Settle = nil, 3*time.Second

	if report, err = runLarxus(t, answering); err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report, expected(recreate, compare.Break, damaged))

	known := compareOptions("base", "halfway")
	known.Ready, known.Timeout = []string{app, "listening"}, time.Minute
	known.Env = []string{"SLOW=" + (2 * known.Settle).String()}

	if report, err = runLarxus(t, known); err != nil {
		t.Fatal(err)
	}

	expectCheck(t, report, expected(recreate, compare.OK, "data survives in both"))
}

func expectEach(t *testing.T, report compare.Report, names []string, status compare.Status, detail string) {
	t.Helper()

	for _, name := range names {
		expectCheck(t, report, expected(name, status, detail))
	}
}

func TestDoesNotBlameAFailingCommandAfterAGuess(t *testing.T) {
	const advice = "it may not have finished starting; add -ready to be sure"

	names := []string{placement, recreate, oldData, "health command"}

	for _, test := range []struct {
		image string
		ready []string
		known compare.Status
	}{
		{"warming", []string{app, "listening"}, compare.OK},
		{"mute", []string{app, "offline"}, compare.Break},
	} {
		t.Run(test.image, func(t *testing.T) {
			options := compareOptions("base", test.image)
			options.Ready, options.Settle, options.Timeout = nil, 3*time.Second, time.Minute

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			expectEach(t, report, names, compare.Skip, advice)

			if got := report.Unchecked(names); !slices.Equal(got, names) {
				t.Errorf("-require sees %q as not checked, want %q", got, names)
			}

			options.Ready = test.ready

			if report, err = runLarxus(t, options); err != nil {
				t.Fatal(err)
			}

			expectEach(t, report, names, test.known, "")
		})
	}
}

func TestStillBlamesWhatAGuessDoesNotExplain(t *testing.T) {
	for _, test := range []struct {
		oldName, newName string
		broken           []string
		mentionedAs      string
	}{
		{"base", "wipes", []string{recreate, oldData}, "DATA LOST"},
		{"base", "renamed", []string{oldData}, "does not see data written by the old one"},
		{"stubborn", "fragile", []string{oldData}, "cannot keep the value"},
	} {
		t.Run(test.newName, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			options.Ready, options.Settle = nil, 3*time.Second

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			for _, name := range test.broken {
				expectCheck(t, report, expected(name, compare.Break, ""))
			}

			if _, details := breaksIn(report); !strings.Contains(details, test.mentionedAs) {
				t.Errorf("breaks = %q, want them to mention %q", details, test.mentionedAs)
			}
		})
	}
}

func TestNamesACommandThatFailsWhenTheOldImageCannotBeRecreated(t *testing.T) {
	const advice = "it may not have finished starting; add -ready to be sure"

	for _, test := range []struct{ oldName, newName, command string }{
		{"single", "noput", "-write"},
		{"wipes", "noget", "-read"},
	} {
		t.Run(test.newName, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			detail := "the " + test.command + " command fails on the new image: NOREPLICAS"

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			expectCheck(t, report, expected(recreate, compare.Break, detail))

			options.Ready, options.Settle = nil, 3*time.Second

			if report, err = runLarxus(t, options); err != nil {
				t.Fatal(err)
			}

			expectCheck(t, report, expected(recreate, compare.Skip, detail))
			expectCheck(t, report, expected(recreate, compare.Skip, advice))

			if breaks, _ := breaksIn(report); len(breaks) != 0 {
				t.Errorf("breaks = %q after a guess\n%+v", breaks, report.Checks)
			}
		})
	}
}

func TestAnImageThatStartsOnlyOnceIsNoBreakOfItself(t *testing.T) {
	for _, ready := range [][]string{{app, "listening"}, nil} {
		options := compareOptions("single", "single")
		options.Ready, options.Settle = ready, 3*time.Second

		report, err := runLarxus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		if breaks, _ := breaksIn(report); len(breaks) != 0 {
			t.Errorf("ready %q: breaks = %q\n%+v", ready, breaks, report.Checks)
		}

		expectCheck(t, report, expected(recreate, compare.Skip, "does not restart on its own data either"))
	}
}

func TestAMissingWriteCommandIsNotLostData(t *testing.T) {
	for _, test := range []struct {
		oldName string
		want    compare.Status
		detail  string
	}{
		{"quiet", compare.Skip, "the -write command is not in the new image"},
		{"base", compare.Break, "the new one wrote none there"},
	} {
		t.Run(test.oldName, func(t *testing.T) {
			options := compareOptions(test.oldName, "bare")
			options.Write, options.Health = []string{"/bin/sh", "-c", "/app put 42"}, []string{app, "ok"}

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			expectCheck(t, report, expected(placement, test.want, test.detail))
		})
	}
}

func TestACommandThatTheShellCannotFindIsNotLostData(t *testing.T) {
	const (
		notInNew = "command is not in the new image"
		noHelper = "sh: 1: helper: not found"
	)

	skipped := func(name string) compare.Check { return expected(name, compare.Skip, notInNew) }
	broke := func(name, detail string) compare.Check { return expected(name, compare.Break, detail) }

	for _, test := range []struct {
		oldName, newName string
		want             []compare.Check
	}{
		{"tidy", "quiet", []compare.Check{skipped(placement), skipped(recreate), skipped(oldData)}},
		{"client", "quiet", []compare.Check{broke(placement, "none there"), skipped(recreate), skipped(oldData)}},
		{"tidy", "cannot", []compare.Check{broke(placement, "none there"), broke(recreate, "refused to put")}},
		{"tidy", "forgets", []compare.Check{broke(recreate, "DATA LOST"), broke(oldData, "does not see data")}},
		{"tidy", "helpless", []compare.Check{
			broke(placement, "none there"), broke(recreate, noHelper), broke(oldData, noHelper),
		}},
		{"tidy", "tidy", []compare.Check{
			expected(placement, compare.OK, ""), expected(recreate, compare.OK, ""), expected(oldData, compare.OK, ""),
		}},
	} {
		t.Run(test.oldName+" to "+test.newName, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			options.Write, options.Read = []string{"sh", "-c", "client put 42"}, []string{"sh", "-c", "client get"}

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			for _, want := range test.want {
				expectCheck(t, report, want)
			}
		})
	}
}

func TestAProgramThatTheShellFindsIsJudged(t *testing.T) {
	const (
		put, get = "client put 42", "client get"
		noFlush  = "sh: 1: flush: not found"
		notInNew = "command is not in the new image"
	)

	fine := func(name string) compare.Check { return expected(name, compare.OK, "") }
	skipped := func(name string) compare.Check { return expected(name, compare.Skip, notInNew) }
	broke := func(name, detail string) compare.Check { return expected(name, compare.Break, detail) }
	lost := []compare.Check{
		broke(placement, "none there"), broke(recreate, noFlush), broke(oldData, "does not see data"),
	}

	for _, test := range []struct {
		oldName, newName, write, read string
		want                          []compare.Check
	}{
		{"flushes", "astray", put + " && flush ok", get, lost},
		{"flushes", "astray", put + "; flush ok", get, lost},
		{"flushes", "tidy", put, get + "; flush ok", []compare.Check{
			fine(placement), broke(recreate, noFlush), broke(oldData, noFlush),
		}},
		{"flushes", "tidy", put + " && flush ok", get, []compare.Check{
			fine(placement), broke(recreate, noFlush), fine(oldData),
		}},
		{"flushes", "quiet", put + "; flush ok", get, []compare.Check{
			skipped(placement), skipped(recreate), skipped(oldData),
		}},
		{"tidy", "installs", put, get, []compare.Check{
			fine(placement), fine(recreate), broke(oldData, "sh: 1: client: not found"),
		}},
	} {
		t.Run(test.newName+" "+test.write+" "+test.read, func(t *testing.T) {
			options := compareOptions(test.oldName, test.newName)
			options.Write, options.Read = []string{"sh", "-c", test.write}, []string{"sh", "-c", test.read}

			report, err := runLarxus(t, options)
			if err != nil {
				t.Fatal(err)
			}

			for _, want := range test.want {
				expectCheck(t, report, want)
			}
		})
	}
}

func TestAFolderWithAnotherModeIsNotMovedData(t *testing.T) {
	options := compareOptions("large", "touches")
	options.Write, options.Read = nil, nil

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if got := report.Checks[1]; got.Status != compare.OK {
		t.Errorf("got %+v, want ok: only the mode of /tools changed", got)
	}
}

func TestHidesSecretsPrintedByTheImage(t *testing.T) {
	for _, value := range []string{"s3cr3t-value", strings.Repeat("s3cr3t-line\n", 9)} {
		options := compareOptions("base", "crash")
		options.Env = []string{"DB_PASSWORD=" + value}

		report, err := runLarxus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		if text := fmt.Sprint(report); strings.Contains(text, "s3cr3t") || !strings.Contains(text, "***") {
			t.Error(text)
		}

		options.Old, options.New = options.New, options.Old

		_, err = runLarxus(t, options)
		if err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Error(err)
		}
	}
}

func TestNoNetworkByDefault(t *testing.T) {
	options := compareOptions("base", "base")

	options.Ready = []string{app, "offline"}
	if _, err := runLarxus(t, options); err != nil {
		t.Fatal(err)
	}

	options.AllowNetwork, options.Timeout = true, 2*time.Second
	if _, err := runLarxus(t, options); err == nil {
		t.Error("the check for a network interface never fails, so it proves nothing")
	}
}

func TestRefusesABrokenBaseline(t *testing.T) {
	_, err := runLarxus(t, compareOptions("crash", "base"))
	if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
		t.Errorf("err = %v", err)
	}
}

func TestMissingReadyCommandBlamesNoImage(t *testing.T) {
	options := compareOptions("base", "noshell")
	options.Ready = []string{"/bin/sh", "-c", "/app ok"}

	for range 2 {
		report, err := runLarxus(t, options)
		if err == nil || !strings.Contains(err.Error(), "the -ready command is not in "+imageRef("noshell")) {
			t.Errorf("err = %v\n%+v", err, report.Checks)
		}

		if _, ok := errors.AsType[*compare.BaselineError](err); ok {
			t.Errorf("the image is blamed: %v", err)
		}

		options.Old, options.New = options.New, options.Old
	}
}

func TestVolumesComeFromTheNewImageWhenTheOldHasNone(t *testing.T) {
	checkBreaks(t, compareOptions("novolume", "uid"), []string{oldData}, "permission denied")

	report, err := runLarxus(t, compareOptions("novolume", "base"))
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestRefusesToReadWithoutAVolume(t *testing.T) {
	options := compareOptions("novolume", "novolume")

	if _, err := runLarxus(t, options); err == nil || !strings.Contains(err.Error(), "-v") {
		t.Errorf("err = %v, want advice to use -v", err)
	}

	options.Volumes = []string{"/data"}
	checkBreaks(t, options, nil, "")
}

func TestCommandReplacesTheCommandOfBothImagesInEveryRun(t *testing.T) {
	options := compareOptions("wrongcmd", "wrongcmd")

	_, err := runLarxus(t, options)
	if _, ok := errors.AsType[*compare.BaselineError](err); !ok {
		t.Fatalf("the image works with its own command, so it proves nothing: %v", err)
	}

	options.Command = []string{app, "serve"}

	report, err := runLarxus(t, options)
	if err != nil {
		t.Fatal(err)
	}

	if report.Count(compare.OK) != len(report.Checks) {
		t.Errorf("not every check is ok: %+v", report.Checks)
	}
}

func TestFindsABreakThatOnlyTheCommandCauses(t *testing.T) {
	options := compareOptions("base", "entry")

	for _, test := range []struct {
		command, onlyBreaks []string
		mentionedAs         string
	}{
		{nil, nil, ""},
		{[]string{app, "serve"}, []string{"start", oldData}, "unknown command /app"},
	} {
		options.Command = test.command

		report, err := runLarxus(t, options)
		if err != nil {
			t.Fatal(err)
		}

		breaks, details := breaksIn(report)
		if !slices.Equal(breaks, test.onlyBreaks) || !strings.Contains(details, test.mentionedAs) {
			t.Errorf("command %q: breaks = %q, want %q\n%+v", test.command, breaks, test.onlyBreaks, report.Checks)
		}
	}
}

func TestInterruptedRunCleansUp(t *testing.T) {
	const (
		firstAfter = 5 * time.Millisecond
		lastAfter  = 1500 * time.Millisecond
	)

	docker := connect(t)

	for after := firstAfter; after < lastAfter; after += firstAfter + after/8 {
		ctx, cancel := context.WithTimeout(t.Context(), after)
		_, err := compare.Run(ctx, docker, compareOptions("base", "stubborn"), t.Logf)

		cancel()

		if err == nil {
			t.Errorf("after %s: finished before the interruption", after)
		}

		checkNothingLeft(t)
	}
}
