package compare

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	tcpTable = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 20768651 1
   1: 0100007F:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 20768652 1
   2: 00000000:0051 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 20768653 1
   3: 0100007F:1F90 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 20768654 1
`
	tcp6Table = `  sl  local_address                         remote_address                        st tx_queue
   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000
   1: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000
   2: 00000000000000000000000001000000:01BC 00000000000000000000000000000000:0000 0A 00000000
`
	udpTable = `   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref
 3095: 0100007F:03E9 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 20768642 2
 3100: 0F02000A:03EE 0100007F:14E9 01 00000000:00000000 00:00000000 00000000     0        0 20768647 2
 3101: 00000000:03EF 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 20768650 2
 3351: 00000000:14E9 00000000:0000 07 00000000:00000380 00:00000000 00000000     0        0 20768641 2
 3514: 00000000:B58C 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 20768648 2
`
	udp6Table = `  sl  local_address                         remote_address                        st tx_queue
 3096: 00000000000000000000000000000000:14E9 00000000000000000000000000000000:0000 07 00000000
 3097: 00000000000000000000000000000000:0035 00000000000000000000000000000000:0000 07 00000000
 3098: 00000000000000000000000001000000:03EC 00000000000000000000000000000000:0000 07 00000000
 3099: 0000000000000000FFFF00000100007F:03ED 00000000000000000000000000000000:0000 07 00000000
 3515: 00000000000000000000000000000000:8000 00000000000000000000000000000000:0000 07 00000000
`
)

func TestListeningPorts(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name   string
		tables engine.SocketTables
		want   []string
	}{
		{"tcp", engine.SocketTables{TCP: tcpTable}, []string{"8080/tcp"}},
		{"tcp6", engine.SocketTables{TCP: tcp6Table}, []string{"443/tcp", "8080/tcp"}},
		{"udp", engine.SocketTables{UDP: udpTable}, []string{"5353/udp"}},
		{"udp6", engine.SocketTables{UDP: udp6Table}, []string{"53/udp", "5353/udp"}},
		{"all four", engine.SocketTables{TCP: tcpTable + tcp6Table, UDP: udpTable + udp6Table}, []string{
			"443/tcp", "53/udp", "5353/udp", "8080/tcp",
		}},
		{"no sockets", engine.SocketTables{}, nil},
	} {
		if got := listeningPorts(test.tables); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestUnreadablePortsSkipThePortsCheck(t *testing.T) {
	t.Setenv("DOCKER_HOST", fakeDocker(t, http.StatusOK, ""))

	docker, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var facts Facts

	run := &runner{docker: docker, logf: t.Logf}
	if err = run.readPorts(t.Context(), "id", subject{architecture: "riscv64"}, &facts); err != nil {
		t.Fatalf("the run stopped: %v", err)
	}

	if got := judgePorts(facts, Facts{}, Options{}); got.Status != Skip || !strings.Contains(got.Detail, "riscv64") {
		t.Errorf("got %+v, want a skip that names the architecture", got)
	}
}
