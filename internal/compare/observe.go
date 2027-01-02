package compare

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	readyPollInterval      = 300 * time.Millisecond
	exitNoticeTime         = 2 * time.Second
	consecutivePassesReady = 2
	shownLogLines          = 25
	exitKilled             = 137
	stopTimeTolerance      = 200 * time.Millisecond
	shortestNamedPause     = time.Second
)

type Probe struct {
	Ran, OK, CommandMissing bool
	MissingInShell          bool
	Output, Stdout, Stderr  string
}

func (p Probe) missing() bool { return p.CommandMissing || p.MissingInShell }

func (p Probe) mayComeFromExit() bool {
	return p.CommandMissing && strings.Contains(p.Output, "no such file or directory")
}

func (p Probe) failedPerhapsByExit() bool {
	notInPath := p.CommandMissing && strings.Contains(p.Output, "executable file not found")

	return p.Ran && !p.OK && !notInPath
}

func (p Probe) awaitedIfJudged(judged bool) Probe {
	if judged || p.mayComeFromExit() {
		return p
	}

	return Probe{}
}

func (p Probe) showsNothing(first Probe) bool {
	return p.Output == "" || (p.Stdout == "" && first.Stdout != "")
}

type Ending struct {
	StopTime time.Duration
	ExitCode int
	Killed   bool
}

type Facts struct {
	Ending

	Started        bool
	StartError     string
	Lived          time.Duration
	Frozen         time.Duration
	Write          Probe
	Read           Probe
	Health         Probe
	HasHealthcheck bool
	UIDs           []string
	UIDError       string
	Ports          []string
	PortsError     string
	PortsUnsure    string
	PassingPorts   []string
	Volumes        map[string]Tally
	Files          map[string]engine.File
	FilesAtReady   map[string]engine.File
	KeptFromReady  map[string]Tally
	FilesError     string
	Strays         []Stray
	Restarted      bool
	RestartError   string
	ReadAgain      Probe
	WriteAgain     Probe
}

func (f Facts) volumeFiles() int {
	files := 0
	for _, tally := range f.Volumes {
		files += tally.Files
	}

	return files
}

func (f Facts) commandMissing() bool {
	writeFailed := f.Write.Ran && !f.Write.OK

	return f.Write.missing() || f.Read.CommandMissing || f.Read.MissingInShell && !writeFailed
}

func (f Facts) keepsData() bool {
	return f.ReadAgain.OK && f.ReadAgain.showsSameLinesAs(f.Read)
}

func (f Facts) answeredAtFirst() bool {
	return f.Read.OK && (!f.Write.Ran || f.Write.OK)
}

func (f Facts) hadNothingToRead(newRead Probe) bool {
	printedNothing := f.Read.Stdout == "" && newRead.Stdout == ""

	return !f.Write.Ran && printedNothing && f.keepsData()
}

func (r *runner) observe(ctx context.Context, side subject) (Facts, error) {
	facts := Facts{Volumes: map[string]Tally{}, HasHealthcheck: hasHealthcheck(side.config)}

	name := "larxus-" + r.runID + "-" + side.side
	first, second := name+"-1", name+"-2"

	defer r.removeContainer(ctx, first)

	err := r.runFromEmpty(ctx, first, side, &facts)
	if err != nil || !facts.Started {
		return facts, err
	}

	r.removeContainer(ctx, first)

	if len(r.options.Volumes) == 0 {
		return facts, nil
	}

	r.logf("%s: recreating the container on the same volumes", side.side)

	defer r.removeContainer(ctx, second)

	err = r.runOnOwnData(ctx, second, side, &facts)

	return facts, err
}

func hasHealthcheck(config engine.ImageConfig) bool {
	return config.Healthcheck != nil && len(config.Healthcheck.Test) > 0 && config.Healthcheck.Test[0] != "NONE"
}

func (r *runner) runFromEmpty(ctx context.Context, name string, side subject, facts *Facts) error {
	id, err := r.create(ctx, name, side.id, side.volumes)
	if err != nil {
		return err
	}

	r.logf("%s: starting %s", side.side, side.image)

	running, err := r.lookAtRunning(ctx, id, side, facts)
	if err != nil || !facts.Started {
		return err
	}

	r.logf("%s: stopping, then checking where data went", side.side)

	if facts.Ending, err = r.stop(ctx, id); err != nil {
		return err
	}

	return r.findWrittenData(ctx, id, running.Mounts, facts)
}

func (r *runner) lookAtRunning(ctx context.Context, id string, side subject, facts *Facts) (engine.Container, error) {
	start, err := r.startUntilReady(ctx, id, side.image)
	if err != nil {
		return engine.Container{}, err
	}

	facts.StartError = start.failure

	facts.Started = facts.StartError == ""
	if !facts.Started {
		facts.Lived, err = r.lifetime(ctx, id)

		return engine.Container{}, err
	}

	untilReady := time.Since(start.at)

	if err = r.listFilesAtReady(ctx, id, facts); err != nil {
		return engine.Container{}, err
	}

	if err = r.runProbes(ctx, id, facts); err == nil {
		err = r.readPorts(ctx, id, side, facts)
	}

	facts.Lived = time.Since(start.at) - facts.Frozen

	running, err := r.inspectAfter(ctx, id, err, facts.Write, facts.Read, facts.Health)
	if err != nil {
		return running, err
	}

	if !running.State.Running {
		facts.Lived = running.State.Lifetime()
		facts.Frozen = max(0, min(facts.Frozen, facts.Lived-untilReady))
		facts.Started, facts.StartError = false, r.exitedAfterPause(ctx, running, facts.Frozen)
	}

	return running, nil
}

