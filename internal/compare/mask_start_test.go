package compare

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	hexSecret   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tokenSecret = "Zq9FakeLongTokenA1b2C3d4E5A1b2C3d4E5A1b2C3d4E5A1b2C3d4E5"
)

type startCase struct {
	name          string
	env           []string
	printed, want string
}

func expectStarts(t *testing.T, cases []startCase) {
	t.Helper()

	for _, test := range cases {
		for range 2 {
			if got := newMasker(test.env)(test.printed); got != test.want {
				t.Errorf("%s, %q:\n got %s\nwant %s", test.name, test.env, got, test.want)
			}

			slices.Reverse(test.env)
		}
	}
}

func TestHidesACutSecret(t *testing.T) {
	t.Parallel()

	expectStarts(t, []startCase{
		{
			"in quotes",
			[]string{"QA_SECRET=" + hexSecret},
			"near 'usr x identified by '" + hexSecret[:59] + "' at line 1", "near 'usr x identified by '***' at line 1",
		},
		{
			"at the end",
			[]string{"QA_SECRET=" + tokenSecret},
			"with args beginning with: '" + tokenSecret[:40], "with args beginning with: '***",
		},
		{"name says nothing", []string{"QA_VALUE=" + tokenSecret}, "got " + tokenSecret[:30] + "...", "got ***..."},
		{"whole, then cut", []string{"KEY=" + tokenSecret}, tokenSecret + " " + tokenSecret[:20], "*** ***"},
		{"twice in a row", []string{"KEY=" + tokenSecret}, tokenSecret + tokenSecret, "******"},
		{"overlaps itself", []string{"KEY=++;++"}, "++;++;++", "***"},
		{"starts late", []string{"KEY=aaaaaaaaab"}, "aaaaaaaaaab", "***"},
		{"encoded", []string{"KEY=p@ss word/PW-1"}, "p%40ss%20word%2f...", "***..."},
		{"looks encoded", []string{"KEY=a%252", "TOKEN=x%25"}, "a%2525 x%25'", "***5 ***'"},
		{"cut in an encoded byte", []string{"KEY=p@ss word/PW-1"}, "p%40ss+word%2' p%40ss+word%'", "***' ***'"},
		{"cut in a letter", []string{"KEY=geheimes-Wörtchen"}, "geheimes-W\xc3' failed", "***' failed"},
		{"another letter", []string{"KEY=geheimes-Wörtchen"}, "geheimes-Würde", "***ürde"},
		{
			"lines of a key",
			[]string{"PRIVATE_KEY=-----BEGIN KEY-----\n" + tokenSecret + "\n" + hexSecret + "\n"},
			"a -----BEGIN KEY-----\n" + tokenSecret[:30] + " b " + hexSecret[:30], "a *** b ***",
		},
		{
			"one is the start of the other",
			[]string{"A_KEY=" + tokenSecret[:16], "B_KEY=" + tokenSecret},
			tokenSecret[:16] + " " + tokenSecret[:30] + " " + tokenSecret[:12] + " " + tokenSecret, "*** *** *** ***",
		},
		{
			"they overlap",
			[]string{"A_KEY=long-secret-1", "B_KEY=secret-1234567890"},
			"long-secret-1234567 long-secret-1", "*** ***",
		},
	})
}

func TestHidesACutShortSecret(t *testing.T) {
	t.Parallel()

	expectStarts(t, []startCase{
		{"half", []string{"DB_PASSWORD=Xk9mP2qL7v"}, "'Xk9mP' Xk9mP2q... Xk9mP2qL7", "'***' ***... ***"},
		{"less than half", []string{"DB_PASSWORD=Xk9mP2qL7v"}, "'Xk9m'", "'Xk9m'"},
		{"in a word", []string{"DB_PASSWORD=Xk9mP2qL7v"}, "aXk9mP Xk9mPa", "aXk9mP Xk9mPa"},
		{"eight at most", []string{"DB_PASSWORD=" + tokenSecret}, "Zq9FakeL Zq9FakeLo", "Zq9FakeL ***"},
		{"a word", []string{"DB_PASSWORD=postgres1", "TOKEN=password"}, "postgres, passwor", "postgres, passwor"},
		{"a number", []string{"DB_PASSWORD=54321x"}, "port 5432", "port 5432"},
		{"a date", []string{"DB_PASSWORD=2026-key"}, "2026-12-30", "2026-12-30"},
	})
}

