package compare

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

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

func (p place) isNew() bool { return !p.known }

func (p place) grew() bool { return !p.known || p.growth() > 0 }

func (p place) mayHoldMovedData() bool { return !p.known || p.growth() >= leastMovedBytes }

func (p place) isWorthANote() bool {
	return !p.known || (p.growth() >= leastMovedBytes && p.Bytes >= largeChange*p.oldBytes)
}

func placesOutside(oldStrays, newStrays []Stray) []place {
	places := make([]place, 0, len(newStrays))
	for _, stray := range newStrays {
		places = append(places, place{Stray: stray})
	}

	for _, old := range oldStrays {
		at := slices.IndexFunc(places, func(found place) bool { return found.Path == old.Path })
		if at >= 0 {
			places[at].known = true
		} else {
			at = slices.IndexFunc(places, func(found place) bool {
				return isUnder(old.Path, found.Path) || isUnder(found.Path, old.Path)
			})
		}

		if at >= 0 {
			places[at].oldBytes += old.Bytes
		}
	}

	return places
}

func bytesIn(strays []Stray) int64 {
	var total int64
	for _, stray := range strays {
		total += stray.Bytes
	}

	return total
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

func describeLoss(emptied, moved []string, places []place) string {
	loss := strings.Join(slices.Concat(emptied, moved), "; ")

	isListed := place.mayHoldMovedData
	if len(moved) > 0 {
		isListed = place.grew
	}

	byGrowth := slices.SortedStableFunc(slices.Values(places), func(a, b place) int {
		return cmp.Compare(b.growth(), a.growth())
	})

	instead := listPlaces(byGrowth, isListed)
	if len(instead) == 0 {
		return loss
	}

	return loss + "; it wrote to " + strings.Join(instead, ", ") + " instead, which is deleted with the container"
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

func volumesMovedOut(oldFacts, newFacts Facts, volumes []string) []string {
	var (
		missing int64
		moved   []string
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

	outside := bytesIn(newFacts.Strays) - bytesIn(oldFacts.Strays)
	if missing < leastMovedBytes || outside*largeChange < missing {
		return nil
	}

	return moved
}
