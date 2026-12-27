package compare

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const readerSuffix = "-ports"

type portsDocker struct {
	mutex   sync.Mutex
	open    map[string][]string
	dies    string
	unread  string
	started []string

	healthcheck []string
	hostnames   map[string]string
}

func socketsOf(ports string) string {
	tables := map[string]string{"tcp": "local_address\n", "udp": "local_address\n"}
	states := map[string]string{"tcp": tcpListen, "udp": udpUnconnected}

	for port := range strings.FieldsSeq(ports) {
		var number int

		text, protocol, _ := strings.Cut(port, "/")
		if _, err := fmt.Sscan(text, &number); err != nil {
			panic(err)
		}

		tables[protocol] += fmt.Sprintf("0: 00000000:%04X 00000000:0000 %s\n", number, states[protocol])
	}

	return tables["tcp"] + "udp\n" + tables["udp"]
}

func answer(res http.ResponseWriter, body map[string]any) {
	if err := json.NewEncoder(res).Encode(body); err != nil {
		panic(err)
	}
}

func (f *portsDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	res.Header().Set("Api-Version", "1.47")

	id := path.Base(path.Dir(req.URL.Path))

	switch path.Base(req.URL.Path) {
	case "create":
		_, name, _ := strings.Cut(strings.TrimPrefix(req.URL.Query().Get("name"), "larxus-"), "-")
		f.recordHostname(name, req)
		answer(res, map[string]any{"Id": name})
	case "start":
		f.started = append(f.started, id)
	case "json":
		answer(res, map[string]any{
			"Architecture": "amd64",
			"Config":       map[string]any{"Healthcheck": map[string]any{"Test": f.healthcheck}},
			"State":        map[string]any{"Running": id != f.dies, "ExitCode": 3},
		})
	case "top":
		fmt.Fprint(res, `{"Processes":[["1","0"]]}`)
	case "wait":
		code := 0
		if id == f.unread+readerSuffix {
			code = 1
		}

		fmt.Fprintf(res, `{"StatusCode":%d}`, code)
	case "logs":
		if start, isReader := strings.CutSuffix(id, readerSuffix); isReader {
			answerLogs(res, socketsOf(f.open[start][0]))
			f.open[start] = f.open[start][1:]
		}
	case "changes":
		fmt.Fprint(res, `[]`)
	default:
		fmt.Fprint(res, `{}`)
	}
}

func (f *portsDocker) recordHostname(name string, req *http.Request) {
	var body creation
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		panic(err)
	}

	if f.hostnames != nil {
		f.hostnames[name] = body.Hostname
	}
}

func answerLogs(res http.ResponseWriter, text string) {
	header := binary.BigEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(text)&0xffffff))
	fmt.Fprintf(res, "%s%s", header, text)
}

type portsCase struct {
	name         string
	open         map[string][]string
	dies, unread string
	startedAgain []string
	want         Check
	guessed      bool
}

const (
	oldAgain, newAgain = "old-again", "new-again"
	left               = "; not counted, because not every start had them open: "
)

func expectPorts(t *testing.T, docker *portsDocker, cases []portsCase) {
	t.Helper()

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range cases {
		docker.open, docker.dies, docker.unread, docker.started = maps.Clone(test.open), test.dies, test.unread, nil
		test.want.Name = checkPorts

		docker.healthcheck = []string{"CMD", "ping"}
		if test.guessed {
			docker.healthcheck = nil
		}

		report, err := Run(t.Context(), client, Options{Old: "old", New: "new", Timeout: time.Minute}, t.Logf)
		if err != nil || !slices.Contains(report.Checks, test.want) {
			t.Errorf("%s: want %+v in %+v, %v", test.name, test.want, report.Checks, err)
		}

		again := slices.DeleteFunc(docker.started, func(id string) bool { return !strings.HasSuffix(id, "-again") })
		slices.Sort(again)

		if !slices.Equal(again, test.startedAgain) {
			t.Errorf("%s: started again %q, want %q", test.name, again, test.startedAgain)
		}
	}
}

func TestFixedPortsNeedNoSecondStart(t *testing.T) {
	docker := &portsDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	expectPorts(t, docker, []portsCase{
		{
			name: "the same ports", open: map[string][]string{"old": {"53/tcp 53/udp"}, "new": {"53/tcp 53/udp"}},
			want: Check{Status: OK, Detail: "both listen on 53/tcp, 53/udp"},
		},
		{
			name: "a TCP port closed", open: map[string][]string{"old": {"53/tcp 53/udp"}, "new": {"53/udp"}},
			want: Check{Status: Break, Detail: "the new image no longer listens on 53/tcp"},
		},
	})
}

