package compare

import (
	"strings"
	"testing"

	"github.com/phuoctmse/larxus/internal/engine"
)

func shellMisses(script string, missing ...string) bool {
	message := "sh: 1: " + strings.Join(missing, ": not found\nsh: 1: ") + ": not found"

	return missingInShell([]string{"sh", "-c", script},
		engine.ExecResult{Code: exitCommandNotFound, Output: message, Stderr: message})
}

func TestASimpleScriptWithoutItsProgram(t *testing.T) {
	t.Parallel()

	for _, script := range []string{
		"client put",
		"  client put  ",
		"\n\tclient put;\n",
		"cd /x && client put",
		"cd /x&&client put",
		"cd /x\n\nclient put",
		"cd /x &&\n client put",
		"export A=1; client put",
		`export "PATH=$PATH:/opt" B; client put`,
		"A=1 client put",
		"A=1 B='2 3' client put",
		`A=1; B=$A C="${A}2" D=; client put`,
		"PATH=$PATH:/opt client put",
		"exec client put",
		"A=1 exec client put",
		"command client put",
		"set -e; client put",
		"set -euxo pipefail\nclient put a\nclient put b",
		"set -Ee -o nounset; client put",
		"echo 42 | client put",
		"echo 'it is `5$`' \"a \\\" b; c\" | client put",
		"cd /x >/dev/null 2>&1; client put",
		"client put 2>&1",
		"client put >/dev/null",
		"client put a && client put b",
		"client put a; client put b",
		"cd /x && client put a && client put b",
		"client put a; set +e; echo done; client put b",
		`client put "insert into t values (1); commit"`,
		`client put "insert into t(a) values (1) # note"`,
		"client put 'insert into `t` values (1) > $(x)'",
		`client put "$KEY" "${VALUE}" $KEY-${VALUE} "it's" key=42`,
		"client put 'a\nb'",
		"client put käse",
	} {
		if !shellMisses(script, "client") {
			t.Errorf("%q: only the client is missing, but it does not count as missing", script)
		}
	}
}

func expectNotMissing(t *testing.T, scripts ...string) {
	t.Helper()

	for _, script := range scripts {
		if shellMisses(script, "cflush") {
			t.Errorf("%q: another program may have run, but cflush counts as missing", script)
		}
	}
}

func TestAnotherProgramInTheScript(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"cset 42 && cflush",
		"cset 42&&cflush",
		"cset 42; cflush",
		"cset 42 | cflush",
		"cset 42\ncflush",
		"cd /x\ncset 42\n\ncflush",
		"cd /x && cset 42 && cflush",
		"A=1 cset 42; cflush",
		"exec cset 42; cflush",
		"command cset 42; cflush",
		"cflush a; cset 42; cflush b",
		"cflush && cset 42",
		"cflush | cset 42",
		"set -o pipefail; cflush | cset 42",
		"sleep 1; cflush",
		"cat /in | cflush",
		"printf 42 | cflush",
		"umask 077; cflush",
		"test -e /x; cflush",
		"test -v 'a[$(cset 42)]'; cflush",
		"[ -e /x ]; cflush",
		"trap 'cset 42' EXIT; cflush",
		". /lib.sh; cflush",
		"source /lib.sh; cflush",
		"eval cset 42; cflush",
		"eval 'cset 42'; cflush",
		"eval cflush",
		"sh /store.sh; cflush",
		"sh /store.sh -c K=42 && cflush",
		`sh -c "cset 42"; cflush`,
		`sh -c "cflush"`,
		"C=cset; $C 42; cflush",
		"C=cflush; $C",
		`C=cflush; "${C}"`,
		`"cflush"`,
		"cflush; exit 127",
		"2>&1 cflush",
		"A=1 echo; cflush",
		"command cd /x; cflush",
		"command -v cflush",
		"exec; cflush",
	)
}

func TestAScriptThatIsNotSimple(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"",
		"cset 42 || cflush",
		"cflush || cflush",
		"cset 42 & cflush",
		"cflush & cset 42; wait $!",
		"cflush &",
		"cflush;;",
		"! cflush",
		"if cset 42; then cflush; fi",
		"if ! cflush; then exit 127; fi",
		"for i in 1 2; do cflush; cset 42; done",
		"while cset 42; do cflush; done",
		"case a in a) cset 42;; esac; cflush",
		"f() { cset 42; }; f; cflush",
		"cflush() { cset 42; cflush; }; cflush",
		"(cset 42); cflush",
		"(cflush)",
		"{ cset 42; }; cflush",
		"{ cflush; }",
		"# flush\ncflush",
		"cflush # cset 42",
		"cflush a#b",
		"echo a\\\n#b; cset 42\ncflush",
		"echo a\\ b; cflush",
		"cflush \\\n42",
		"echo a\r\ncflush",
		"cset '42; cflush",
		`echo "; cset 42; cflush`,
		": <<'E'\necho don't\nE\ncset 42\n# that's it\ncflush",
		"cflush <<E\n42\nE",
		"cflush <<<42",
		"cflush *",
		"cflush {a,b}",
		"cflush $'a'",
		"cflush $1",
		"cflush $?",
		"cflush $[1]",
	)
}

