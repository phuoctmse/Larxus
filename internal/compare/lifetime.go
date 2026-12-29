package compare

import (
	"context"
	"errors"
	"time"
)

const extraLife = 2 * time.Second

func (r *runner) lifetime(ctx context.Context, id string) (time.Duration, error) {
	container, err := r.docker.Inspect(ctx, id)

	return container.State.Lifetime(), err
}

func (r *runner) outlast(ctx context.Context, side subject, seen *observations) error {
	oldFacts, newFacts := &seen.oldImage, seen.newImage
	needed := newFacts.Lived + extraLife
	outlasted := oldFacts.Lived >= needed && oldFacts.Frozen >= newFacts.Frozen

	if newFacts.Started || newFacts.Lived == 0 || !oldFacts.Started || outlasted {
		return nil
	}

	r.logf("old: running it once more, to see if it lasts longer than the new one")

	failure, err := r.runFor(ctx, side, needed, newFacts.Frozen)
	if failure != "" {
		oldFacts.Started, oldFacts.StartError = false, failure
	}

	return err
}

func (r *runner) runFor(ctx context.Context, side subject, duration, frozen time.Duration) (string, error) {
	name := "larxus-" + r.runID + "-old-longer"
	defer r.removeContainer(ctx, name)

	id, err := r.create(ctx, name, side.id, nil)
	if err != nil {
		return "", err
	}

	start, err := r.startUntilReady(ctx, id, side.image)
	if err != nil {
		return "", err
	}

	var facts Facts

	if start.failure == "" {
		err = r.liveOn(ctx, id, start.at.Add(duration), frozen, &facts)
	}

	container, err := r.inspectAfter(ctx, id, err, facts.Write, facts.Read, facts.Health)

	switch {
	case err != nil || container.State.Running:
		return "", err
	case start.failure != "":
		return start.failure, nil
	default:
		return r.exitedAfterPause(ctx, container, facts.Frozen), nil
	}
}

func (r *runner) liveOn(ctx context.Context, id string, end time.Time, frozen time.Duration, facts *Facts) error {
	if frozen > 0 {
		if err := r.freeze(ctx, id); err != nil {
			return err
		}

		facts.Frozen = frozen

		if err := errors.Join(pause(ctx, frozen), r.thaw(ctx, id)); err != nil {
			return err
		}

		if earliest := time.Now().Add(extraLife); end.Before(earliest) {
			end = earliest
		}
	}

	if err := r.runProbes(ctx, id, facts); err != nil {
		return err
	}

	return pause(ctx, time.Until(end))
}
