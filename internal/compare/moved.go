package compare

import "fmt"

const (
	leastMovedBytes = megabyte
	largeChange     = 2
)

type place struct {
	Stray

	known    bool
	oldBytes int64
}

func (p place) String() string {
	size := formatSize(p.Bytes)
	if p.known {
		size += "; " + formatSize(p.oldBytes) + " on the old image"
	}

	return fmt.Sprintf("%s (%d files, %s)", p.Path, p.Files, size)
}

func (p place) growth() int64 { return max(p.Bytes-p.oldBytes, 0) }

func (p place) mayHoldMovedData() bool { return !p.known || p.growth() >= leastMovedBytes }

func (p place) isWorthANote() bool {
	return !p.known || (p.growth() >= leastMovedBytes && p.Bytes >= largeChange*p.oldBytes)
}

func placesOutside(oldStrays, newStrays []Stray) []place {
	places := make([]place, 0, len(newStrays))

	for _, stray := range newStrays {
		found := place{Stray: stray}

		for _, old := range oldStrays {
			found.known = found.known || old.Path == stray.Path

			if isUnder(old.Path, stray.Path) || isUnder(stray.Path, old.Path) {
				found.oldBytes += old.Bytes
			}
		}

		places = append(places, found)
	}

	return places
}

func listPlaces(places []place, isListed func(place) bool) []string {
	var listed []string

	for _, found := range places {
		if isListed(found) {
			listed = append(listed, found.String())
		}
	}

	return shorten(listed)
}

func newPlaces(oldStrays, newStrays []Stray) []string {
	return listPlaces(placesOutside(oldStrays, newStrays), place.isWorthANote)
}

func emptiedVolumes(oldFacts, newFacts Facts, volumes []string) []string {
	var emptied []string

	for _, volume := range volumes {
		files := oldFacts.Volumes[volume].Files
		if files > 0 && newFacts.Volumes[volume].Files == 0 {
			emptied = append(emptied,
				fmt.Sprintf("the old image wrote %d files to %s, the new one wrote none there", files, volume))
		}
	}

	return emptied
}

func volumesMovedOut(oldFacts, newFacts Facts, volumes []string, places []place) []string {
	var (
		missing, outside int64
		moved            []string
	)

	for _, volume := range volumes {
		before, after := oldFacts.Volumes[volume], newFacts.Volumes[volume]
		lost := before.Bytes - after.Bytes
		shrank := lost >= leastMovedBytes && after.Bytes*largeChange < before.Bytes

		if shrank || lost < 0 {
			missing += lost
		}

		if shrank && after.Files > 0 {
			moved = append(moved, fmt.Sprintf("the old image kept %s in %s, the new one only %s",
				formatSize(before.Bytes), volume, formatSize(after.Bytes)))
		}
	}

	for _, found := range places {
		if found.mayHoldMovedData() {
			outside += found.growth()
		}
	}

	if missing < leastMovedBytes || outside*largeChange < missing {
		return nil
	}

	return moved
}