func TestASubstitutionInTheScript(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"cflush $(cset 42)",
		`cflush "$(cset 42)"`,
		`cflush "a $(cset 42)"`,
		`cflush "$[a[$(cset 42)]]"`,
		"cflush `cset 42`",
		"cflush \"`cset 42`\"",
		"cflush <(cset 42)",
		"cflush ${A:-$(cset 42)}",
		`cflush "${A:-$(cset 42)}"`,
		`cflush "${A:-42}"`,
		": ${x:-<(cset 42)}; cflush",
		"x=$(cset 42) cflush",
		`x="$(cset 42)"; cflush`,
		"x=`cset 42`; cflush",
		"x=$(cflush)",
		"echo $(cset 42); cflush",
		"d=\"$(pwd) # dir\"; cset 42\ncflush",
		"tag=\"$(echo v)#1\"; cset 42\ncflush",
	)
}

func TestTheScriptStoresSomething(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"echo 42 > /data/v && cflush",
		"echo 42 >/data/v; cflush",
		"echo 42 >> /data/v; cflush",
		"echo 42 >| /data/v; cflush",
		"echo 42 1>/data/v; cflush",
		"echo 42 &>/data/v; cflush",
		"echo 42 <> /data/v; cflush",
		"echo 42 >&2v; cflush",
		"echo 42 2>&1v; cflush",
		"echo 42 >/dev/null/v; cflush",
		"echo 42 > /dev/null; cflush",
		"echo 42>/dev/null; cflush",
		"> /data/v; cflush",
		"exec > /data/v; cflush",
		"cflush > /data/log",
		"cflush < /in",
	)
}

func TestTheFirstProgramMayHaveBeenFound(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"cd /a; cflush; cd /b; cflush",
		"cflush; PATH=/a; cflush",
		`cflush; export "PATH=/usr/bin"; cflush`,
		"cflush; PATH=/a cflush",
		"PATH=/a cflush; cflush",
		"set -k; cflush PATH=/a; cflush",
		"set -o keyword; cflush PATH=/a; cflush",
	)
}

func TestTheShellRunsTextOfASimpleScript(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"PS4='$(cset 42)'; set -x; cflush",
		"PS4='`cset 42`'; set -x; cflush",
		"RANDOM='a[$(cset 42)]'; cflush",
		`RANDOM="a[\$(cset 42)]"; cflush`,
		"export RANDOM='a[$(cset 42)]'; cflush",
		"export 'RANDOM=a[$(cset 42)]'; cflush",
		"echo 'a[$(cset 42)]'; RANDOM=$_; cflush",
		"set -H -o history\necho 'x\"; cset 42; \"'\necho \"!!:1\"; cflush",
		"set -o history -o histexpand\necho 'x\"; cset 42; \"'\necho \"!!:1\"; cflush",
	)
}

func TestSeveralProgramsThatTheShellMisses(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		script  string
		missing []string
		want    bool
	}{
		{"cset 42; cflush", []string{"cset", "cflush"}, true},
		{"cget | cfmt", []string{"cget", "cfmt"}, true},
		{"cget | cfmt", []string{"cfmt", "cget"}, true},
		{"cget | cfmt", []string{"cfmt"}, false},
		{"cset 42 && cflush", []string{"cset"}, false},
		{"cset 42; cwarm; cflush", []string{"cset", "cflush"}, false},
		{"cset 42; cflush", []string{"helper", "cflush"}, false},
		{"cflush", []string{"cflush", "helper"}, false},
		{"echo cflush", []string{"cflush"}, false},
		{"time -x; time cset 42; cflush", []string{"time", "cflush"}, false},
		{"A=1 time; time cset 42; cflush", []string{"time", "cflush"}, false},
		{"command coproc; coproc cset 42; cflush", []string{"coproc", "cflush"}, false},
		{"echo a | exec eval; eval 'cset 42'; cflush", []string{"eval", "cflush"}, false},
		{"A=1 fi; A=1 if; if cset 42; fi; cflush", []string{"fi", "if", "cflush"}, false},
	} {
		if got := shellMisses(test.script, test.missing...); got != test.want {
			t.Errorf("%q without %q: got %t, want %t", test.script, test.missing, got, test.want)
		}
	}
}
