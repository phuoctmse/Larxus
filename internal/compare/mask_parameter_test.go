package compare

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phuoctmse/larxus/internal/engine"
)

type maskCase struct{ name, value, printed, want string }

func expectMasked(t *testing.T, cases []maskCase) {
	t.Helper()

	for _, test := range cases {
		if got := newMasker([]string{"CONNECTION=" + test.value})(test.printed); got != test.want {
			t.Errorf("%s:\n got %s\nwant %s", test.name, got, test.want)
		}
	}
}

func TestHidesAPasswordParameter(t *testing.T) {
	t.Parallel()

	expectMasked(t, []maskCase{
		{
			"last in a URL", "postgres://db/shop?user=app&password=my%20secretPW",
			"postgres://db/other?user=app&password=my%20secretPW", "postgres://db/other?user=app&password=***",
		},
		{
			"first in a URL", "postgres://db/shop?password=secretPW&user=app",
			"postgres://db/other?password=secretPW&user=app", "postgres://db/other?password=***&user=app",
		},
		{
			"on its own, decoded", "postgres://db/shop?password=my%20secret%2fPW&user=app",
			"app cannot log in with my secret/PW", "app cannot log in with ***",
		},
		{
			"encoded again", "jdbc:postgresql://db/shop?password=my+secretPW",
			"tried my%20secretPW and my secretPW", "tried *** and ***",
		},
		{
			"connection string", "host=db password=secretPW dbname=shop",
			"host=db password=secretPW dbname=other, tried secretPW", "host=db password=*** dbname=other, tried ***",
		},
		{
			"spaces around =", "host = db password = secretPW dbname = shop",
			"password = secretPW dbname = other, tried secretPW", "password = *** dbname = other, tried ***",
		},
		{
			"semicolons", "Server=db;User Id=app;Password=secretPW;Database=shop",
			"Password=secretPW;Database=other, tried secretPW", "Password=***;Database=other, tried ***",
		},
		{
			"raw : and @ in a parameter", "postgres://db/shop?password=:%3d@secretPW",
			"postgres://db/other?password=:%3d@secretPW", "postgres://db/other?password=***",
		},
		{
			"escaped space", `host=db password=my\ secretPW dbname=shop`,
			`password=my\ secretPW dbname=other, tried my secretPW`, `password=*** dbname=other, tried ***`,
		},
		{
			"apostrophe inside", "host=db password=it's-secretPW dbname=shop",
			"password=it's-secretPW dbname=other, tried it's-secretPW", "password=*** dbname=other, tried ***",
		},
		{
			"only digits", "host=db password=90210 dbname=shop",
			"port 5432, tried 90210", "port 5432, tried ***",
		},
		{
			"more than one, and twice in a line", "password=firstPW sslpassword=secondPW",
			"a password=firstPW b password=firstPW c secondPW d firstPW", "a password=*** b password=*** c *** d ***",
		},
	})
}

func TestHidesThePasswordBeforeAProtocolOrADatabase(t *testing.T) {
	t.Parallel()

	passwords := []string{"hunter2x", "$P", "se@cret:/PW", "hun(ter)2x", "hunt@/er2x", "hunter 2x"}

	for host, more := range map[string][]string{
		"@tcp(db:3306)/shop?mail=me@/x": {"/hunter2x"},
		"@unix(/run/db.sock)/shop":      {"/hunter2x"},
		"@(db:3306)/shop":               {"/hunter2x"},
		"@cloud-sql(db)/shop":           {"/hunter2x"},
		"@my.proto+tls_1(db)/shop":      {"/hunter2x"},
		"@/shop":                        nil,
	} {
		for _, password := range slices.Concat(passwords, more) {
			other := strings.Replace(host, "shop", "other", 1)

			mask := newMasker([]string{"CONNECTION=app:" + password + host})

			got := mask("app:" + password + other + ", tried " + password)
			if want := "app:***" + other + ", tried ***"; got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		}
	}
}

func TestShowsPartsOfAValueThatIsNoConnectionString(t *testing.T) {
	t.Parallel()

	const printed = "both write to /data and /work/lib, me and bob see http://web/other and scope/other on 5432"

	for _, value := range []string{
		"me@example.org", "mail:me@example.org", "mail:me@example.org/x", "Bob:<me@example.org> (bob)", "me@/data",
		"/srv/data:me@/x", "src:/data@/backup", "C:/work/@/app", "http://web/@/start", "http://web/@bob(5432)/x",
		"npm:@scope/lib", "web:5432/data",
	} {
		if got := newMasker([]string{"SETTING=" + value})(printed); got != printed {
			t.Errorf("%s: got %q", value, got)
		}
	}
}

