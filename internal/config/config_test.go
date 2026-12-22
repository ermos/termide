package config

import (
	"os"
	"strings"
	"testing"
)

func TestSave(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	write := func(text string) {
		if err := os.WriteFile(s.Path(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"theme": "light", "mine": {"a": 1}, "keys": {"notes": "cmd+y"}}`)
	c, err := s.Load("")
	if err != nil {
		t.Fatal(err)
	}
	c.Keys, c.FontSize = nil, 20
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.Path())
	c, err = s.Load("")
	if err != nil || c.Theme != "light" || c.FontSize != 20 || len(c.Keys) != 0 || !strings.Contains(string(data), `"mine"`) {
		t.Errorf("%v, %+v from\n%s", err, c, data)
	}

	// The user is in the middle of a change that has a mistake.
	const broken = `{"theme": "light",, }`
	write(broken)
	if err := s.Save(c); err == nil {
		t.Error("a file that cannot be read was replaced")
	}
	if data, _ := os.ReadFile(s.Path()); string(data) != broken {
		t.Errorf("the file became %s", data)
	}
}
