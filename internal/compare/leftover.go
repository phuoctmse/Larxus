package compare

import "github.com/phuoctmse/larxus/internal/engine"

type LeftBehindError struct{ cause error }

func (e *LeftBehindError) Error() string { return e.cause.Error() }

func (e *LeftBehindError) Unwrap() error { return e.cause }

func (r *runner) noteRemoval(resource string, err error) {
	if err == nil || engine.IsNotFound(err) {
		r.leftBehind.Delete(resource)

		return
	}

	r.leftBehind.Store(resource, true)
}

func (r *runner) markLeftBehind(err error) error {
	r.leftBehind.Range(func(any, any) bool {
		if err != nil {
			err = &LeftBehindError{err}
		}

		return false
	})

	return err
}
