// Package shell prepares shells so that Termide can follow prompts, directories
// and agents without touching the user's own configuration files.
package shell

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ermos/termide/internal/agent"
)

//go:embed all:scripts
var scripts embed.FS

var hookEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PostToolUseFailure", "PermissionRequest", "PermissionDenied", "Notification",
	"Stop", "StopFailure", "Interrupt", "SubagentStart", "SubagentStop",
}

// EnvUnrecorded makes a shell keep what starts with a space out of its history. That
// is how the commands of agents stay apart from those of the user.
const EnvUnrecorded = "TERMIDE_UNRECORDED"

const opencodeEnv = "OPENCODE_CONFIG_CONTENT"

// permissionTimeout keeps a request answerable from Termide for a whole day.
const permissionTimeout = 24 * 60 * 60

type Integration struct {
	dir string
	bin string
}

// Install writes the integration scripts under dir. bin is the Termide executable.
func Install(dir, bin string) (*Integration, error) {
	in := &Integration{dir: dir, bin: bin}
	err := fs.WalkDir(scripts, "scripts", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("scripts", p)
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := scripts.ReadFile(p)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if strings.HasPrefix(rel, "bin/") {
			mode = 0o755
		}
		return os.WriteFile(dst, data, mode)
	})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(in.settings(), claudeSettings(bin), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(in.rules(), []byte(agent.Rules+"\n"), 0o644); err != nil {
		return nil, err
	}
	return in, os.WriteFile(in.mcp(), mcpConfig(bin), 0o644)
}

func (in *Integration) settings() string { return filepath.Join(in.dir, "claude-settings.json") }

func (in *Integration) mcp() string { return filepath.Join(in.dir, "claude-mcp.json") }

func (in *Integration) rules() string { return filepath.Join(in.dir, "agents.md") }

// opencodeConfig is merged by opencode with the user's own. Its permissions cannot
// tell that running a window is like using its shell, so it asks.
func (in *Integration) opencodeConfig(env map[string]string) string {
	out, _ := json.Marshal(map[string]any{
		"instructions": []string{in.rules()},
		"mcp": map[string]any{"termide": map[string]any{
			"type": "local", "command": []string{in.bin, "mcp"}, "enabled": true,
			"environment": map[string]string{agent.EnvPane: env[agent.EnvPane], agent.EnvSocket: env[agent.EnvSocket]},
		}},
		"permission": map[string]string{"termide_run": "ask", "termide_send": "ask"},
	})
	return string(out)
}

func mcpConfig(bin string) []byte {
	out, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"termide": map[string]any{
		"type": "stdio", "command": bin, "args": []string{"mcp"},
		"env": map[string]string{agent.EnvPane: "${" + agent.EnvPane + "}", agent.EnvSocket: "${" + agent.EnvSocket + "}"},
	}}}, "", "  ")
	return out
}

func claudeSettings(bin string) []byte {
	hooks := map[string]any{}
	for _, name := range hookEvents {
		h := map[string]any{"type": "command", "command": bin, "args": []string{"hook"}, "timeout": 10}
		if name == "PermissionRequest" {
			h["timeout"] = permissionTimeout
		}
		hooks[name] = []any{map[string]any{"hooks": []any{h}}}
	}
	// Running commands still goes through the usual permission prompt.
	var allow []string
	for _, name := range agent.FreeTools {
		allow = append(allow, "mcp__termide__"+name)
	}
	out, _ := json.MarshalIndent(map[string]any{
		"hooks": hooks, "permissions": map[string]any{"allow": allow},
	}, "", "  ")
	return out
}

// Command returns the argument vector and environment for an interactive shell.
func (in *Integration) Command(sh string, base []string, extra map[string]string) (argv, env []string) {
	if sh == "" {
		sh = os.Getenv("SHELL")
	}
	if sh == "" {
		sh = "/bin/zsh"
	}
	vars := map[string]string{
		"TERM": "xterm-256color", "COLORTERM": "truecolor",
		"TERM_PROGRAM": "Termide", "TERM_PROGRAM_VERSION": "0.2.0",
		"TERMIDE_BIN":             in.bin,
		"TERMIDE_SHIMS":           filepath.Join(in.dir, "bin"),
		"TERMIDE_CLAUDE_SETTINGS": in.settings(),
		"TERMIDE_CLAUDE_MCP":      in.mcp(),
		"TERMIDE_AGENT_RULES":     agent.Rules,
	}
	for k, v := range extra {
		vars[k] = v
	}
	old := map[string]string{}
	for _, kv := range base {
		k, v, _ := strings.Cut(kv, "=")
		old[k] = v
	}
	// Unless the user has one, or Termide itself was started from Termide.
	if own := old[opencodeEnv]; own == "" || old["TERMIDE_BIN"] != "" {
		vars[opencodeEnv] = in.opencodeConfig(extra)
	}
	if old["LANG"] == "" && old["LC_ALL"] == "" {
		vars["LANG"] = "en_US.UTF-8"
	}

	argv = []string{sh, "-l"}
	switch filepath.Base(sh) {
	case "zsh":
		vars["TERMIDE_USER_ZDOTDIR"] = old["ZDOTDIR"]
		if old["ZDOTDIR"] == "" {
			vars["TERMIDE_USER_ZDOTDIR"] = old["HOME"]
		}
		vars["ZDOTDIR"] = filepath.Join(in.dir, "zsh")
	case "bash":
		argv = []string{sh, "--init-file", filepath.Join(in.dir, "bash", "init.bash"), "-i"}
	case "fish":
		argv = append(argv, "-C", fmt.Sprintf("source '%s'", filepath.Join(in.dir, "fish", "init.fish")))
	}

	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := vars[k]; !ok && !inherited(k) {
			env = append(env, kv)
		}
	}
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	return argv, env
}

// inherited reports variables that describe the session Termide itself was started
// from. Leaking them would make an agent believe it runs nested in another one.
func inherited(name string) bool {
	switch name {
	case "CLAUDECODE", "ITERM_SESSION_ID", "TERM_SESSION_ID", "TMUX", "TMUX_PANE":
		return true
	}
	return strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "ITERM_")
}

// Quote makes s a single shell word.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
