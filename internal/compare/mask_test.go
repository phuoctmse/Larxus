package compare

import (
	"strings"
	"testing"
)

func TestHidesTheURLPasswordInEverySpelling(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, password string
		printed        []string
	}{
		{"space as %20", "my%20secretPW", []string{"my%20secretPW", "my secretPW", "my+secretPW"}},
		{"space as plus", "my+secretPW", []string{"my+secretPW", "my secretPW", "my%20secretPW", "my%2BsecretPW"}},
		{"lower case hex", "my%2fsecretPW", []string{"my%2fsecretPW", "my%2FsecretPW", "my/secretPW"}},
		{"upper case hex", "my%2FsecretPW", []string{"my%2fsecretPW", "my%2FsecretPW", "my/secretPW"}},
		{
			"mixed encoding", "s%2fcr%2Fet!%20PW",
			[]string{"s%2fcr%2Fet!%20PW", "s%2Fcr%2Fet%21+PW", "s/cr%2fet!%20PW", "s/cr/et! PW"},
		},
		{"letters encoded too", "%73ecret%50W", []string{"%73ecret%50W", "secretPW", "%73%65cretPW"}},
		{"percent sign that is no encoding", "100%secretPW", []string{"100%secretPW", "100%25secretPW"}},
		{"that and an encoding", "100%secret%20PW", []string{"100%secret%20PW", "100%secret PW", "100%25secret%20PW"}},
		{"percent sign at the end", "secretPW%", []string{"secretPW%", "secretPW%25"}},
		{"encoded twice", "my%2520secretPW", []string{"my%2520secretPW", "my%20secretPW"}},
		{"raw @", "p@ss@wordPW", []string{"p@ss@wordPW", "p%40ss%40wordPW"}},
		{"raw :", "pass:wordPW", []string{"pass:wordPW", "pass%3AwordPW", "pass%3awordPW"}},
		{"raw /", "p/w", []string{"p/w", "p%2Fw", "p%2fw"}},
		{"short with a raw / and @", "$/@", []string{"$/@", "%24%2F%40"}},
		{"raw / after a raw @", "pass@my/wordPW", []string{"pass@my/wordPW", "pass%40my%2FwordPW", "pass%40my/wordPW"}},
		{"encoded around a raw @", "pa!%2F%2F%2F@%50W", []string{"pa%21%2F%2F%2F@PW", "pa!///@PW"}},
		{"raw ? and #", "pa?ss#wordPW", []string{"pa?ss#wordPW", "pa%3Fss%23wordPW"}},
		{"raw space", "my secretPW", []string{"my secretPW", "my%20secretPW", "my+secretPW"}},
		{"raw ://", "pass://wordPW", []string{"pass://wordPW", "pass%3A%2F%2FwordPW"}},
		{"not UTF-8", "caf%e9PW", []string{"caf%e9PW", "caf%E9PW", "caf\xe9PW"}},
	} {
		for _, start := range []string{
			"postgres://app:", "postgres://my%20app:", "postgres://app@corp:", "redis://:", "//app:",
		} {
			mask := newMasker([]string{"DATABASE_URL=" + start + test.password + "@db/shop"})

			for _, printed := range test.printed {
				if got, want := mask(start+printed+"@db/other"), start+"***@db/other"; got != want {
					t.Errorf("%s: got %q, want %q", test.name, got, want)
				}
			}
		}
	}
}

func TestHidesThePasswordOfEveryURLInAValue(t *testing.T) {
	t.Parallel()

	first, second := "amqp://"+"app:first%20PW@mq1:5672", "web:other%2fPW@mq2:5672"

	for _, value := range []string{
		first + "," + second,
		first + ";" + second,
		first + ",amqp://" + second,
		first + " amqp://" + second,
		first + "\namqp://" + second,
		first + "/a|amqp://" + second,
		"http://proxy:3128," + first + ",amqp://" + second,
		`["` + first + `", "amqp://` + second + `"]`,
	} {
		mask := newMasker([]string{"BROKERS=" + value})

		got := mask("proxy:3128, app:first%20PW@mq1 failed, web:other%2fPW@mq2 failed, first PW, other/PW")
		if want := "proxy:3128, app:***@mq1 failed, web:***@mq2 failed, ***, ***"; got != want {
			t.Errorf("%s: got %q, want %q", value, got, want)
		}
	}
}

func TestHidesAPlainValueInAURL(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{"DB_PASSWORD=p@ss word/PW", "TOKEN=50%25off+PW"})

	for _, printed := range []string{
		"p@ss word/PW", "p%40ss%20word%2FPW", "p%40ss+word%2fPW", "p%40ss%20word/PW", "50%25off+PW", "50%2525off%2BPW",
	} {
		if got := mask("app:" + printed + "@db/shop"); got != "app:***@db/shop" {
			t.Errorf("%s: got %q", printed, got)
		}
	}
}

func TestShowsTheOtherPartsOfAURL(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{
		"DATABASE_URL=postgres://app:P@ssw0rd@db:5432/shop?contact=me@example.org",
		"PROXY=http://proxy:3128/start",
		"PAGE=https://guest@web:8080/start",
	})

	for _, printed := range []string{
		"app cannot open shop on db:5432 with PostgreSQL, 100%",
		"postgres://app@db:5432/other?contact=me@example.org",
		"http://proxy:3128/other",
		"https://guest@web:8080/other",
	} {
		if got := mask(printed); got != printed {
			t.Errorf("got %q, want %q", got, printed)
		}
	}
}

func TestHidesALongerSpellingFirst(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{"SHORT=secret", "DATABASE_URL=postgres://app:my%20secret%20PW@db/shop"})

	got := mask("secret, my%20secret%20PW, my secret PW, my+secret+PW")
	if want := strings.Repeat("***, ", 3) + "***"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHidesEachLineOfAURLPassword(t *testing.T) {
	t.Parallel()

	mask := newMasker([]string{"DATABASE_URL=postgres://app:secret%0APW12@db/shop"})

	for _, printed := range []string{"secret\nPW12", "secret", "PW12", "secret%0aPW12"} {
		if got := mask(printed); strings.Trim(got, "*\n") != "" {
			t.Errorf("%q: got %q", printed, got)
		}
	}
}
