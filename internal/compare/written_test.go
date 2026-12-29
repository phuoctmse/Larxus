package compare

import (
	"maps"
	"slices"
	"testing"

	"github.com/phuoctmse/larxus/internal/engine"
)

func TestTallyLeavesOutTheMountsBelow(t *testing.T) {
	t.Parallel()

	mounts := []engine.ContainerMount{
		{Type: "volume", Destination: "/data"},
		{Type: "volume", Destination: "/data/deep"},
		{Type: "volume", Destination: "/database"},
	}

	for _, test := range []struct {
		place, source string
		files         []engine.File
		want          Tally
	}{
		{"/data", "/data/.", []engine.File{{Name: "./a", Bytes: 1}, {Name: "./deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/data/", "/data//.", []engine.File{{Name: "./a", Bytes: 1}, {Name: "./deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/data", "/data/.", []engine.File{{Name: "./deeper/c", Bytes: 4}}, Tally{1, 4}},
		{"/data/deep", "/data/deep/.", []engine.File{{Name: "./b", Bytes: 2}}, Tally{1, 2}},
		{"/data", "/data", []engine.File{{Name: "data/a", Bytes: 1}, {Name: "data/deep/b", Bytes: 2}}, Tally{1, 1}},
		{"/etc/one", "/etc/one", []engine.File{{Name: "one", Bytes: 3}}, Tally{1, 3}},
	} {
		found := withoutMounts(test.files, test.source, mountsBelow(test.place, mounts))
		if got := tallyBelow(test.place, found, mounts); got != test.want {
			t.Errorf("%s: tally of %v = %+v, want %+v", test.source, test.files, got, test.want)
		}
	}
}

func TestKeptFromReady(t *testing.T) {
	t.Parallel()

	atReady := map[string]engine.File{
		"/data": {Folder: true}, "/data/db": {}, "/data/pid": {},
	}
	after := map[string]engine.File{
		"/data": {Folder: true}, "/data/db": {Bytes: 10}, "/data/written": {},
	}

	got := slices.Sorted(maps.Keys(keptFromReady(atReady, after)))
	if want := []string{"/data", "/data/db"}; !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

func TestFindWrittenDataNotesWhatWasThereAtReady(t *testing.T) {
	t.Setenv("DOCKER_HOST", serveAsDocker(t, &creationRecorder{}))

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := &runner{docker: docker, options: Options{Volumes: []string{"/data"}}}
	facts := Facts{Volumes: map[string]Tally{}, FilesAtReady: map[string]engine.File{"/data/value": {}}}

	if err = run.findWrittenData(t.Context(), "1", nil, &facts); err != nil {
		t.Fatal(err)
	}

	if want := (Tally{Files: 1}); facts.KeptFromReady["/data"] != want {
		t.Errorf("kept from ready = %+v, want %+v", facts.KeptFromReady["/data"], want)
	}
}
