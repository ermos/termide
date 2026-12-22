package ports

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	got := parse("p12\ncnode\nf13\nn*:3000\nf15\nn[::1]:3000\nf16\nn127.0.0.1:9229\np40\ncAirPlay Receiver\nf9\nn*:80\n")
	want := []Listener{{80, 40, "AirPlay Receiver"}, {3000, 12, "node"}, {9229, 12, "node"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestTaken(t *testing.T) {
	for out, want := range map[string]int{
		"node:net:1817\nError: listen EADDRINUSE: address already in use :::3000\n    at x (node:net:1)": 3000,
		"listen tcp 127.0.0.1:8080: bind: address already in use":                                        8080,
		"Bind for 0.0.0.0:5432 failed: port is already allocated":                                        5432,
		"Error: Port 5173 is already in use":                                                             5173,
		"Address already in use\nPort 5000 is in use by another program. Either identify and stop that":  5000,
		"server listening on :3000\nexit status 1":                                                       0,
		"main.go:12: undefined: port":                                                                    0,
	} {
		if got := Taken(out); got != want {
			t.Errorf("%q gives %d", out, got)
		}
	}
}
