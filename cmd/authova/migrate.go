package main

import (
	"errors"
	"strconv"
	"strings"
)

func migrationVersions(args []string) (from, to int, err error) {
	if len(args) == 0 {
		return 0, 0, nil
	}
	if len(args) == 2 {
		from, starts := migrationVersion(args[0], "--expect-from=")
		to, ends := migrationVersion(args[1], "--expect-to=")
		if starts && ends && to > from && to-from == 1 {
			return from, to, nil
		}
	}
	return 0, 0, errors.New("use migrate or migrate --expect-from=N --expect-to=N+1")
}

func migrationVersion(arg, prefix string) (int, bool) {
	value, found := strings.CutPrefix(arg, prefix)
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	return n, err == nil && n > 0 && value == strconv.Itoa(n)
}
