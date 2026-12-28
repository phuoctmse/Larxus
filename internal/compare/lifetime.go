package compare

import (
	"context"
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

	if newFacts.Started || newFacts.Lived == 0 || !oldFacts.Started || oldFacts.Lived >= needed {
		return nil
	}

	r.logf("old: running it once more, to see if it lasts longer than the new one")

	failure, err := r.runFor(ctx, side, needed)
	if failure != "" {
		oldFacts.Started, oldFacts.StartError = false, failure
	}

	return err
}

func (r *runner) runFor(ctx context.Context, side subject, duration time.Duration) (string, error) {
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
		if err = r.runProbes(ctx, id, &facts); err == nil {
			err = pause(ctx, duration-time.Since(start.at))
		}
	}

	container, err := r.inspectAfter(ctx, id, err, facts.Write, facts.Read, facts.Health)

	switch {
	case err != nil || container.State.Running:
		return "", err
	case start.failure != "":
		return start.failure, nil
	default:
		return r.exitedAfterReady(ctx, container), nil
	}
}
