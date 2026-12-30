package compare

import (
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type portReadingDocker struct{ creationRecorder }

func (f *portReadingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	if strings.Contains(req.URL.Path, "/images/") {
		reply(res, engine.Image{ID: path.Base(path.Dir(req.URL.Path)), Architecture: "amd64"})

		return
	}

	f.creationRecorder.ServeHTTP(res, req)
}

func TestHostnameReachesEveryRun(t *testing.T) {
	fake := &portReadingDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, fake))

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, hostname := range []string{"", "db1"} {
		fake.created = nil

		options := Options{Old: "old", New: "new", Volumes: []string{"/data"}, Hostname: hostname, Timeout: time.Minute}
		if _, err = Run(t.Context(), docker, options, t.Logf); err != nil {
			t.Fatal(err)
		}

		expectHostname(t, fake.created, hostname)
	}
}

func expectHostname(t *testing.T, containers []creation, hostname string) {
	t.Helper()

	created := map[string]int{}

	for _, container := range containers {
		kind, want := container.Image, hostname
		if strings.HasPrefix(container.Network.Mode, "container:") {
			kind, want = "port reader", ""
		}

		created[kind]++

		if container.Hostname != want {
			t.Errorf("-hostname %q: %s got the host name %q, want %q", hostname, kind, container.Hostname, want)
		}
	}

	if created["old"] != 2 || created["new"] != 3 || created["port reader"] != 2 {
		t.Errorf("containers = %v, want 2 old, 3 new and 2 port readers", created)
	}
}

func TestSkipsMentionTheHostnameFlagUntilItIsGiven(t *testing.T) {
	t.Parallel()

	const advice = "; if it stores data under its host name, set one with -hostname"

	forgets := func(facts *Facts) { facts.ReadAgain = failed("no such file") }
	staysDown := func(facts *Facts) { facts.Restarted = false }

	for _, test := range []struct {
		check, reason string
		change        func(*Facts)
	}{
		{checkRecreate, "the old image does not keep the -write data either", forgets},
		{checkOldData, "the old image does not read the same from its own data either", forgets},
		{checkRecreate, "the old image does not restart on its own data either", staysDown},
		{checkOldData, "the old image does not restart on its own data either", staysDown},
	} {
		for hostname, detail := range map[string]string{"": test.reason + advice, "db1": test.reason} {
			seen := healthy()
			seen.options.Hostname = hostname
			test.change(&seen.oldFacts)

			want := Check{Name: test.check, Status: Skip, Detail: detail}
			if checks := seen.judge(); !slices.Contains(checks, want) {
				t.Errorf("-hostname %q: want %+v in %+v", hostname, want, checks)
			}
		}
	}
}
