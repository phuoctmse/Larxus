package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/phuoctmse/larxus/internal/compare"
	"github.com/phuoctmse/larxus/internal/engine"
)

const usage = `larxus: can the new image replace the old one?

Usage:
  larxus [flags] OLD_IMAGE NEW_IMAGE
  larxus clean      remove what interrupted runs left behind

Both images run at the same time, with temporary volumes and no network.
Exit code: 0 nothing broke, 1 something broke, 2 could not compare
or a check named by -require did not run.

Flags:
`

const (
	exitNothingBroke = iota
	exitSomethingBroke
	exitCouldNotCompare
)

const (
	detailColumn    = 23
	unknown         = "unknown"
	shortHashLength = 12
)

var version string

type app struct {
	stdout, stderr io.Writer
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := app{stdout: os.Stdout, stderr: os.Stderr}.run(ctx, os.Args[1:])

	stop()
	os.Exit(code)
}

func (a app) run(ctx context.Context, args []string) int {
	var in input

	flags := in.flagSet(a.stderr)
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return exitNothingBroke
	} else if err != nil {
		return exitCouldNotCompare
	}

	switch {
	case in.showVersion:
		return a.printVersion()
	case flags.NArg() == 1 && flags.Arg(0) == "clean":
		return a.clean(ctx)
	case len(args) == 0:
		flags.Usage()

		return exitCouldNotCompare
	default:
	}

	if err := checkArguments(flags); err != nil {
		code := a.fail(err)
		fmt.Fprintln(a.stderr, "Run larxus -h for the usage and the flags.")

		return code
	}

	options, err := in.options(flags.Arg(0), flags.Arg(1))
	if err != nil {
		return a.fail(err)
	}

	options.Larxus = larxusBuild()

	required, err := in.requiredChecks()
	if err != nil {
		return a.fail(err)
	}

	return a.compare(ctx, options, required, in.asJSON)
}

func (a app) fail(err error) int {
	fmt.Fprintln(a.stderr, "larxus:", err)

	return exitCouldNotCompare
}

func (a app) printVersion() int {
	build, ok := debug.ReadBuildInfo()
	if !ok {
		return a.fail(errors.New("this binary has no build information"))
	}

	fmt.Fprintln(a.stdout, versionLine(version, build))

	return exitNothingBroke
}

func versionLine(override string, info *debug.BuildInfo) string {
	build := buildOf(override, info)

	return fmt.Sprintf("larxus %s (commit %s, %s)", build.Version, cmp.Or(build.Commit, unknown), info.GoVersion)
}

func larxusBuild() compare.Build {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		info = &debug.BuildInfo{}
	}

	return buildOf(version, info)
}

func buildOf(override string, info *debug.BuildInfo) compare.Build {
	build := compare.Build{Version: cmp.Or(override, info.Main.Version, "(devel)")}

	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			build.Commit = setting.Value
		}
	}

	return build
}

func (a app) clean(ctx context.Context) int {
	docker, err := engine.New(ctx)
	if err != nil {
		return a.fail(err)
	}

	removed, err := docker.Clean(ctx)
	if err != nil {
		return a.fail(err)
	}

	fmt.Fprintf(a.stdout, "removed %d containers and volumes\n", removed)

	return exitNothingBroke
}

func (a app) compare(ctx context.Context, options compare.Options, required []string, asJSON bool) int {
	docker, err := engine.New(ctx)
	if err != nil {
		return a.fail(err)
	}

	progress := func(format string, args ...any) { fmt.Fprintf(a.stderr, "  "+format+"\n", args...) }

	report, err := compare.Run(ctx, docker, options, progress)
	if err != nil {
		if ctx.Err() != nil {
			err = interrupted(err)
		}

		return a.fail(err)
	}

	return a.report(report, required, asJSON)
}

func interrupted(err error) error {
	if _, left := errors.AsType[*compare.LeftBehindError](err); left {
		return errors.New("interrupted; some temporary containers or volumes may be left; run: larxus clean")
	}

	return errors.New("interrupted; temporary containers and volumes were removed")
}

func (a app) report(report compare.Report, required []string, asJSON bool) int {
	unchecked := strings.Join(report.Unchecked(required), ", ")

	if asJSON {
		if err := a.printJSON(report); err != nil {
			return a.fail(err)
		}
	} else {
		a.printText(report)
	}

	switch {
	case unchecked != "" && asJSON:
		fmt.Fprintln(a.stderr, "larxus: required but not checked:", unchecked)
	case unchecked != "":
		fmt.Fprintln(a.stdout, "Required but not checked:", unchecked)
	default:
	}

	switch {
	case report.Count(compare.Break) > 0:
		return exitSomethingBroke
	case unchecked != "":
		return exitCouldNotCompare
	default:
		return exitNothingBroke
	}
}

func (a app) printJSON(report compare.Report) error {
	encoder := json.NewEncoder(a.stdout)
	encoder.SetIndent("", "  ")

	return encoder.Encode(report)
}

func (a app) printText(report compare.Report) {
	tags := map[compare.Status]string{
		compare.OK: "ok   ", compare.Break: "BREAK", compare.Note: "note ", compare.Skip: "-    ",
	}

	fmt.Fprintf(a.stdout, "\n%s -> %s\n", report.Old, report.New)
	fmt.Fprintf(a.stdout, "old: %s, new: %s\n", imageLabel(report.OldImage), imageLabel(report.NewImage))
	fmt.Fprintf(a.stdout, "larxus %s (commit %s), Docker %s\n\n", report.Larxus.Version,
		cmp.Or(shortHash(report.Larxus.Commit), unknown), cmp.Or(report.DockerVersion, "version "+unknown))

	for _, check := range report.Checks {
		detail := strings.ReplaceAll(check.Detail, "\n", "\n"+strings.Repeat(" ", detailColumn))
		fmt.Fprintf(a.stdout, "%s  %-15s %s\n", tags[check.Status], check.Name, detail)
	}

	skipped := report.Count(compare.Skip)
	ran := len(report.Checks) - skipped

	if broken := report.Count(compare.Break); broken > 0 {
		fmt.Fprintf(a.stdout, "\n%d of %d checks found a break", broken, ran)
	} else {
		fmt.Fprintf(a.stdout, "\nNo break found in %d checks. This does not prove the swap is safe", ran)
	}

	fmt.Fprintf(a.stdout, ". Not checked: %d. (%.1fs)\n", skipped, report.Seconds)
}

func imageLabel(image compare.Image) string {
	label := shortHash(image.ID[strings.LastIndex(image.ID, ":")+1:])

	if image.Digest != "" {
		hash := strings.LastIndex(image.Digest, ":") + 1
		label += " (" + image.Digest[:hash] + shortHash(image.Digest[hash:]) + "...)"
	}

	return label
}

func shortHash(hash string) string { return hash[:min(len(hash), shortHashLength)] }