func TestHidesAParameterBehindACutSecret(t *testing.T) {
	t.Parallel()

	expectStarts(t, []startCase{
		{"at the start", []string{"DB_CREDENTIALS=password=Old9FakePass"}, "password=Other7FakePass", "***"},
		{
			"in the middle",
			[]string{"DB_SECRET=user=app password=Old9FakePass host=db"},
			"user=app password=Other7FakePass host=db", "*** host=db",
		},
		{"escaped quote", []string{`DB_CREDENTIALS=password=Old9Fake"Pass77`}, `password=Old9Fake\"Pass77`, "***"},
		{
			"next line",
			[]string{"DB_CREDENTIALS=password=Old9FakePass"},
			"é ready\npassword='Other7 Fake\nready", "é ready\n***'***\nready",
		},
		{"whole, then more", []string{"DB_CREDENTIALS=password=Old9Fake"}, "password=Old9FakeOther7 on", "*** on"},
		{
			"secret with a quote",
			[]string{`API_KEY=password="Old9Fake'`},
			`password="Old9Fake'; password="Other7 Fake" on`, `***" on`,
		},
	})
}

func TestHidesACutSecretThatStartsWithASlash(t *testing.T) {
	t.Parallel()

	const secret = "/abcDefGhiJklMnoPqr7stuvw"

	expectStarts(t, []startCase{
		{
			"password",
			[]string{"DB_PASSWORD=" + secret},
			secret[:8] + " " + secret[:9] + " " + secret[:19], "/abcDefG *** ***",
		},
		{"file", []string{"DB_PASSWORD_FILE=/run/secrets/db"}, "/run/secrets/other", "/run/secrets/other"},
		{"path", []string{"tls_key_path=/etc/ssl/private/db"}, "/etc/ssl/private/other", "/etc/ssl/private/other"},
		{"folder", []string{"SSL_CERT_DIR=/etc/ssl/certs/db"}, "/etc/ssl/certs/other", "/etc/ssl/certs/other"},
		{"no path", []string{"DB_PASSWORD_FILE=" + secret[1:]}, secret[1:19], "***"},
		{"inside a word", []string{"REDIRECT_SECRET=" + secret}, secret[:19], "***"},
		{"words", []string{"DB_PASSWORD=/correct/horse/battery"}, "/correct /correct/horse/", "/correct ***"},
		{"store password", []string{"KEYSTORE_PASSWORD=/run/secrets/db"}, "/run/secrets/other", "***other"},
		{"key", []string{"API_KEY=" + secret}, secret[:8] + " " + secret[:9], "/abcDefG ***"},
	})
}

func TestShowsTheFolderOfAKey(t *testing.T) {
	t.Parallel()

	expectStarts(t, []startCase{
		{"key", []string{"TLS_KEY=/run/secrets/tls-key"}, "/run/secrets/other", "/run/secrets/other"},
		{"whole", []string{"TLS_KEY=/run/secrets/tls-key"}, "/run/secrets/tls-key", "***"},
		{"cert", []string{"SSL_CERT=/etc/ssl/certs/server.pem"}, "/etc/ssl/certs/ca.pem", "/etc/ssl/certs/ca.pem"},
		{"store", []string{"KEYSTORE=/var/lib/app/keystore.jks"}, "to /var/lib/mysql", "to /var/lib/mysql"},
		{
			"cut behind it",
			[]string{"KEYSTORE=/var/lib/app/keystore.jks"},
			"/var/lib/app/keystore /var/lib/app/keystore.", "/var/lib/app/keystore ***",
		},
		{"digits", []string{"API_KEY=/abc/d3f/ghi/jkl-mno-pqr"}, "/abc/d3f/ghi/ /abc/d3f/ghi/j", "/abc/d3f/ghi/ ***"},
		{
			"password too",
			[]string{"TLS_KEY=/run/secrets/tls-key", "DB_PASSWORD=/run/secrets/tls-key"},
			"/run/secrets/other", "***other",
		},
		{
			"next line",
			[]string{"API_KEY=/run/secrets/db\n" + tokenSecret},
			"/run/secrets/other " + tokenSecret[:9], "/run/secrets/other ***",
		},
	})
}

