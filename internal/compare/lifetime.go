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

func (r *runner) outlast(ctx context.Context, oldImage string, seen *observations) error {
	oldFacts, newFacts := &seen.oldImage, seen.newImage
	needed := newFacts.Lived + extraLife

	if newFacts.Started || newFacts.Lived == 0 || !oldFacts.Started || oldFacts.Lived >= needed {
		return nil
	}

	r.logf("old: running it once more, to see if it lasts longer than the new one")

	failure, err := r.runFor(ctx, oldImage, needed)
	if failure != "" {
		oldFacts.Started, oldFacts.StartError = false, failure
	}

	return err
}

func (r *runner) runFor(ctx context.Context, image string, duration time.Duration) (string, error) {
	name := "momus-" + r.runID + "-old-again"
	defer r.removeContainer(ctx, name)

	id, err := r.create(ctx, name, image, nil)
	if err != nil {
		return "", err
	}

	start, err := r.startUntilReady(ctx, id)
	if err != nil {
		return "", err
	}

	if start.failure == "" {
		if err = r.runProbes(ctx, id, &Facts{}); err == nil {
			err = pause(ctx, duration-time.Since(start.at))
		}
	}

	container, err := r.inspectAfter(ctx, id, err)

	switch {
	case err != nil || container.State.Running:
		return "", err
	case start.failure != "":
		return start.failure, nil
	default:
		return r.exitedAfterReady(ctx, container), nil
	}
}
