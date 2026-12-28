package compare

import (
	"slices"
	"testing"
)

func sized(bytes int64) Tally {
	return Tally{Files: 1, Bytes: bytes}
}

func strayOf(name string, bytes int64) []Stray {
	return []Stray{{Path: name, Tally: sized(bytes)}}
}

func moving(oldVolume, newVolume, oldOutside, newOutside int64) func(seen *situation) {
	return func(seen *situation) {
		seen.oldFacts.Volumes["/data"], seen.newFacts.Volumes["/data"] = sized(oldVolume), sized(newVolume)
		seen.oldFacts.Strays, seen.newFacts.Strays = strayOf("/srv/app", oldOutside), strayOf("/srv/app", newOutside)
	}
}

func TestJudgeMovedData(t *testing.T) {
	t.Parallel()

	const (
		moved = "the old image kept 8.0 MB in /data, the new one only 2 B; it wrote to /srv/app"
		grown = "also writes outside the volumes: /srv/app"
	)

	expectCases(t, checkPlacement, []judgeCase{
		{
			"the data is in a known place", moving(8*megabyte, 2, 2, 8*megabyte), Break,
			moved + " (1 files, 8.0 MB; 2 B on the old image) instead, which is deleted with the container",
		},
		{"the data is in a new place", func(seen *situation) {
			moving(8*megabyte, 2, 2, 8*megabyte)(seen)
			seen.oldFacts.Strays = strayOf("/srv/app/cache", 2)
		}, Break, moved + " (1 files, 8.0 MB) instead"},
		{"the known place was already large", moving(8*megabyte, 2, 90*megabyte, 98*megabyte), Break, moved},
		{"the volume is empty and a known place grew", func(seen *situation) {
			moving(8*megabyte, 0, 2, 8*megabyte)(seen)
			seen.newFacts.Volumes = nil
		}, Break, "the new one wrote none there; it wrote to /srv/app (1 files, 8.0 MB; 2 B on the old image) instead"},
		{"similar sizes", moving(8*megabyte, 7*megabyte, 5*megabyte, 6*megabyte), OK, "both write to /data"},
		{"only the volume shrank", moving(80*megabyte, 2, 2, 2), OK, "both write to /data"},
		{"only the known place grew", moving(8*megabyte, 8*megabyte, 2, 8*megabyte), Note, grown},
	})
}

func TestJudgeMovedDataAtTheThresholds(t *testing.T) {
	t.Parallel()

	expectCases(t, checkPlacement, []judgeCase{
		{"just enough is missing", moving(megabyte+1, 1, 0, megabyte), Break, "it wrote to /srv/app"},
		{"too little is missing", moving(megabyte, 1, 0, megabyte), Note, "also writes"},
		{"just under half is kept", moving(8*megabyte, 4*megabyte-1, 0, 8*megabyte), Break, "it wrote to /srv/app"},
		{"half is kept", moving(8*megabyte, 4*megabyte, 0, 8*megabyte), Note, "also writes"},
		{"half of it is outside", moving(8*megabyte, 0, 0, 4*megabyte), Break, "it wrote to /srv/app"},
		{"just under half of it is outside", moving(8*megabyte, 0, 0, 4*megabyte-1), Note, "also writes"},
		{"a known place grew by the least that counts", moving(9, 9, megabyte, 2*megabyte), Note, "also writes"},
		{"a known place grew by too little", moving(9, 9, 1, megabyte), OK, "both write to /data"},
		{"a known place did not double", moving(9, 9, 4*megabyte, 8*megabyte-1), OK, "both write to /data"},
	})
}

func TestJudgeMovedDataWithTwoVolumes(t *testing.T) {
	t.Parallel()

	setup := func(newData, newMore, newOutside int64) func(seen *situation) {
		return func(seen *situation) {
			moving(8*megabyte, newData, 0, newOutside)(seen)

			seen.options.Volumes = []string{"/data", "/more"}
			seen.oldFacts.Volumes["/more"], seen.newFacts.Volumes["/more"] = sized(8*megabyte), sized(newMore)
		}
	}

	expectCases(t, checkPlacement, []judgeCase{
		{"one moved out", setup(2, 8*megabyte, 8*megabyte), Break, "kept 8.0 MB in /data, the new one only 2 B; it"},
		{
			"both moved out", setup(2, 3, 16*megabyte), Break,
			"in /data, the new one only 2 B; the old image kept 8.0 MB in /more",
		},
		{"one is empty, one moved out", func(seen *situation) {
			setup(2, 0, 16*megabyte)(seen)
			delete(seen.newFacts.Volumes, "/more")
		}, Break, "to /more, the new one wrote none there; the old image kept 8.0 MB in /data"},
		{"one moved into the other", setup(2, 16*megabyte, 5*megabyte), Note, "also writes"},
	})
}

