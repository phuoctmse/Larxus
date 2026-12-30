package main

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestCommandFlag(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"not given", nil, nil},
		{"empty", []string{"-command", ""}, nil},
		{"only spaces", []string{"-command", "  "}, nil},
		{"one empty argument", []string{"-command", `""`}, []string{""}},
		{"split without a shell", []string{"-command", `serve "a b" $HOME`}, []string{"serve", "a b", "$HOME"}},
	} {
		var in input

		if err := in.flagSet(io.Discard).Parse(test.args); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}

		options, err := in.options("old", "new")
		if err != nil || !slices.Equal(options.Command, test.want) {
			t.Errorf("%s: got %q (%v), want %q", test.name, options.Command, err, test.want)
		}
	}
}

func TestCommandFlagRefusesAnUnfinishedQuoteWithoutRepeatingIt(t *testing.T) {
	t.Parallel()

	in := input{command: `serve --password "s3cr3t`}

	_, err := in.options("old", "new")
	if err == nil || !strings.HasPrefix(err.Error(), "-command: ") || strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("err = %v", err)
	}
}

func TestShellOperatorEndsTheRunBeforeDockerIsAsked(t *testing.T) {
	t.Setenv("DOCKER_HOST", "refused://")

	operators := []string{
		"&&", "||", "|", "|&", ";", "&", "<", ">", ">>", "1>", "2>", "2>>", "&>", "2>&1", ">&2",
	}

	for _, name := range []string{"-command", "-ready", "-write", "-read"} {
		for _, operator := range operators {
			var stdout, stderr bytes.Buffer

			args := []string{"-read", "get", name, "login s3cr3t " + operator + " save 0th3r", "old", "new"}
			code := app{stdout: &stdout, stderr: &stderr}.run(t.Context(), args)
			message := stderr.String()

			if code != exitCouldNotCompare || stdout.Len() > 0 {
				t.Errorf("%s with %s: exit code %d, want %d; stdout %q",
					name, operator, code, exitCouldNotCompare, stdout.String())
			}

			start := "larxus: " + name + ": " + operator + " "
			if !strings.HasPrefix(message, start) || !strings.Contains(message, "sh -c '...'") {
				t.Errorf("%s with %s: the message does not name both and the way out: %q", name, operator, message)
			}

			if strings.Contains(message, "s3cr3t") || strings.Contains(message, "0th3r") {
				t.Errorf("%s with %s: the message repeats the command: %q", name, operator, message)
			}
		}
	}
}

func TestShellOperatorsStayAllowedWhereAShellReadsThem(t *testing.T) {
	t.Parallel()

	in := input{health: "a && b | c > d", write: "sh -c 'a && b'", read: `find / -exec cat {} \;`}

	options, err := in.options("old", "new")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct{ got, want []string }{
		{options.Health, []string{"/bin/sh", "-c", "a && b | c > d"}},
		{options.Write, []string{"sh", "-c", "a && b"}},
		{options.Read, []string{"find", "/", "-exec", "cat", "{}", ";"}},
	} {
		if !slices.Equal(test.got, test.want) {
			t.Errorf("got %q, want %q", test.got, test.want)
		}
	}
}
