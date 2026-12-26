package compare

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

type portReadingDocker struct{ creationRecorder }

func (f *portReadingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	if strings.Contains(req.URL.Path, "/images/") {
		fmt.Fprint(res, `{"Architecture":"amd64"}`)

		return
	}

	f.creationRecorder.ServeHTTP(res, req)
}

func TestHostnameReachesEveryRunButNotThePortReaders(t *testing.T) {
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

	for name, reason := range map[string]string{
		checkRecreate: "the old image does not keep the -write data either",
		checkOldData:  "the old image does not read the same from its own data either",
	} {
		for hostname, want := range map[string]string{"": reason + advice, "db1": reason} {
			seen := healthy()
			seen.options.Hostname = hostname
			seen.oldFacts.ReadAgain = failed("no such file")

			for _, check := range seen.judge() {
				if check.Name == name && (check.Status != Skip || check.Detail != want) {
					t.Errorf("-hostname %q: got %+v, want a skip that says %q", hostname, check, want)
				}
			}
		}
	}
}