func TestJudgeMovedDataCountsTheTotalOutside(t *testing.T) {
	t.Parallel()

	setup := func(oldVolume, newVolume int64, oldStrays, newStrays []Stray) func(seen *situation) {
		return func(seen *situation) {
			moving(oldVolume, newVolume, 0, 0)(seen)
			seen.oldFacts.Strays, seen.newFacts.Strays = oldStrays, newStrays
		}
	}

	const small = megabyte - 1

	expectCases(t, checkPlacement, []judgeCase{
		{"a folder has the version in its name", setup(8*megabyte, 2*megabyte,
			strayOf("/opt/app-1.0", 12*megabyte), strayOf("/opt/app-1.1", 12*megabyte)), Note, "also writes"},
		{"the total outside fell", setup(8*megabyte, 2,
			strayOf("/opt/app-1.0", 50*megabyte), strayOf("/opt/app-1.1", 10*megabyte)), Note, "also writes"},
		{
			"the version changed and the data moved", setup(8*megabyte, 2, strayOf("/opt/app-1.0", 12*megabyte),
				slices.Concat(strayOf("/opt/app-1.1", 12*megabyte), strayOf("/srv/db", 8*megabyte))), Break,
			"/srv/db (1 files, 8.0 MB)",
		},
		{
			"a place was split", setup(8*megabyte, 100, strayOf("/srv", 10*megabyte),
				slices.Concat(strayOf("/srv/a", 9*megabyte), strayOf("/srv/db", 8*megabyte))), Break,
			"it wrote to /srv/db (1 files, 8.0 MB), /srv/a",
		},
		{
			"a place inside another one", setup(8*megabyte, 100,
				slices.Concat(strayOf("/srv/x/y", 9*megabyte), strayOf("/srv", megabyte)),
				slices.Concat(strayOf("/srv/x/y", 9*megabyte), strayOf("/srv", 9*megabyte))), Break,
			"it wrote to /srv (1 files, 9.0 MB; 1.0 MB on the old image) instead",
		},
		{"known places grew by a little each", setup(megabyte+1, 1,
			slices.Concat(strayOf("/a", 1), strayOf("/b", 1)),
			slices.Concat(strayOf("/a", small), strayOf("/b", small))), Break, "it wrote to /a (1 files, 1024.0 KB"},
	})
}

func TestGrowthOutside(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name                 string
		oldStrays, newStrays []Stray
		want                 []int64
	}{
		{"nothing", nil, nil, nil},
		{"a new place", nil, strayOf("/srv", 5), []int64{5}},
		{"the same place", strayOf("/srv", 2), strayOf("/srv", 5), []int64{3}},
		{"a place that shrank", strayOf("/srv", 5), strayOf("/srv", 2), []int64{0}},
		{
			"files that are now grouped", slices.Concat(strayOf("/srv/a", 1), strayOf("/srv/b", 1)),
			strayOf("/srv", 5),
			[]int64{3},
		},
		{"files that were grouped", strayOf("/srv", 2), strayOf("/srv/a", 5), []int64{3}},
		{
			"one place that was split", strayOf("/srv", 7), slices.Concat(strayOf("/srv/a", 5), strayOf("/srv/b", 4)),
			[]int64{0, 4},
		},
		{"a similar name", strayOf("/srv", 2), strayOf("/srv2", 5), []int64{5}},
	} {
		var got []int64
		for _, found := range placesOutside(test.oldStrays, test.newStrays) {
			got = append(got, found.growth())
		}

		if !slices.Equal(got, test.want) {
			t.Errorf("%s: got %d, want %d", test.name, got, test.want)
		}
	}
}