func (r *runner) runOnOwnData(ctx context.Context, name string, side subject, facts *Facts) error {
	id, err := r.create(ctx, name, side.id, side.volumes)
	if err != nil {
		return err
	}

	start, err := r.startUntilReady(ctx, id, side.image)
	if err != nil {
		return err
	}

	facts.RestartError = start.failure

	facts.Restarted = facts.RestartError == ""
	if !facts.Restarted {
		return r.docker.Stop(ctx, id, r.options.StopGrace)
	}

	facts.ReadAgain, err = r.probe(ctx, id, r.options.Read)
	if err == nil && side.side == newSide {
		facts.WriteAgain, err = r.probe(ctx, id, r.options.Write)
	}

	running, err := r.inspectAfter(ctx, id, err, facts.ReadAgain, facts.WriteAgain.awaitedIfJudged(false))
	if err != nil {
		return err
	}

	if !running.State.Running {
		facts.Restarted, facts.RestartError = false, r.exitedAfterReady(ctx, running)
	}

	return r.docker.Stop(ctx, id, r.options.StopGrace)
}

func (r *runner) inspectAfter(
	ctx context.Context, id string, probeErr error, probes ...Probe,
) (engine.Container, error) {
	look := r.docker.Inspect
	if probeErr != nil || slices.ContainsFunc(probes, Probe.failedPerhapsByExit) {
		look = r.inspectUntilExit
	}

	container, err := look(ctx, id)
	if probeErr != nil && (err != nil || container.State.Running) {
		return container, probeErr
	}

	return container, err
}

func (r *runner) inspectUntilExit(ctx context.Context, id string) (engine.Container, error) {
	started := time.Now()

	for {
		container, err := r.docker.Inspect(ctx, id)
		if err != nil || !container.State.Running || time.Since(started) > exitNoticeTime {
			return container, err
		}

		if err = pause(ctx, readyPollInterval); err != nil {
			return container, err
		}
	}
}

func (r *runner) exited(ctx context.Context, id string, state engine.ContainerState) string {
	return fmt.Sprintf("exited with code %d%s", state.ExitCode, r.logTail(ctx, id))
}

func (r *runner) exitedAfterReady(ctx context.Context, container engine.Container) string {
	return r.exitedAfterPause(ctx, container, 0)
}

func (r *runner) exitedAfterPause(ctx context.Context, container engine.Container, frozen time.Duration) string {
	paused := ""
	if frozen >= shortestNamedPause {
		paused = fmt.Sprintf("was paused by larxus for %s, ", frozen.Round(time.Second))
	}

	return "became ready, " + paused + "then " + r.exited(ctx, container.ID, container.State)
}

func (r *runner) create(ctx context.Context, name, imageID string, volumes map[string]string) (string, error) {
	network := "none"
	if r.options.AllowNetwork {
		network = "bridge"
	}

	spec := engine.Spec{
		Name: name, Image: imageID, User: r.options.User, Network: network,
		Hostname: r.options.Hostname, Env: r.options.Env, Command: r.options.Command,
		ReadOnly: r.options.ReadOnly, CapDrop: r.options.CapDrop, Memory: r.options.Memory,
	}
	for _, path := range r.options.Volumes {
		spec.Mounts = append(spec.Mounts, engine.Mount{Type: "volume", Source: volumes[path], Target: path})
	}

	id, err := r.docker.Create(context.WithoutCancel(ctx), spec)
	if err != nil {
		return "", err
	}

	return id, ctx.Err()
}

type startup struct {
	failure string
	at      time.Time
}

func (r *runner) startUntilReady(ctx context.Context, id, image string) (startup, error) {
	if err := r.docker.Start(ctx, id); err != nil {
		if ctx.Err() != nil {
			return startup{}, ctx.Err()
		}

		return startup{failure: "Docker could not start it: " + firstLine(err.Error())}, nil
	}

	started := time.Now()
	failure, err := r.waitUntilReady(ctx, id, image)

	return startup{failure, started}, err
}

func (r *runner) waitUntilReady(ctx context.Context, id, image string) (string, error) {
	started, passes := time.Now(), 0

	for {
		answer, err := r.askReadiness(ctx, id, image, started)
		if err != nil || answer.failure != "" {
			return answer.failure, err
		}

		if answer.ready {
			passes++
		} else {
			passes = 0
		}

		if passes >= consecutivePassesReady {
			return "", nil
		}

		if time.Since(started) > r.options.Timeout {
			return r.notReady(ctx, id, answer.detail), nil
		}

		if err = pause(ctx, readyPollInterval); err != nil {
			return "", err
		}
	}
}

