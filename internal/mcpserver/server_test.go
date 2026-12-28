package mcpserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testServer(cfg Config) *Server {
	r := &Registry{}
	echo := func(_ context.Context, in struct {
		Text string `json:"text"`
	}) (any, error) {
		return map[string]string{"text": in.Text}, nil
	}
	Add(r, Tool{Name: "look", Need: AccessRead}, echo)
	Add(r, Tool{Name: "change", Need: AccessWrite}, echo)
	Add(r, Tool{Name: "delete", Need: AccessDelete}, echo)
	return &Server{Registry: r, Name: "test", Version: "1", cfg: cfg}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: url + Path, HTTPClient: &http.Client{Transport: bearer(token)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tool := range res.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func TestAccessChangeAppliesToConnectedAgents(t *testing.T) {
	srv := testServer(Config{Enabled: true, Access: AccessRead, Token: "secret"})
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	s := connect(t, hs.URL, "secret")
	if got := toolNames(t, s); !reflect.DeepEqual(got, []string{"look"}) {
		t.Errorf("read: %v", got)
	}
	if res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "delete", Arguments: map[string]any{"text": "x"}}); err == nil && !res.IsError {
		t.Error("read access could call delete")
	}
	srv.mu.Lock()
	srv.cfg.Access = AccessWrite
	srv.mu.Unlock()
	if got := toolNames(t, s); !reflect.DeepEqual(got, []string{"change", "look"}) {
		t.Errorf("write: %v", got)
	}
}

func TestRequestsRefused(t *testing.T) {
	hs := httptest.NewServer(testServer(Config{Enabled: true, Access: AccessRead, Token: "secret"}).Handler())
	defer hs.Close()
	post := func(change func(*http.Request)) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
		r, _ := http.NewRequest(http.MethodPost, hs.URL+Path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		change(r)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		return res.StatusCode
	}
	ok := func(r *http.Request) { r.Header.Set("Authorization", "Bearer secret") }
	for name, c := range map[string]struct {
		change func(*http.Request)
		want   int
	}{
		"token":       {ok, 200},
		"no token":    {func(*http.Request) {}, 401},
		"wrong token": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer secre") }, 401},
		"empty token": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }, 401},
		"web page":    {func(r *http.Request) { ok(r); r.Header.Set("Origin", "https://example.com") }, 403},
		"rebinding":   {func(r *http.Request) { ok(r); r.Host = "example.com" }, 403},
	} {
		if got := post(c.change); got != c.want {
			t.Errorf("%s: status %d, want %d", name, got, c.want)
		}
	}
	// No token set refuses everything, the empty token too.
	none := httptest.NewServer(testServer(Config{Access: AccessRead}).Handler())
	defer none.Close()
	r, _ := http.NewRequest(http.MethodPost, none.URL+Path, strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer ")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 401 {
		t.Errorf("no token set: status %d", res.StatusCode)
	}
}

func TestApplyStartsAndStops(t *testing.T) {
	srv := testServer(Config{})
	port := 17071
	if err := srv.Apply(Config{Enabled: true, Access: AccessRead, Token: "a"}, port); err != nil {
		t.Skip("port in use:", err)
	}
	if !srv.Running() {
		t.Fatal("not running")
	}
	connect(t, "http://127.0.0.1:17071", "a")
	// A second Eirin can't take the port, and says so.
	other := testServer(Config{})
	if err := other.Apply(Config{Enabled: true, Access: AccessRead, Token: "a"}, port); err == nil || other.Running() {
		t.Error("two servers on one port")
	}
	if err := srv.Apply(Config{Enabled: false}, port); err != nil || srv.Running() {
		t.Errorf("still running (%v)", err)
	}
}

func TestConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eirin", FileName)
	if c := Load(path); c.Enabled || c.Access != AccessRead {
		t.Errorf("no file: %+v", c)
	}
	want := Config{Enabled: true, Access: AccessDelete, Token: NewToken()}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	if got := Load(path); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v (%v): the token must be the user's only", info.Mode(), err)
	}
	// A broken or tampered file never opens access.
	for _, bad := range []string{"{", `{"enabled":true,"access":"all","token":""}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if c := Load(path); c.Enabled || c.Access != AccessRead {
			t.Errorf("%s: %+v", bad, c)
		}
	}
}

func TestClients(t *testing.T) {
	for _, c := range Clients("http://127.0.0.1:7071/mcp", "tok") {
		if !strings.Contains(c.Snippet, "http://127.0.0.1:7071/mcp") || !strings.Contains(c.Snippet, "Bearer tok") || c.Where == "" {
			t.Errorf("%s: %s", c.ID, c.Snippet)
		}
	}
}

func TestSetUpClaudeCode(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, ".local", "bin", "claude")
	log := filepath.Join(home, "log")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\n[ \"$2\" = remove ] && exit 1\n[ -e " + home + "/fail ] && { echo \"bad $*\"; exit 1; }\nexit 0\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findClaudeIn(home); got != exe {
		t.Fatalf("found %q", got)
	}
	if err := SetUpClaudeCode(context.Background(), exe, "http://x/mcp", "tok"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	want := "mcp remove --scope user eirin\nmcp add --transport http --scope user eirin http://x/mcp --header Authorization: Bearer tok\n"
	if string(b) != want {
		t.Errorf("ran:\n%s", b)
	}
	// An error is shown to the user without the token.
	if err := os.WriteFile(filepath.Join(home, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetUpClaudeCode(context.Background(), exe, "http://x/mcp", "tok"); err == nil || strings.Contains(err.Error(), "Bearer tok") {
		t.Errorf("error: %v", err)
	}
}
