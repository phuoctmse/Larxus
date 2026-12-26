package main

import (
	"errors"
	"flag"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const wantedImages = 2

var imageName = regexp.MustCompile(`^[\w.-]+(:\d+)?(/[\w.-]+)*(:[\w.-]+)?(@\w+:\w+)?$`)

func checkArguments(flags *flag.FlagSet) error {
	args := flags.Args()

	if late := slices.IndexFunc(args, looksLikeFlag); late > 0 {
		before := args[min(late, wantedImages)-1]
		if !imageName.MatchString(before) {
			before = "something that is not an image name"
		}

		return fmt.Errorf("flags go before the image names: %s came after %s", knownFlag(flags, args[late]), before)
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