func TestHidesAQuotedPasswordParameter(t *testing.T) {
	t.Parallel()

	expectMasked(t, []maskCase{
		{
			"single quotes", "host=db password='my secret; PW' dbname=shop",
			"password='my secret; PW' dbname=other, tried my secret; PW", "password='***' dbname=other, tried ***",
		},
		{
			"double quotes", `Server=db;Pwd="my secret&PW";Database=shop`,
			`Pwd="my secret&PW";Database=other, tried my secret&PW`, `Pwd="***";Database=other, tried ***`,
		},
		{
			"escaped quote", `host=db password='my\'secret PW' dbname=shop`,
			`password='my\'secret PW' dbname=other, tried my'secret PW`, `password='***' dbname=other, tried ***`,
		},
		{
			"doubled quote", `Pwd="my""secret PW";Database=shop`,
			`Pwd="my""secret PW";Database=other, tried my"secret PW`, `Pwd="***";Database=other, tried ***`,
		},
		{
			"two quotes that are not doubled", `host=db password='my\'""secret PW' dbname=shop`,
			`password='my\'""secret PW' dbname=other, tried my'""secret PW`, `password='***' dbname=other, tried ***`,
		},
		{
			"backslash before a doubled quote", `Server=db;Pwd='my\''secret PW';Database=shop`,
			`Pwd='my\''secret PW';Database=other`, `Pwd='***';Database=other`,
		},
	})
}

func TestHidesWhatFollowsAPasswordName(t *testing.T) {
	t.Parallel()

	mask := newMasker(nil)

	for _, name := range []string{
		"password", "PASSWORD", "Passwd", "pwd", "secret", "token", "db_password", "client_secret", "accessToken",
	} {
		if got, want := mask("x "+name+"=ab y"), "x "+name+"=*** y"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	for _, test := range [][2]string{
		{"password=a&b=1;token=c;d", "password=***&b=1;token=***;d"},
		{`{"dsn":"host=db password=ab"}`, `{"dsn":"host=db password=***"}`},
		{`{"dsn":"password=\"a b\"","port":5432}`, `{"dsn":"password=\"***","port":5432}`},
		{`{"url":"db?user=a\u0026password=ab"}`, `{"url":"db?user=a\u0026password=***"}`},
		{"cut password=secr", "cut password=***"},
		{"cut password='my secr", "cut password='***"},
		{"cut password=\"my secr\nnext \"line\"", "cut password=\"***\nnext \"line\""},
		{"password=ab\npwd=cd\nready on 5432", "password=***\npwd=***\nready on 5432"},
		{"password='a b' failed, can't go on", "password='***' failed, can't go on"},
		{"password=***", "password=***"},
	} {
		if got := mask(test[0]); got != test[1] {
			t.Errorf("got %q, want %q", got, test[1])
		}
	}
}

func TestShowsTextThatHoldsNoPassword(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{
		"CONNECTION=host=db password= dbname=shop", "OPTIONS=max_token=5 use_token=true empty_secret='' ratio:1",
	})

	for _, printed := range []string{
		"password=",
		"password= dbname=other",
		"password=\nready",
		"password =\nready",
		`password="" user=app`,
		"password=''; user=app",
		"password=&user=app",
		"wrong password for user app",
		"password authentication failed for user=app",
		"secret: none, token count 5",
		"tokens=5 passwords=2 secrets=1",
		"token_type=bearer password_file=/run/file",
		"2026-12-26T12:14:10Z INFO listening on 0.0.0.0:8080 workers=5 tls=true uid=1000",
		"both write to /var/lib/db",
	} {
		if got := mask(printed); got != printed {
			t.Errorf("got %q, want %q", got, printed)
		}
	}
}

func TestHidesAPasswordParameterOfSeveralLines(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{"CONNECTION=host=db password='first PW\nsecond PW' dbname=shop"})

	for _, test := range [][2]string{
		{"password='first PW\nsecond PW' dbname=other", "password='***' dbname=other"},
		{"cut: password='first PW", "cut: password='***"},
		{"password='first", "password='***"},
		{"second PW' dbname=other", "***' dbname=other"},
		{"log: second PW, first PW", "log: ***, ***"},
	} {
		if got := mask(test[0]); got != test[1] {
			t.Errorf("got %q, want %q", got, test[1])
		}
	}
}

type talkingDocker struct {
	dyingDocker

	log string
}

func (f *talkingDocker) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	if path.Base(req.URL.Path) != "logs" {
		f.dyingDocker.ServeHTTP(res, req)

		return
	}

	fmt.Fprintf(res, "\x01\x00\x00\x00\x00\x00\x00%c%s", len(f.log), f.log)
}

func TestHidesPasswordsInTheJSONReport(t *testing.T) {
	docker := &talkingDocker{
		dies: "new-1", created: map[string]int{},
		log: "db/other?user=app&password=s3cr3t%20PW&x=1\npassword=\"s3cr3t PW\" s3cr3t PW\npassword='s3cr3t",
	}
	t.Setenv("DOCKER_HOST", serveAsDocker(t, docker))

	client, err := engine.New(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	report, err := Run(t.Context(), client, Options{
		Old: "old", New: "new", Env: []string{"DATABASE_URL=postgres://db/shop?password=s3cr3t%20PW"},
		Volumes: []string{"/data"}, Read: []string{"get"}, Timeout: time.Minute,
	}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}

	want := `db/other?user=app\u0026password=***\u0026x=1\npassword=\"***\" ***\npassword='***"`
	if text := string(encoded); strings.Contains(text, "s3cr3t") || !strings.Contains(text, want) {
		t.Errorf("got %s, want it to contain %s", text, want)
	}
}
