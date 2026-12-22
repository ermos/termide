package shell_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/shell"
	"github.com/ermos/termide/internal/term"
	"github.com/ermos/termide/internal/vt"
)

// Starts real shells on a fake home and checks what Termide depends on: user files
// are still loaded, prompts are marked, and claude resolves to the shim.
func TestIntegration(t *testing.T) {
	for _, sh := range []string{"zsh", "bash"} {
		t.Run(sh, func(t *testing.T) {
			t.Parallel()
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skip(err)
			}
			home, _ := filepath.EvalSymlinks(t.TempDir())
			write := func(name, text string, mode os.FileMode) {
				p := filepath.Join(home, name)
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(text), mode); err != nil {
					t.Fatal(err)
				}
			}
			rc := "export USER_RC=loaded PATH=" + home + "/real:$PATH\n"
			write(".zshrc", rc, 0o644)
			write(".bash_profile", rc, 0o644)
			write("real/claude", "#!/bin/sh\necho \"real[$*]\"\n", 0o755)

			in, err := shell.Install(filepath.Join(home, "termide"), "/bin/true")
			if err != nil {
				t.Fatal(err)
			}
			argv, env := in.Command(bin, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "CLAUDECODE=1"}, map[string]string{agent.EnvPane: "pane"})

			var mu sync.Mutex
			var dirs, commands []string
			var screen *vt.Terminal
			exited := make(chan int, 1)
			m := term.NewManager(term.Callbacks{
				Changed: func(string) {},
				CWD:     func(_, dir string) { mu.Lock(); dirs = append(dirs, dir); mu.Unlock() },
				Command: func(_ string, started bool) {
					if !started {
						mu.Lock()
						defer mu.Unlock()
						commands = append(commands, "done")
					}
				},
				Exit: func(_ string, code int) { exited <- code },
			})
			script := `echo "rc=$USER_RC hist=$HISTFILE nested=$CLAUDECODE;"; claude hello; claude mcp list; claude --append-system-prompt mine; echo "$OPENCODE_CONFIG_CONTENT" | tr -d "\\n"; (exit 3)` + "\recho code=$?; exit 4\r"
			s, err := m.Start(term.Options{ID: "a", Argv: argv, Env: env, CWD: home, Cols: 2000, Rows: 40, Input: script})
			if err != nil {
				t.Fatal(err)
			}
			screen = s.VT
			select {
			case code := <-exited:
				if code != 4 {
					t.Errorf("exit code %d, want 4", code)
				}
			case <-time.After(15 * time.Second):
				m.CloseAll()
				t.Error("shell did not exit")
			}
			mu.Lock()
			defer mu.Unlock()
			out := screen.Tail(100)
			want := []string{
				"rc=loaded", "nested=;", "code=3",
				"real[--append-system-prompt " + agent.Rules + " --mcp-config " + home + "/termide/claude-mcp.json --settings " + home + "/termide/claude-settings.json hello]",
				"real[mcp list]", "claude-settings.json --append-system-prompt mine]", `"TERMIDE_PANE":"pane"`,
			}
			if len(dirs) == 0 || dirs[0] != home {
				t.Errorf("directories reported: %q", dirs)
			}
			if len(commands) == 0 {
				t.Error("the end of commands is not reported")
			}
			if sh == "zsh" {
				want = append(want, "hist="+home+"/.zsh_history")
				if c := screen.LastCommand(); c.Text != "echo code=$?; exit 4" || !c.Running {
					t.Errorf("last command %+v", c)
				}
			}
			for _, w := range want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in output:\n%s", w, out)
				}
			}
		})
	}
}