func TestHidesACutPasswordInAURL(t *testing.T) {
	t.Parallel()

	const password = "Sup3rS3cr3tPassw0rd"

	expectStarts(t, []startCase{
		{
			"scheme, host and database stay",
			[]string{"DATABASE_URL=postgres://app:" + password + "@db:5432/shop"},
			"postgres://app:" + password[:12] + "...@db:5432/shop, postgres://app@db:5432/shop",
			"postgres://app:***...@db:5432/shop, postgres://app@db:5432/shop",
		},
		{
			"decoded",
			[]string{"DATABASE_URL=postgres://app:my%20secret%2FPW1@db/shop"},
			"tried my secret/P, my%20secret%2fP, my+secret%2", "tried ***, ***, ***",
		},
		{
			"raw @",
			[]string{"DATABASE_URL=postgres://app:p@ss@word-PW1@db/shop?mail=me@example.org"},
			"p@ss@word-, p@ss@word-PW1@db/other", "***, ***@db/other",
		},
		{
			"list of hosts",
			[]string{"BROKERS=amqp://app:first-PW-1@mq1:5672,web:other-PW-2@mq2:5672"},
			"app:first-PW-... other-PW-... first-PW-1@mq1 failed", "app:***... ***... ***@mq1 failed",
		},
		{
			"separator in it",
			[]string{"DATABASE_URL=postgres://app:pa,ss:word-PW1@db/shop"},
			"app:pa,ss:word-...", "app:***...",
		},
		{
			"parameter",
			[]string{"DB_CONN=host=db password=my-secret-PW1 dbname=shop"},
			"host=db dbname=other, tried my-secret-P", "host=db dbname=other, tried ***",
		},
		{
			"before a protocol",
			[]string{"DB_DSN=app:my-secret-PW1@tcp(db:3306)/shop"},
			"app@tcp(db:3306)/shop, tried my-secret-P", "app@tcp(db:3306)/shop, tried ***",
		},
		{
			"token in the path",
			[]string{"HOOK_URL=https://hooks.example.org/services/T0AB1CD2E3/x9Y8z7"},
			"https://hooks.example.org/services/T0AB1CD2E3/x9, https://hooks.example.org/services/all",
			"https://hooks.example.org***, https://hooks.example.org/services/all",
		},
	})
}

func TestShowsOrdinaryStarts(t *testing.T) {
	t.Parallel()

	const printed = "The files belonging to this database system will be owned by user postgres, uid 999.\n" +
		"2026-12-30 04:38:30.123 UTC [1] LOG:  starting PostgreSQL 16.4 on x86_64, listening on 0.0.0.0:5432\n" +
		"fixing permissions on existing directory /var/lib/postgresql/16/main ... ok, password authentication\n" +
		"redis_version:7.2.4 Configuration loaded from /etc/redis/other.conf, /run/secrets/other\n" +
		"[Server] /usr/sbin/mysqld: ready for connections to https://auth.example.org/realms/other, port 3306\n" +
		"host=db port=5432 dbname=other LANG en_US.utf8 Xmx512m appender application 1735500000.42 true false"

	mask := newMasker([]string{
		"POSTGRES_PASSWORD=Sup3rS3cr3tPassw0rd", "MYSQL_DATABASE=app", "PGPORT=5432", "TLS=true",
		"PGDATA=/var/lib/postgresql/data", "TLS_KEY=/run/secrets/tls-key", "CONFIG=/etc/redis/redis.conf",
		"DATABASE_URL=postgres://app:Sup3rS3cr3tPassw0rd@db-1a2b3c4d5e/shop", "LANG=en_US.UTF-8",
		"AUTH_URL=https://auth.example.org/realms/app", "DB_CONN=host=db port=5432 dbname=shop",
		"JAVA_OPTS=-Xmx512m -XX:MaxRAMPercentage=75.0",
	})

	if got := mask(printed); got != printed {
		t.Errorf("got %s", got)
	}

	const url = "postgres://app@db-1a2b3c4d5e/other"
	if got := mask(url); got != url {
		t.Errorf("got %s", got)
	}
}

func TestHidesASecretInLongOutput(t *testing.T) {
	t.Parallel()

	const limit = 64 << 10

	key := strings.Repeat(tokenSecret+hexSecret+"\n", 32)
	mask := newMasker([]string{"PRIVATE_KEY=" + key, "QA_SECRET=" + tokenSecret})

	log := strings.Repeat("ready to accept connections\n", limit)[:limit-30]
	if got := mask(log + tokenSecret[:30]); got != log+"***" {
		t.Errorf("got %q at the end", got[len(got)-40:])
	}
}

func TestHidesACutSecretInTheReport(t *testing.T) {
	docker := &talkingDocker{log: "near '" + hexSecret[:59] + "' and " + tokenSecret[:30]}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, dies := range []string{"new-1", "old-1"} {
		docker.dies, docker.dead, docker.created = dies, false, map[string]int{}

		var progress strings.Builder

		report, err := Run(t.Context(), client, Options{
			Old: "old", New: "new", Env: []string{"QA_SECRET=" + hexSecret, "QA_URL=redis://:" + tokenSecret + "@db"},
			Volumes: []string{"/data"}, Read: []string{"get"}, Timeout: time.Minute,
		}, func(format string, args ...any) { fmt.Fprintf(&progress, format, args...) })
		if (err != nil) != (dies == "old-1") {
			t.Fatal(err)
		}

		encoded, jsonErr := json.Marshal(report)
		if jsonErr != nil {
			t.Fatal(jsonErr)
		}

		text := fmt.Sprint(report, err, progress.String(), string(encoded))
		if strings.Contains(text, hexSecret[:4]) || strings.Contains(text, tokenSecret[:4]) ||
			!strings.Contains(text, "near '***' and ***") {
			t.Errorf("%s: got %s", dies, text)
		}
	}
}
