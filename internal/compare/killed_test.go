package compare

import (
	"fmt"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type killingDocker struct{ dyingDocker }

func (f *killingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	if path.Base(req.URL.Path) == "json" && strings.HasPrefix(path.Base(path.Dir(req.URL.Path)), "old-") {
		res.Header().Set("Api-Version", "1.47")
		fmt.Fprintf(res, `{"State":{"Running":true,"ExitCode":%d}}`, exitKilled)

		return
	}

	f.dyingDocker.ServeHTTP(res, req)
}

func TestOldImageKilledAfterAGuess(t *testing.T) {
	docker := &killingDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	const exited = "the new image became ready, then exited with code 3"

	for _, test := range []struct {
		name         string
		ready, probe []string
		read         bool
		want         Status
		says         string
	}{
		{"a guess and no -read", nil, []string{"set"}, false, Skip, "add -ready to be sure; on its data " + exited},
		{"a guess, the data was read back", nil, []string{"get"}, true, Break, exited},
		{"-ready and no -read", []string{"ping"}, []string{"set"}, false, Break, "the new image exited with code 3"},
	} {
		docker.dies, docker.dead, docker.created = "new-3", false, map[string]int{}

		options := Options{
			Old: "old", New: "new", Volumes: []string{"/data"}, Ready: test.ready, Timeout: time.Minute,
		}
		if test.read {
			options.Read = test.probe
		} else {
			options.Write = test.probe
		}

		report, err := Run(t.Context(), client, options, t.Logf)
		if err != nil {
			t.Errorf("%s: %v", test.name, err)

			continue
		}

		expectCheck(t, report.Checks, checkOldData, judgeCase{name: test.name, want: test.want, detail: test.says})

		if test.want == Skip && len(report.Unchecked([]string{checkOldData})) != 1 {
			t.Errorf("%s: -require does not see the skip", test.name)
		}
	}
}
