// Package mcpserver is Eirin's MCP server: it lets coding agents (Claude Code,
// Codex, …) work with the running app. This package has the parts that don't
// depend on the app: the settings file, the HTTP server and its token, access
// levels, the choice of frames, and the agents' setup. The tools themselves
// are in internal/app (mcp_*_desktop.go).
package mcpserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

// FileName is the settings file's name, in the database's folder. The token
// must not be in the database, which is copied to the library (snapshot).
const FileName = "mcp.json"

// Access is what agents may do. Each level includes the ones before it.
type Access string

const (
	AccessRead   Access = "read"   // look only
	AccessWrite  Access = "write"  // changes that can be undone, projects, stacking
	AccessDelete Access = "delete" // also delete files and projects
)

var ranks = map[Access]int{AccessRead: 1, AccessWrite: 2, AccessDelete: 3}

// Valid reports whether a is a known level.
func (a Access) Valid() bool { return ranks[a] > 0 }

// Allows reports whether a is enough for something that needs level need.
func (a Access) Allows(need Access) bool { return a.Valid() && need.Valid() && ranks[a] >= ranks[need] }

// Config is the server's settings.
type Config struct {
	Enabled bool   `json:"enabled"`
	Access  Access `json:"access"`
	// Token is what agents must send (Authorization: Bearer …).
	Token string `json:"token"`
}

// NewToken returns a random token.
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// Load reads the settings: off, and read-only once turned on, if there are none.
func Load(path string) Config {
	c := Config{Access: AccessRead}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &c) != nil {
			c = Config{}
		}
	}
	if !c.Access.Valid() {
		c.Access = AccessRead
	}
	if c.Token == "" {
		c.Enabled = false
	}
	return c
}

// Save writes the settings, readable by the user only.
func Save(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), FileName+".*") // created 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
