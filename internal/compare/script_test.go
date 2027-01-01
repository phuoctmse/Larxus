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

func TestNothingRanBeforeTheMissingProgram(t *testing.T) {
	t.Parallel()

	for _, script := range []string{
		"client put",
		"  client put  ",
		"cd /x && client put",
		"cd /x&&client put",
		"cd /x\nclient put",
		"export A=1; client put",
		"A=1 client put",
		"A=1 B='2 3' client put",
		"A=1; B=$A; client put",
		"PATH=$PATH:/opt client put",
		"exec client put",
		"exec 2>&1; client put",
		"command client put",
		"set -e; umask 077; client put",
		"echo 42 | client put",
		`printf '%s\n' 42 | client put`,
		"echo start >&2; client put",
		"cd /x >/dev/null 2>&1; client put",
		"[ -n \"$A\" ] || exit 3; client put",
		"if [ -e /x ]; then client put; fi",
		"if ! client put; then exit 127; fi",
		"(cd /x && client put)",
		"{ cd /x; client put; }",
		"# store\nclient put",
		"client put # cset 42",
		"client put 2>&1",
		"client put > /data/log",
		"client put < /in",
		"client put a && client put b",
		"client put a; client put b",
		"A=1 client put a; A=1 client put b",
		"cd /x && client put a && client put b",
		"client put && cset 42",
		"client put | cset",
		`client put "insert into t(a) values (1); commit"`,
		"client put 'insert into `t` values (1) > $(x)'",
		`client put "$KEY" "${VALUE:-42}" $1 \"`,
		`client put "it's"`,
		`"client" put`,
		"x=$(client get)",
		`x="$(client get)" && echo "$x"`,
		"C=client; $C put",
		`C=client; "${C}" put`,
		"eval client put",
		`eval "client put"`,
		`eval 'cd /x; client put'`,
		`sh -c "client put"`,
		`cd /x && /bin/sh -ec 'client put'`,
	} {
		if !shellMisses(script, "client") {
			t.Errorf("%q: nothing ran before the client, but it does not count as missing", script)
		}
	}
}

func expectNotMissing(t *testing.T, scripts ...string) {
	t.Helper()

	for _, script := range scripts {
		if shellMisses(script, "cflush") {
			t.Errorf("%q: another program may have run before cflush, but it counts as missing", script)
		}
	}
}

func TestAnotherProgramMayHaveRunBeforeTheMissingOne(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"cset 42 && cflush",
		"cset 42&&cflush",
		"cset 42; cflush",
		"cset 42 || cflush",
		"cset 42 | cflush",
		"cset 42 & cflush",
		"cset 42\ncflush",
		"cd /x\ncset 42\n\ncflush",
		"cd /x && cset 42 && cflush",
		"A=1 cset 42; cflush",
		"exec cset 42; cflush",
		"command cset 42; cflush",
		"! cset 42; cflush",
		"if cset 42; then cflush; fi",
		"(cset 42); cflush",
		"{ cset 42; }; cflush",
		"cflush a; cset 42; cflush b",
		"for i in 1 2; do cflush; cset 42; done",
		"while cset 42; do cflush; done",
		"f() { cset 42; }; f; cflush",
		"cflush() { cset 42; cflush; }; cflush",
		"case a in a) cset 42;; esac; cflush",
		"trap 'cset 42' EXIT; cflush",
		". /lib.sh; cflush",
		"source /lib.sh; cflush",
		"sh /store; cflush",
		"time cset 42; cflush",
		"cat /in | cflush",
		"sleep 1; cflush",
		"cset '42; cflush",
		`echo "; cset 42; cflush`,
	)
}

func TestSomethingMayBeStoredBeforeTheMissingProgram(t *testing.T) {
	t.Parallel()

	expectNotMissing(t,
		"cflush $(cset 42)",
		`cflush "$(cset 42)"`,
		`cflush "a $(cset 42)"`,
		"cflush `cset 42`",
		"cflush \"`cset 42`\"",
		"cflush a=$(cset 42)",
		"cflush <(cset 42)",
		"cflush ${A:-$(cset 42)}",
		"x=$(cset 42) cflush",
		`x="$(cset 42)"; cflush`,
		"x=`cset 42`; cflush",
		"echo $(cset 42); cflush",
		"echo `cset 42`; cflush",
		"echo 42 > /data/v && cflush",
		"echo 42 >/data/v; cflush",
		"echo 42 >> /data/v; cflush",
		"echo 42 >| /data/v; cflush",
		"echo 42 1>/data/v; cflush",
		"echo 42 &>/data/v; cflush",
		"echo 42 <> /data/v; cflush",
		"(echo 42) > /data/v; cflush",
		"{ echo 42; } > /data/v; cflush",
		"> /data/v; cflush",
		"exec > /data/v; cflush",
		"A=1 > /data/v; cflush",
		"eval \"$A\"; cflush",
		"eval 'cset 42'; cflush",
		"eval 'cset 42; cflush'",
		"eval cset 42; cflush",
		"eval 'echo 42 > /data/v'; cflush",
		"eval 'echo 42' > /data/v; cflush",
		`sh -c "cset 42; cflush"`,
		`sh -c "cset 42"; cflush`,
		"C=cset; $C 42; cflush",
		"C=cset; $C 42; C=cflush; $C",
		"cd /a; cflush; cd /b; cflush",
		"PATH=/a cflush; cflush",
		"cflush; PATH=/a; cflush",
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
		{"cset 42; cwarm; cflush", []string{"cset", "cflush"}, false},
		{"cset 42; cflush", []string{"helper", "cflush"}, false},
	} {
		if got := shellMisses(test.script, test.missing...); got != test.want {
			t.Errorf("%q without %q: got %t, want %t", test.script, test.missing, got, test.want)
		}
	}
}