func TestOnlyUDPPortsOfEveryStartCount(t *testing.T) {
	docker := &portsDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	expectPorts(t, docker, []portsCase{
		{
			name: "each start has other ports", startedAgain: []string{newAgain, oldAgain},
			open: map[string][]string{
				"old": {"53/udp 1161/udp"}, oldAgain: {"53/udp 3333/udp"},
				"new": {"53/udp 2222/udp"}, newAgain: {"53/udp 4444/udp"},
			},
			want: Check{Status: OK, Detail: "both listen on 53/udp" + left + "1161/udp, 2222/udp"},
		},
		{
			name: "many ports of one start", startedAgain: []string{oldAgain},
			open: map[string][]string{
				"old": {"53/udp 1001/udp 1002/udp 1003/udp 1004/udp 1005/udp 1006/udp"}, oldAgain: {"53/udp"},
				"new": {"53/udp"},
			},
			want: Check{
				Status: OK, Detail: "both listen on 53/udp" + left + "1001/udp, 1002/udp, 1003/udp, 1004/udp, 2 more",
			},
		},
		{
			name: "two starts share a port by chance", startedAgain: []string{oldAgain, oldAgain},
			open: map[string][]string{
				"old": {"53/udp 1001/udp"}, oldAgain: {"53/udp 1001/udp 1003/udp", "53/udp 1004/udp"},
				"new": {"53/udp"},
			},
			want: Check{Status: OK, Detail: "both listen on 53/udp" + left + "1001/udp"},
		},
		{
			name: "a port closed", startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"53/tcp 53/udp"}, oldAgain: {"53/tcp 53/udp"}, "new": {"53/tcp"}},
			want: Check{Status: Break, Detail: "the new image no longer listens on 53/udp"},
		},
		{
			name: "a port closed next to changing ones", startedAgain: []string{oldAgain, oldAgain},
			open: map[string][]string{
				"old": {"53/udp 1161/udp"}, oldAgain: {"53/udp 3333/udp", "53/udp 4444/udp"}, "new": {""},
			},
			want: Check{Status: Break, Detail: "the new image no longer listens on 53/udp" + left + "1161/udp"},
		},
		{
			name: "a port opened", startedAgain: []string{newAgain},
			open: map[string][]string{"old": {"53/tcp"}, "new": {"53/tcp 53/udp"}, newAgain: {"53/tcp 53/udp"}},
			want: Check{Status: Note, Detail: "the new image also listens on 53/udp"},
		},
	})
}

func TestUDPPortsWhenReadinessIsAGuess(t *testing.T) {
	const (
		hint   = ", but it may not have finished starting; add -ready to be sure"
		noPort = "the old image listens on no reachable port" + hint
	)

	docker := &portsDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	expectPorts(t, docker, []portsCase{
		{
			name: "only the new image has a port", guessed: true,
			open: map[string][]string{"old": {""}, "new": {"53/udp"}},
			want: Check{Status: Skip, Detail: noPort},
		},
		{
			name: "the old image has only a changing port", guessed: true, startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"1161/udp"}, oldAgain: {"3333/udp"}, "new": {""}},
			want: Check{Status: Skip, Detail: noPort + left + "1161/udp"},
		},
		{
			name: "a port closed", guessed: true, startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"53/udp"}, oldAgain: {"53/udp"}, "new": {""}},
			want: Check{Status: Break, Detail: "the new image no longer listens on 53/udp" + hint},
		},
		{
			name: "the only port cannot be confirmed", guessed: true, dies: oldAgain, startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"53/udp"}, "new": {""}},
			want: Check{Status: Skip, Detail: "only the old image had 53/udp open, and larxus could not check " +
				"that it always does, because another start failed: exited with code 3"},
		},
	})
}

func TestFailedSecondStartIsNeverOK(t *testing.T) {
	const (
		unsure = "only the old image had 53/udp open, and larxus could not check that it always does, because "
		exited = "another start failed: exited with code 3"
	)

	docker := &portsDocker{}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	expectPorts(t, docker, []portsCase{
		{
			name: "it exits", dies: oldAgain, startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"53/tcp 53/udp"}, "new": {"53/tcp"}},
			want: Check{Status: Skip, Detail: unsure + exited},
		},
		{
			name: "it exits, but a TCP port closed", dies: oldAgain, startedAgain: []string{oldAgain},
			open: map[string][]string{"old": {"53/tcp 53/udp"}, "new": {""}},
			want: Check{Status: Break, Detail: "the new image no longer listens on 53/tcp; " + unsure + exited},
		},
		{
			name: "its ports cannot be read", unread: newAgain, startedAgain: []string{newAgain},
			open: map[string][]string{"old": {"53/tcp"}, "new": {"53/tcp 53/udp"}},
			want: Check{Status: Skip, Detail: strings.Replace(unsure, "old", "new", 1) +
				"larxus could not read the open ports: the program that reads them stopped with exit code 1"},
		},
		{
			name: "the new image exits, and the old one has ports that are left out", dies: newAgain,
			startedAgain: []string{newAgain, oldAgain},
			open: map[string][]string{
				"old": {"53/udp 1161/udp"}, oldAgain: {"53/udp 3333/udp"}, "new": {"53/udp 2222/udp"},
			},
			want: Check{Status: Skip, Detail: "only the new image had 2222/udp open, and larxus could not check " +
				"that it always does, because another start failed: exited with code 3" +
				"; not counted, because not every start had them open: 1161/udp"},
		},
	})
}

