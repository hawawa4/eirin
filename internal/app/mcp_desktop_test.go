//go:build !server

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpBearer struct{ token string }

func (b mcpBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// agent is an MCP client connected to a test app with a small library.
type agent struct {
	t    *testing.T
	app  *App
	root string
	s    *mcp.ClientSession
}

func newAgent(t *testing.T, access mcpserver.Access) agent {
	t.Helper()
	a := newTestApp(t)
	root := t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	cfg := mcpserver.Config{Enabled: true, Access: access, Token: "tok"}
	must(t, mcpserver.Save(a.mcpConfigPath(), cfg))
	srv := &mcpserver.Server{Registry: a.mcpTools(), Name: "eirin", Version: "test"}
	// The handler only needs the settings: a server that isn't listening has them too.
	must(t, srv.Apply(mcpserver.Config{Access: access, Token: "tok"}, 0))
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: hs.URL + mcpserver.Path, HTTPClient: &http.Client{Transport: mcpBearer{"tok"}}}, nil)
	must(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return agent{t, a, root, s}
}

// call runs a tool and returns its JSON, or its error.
func (g agent) call(tool string, args map[string]any) (map[string]any, error) {
	g.t.Helper()
	res, err := g.s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, err
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return nil, fmt.Errorf("%s", text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		g.t.Fatalf("%s: %v in %s", tool, err, text)
	}
	return out, nil
}

func (g agent) ok(tool string, args map[string]any) map[string]any {
	g.t.Helper()
	out, err := g.call(tool, args)
	if err != nil {
		g.t.Fatalf("%s: %v", tool, err)
	}
	return out
}

func (g agent) refused(tool string, args map[string]any, why string) {
	g.t.Helper()
	if out, err := g.call(tool, args); err == nil || !strings.Contains(err.Error(), why) {
		g.t.Errorf("%s %v: got %v, %v; want an error with %q", tool, args, out, err, why)
	}
}

