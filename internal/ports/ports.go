// Package ports finds which programs listen on TCP ports.
package ports

import (
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Listener struct {
	Port    int
	PID     int
	Program string
}

// List returns the listeners among some processes, in the order of their ports.
// Without any, it looks at every process of the user, which takes ten times the
// work and must not be done on a timer.
func List(pids ...int) []Listener {
	args := []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn"}
	if len(pids) > 0 {
		list := make([]string, len(pids))
		for i, pid := range pids {
			list[i] = strconv.Itoa(pid)
		}
		args = append(args, "-a", "-p", strings.Join(list, ","))
	}
	// lsof fails when it finds nothing.
	out, _ := exec.Command("/usr/sbin/lsof", args...).Output()
	return parse(string(out))
}

func parse(out string) []Listener {
	var list []Listener
	var l Listener
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch v := line[1:]; line[0] {
		case 'p':
			l = Listener{}
			l.PID, _ = strconv.Atoi(v)
		case 'c':
			l.Program = v
		case 'n':
			l.Port, _ = strconv.Atoi(v[strings.LastIndexByte(v, ':')+1:])
			if l.Port > 0 && l.PID > 0 && !slices.Contains(list, l) { // IPv4 and IPv6
				list = append(list, l)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b Listener) int { return a.Port - b.Port })
	return list
}

var (
	taken  = regexp.MustCompile(`(?i)EADDRINUSE|\b(address|port)\b.*\b(in use|already allocated|being used|is taken)`)
	number = regexp.MustCompile(`(?i)(?:\bport:?\s+|:)(\d{2,5})\b`)
)

// Taken finds the port that a program could not use in its output, or 0.
func Taken(output string) int {
	for line := range strings.Lines(output) {
		if !taken.MatchString(line) {
			continue
		}
		if all := number.FindAllStringSubmatch(line, -1); all != nil {
			if n, _ := strconv.Atoi(all[len(all)-1][1]); n < 1<<16 {
				return n
			}
		}
	}
	return 0
}
