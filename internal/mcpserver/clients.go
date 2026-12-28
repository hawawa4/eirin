package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ServerName is what Eirin is called in the agents' settings.
const ServerName = "eirin"

// ClaudeCode is the agent Eirin can set up by itself.
const ClaudeCode = "claude-code"

// Client is a coding agent and how to connect it.
type Client struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Where is what to do with Snippet: "Run in a terminal", or the file it
	// goes in.
	Where   string `json:"where"`
	Snippet string `json:"snippet"`
	// CanSetUp: Eirin can do it itself (SetUpClaudeCode).
	CanSetUp bool `json:"canSetUp"`
}

// Clients lists the agents, set up for the server at url with token.
func Clients(url, token string) []Client {
	header := "Authorization: Bearer " + token
	headers := map[string]string{"Authorization": "Bearer " + token}
	return []Client{
		{
			ID: ClaudeCode, Name: "Claude Code", Where: "Run in a terminal",
			Snippet:  fmt.Sprintf("claude mcp add --transport http --scope user %s %s --header %q", ServerName, url, header),
			CanSetUp: FindClaude() != "",
		},
		{
			ID: "codex", Name: "Codex", Where: "~/.codex/config.toml",
			Snippet: fmt.Sprintf("[mcp_servers.%s]\nurl = %q\nhttp_headers = { \"Authorization\" = %q }", ServerName, url, "Bearer "+token),
		},
		{
			ID: "gemini", Name: "Gemini CLI", Where: "Run in a terminal",
			Snippet: fmt.Sprintf("gemini mcp add --scope user --transport http --header %q %s %s", header, ServerName, url),
		},
		{
			ID: "cursor", Name: "Cursor", Where: "~/.cursor/mcp.json",
			Snippet: serversJSON(map[string]any{"url": url, "headers": headers}),
		},
		{
			ID: "other", Name: "Other", Where: "The agent's MCP settings",
			Snippet: serversJSON(map[string]any{"type": "http", "url": url, "headers": headers}),
		},
	}
}

func serversJSON(server map[string]any) string {
	b, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{ServerName: server}}, "", "  ")
	return string(b)
}

// FindClaude returns Claude Code's executable, or "". A desktop app often has
// a shorter PATH than a terminal, so its usual places are tried too, then the
// copy inside its VS Code extension.
func FindClaude() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return findClaudeIn(home)
}

func findClaudeIn(home string) string {
	exe := "claude"
	if runtime.GOOS == "windows" {
		exe = "claude.exe"
	}
	paths := []string{
		filepath.Join(home, ".local", "bin", exe),
		filepath.Join(home, ".claude", "local", exe),
	}
	for _, dir := range []string{".vscode", ".vscode-insiders", ".cursor"} {
		found, _ := filepath.Glob(filepath.Join(home, dir, "extensions", "anthropic.claude-code-*", "resources", "native-binary", exe))
		sort.Slice(found, func(i, j int) bool { return modTime(found[i]).After(modTime(found[j])) }) // newest first
		paths = append(paths, found...)
	}
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// SetUpClaudeCode adds Eirin to the user's Claude Code, for every project,
// with its own command line. An earlier entry is replaced.
func SetUpClaudeCode(ctx context.Context, claude, url, token string) error {
	if claude == "" {
		return errors.New("claude Code wasn't found on this computer")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Fails when there is no earlier entry: that's fine.
	_ = exec.CommandContext(ctx, claude, "mcp", "remove", "--scope", "user", ServerName).Run()
	out, err := exec.CommandContext(ctx, claude, "mcp", "add", "--transport", "http", "--scope", "user",
		ServerName, url, "--header", "Authorization: Bearer "+token).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(strings.ReplaceAll(string(out), token, "…"))
		return fmt.Errorf("claude mcp add failed: %w: %s", err, msg)
	}
	return nil
}