func (r *runner) notReady(ctx context.Context, id, detail string) string {
	if detail != "" {
		detail = " (" + detail + ")"
	}

	return fmt.Sprintf("not ready after %s%s%s", r.options.Timeout, detail, r.logTail(ctx, id))
}

func pause(ctx context.Context, duration time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(duration):
		return nil
	}
}

type readiness struct {
	ready   bool
	detail  string
	failure string
}

func (r *runner) askReadiness(ctx context.Context, id, image string, started time.Time) (readiness, error) {
	container, err := r.docker.Inspect(ctx, id)
	if err != nil {
		return readiness{}, err
	}

	state := container.State

	switch {
	case !state.Running:
		return readiness{failure: r.exited(ctx, id, state)}, nil
	case len(r.options.Ready) > 0:
		return r.askReadyCommand(ctx, id, image)
	case state.Health != nil:
		return readiness{
			ready:  state.Health.Status == "healthy",
			detail: "health status is " + state.Health.Status,
		}, nil
	default:
		return readiness{ready: time.Since(started) >= r.options.Settle, detail: "no answer yet"}, nil
	}
}

func (r *runner) askReadyCommand(ctx context.Context, id, image string) (readiness, error) {
	probe, err := r.probe(ctx, id, r.options.Ready)

	switch {
	case ctx.Err() != nil && err != nil:
		return readiness{}, ctx.Err()
	case err != nil:
		return readiness{detail: firstLine(err.Error())}, nil
	case probe.CommandMissing:
		return r.explainMissing(ctx, id, image, probe)
	default:
		return readiness{ready: probe.OK, detail: firstLine(probe.Output)}, nil
	}
}

func (r *runner) explainMissing(ctx context.Context, id, image string, probe Probe) (readiness, error) {
	if probe.mayComeFromExit() {
		container, err := r.inspectUntilExit(ctx, id)
		if err != nil {
			return readiness{}, err
		}

		if !container.State.Running {
			return readiness{failure: r.exited(ctx, id, container.State)}, nil
		}
	}

	return readiness{}, fmt.Errorf("the -ready command is not in %s; use one that both images have: %s",
		image, firstLine(probe.Output))
}

func (r *runner) logTail(ctx context.Context, id string) string {
	output, err := r.docker.Logs(ctx, id, shownLogLines+1)
	lines, title := strings.Split(strings.TrimRight(output, "\n"), "\n"), "last log lines"

	if hidden := len(lines) - shownLogLines; hidden > 0 {
		lines, title = lines[hidden:], title+", earlier ones are left out"
	}

	excerpt := strings.TrimSpace(strings.Join(lines, "\n"))
	if err != nil || excerpt == "" {
		return ""
	}

	return "; " + title + ":\n" + excerpt
}

func (r *runner) runProbes(ctx context.Context, id string, facts *Facts) error {
	var err error

	if facts.Write, err = r.probe(ctx, id, r.options.Write); err != nil {
		return err
	}

	if facts.Read, err = r.probe(ctx, id, r.options.Read); err != nil {
		return err
	}

	if facts.Health, err = r.probe(ctx, id, r.options.Health); err != nil {
		return err
	}

	facts.UIDs, err = r.docker.UIDs(ctx, id)
	if engine.IsInternalError(err) {
		facts.UIDError = "Docker could not read the uid: " + said(Probe{Output: err.Error()})

		return nil
	}

	return err
}

func (r *runner) probe(ctx context.Context, id string, argv []string) (Probe, error) {
	if len(argv) == 0 {
		return Probe{}, nil
	}

	result, err := r.docker.Exec(ctx, id, argv)
	if err != nil {
		return Probe{}, err
	}

	return Probe{
		Ran: true, OK: result.Code == 0, CommandMissing: result.CommandMissing,
		MissingInShell: missingInShell(argv, result),
		Output:         result.Output, Stdout: result.Stdout, Stderr: result.Stderr,
	}, nil
}

func (r *runner) stop(ctx context.Context, id string) (Ending, error) {
	begin := time.Now()

	if err := r.docker.Stop(ctx, id, r.options.StopGrace); err != nil {
		return Ending{}, err
	}

	ending := Ending{StopTime: time.Since(begin)}

	stopped, err := r.docker.Inspect(ctx, id)
	if err != nil {
		return ending, err
	}

	ending.ExitCode = stopped.State.ExitCode
	ending.Killed = ending.ExitCode == exitKilled && ending.StopTime >= r.options.StopGrace-stopTimeTolerance

	return ending, nil
}

func (r *runner) removeContainer(ctx context.Context, name string) {
	ctx, cancel := cleanupContext(ctx)
	defer cancel()

	err := r.docker.RemoveWithAnonymousVolumes(ctx, name)
	r.noteRemoval("container "+name, err)

	if err != nil && !engine.IsNotFound(err) {
		r.logf("could not remove container %s: %v (run: larxus clean)", name, err)
	}
}
