package compare

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	runIDBytes     = 4
	cleanupTimeout = 30 * time.Second
)

type Status string

const (
	OK    Status = "ok"
	Break Status = "break"
	Note  Status = "note"
	Skip  Status = "skip"
)

type Check struct {
	Name      string `json:"name"`
	Status    Status `json:"status"`
	Detail    string `json:"detail"`
	Unchecked bool   `json:"-"`
}

type Build struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

type Image struct {
	ID     string `json:"id"`
	Digest string `json:"digest,omitempty"`
}

type Report struct {
	Old           string  `json:"old"`
	New           string  `json:"new"`
	Checks        []Check `json:"checks"`
	Seconds       float64 `json:"seconds"`
	Larxus        Build   `json:"larxus"`
	DockerVersion string  `json:"dockerVersion,omitempty"`
	OldImage      Image   `json:"oldImage"`
	NewImage      Image   `json:"newImage"`
}

func (r Report) Count(status Status) int {
	count := 0

	for _, check := range r.Checks {
		if check.Status == status {
			count++
		}
	}

	return count
}

type BaselineError struct{ Msg string }

func (e *BaselineError) Error() string { return e.Msg }

type Options struct {
	Old, New     string
	Env          []string
	Volumes      []string
	User         string
	Hostname     string
	Command      []string
	Ready        []string
	Write, Read  []string
	Health       []string
	Timeout      time.Duration
	Settle       time.Duration
	StopGrace    time.Duration
	AllowNetwork bool
	ReadOnly     bool
	CapDrop      []string
	Memory       int64
	Larxus       Build

	FailOnWarning bool
}

func Run(
	ctx context.Context, docker *engine.Client, options Options, logf func(string, ...any),
) (Report, error) {
	begin := time.Now()
	mask := newMasker(options.Env)
	run := &runner{
		docker:  docker,
		options: options,
		logf:    func(format string, args ...any) { logf("%s", mask(fmt.Sprintf(format, args...))) },
	}

	checks, err := run.compare(ctx)
	for i := range checks {
		checks[i].Detail = mask(checks[i].Detail)
	}

	report := Report{
		Old: options.Old, New: options.New, Checks: checks, Seconds: time.Since(begin).Seconds(),
		Larxus:        Build{Version: mask(options.Larxus.Version), Commit: mask(options.Larxus.Commit)},
		DockerVersion: mask(run.dockerVersion),
		OldImage:      Image{ID: mask(run.oldImage.ID), Digest: mask(run.oldImage.Digest)},
		NewImage:      Image{ID: mask(run.newImage.ID), Digest: mask(run.newImage.Digest)},
	}

	return report, run.markLeftBehind(maskError(ctx, err, mask))
}

func maskError(ctx context.Context, err error, mask func(string) string) error {
	if baseline, ok := errors.AsType[*BaselineError](err); ok {
		return &BaselineError{mask(baseline.Msg)}
	}

	if err != nil && ctx.Err() == nil {
		return errors.New(mask(err.Error()))
	}

	return err
}

type runner struct {
	docker             *engine.Client
	options            Options
	runID              string
	logf               func(string, ...any)
	dockerVersion      string
	oldImage, newImage Image
	leftBehind         sync.Map
}

const (
	oldSide = "old"
	newSide = "new"
)

type subject struct {
	side, image, id, architecture string
	config                        engine.ImageConfig
	volumes                       map[string]string
}

func newSubject(side, name string, image engine.Image) subject {
	return subject{side, name, image.ID, image.Architecture, image.Config, map[string]string{}}
}

func (r *runner) compare(ctx context.Context) ([]Check, error) {
	oldImage, err := r.image(ctx, r.options.Old)
	if err != nil {
		return nil, err
	}

	newImage, err := r.image(ctx, r.options.New)
	if err != nil {
		return nil, err
	}

	r.oldImage = Image{ID: oldImage.ID, Digest: oldImage.RepoDigest(r.options.Old)}
	r.newImage = Image{ID: newImage.ID, Digest: newImage.RepoDigest(r.options.New)}
	r.dockerVersion = r.askDockerVersion(ctx)

	if err = r.chooseVolumes(oldImage, newImage); err != nil {
		return nil, err
	}

	if r.runID, err = newRunID(); err != nil {
		return nil, err
	}

	oldSubject := newSubject(oldSide, r.options.Old, oldImage)
	newSubject := newSubject(newSide, r.options.New, newImage)

	defer r.removeVolumes(ctx, oldSubject.volumes, newSubject.volumes)

	for _, side := range []subject{oldSubject, newSubject} {
		if err = r.createVolumes(ctx, side); err != nil {
			return nil, err
		}
	}

	seen, err := r.observeBoth(ctx, oldSubject, newSubject)
	if err != nil {
		return nil, err
	}

	if err = r.outlast(ctx, oldSubject, &seen); err != nil {
		return nil, err
	}

	if err = checkBaseline(seen.oldImage); err != nil {
		return nil, err
	}

	if err = r.confirmUDPPorts(ctx, oldSubject, newSubject, &seen); err != nil {
		return nil, err
	}

	var result upgrade
	if seen.oldImage.volumeFiles() > 0 {
		if result, err = r.upgrade(ctx, newSubject, oldSubject.volumes, seen.newImage.WriteAgain.OK); err != nil {
			return nil, err
		}
	}

	return judge(seen.oldImage, seen.newImage, result, r.options), nil
}