// file adds a library file with its record.
func (g agent) file(name string, f store.Frame) string {
	g.t.Helper()
	path := filepath.Join(g.root, name)
	must(g.t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(g.t, os.WriteFile(path, []byte(name), 0o600))
	f.NasPath, f.FileSize, f.CachedAt = path, int64(len(name)), 1
	must(g.t, g.app.store().UpsertFrame(path, f))
	return path
}

func (g agent) light(name string) string {
	return g.file(name, store.Frame{FrameType: "light", Object: "M 31", Telescope: "Seestar S50", Filter: "LP", ExpTime: 10, DateObs: "2025-01-01T23:00:00"})
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestMCPToolsPerAccess(t *testing.T) {
	r := newTestApp(t).mcpTools()
	read, write, all := r.Names(mcpserver.AccessRead), r.Names(mcpserver.AccessWrite), r.Names(mcpserver.AccessDelete)
	for _, n := range read {
		for _, verb := range []string{"set_", "add_", "remove_", "create_", "delete_", "start_", "save_", "rename_", "cancel_", "scan_", "keep_"} {
			if strings.HasPrefix(n, verb) {
				t.Errorf("%s needs only read access", n)
			}
		}
	}
	if len(all)-len(write) != 3 {
		t.Errorf("delete adds %d tools", len(all)-len(write))
	}
	for _, n := range write {
		if strings.HasPrefix(n, "delete_") {
			t.Errorf("%s needs only write access", n)
		}
	}
}

func TestMCPRejectAndDelete(t *testing.T) {
	g := newAgent(t, mcpserver.AccessDelete)
	a, b := g.light("a.fit"), g.light("b.fit")
	outside := filepath.Join(t.TempDir(), "home.txt")
	must(t, os.WriteFile(outside, []byte("x"), 0o600))

	// Only files of the library can be named, and none is touched if one isn't.
	g.refused("set_rejected", map[string]any{"paths": []string{a, outside}, "rejected": true}, "aren't in the library")
	g.refused("delete_rejected_frames", map[string]any{"paths": []string{outside}, "dryRun": false}, "aren't in the library")
	// Even one with a record, outside the library folder.
	must(t, g.app.store().UpsertFrame(outside, store.Frame{FrameType: "light", CachedAt: 1}))
	must(t, g.app.store().RejectFrame(outside, ""))
	g.refused("delete_rejected_frames", map[string]any{"paths": []string{outside}, "dryRun": false}, "aren't in the library")

	g.refused("delete_rejected_frames", map[string]any{"paths": []string{a}, "dryRun": false}, "isn't rejected")
	lights := map[string]any{"types": []string{"light"}}
	g.refused("set_rejected", map[string]any{"filter": lights, "rejected": true}, "expectedCount")
	g.refused("set_rejected", map[string]any{"filter": lights, "expectedCount": 3, "rejected": true}, "matches 2 frames")
	g.ok("set_rejected", map[string]any{"paths": []string{a}, "rejected": true})

	if out := g.ok("delete_rejected_frames", map[string]any{"filter": lights, "expectedCount": 1}); out["dryRun"] != true || !exists(a) {
		t.Errorf("not a dry run by default: %v", out)
	}
	g.ok("delete_rejected_frames", map[string]any{"filter": lights, "expectedCount": 1, "dryRun": false})
	if exists(a) || !exists(b) || !exists(outside) {
		t.Error("deleted the wrong files")
	}
}

func TestMCPPublicAndDetails(t *testing.T) {
	g := newAgent(t, mcpserver.AccessWrite)
	sub := g.light("a.fit")
	pic := g.file("M31_final.fit", store.Frame{FrameType: "processed", Object: "M31"})
	g.refused("set_public", map[string]any{"paths": []string{sub}, "public": true}, "only finished pictures")
	g.ok("set_public", map[string]any{"paths": []string{pic}, "public": true})
	if out := g.ok("search_frames", map[string]any{"public": true}); len(out["frames"].([]any)) != 1 {
		t.Errorf("public: %v", out)
	}
	g.refused("set_frame_info", map[string]any{"paths": []string{sub}, "type": "ligth"}, "unknown frame type")
	g.ok("set_frame_info", map[string]any{"paths": []string{sub}, "object": "M 33"})
	if out := g.ok("list_targets", map[string]any{"withoutPicture": true}); out["total"] != 1.0 {
		t.Errorf("targets: %v", out)
	}
	for _, name := range []string{"../x.fit", "/tmp/x.fit", "b.txt", "", ".fit", "M31_final.fit"} {
		if _, err := g.call("rename_frame", map[string]any{"path": sub, "name": name}); err == nil {
			t.Errorf("renamed to %q", name)
		}
	}
	if out := g.ok("rename_frame", map[string]any{"path": sub, "name": "b.fit"}); !exists(out["path"].(string)) {
		t.Errorf("rename: %v", out)
	}
	g.ok("get_overview", nil)
	g.refused("view_picture", map[string]any{"path": "/etc/passwd"}, "not a frame")
	// Without delete access the tool isn't there at all.
	if _, err := g.call("delete_rejected_frames", map[string]any{"paths": []string{pic}}); err == nil {
		t.Error("deleted with write access")
	}
}

func TestMCPDeleteStackedSubs(t *testing.T) {
	g := newAgent(t, mcpserver.AccessDelete)
	var subs []string
	for i := range 4 {
		subs = append(subs, g.light(fmt.Sprintf("M31/s%d.fit", i)))
	}
	p := g.ok("create_project", map[string]any{"name": "Old M31", "kind": "nightly"})
	id := p["id"]
	if out := g.ok("add_frames_to_project", map[string]any{"projectId": id, "filter": map[string]any{"object": "M31"}, "expectedCount": 4}); out["added"] != 4.0 {
		t.Fatalf("add: %v", out)
	}
	nights := g.ok("get_project", map[string]any{"projectId": id})["nights"].([]any)
	if len(nights) != 1 {
		t.Fatalf("nights: %v", nights)
	}
	key := nights[0].(map[string]any)["key"].(string)
	args := func(dry bool) map[string]any {
		return map[string]any{"projectId": id, "nights": []string{key}, "dryRun": dry}
	}
	night := func(out map[string]any) map[string]any { return out["nights"].([]any)[0].(map[string]any) }
	refused := func(why string) {
		t.Helper()
		n := night(g.ok("delete_stacked_subs", args(false)))
		if r, _ := n["refused"].(string); !strings.Contains(r, why) || n["deleted"] != 0.0 {
			t.Errorf("want refusal %q: %v", why, n)
		}
	}

	refused("hasn't been stacked")
	projectID := int64(id.(float64))
	stack := filepath.Join(g.root, "stack.fit")
	add := func() {
		_, err := g.app.store().AddSessionStack(store.SessionStackRow{ProjectID: projectID, SessionKey: key, StackPath: stack, StackCount: 4})
		must(t, err)
	}
	add()
	refused("can't be read") // on record, but not there
	writeStackFITS(t, stack, 2)
	refused("only 2 of its 4 subs") // the file's own count, not the record's
	writeStackFITS(t, stack, 4)
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(stack, old, old))
	refused("was added after it was stacked")
	later := time.Now().Add(time.Second)
	must(t, os.Chtimes(stack, later, later))

	other := g.ok("create_project", map[string]any{"name": "Other"})
	g.ok("add_frames_to_project", map[string]any{"projectId": other["id"], "paths": subs[3:]})
	refused(`"Other" uses some of them`)
	g.ok("remove_frames_from_project", map[string]any{"projectId": other["id"], "paths": subs[3:]})

	if n := night(g.ok("delete_stacked_subs", args(true))); n["refused"] != nil || !exists(subs[0]) {
		t.Fatalf("dry run: %v", n)
	}
	if n := night(g.ok("delete_stacked_subs", args(false))); n["deleted"] != 4.0 || exists(subs[0]) || !exists(stack) {
		t.Fatalf("delete: %v", n)
	}
	if hashes, err := g.app.store().GetDeletedSubHashes(); err != nil || len(hashes) != 4 {
		t.Errorf("%d subs remembered (%v)", len(hashes), err)
	}
	refused("no subs left")
}

func TestMCPStartStack(t *testing.T) {
	g := newAgent(t, mcpserver.AccessWrite)
	g.light("a.fit")
	p := g.ok("create_project", map[string]any{"name": "N", "kind": "nightly"})
	// Deleting subs needs delete access, also as an option of stacking.
	g.refused("start_stack", map[string]any{"projectId": p["id"], "options": map[string]any{"deleteSubs": true}}, "delete access")
	g.refused("start_stack", map[string]any{"projectId": 99}, "no project with id 99")
	if s := g.ok("get_stacking_status", nil); s["phase"] != "idle" {
		t.Errorf("status: %v", s)
	}
}

func TestMCPSettings(t *testing.T) {
	t.Setenv(mcpserver.EnvPort, "17072")
	a := newTestApp(t)
	t.Cleanup(a.stopMCP)
	if s := a.GetMCPStatus(); s.Enabled || s.Running || len(s.Clients) != 0 {
		t.Errorf("on by default: %+v", s)
	}
	if _, err := a.SetMCP(true, "everything"); err == nil {
		t.Error("unknown access accepted")
	}
	s, err := a.SetMCP(true, "write")
	if err != nil || !s.Running || s.Error != "" || len(s.Clients) == 0 {
		t.Fatalf("%+v (%v)", s, err)
	}
	reset, err := a.ResetMCPToken()
	if err != nil || reset.Clients[0].Snippet == s.Clients[0].Snippet {
		t.Errorf("same token (%v)", err)
	}
	if s, err = a.SetMCP(false, "write"); err != nil || s.Running {
		t.Errorf("%+v (%v)", s, err)
	}
}

func TestMCPQueue(t *testing.T) {
	g := newAgent(t, mcpserver.AccessWrite)
	for _, days := range []int{1, 2, 3} {
		at := time.Now().AddDate(0, 0, -days).UTC().Format("2006-01-02T") + "23:30:00"
		g.file(fmt.Sprintf("q%d.fit", days), store.Frame{FrameType: "light", Object: "M 31", Telescope: "Seestar S50", Filter: "LP", ExpTime: 10, DateObs: at})
	}
	entries := g.ok("list_stack_queue", nil)["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("queue: %v", entries)
	}
	key := entries[0].(map[string]any)["key"].(string)
	if !strings.Contains(key, "|") || strings.Contains(key, "\x1f") {
		t.Errorf("key %q", key)
	}
	made := g.ok("create_projects_from_queue", map[string]any{"entries": []any{map[string]any{"key": key, "name": ""}}})["projects"].([]any)
	if p := made[0].(map[string]any); p["error"] != "" || p["added"] != 3.0 {
		t.Errorf("created: %v", p)
	}
	g.ok("set_queue_done", map[string]any{"key": key, "done": true})
	g.refused("set_queue_done", map[string]any{"key": key, "done": true}, "no such entry")
	g.ok("set_queue_done", map[string]any{"key": key, "done": false})
	if q := g.ok("list_stack_queue", nil); len(q["entries"].([]any)) != 1 {
		t.Errorf("not back in the queue: %v", q)
	}
}
