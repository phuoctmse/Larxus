package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
)

const wantedImages = 2

func checkArguments(flags *flag.FlagSet) error {
	args := flags.Args()

	if late := slices.IndexFunc(args, looksLikeFlag); late > 0 {
		return fmt.Errorf("flags go before the image names: %s came after them", knownFlag(flags, args[late]))
	}

	switch len(args) {
	case wantedImages:
		return nil
	case 1:
		return errors.New("want OLD and NEW, got 1 argument")
	default:
		return fmt.Errorf("want OLD and NEW, got %d arguments", len(args))
	}
}

func looksLikeFlag(arg string) bool {
	return strings.HasPrefix(arg, "-") && strings.Trim(arg, "-") != ""
}

func knownFlag(flags *flag.FlagSet, arg string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
	if name == "h" || name == "help" || flags.Lookup(name) != nil {
		return "-" + name
	}

	return "an unknown flag"
}