func (r *runner) image(ctx context.Context, ref string) (engine.Image, error) {
	image, err := r.docker.Image(ctx, ref)
	if engine.IsNotFound(err) {
		return image, fmt.Errorf("image %s is not on this machine; run: docker pull %s", ref, ref)
	}

	return image, err
}

func (r *runner) askDockerVersion(ctx context.Context) string {
	version, err := r.docker.Version(ctx)
	if err != nil {
		return ""
	}

	return version
}

func (r *runner) chooseVolumes(oldImage, newImage engine.Image) error {
	if len(r.options.Volumes) == 0 {
		r.options.Volumes = documentedVolumes(oldImage)
	}

	if len(r.options.Volumes) == 0 {
		r.options.Volumes = documentedVolumes(newImage)

		if len(r.options.Volumes) > 0 {
			r.logf("the old image has no VOLUME; using the new image's: %s", strings.Join(r.options.Volumes, ", "))
		}
	}

	if len(r.options.Volumes) == 0 && len(r.options.Read) > 0 {
		return errors.New("-write and -read need a volume, and neither image has a VOLUME; name one with -v")
	}

	return nil
}

func documentedVolumes(image engine.Image) []string {
	paths := make([]string, 0, len(image.Config.Volumes))
	for path := range image.Config.Volumes {
		paths = append(paths, path)
	}

	slices.Sort(paths)

	return paths
}

func newRunID() (string, error) {
	raw := make([]byte, runIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}

	return hex.EncodeToString(raw), nil
}

func (r *runner) createVolumes(ctx context.Context, side subject) error {
	for i, path := range r.options.Volumes {
		name := fmt.Sprintf("larxus-%s-%s-%d", r.runID, side.side, i)
		side.volumes[path] = name

		if err := r.docker.CreateVolume(context.WithoutCancel(ctx), name); err != nil {
			return err
		}
	}

	return nil
}

func (r *runner) removeVolumes(ctx context.Context, sides ...map[string]string) {
	ctx, cancel := cleanupContext(ctx)
	defer cancel()

	for _, volumes := range sides {
		for _, name := range volumes {
			err := r.docker.RemoveVolume(ctx, name)
			r.noteRemoval("volume "+name, err)

			if err != nil {
				r.logf("could not remove volume %s: %v (run: larxus clean)", name, err)
			}
		}
	}
}

func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

type observations struct {
	oldImage, newImage Facts
}

func (r *runner) observeBoth(ctx context.Context, oldSubject, newSubject subject) (observations, error) {
	var (
		seen           observations
		oldErr, newErr error
		both           sync.WaitGroup
	)

	both.Go(func() { seen.oldImage, oldErr = r.observe(ctx, oldSubject) })
	both.Go(func() { seen.newImage, newErr = r.observe(ctx, newSubject) })
	both.Wait()

	return seen, errors.Join(oldErr, newErr)
}

func checkBaseline(facts Facts) error {
	failf := func(format string, args ...any) error {
		return &BaselineError{
			"the old image does not pass, so there is nothing to compare with: " + fmt.Sprintf(format, args...),
		}
	}

	switch {
	case !facts.Started:
		return failf("%s", facts.StartError)
	case facts.Write.Ran && !facts.Write.OK:
		return failf("the -write command failed: %s", facts.Write.Output)
	case facts.Read.Ran && !facts.Read.OK:
		return failf("the -read command failed: %s", facts.Read.Output)
	case facts.Health.Ran && !facts.Health.OK:
		return failf("the -health command failed: %s", facts.Health.Output)
	default:
		return nil
	}
}

type upgrade struct {
	ran        bool
	startError string
	read       Probe
	write      Probe
	ending     Ending
	files      map[string]engine.File
}

func (r *runner) upgrade(
	ctx context.Context, side subject, oldVolumes map[string]string, judgesWrite bool,
) (upgrade, error) {
	r.logf("new: starting on the data the old image wrote")

	result := upgrade{ran: true}

	name := "larxus-" + r.runID + "-upgrade"
	defer r.removeContainer(ctx, name)

	id, err := r.create(ctx, name, side.id, oldVolumes)
	if err != nil {
		return result, err
	}

	start, err := r.startUntilReady(ctx, id, side.image)
	if result.startError = start.failure; err != nil || start.failure != "" {
		return result, err
	}

	result.read, err = r.probe(ctx, id, r.options.Read)
	if err == nil {
		result.write, err = r.probe(ctx, id, r.options.Write)
	}

	running, err := r.inspectAfter(ctx, id, err, result.read, result.write.awaitedIfJudged(judgesWrite))
	if err == nil && !running.State.Running {
		result.startError = r.exitedAfterReady(ctx, running)
	}

	if err != nil || result.startError != "" {
		return result, err
	}

	if result.ending, err = r.stop(ctx, id); err != nil {
		return result, err
	}

	result.files, err = r.volumeFiles(ctx, id, running.Mounts)

	return result, err
}