func TestHostnameReachesTheOtherStarts(t *testing.T) {
	docker := &portsDocker{
		open: map[string][]string{
			"old": {"53/udp 1161/udp"}, oldAgain: {"53/udp"}, "new": {"53/udp 2222/udp"}, newAgain: {"53/udp"},
		},
		hostnames: map[string]string{},
	}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	options := Options{Old: "old", New: "new", Hostname: "db1", Timeout: time.Minute}
	if _, err = Run(t.Context(), client, options, t.Logf); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"old-1": "db1", oldAgain: "db1", "new-1": "db1", newAgain: "db1",
		"old" + readerSuffix: "", oldAgain + readerSuffix: "", "new" + readerSuffix: "", newAgain + readerSuffix: "",
	}
	if !maps.Equal(docker.hostnames, want) {
		t.Errorf("host names = %q, want %q", docker.hostnames, want)
	}
}

const (
	isRefused  = "refused"
	neverReady = "never ready"
	exits      = "exits"
	exitsLater = "exits later"
)

type failingStart struct {
	*portsDocker

	how, says, log string
	dead           bool
}

func (f *failingStart) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	call, id := path.Base(req.URL.Path), path.Base(path.Dir(req.URL.Path))

	command, isCommand := strings.CutPrefix(id, "command-")

	switch {
	case call == "exec":
		answer(res, map[string]any{"Id": "command-" + id})
	case isCommand:
		f.answerCommand(res, call, command)
	case id != oldAgain || !f.answerContainer(res, call):
		f.portsDocker.ServeHTTP(res, req)
	}
}

func (f *failingStart) answerCommand(res http.ResponseWriter, call, container string) {
	fails := container == oldAgain && f.how == neverReady

	switch {
	case call == "json" && fails:
		answer(res, map[string]any{"ExitCode": 1})
	case call == "json":
		answer(res, map[string]any{"ExitCode": 0})
	case fails:
		answerLogs(res, f.says)
	}
}

func (f *failingStart) answerContainer(res http.ResponseWriter, call string) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	switch {
	case call == "start" && f.how == isRefused:
		http.Error(res, `{"message":"`+f.says+`"}`, http.StatusInternalServerError)
	case call == "top" && f.how == exitsLater:
		f.dead = true

		http.Error(res, `{"message":"it is not running"}`, http.StatusConflict)
	case call == "json":
		running := f.how != exits && !f.dead
		answer(res, map[string]any{"Id": oldAgain, "State": map[string]any{"Running": running, "ExitCode": 3}})
	case call == "logs":
		answerLogs(res, f.log)
	default:
		return false
	}

	return true
}

func TestSaysHowTheOtherStartFailed(t *testing.T) {
	docker := &failingStart{portsDocker: &portsDocker{}}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	const line = "login with s3cr3t-value"

	for _, test := range []struct{ how, says, log, want string }{
		{neverReady, "", "", "not ready after 2s"},
		{neverReady, "", line, "not ready after 2s; last log lines:\nlogin with ***"},
		{neverReady, line, "", "not ready after 2s (login with ***)"},
		{neverReady, line, line, "not ready after 2s (login with ***); last log lines:\nlogin with ***"},
		{exits, "", "", "exited with code 3"},
		{exits, "", line, "exited with code 3; last log lines:\nlogin with ***"},
		{exitsLater, "", line, "became ready, then exited with code 3; last log lines:\nlogin with ***"},
		{isRefused, line, "", "Docker could not start it: login with ***"},
	} {
		docker.how, docker.says, docker.log, docker.dead = test.how, test.says, test.log, false
		docker.open = map[string][]string{"old": {"53/tcp 53/udp"}, "new": {"53/tcp"}}

		report, err := Run(t.Context(), client, Options{
			Old: "old", New: "new", Env: []string{"DB_PASSWORD=s3cr3t-value"},
			Ready: []string{"ping"}, Timeout: 2 * time.Second,
		}, t.Logf)

		want := Check{Name: checkPorts, Status: Skip, Detail: "only the old image had 53/udp open, " +
			"and larxus could not check that it always does, because another start failed: " + test.want}
		if err != nil || !slices.Contains(report.Checks, want) {
			t.Errorf("%s: want %+v in %+v, %v", test.how, want, report.Checks, err)
		}
	}
}
