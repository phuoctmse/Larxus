package compare

import (
	"archive/tar"
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type imageOnDisk struct {
	changes []engine.Change
	files   map[string][]engine.File
}

type dockerWithFiles map[string]imageOnDisk

func (f dockerWithFiles) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	res.Header().Set("Api-Version", "1.47")

	id := path.Base(path.Dir(req.URL.Path))

	var answer any

	switch path.Base(req.URL.Path) {
	case "create":
		answer = engine.Container{ID: "new"}
		if strings.Contains(req.URL.Query().Get("name"), "-old-") {
			answer = engine.Container{ID: "old"}
		}
	case "changes":
		answer = f[id].changes
	case "archive":
		if err := sendArchive(res, f[id].files[req.URL.Query().Get("path")]); err != nil {
			http.Error(res, err.Error(), http.StatusInternalServerError)
		}

		return
	case "logs", "start":
		return
	default:
		answer = engine.Container{
			State:  engine.ContainerState{Running: true},
			Mounts: []engine.ContainerMount{{Type: "volume", Destination: "/data"}},
		}
	}

	if err := json.NewEncoder(res).Encode(answer); err != nil {
		http.Error(res, err.Error(), http.StatusInternalServerError)
	}
}

func sendArchive(res http.ResponseWriter, files []engine.File) error {
	archive := tar.NewWriter(res)

	for _, file := range files {
		header := tar.Header{Name: file.Name, Size: file.Bytes, Typeflag: tar.TypeReg}
		if file.Folder {
			header.Typeflag = tar.TypeDir
		}

		if err := archive.WriteHeader(&header); err != nil {
			return err
		}

		if _, err := archive.Write(make([]byte, file.Bytes)); err != nil {
			return err
		}
	}

	return archive.Close()
}

func storing(bytes int64) imageOnDisk {
	return imageOnDisk{files: map[string][]engine.File{"/data/.": {{Name: "./db", Bytes: bytes}}}}
}

func (i imageOnDisk) with(kind engine.ChangeKind, place string, files ...engine.File) imageOnDisk {
	i.changes = append(i.changes, engine.Change{Path: path.Dir(place)}, engine.Change{Path: place, Kind: kind})
	i.files[place] = files

	return i
}

func TestAChangedFolderIsNotWrittenData(t *testing.T) {
	docker := dockerWithFiles{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Timeout: time.Minute}
	folder := engine.File{Name: "lib/", Folder: true}
	library := engine.File{Name: "lib/large", Bytes: 9 * megabyte}
	database := engine.File{Name: "db", Bytes: 8 * megabyte}

	for _, test := range []struct {
		judgeCase

		oldImage, newImage imageOnDisk
	}{
		{
			judgeCase{name: "the new image changes a folder", want: OK, detail: "both write to /data"},
			storing(8 * megabyte), storing(2).with(engine.Modified, "/usr/lib", folder, library),
		},
		{
			judgeCase{name: "the old image changes a folder", want: Break, detail: "it wrote to /srv/db (1 files"},
			storing(8*megabyte).with(engine.Modified, "/usr/lib", folder, library),
			storing(2).with(engine.Added, "/srv/db", database),
		},
		{
			judgeCase{name: "a new folder", want: Break, detail: "it wrote to /usr/lib (1 files, 9.0 MB) instead"},
			storing(8 * megabyte), storing(2).with(engine.Added, "/usr/lib", folder, library),
		},
		{
			judgeCase{name: "a changed file", want: Break, detail: "it wrote to /srv/db (1 files, 8.0 MB) instead"},
			storing(8 * megabyte), storing(2).with(engine.Modified, "/srv/db", database),
		},
		{
			judgeCase{name: "only a changed folder", want: Skip, detail: "wrote nothing to /data; add -write"},
			imageOnDisk{files: map[string][]engine.File{}}.with(engine.Modified, "/usr/lib", folder, library),
			storing(2),
		},
	} {
		docker["old"], docker["new"] = test.oldImage, test.newImage

		report, err := Run(t.Context(), client, options, t.Logf)
		if err != nil {
			t.Fatal(err)
		}

		expectCheck(t, report.Checks, checkPlacement, test.judgeCase)
	}
}
