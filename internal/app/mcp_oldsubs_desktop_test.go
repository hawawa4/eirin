//go:build !server

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
		return map[string]any{"projectId": id, "nights": []string{key}, "dryRun": dry, "expectedCount": 4}
	}
	night := func(out map[string]any) map[string]any { return out["stacks"].([]any)[0].(map[string]any) }
	refused := func(why string) {
		t.Helper()
		n := night(g.ok("delete_stacked_subs", args(false)))
		if r, _ := n["refused"].(string); !strings.Contains(r, why) || n["deleted"] != nil {
			t.Errorf("want refusal %q: %v", why, n)
		}
	}

	refused("hasn't been stacked")
	projectID := int64(id.(float64))
	stack := filepath.Join(g.root, "stack.fit")
	add := func(subs int, started time.Time) {
		t.Helper()
		_, err := g.app.store().AddSessionStack(store.SessionStackRow{
			ProjectID: projectID, SessionKey: key, StackPath: stack, StackCount: 4, Subs: subs, CreatedAt: started.UTC().Format(time.RFC3339Nano)})
		must(t, err)
	}
	add(4, time.Now())
	refused("can't be read") // on record, but not there
	writeStackFITS(t, stack, 2)
	refused("only 2 of its 4 subs") // the file's own count, not the record's
	writeStackFITS(t, stack, 4)
	add(4, time.Now().Add(-time.Hour))
	refused("was added after it was stacked")
	add(5, time.Now()) // one that wasn't in the stack left the project since
	refused("only 4 of its 5 subs")
	add(4, time.Now())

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

func TestMCPDeleteStackedSubsOfAProject(t *testing.T) {
	g := newAgent(t, mcpserver.AccessDelete)
	var subs []string
	for i := range 4 {
		subs = append(subs, g.light(fmt.Sprintf("M31/s%d.fit", i)))
	}
	p := g.ok("create_project", map[string]any{"name": "Old M31"})
	id, folder := p["id"], p["folder"].(string)
	g.ok("add_frames_to_project", map[string]any{"projectId": id, "paths": subs})
	remove := func(dry bool) map[string]any {
		t.Helper()
		return g.ok("delete_stacked_subs", map[string]any{"projectId": id, "dryRun": dry, "expectedCount": 4})["stacks"].([]any)[0].(map[string]any)
	}
	refused := func(why string) {
		t.Helper()
		n := remove(false)
		if r, _ := n["refused"].(string); !strings.Contains(r, why) || n["deleted"] != nil {
			t.Errorf("want refusal %q: %v", why, n)
		}
	}
	g.refused("delete_stacked_subs", map[string]any{"projectId": id, "nights": []string{"x"}}, "no nights")

	refused("hasn't been stacked")
	stack := filepath.Join(folder, "M31_stack.fit")
	started := time.Now()
	run := &stackRun{summary: "Kept them."}
	record := func(count int) {
		must(t, g.app.recordProjectStack(run, int64(id.(float64)), stack, count, 4, started))
	}
	// 100 in the file, but only 2 of them are the project's lights: the others
	// came with a stack merged in.
	writeStackFITS(t, stack, 100)
	record(2)
	refused("only 2 of its 4 subs")
	run.unregistered = 1
	record(4)
	refused("1 of its 4 subs couldn't be aligned")
	run.unregistered = 0
	record(4)
	refused("save it first")

	// A file with the same beginning isn't a copy.
	lib := filepath.Join(g.root, "Stacks")
	g.ok("save_project_outputs", map[string]any{"projectId": id, "files": []string{"M31_stack.fit"}, "folder": "Stacks"})
	saved := filepath.Join(lib, "M31_stack.fit")
	whole, err := os.ReadFile(saved)
	must(t, err)
	must(t, os.WriteFile(saved, append(whole, 1), 0o600))
	refused("save it first")
	must(t, os.WriteFile(saved, whole, 0o600))

	late := g.light("M31/late.fit")
	g.ok("add_frames_to_project", map[string]any{"projectId": id, "paths": []string{late}})
	refused("only 4 of its 5 subs")
	g.ok("remove_frames_from_project", map[string]any{"projectId": id, "paths": []string{late}})

	if s := g.ok("get_project", map[string]any{"projectId": id})["lightStack"].(map[string]any); s["file"] != "M31_stack.fit" || s["stackCount"] != 4.0 || s["subsDeleted"] != false {
		t.Errorf("lightStack: %v", s)
	}
	for _, count := range []any{nil, 3} {
		g.refused("delete_stacked_subs", map[string]any{"projectId": id, "dryRun": false, "expectedCount": count}, "4 subs would go")
	}
	c := g.ok("check_stacked_subs", map[string]any{"projectIds": []any{id}})["projects"].([]any)[0].(map[string]any)
	if n := c["stacks"].([]any)[0].(map[string]any); c["deletableSubs"] != 4.0 || n["summary"] != "Kept them." || n["stackedPercent"] != 100.0 {
		t.Errorf("check: %v", c)
	}
	if n := remove(true); n["refused"] != nil || n["stack"] != saved || !exists(subs[0]) {
		t.Fatalf("dry run: %v", n)
	}
	if n := remove(false); n["deleted"] != 4.0 || exists(subs[0]) || !exists(late) || !exists(stack) || !exists(saved) {
		t.Fatalf("delete: %v", n)
	}
	if hashes, err := g.app.store().GetDeletedSubHashes(); err != nil || len(hashes) != 4 {
		t.Errorf("%d subs remembered (%v)", len(hashes), err)
	}
	refused("no subs left")
}

// fakeStackerExe is an eirin-stack that "stacks" count subs into a copy of a
// file, unless the project's folder name contains "bad".
func fakeStackerExe(t *testing.T, a *App, count int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	stack := filepath.Join(dir, "stack.fit")
	writeHeaderFITS(t, stack, 100, 50, "OBJECT  = 'M 31    '", "DATE-OBS= '2025-01-01T23:00:00'", fmt.Sprintf("STACKCNT= %20d", count))
	exe := filepath.Join(dir, "eirin-stack")
	must(t, os.WriteFile(exe, []byte(`#!/bin/sh
case "$3" in *bad*) echo '{"event":"error","step":"stack","message":"broken sub"}'; exit 1;; esac
grep -q '"framing": "min"' "$3" || { echo '{"event":"error","step":"setup","message":"wrong framing"}'; exit 1; }
out=$(sed -n 's/.*"stack": "\(.*\)".*/\1/p' "$3")
cp "`+stack+`" "$out"
echo '{"event":"output","kind":"stack","path":"'"$out"'","stackcnt":`+fmt.Sprint(count)+`}'
echo '{"event":"done","ok":true}'
`), 0o755))
	must(t, a.SetNativeStackerPath(exe))
}

func (g agent) waitForStacks() []any {
	g.t.Helper()
	for range 20 {
		s := g.ok("get_stacking_status", map[string]any{"waitSeconds": 5})
		if b := s["projects"].(map[string]any); b["running"] == false {
			return b["projects"].([]any)
		}
	}
	g.t.Fatal("still stacking")
	return nil
}

// The whole of it: find, make projects, stack, check, delete.
func TestMCPClearOldSubs(t *testing.T) {
	g := newAgent(t, mcpserver.AccessDelete)
	fakeStackerExe(t, g.app, 4)
	var subs []string
	add := func(folder, object string, n int) {
		for i := range n {
			p := g.file(fmt.Sprintf("%s/s%d.fit", folder, i), store.Frame{FrameType: "light", Object: object, Telescope: "S50_e4256f5d", Filter: "LP", ExpTime: 10, DateObs: "2025-01-01T23:00:00"})
			writeHeaderFITS(t, p, 100, 100)
			subs = append(subs, p)
		}
	}
	add("M 31_sub", "M 31", 4)
	add("Other M 31_sub", "M 31", 4) // makes a stack of the same name
	add("bad_sub", "M 33", 3)
	add("few_sub", "M 34", 2)
	later := g.file("M 31_sub/later.fit", store.Frame{FrameType: "light", Object: "M 31", Telescope: "S50_e4256f5d", Filter: "LP", ExpTime: 10, DateObs: "2025-02-01T23:00:00"})

	g.refused("find_old_subs", map[string]any{"to": "2999-01-01"}, "before tonight")
	g.refused("find_old_subs", map[string]any{"to": "soon"}, "YYYY-MM-DD")
	find := func() []any {
		t.Helper()
		out := g.ok("find_old_subs", map[string]any{"to": "2025-01-31", "minSubs": 3})
		if n := out["tooFewSubs"].(map[string]any); n["frames"] != 2.0 {
			t.Errorf("too few: %v", n)
		}
		return out["targets"].([]any)
	}
	targets := []map[string]any{}
	found := find()
	for _, f := range found {
		o := f.(map[string]any)
		targets = append(targets, map[string]any{"key": o["key"], "expectedCount": o["frames"]})
	}
	if len(found) != 3 {
		t.Fatalf("targets: %v", found)
	}
	wrong := g.ok("create_old_subs_projects", map[string]any{"to": "2025-01-31", "targets": []any{
		map[string]any{"key": targets[0]["key"], "expectedCount": 1}, map[string]any{"key": "x", "expectedCount": 1}}})["projects"].([]any)
	if e := fmt.Sprint(wrong); !strings.Contains(e, "subs, not 1") || !strings.Contains(e, "no such target") {
		t.Errorf("wrong: %s", e)
	}
	if ps, _ := g.app.ListProjects(); len(ps) != 0 {
		t.Errorf("projects left: %v", ps)
	}

	var ids []any
	for _, p := range g.ok("create_old_subs_projects", map[string]any{"to": "2025-01-31", "targets": targets})["projects"].([]any) {
		m := p.(map[string]any)
		if m["error"] != nil {
			t.Fatalf("create: %v", m)
		}
		ids = append(ids, m["projectId"])
	}
	again := g.ok("create_old_subs_projects", map[string]any{"to": "2025-01-31", "targets": targets[:1]})["projects"].([]any)[0].(map[string]any)
	if e, _ := again["error"].(string); !strings.Contains(e, "uses some of its subs already") {
		t.Errorf("again: %v", again)
	}
	if ps := find()[0].(map[string]any)["projects"].([]any); len(ps) != 1 || ps[0].(map[string]any)["stacked"] != false {
		t.Errorf("projects of the target: %v", ps)
	}

	stack := map[string]any{"projectIds": ids, "saveTo": "Stacks"}
	g.refused("stack_projects", map[string]any{"projectIds": ids, "saveTo": t.TempDir()}, "")
	g.ok("stack_projects", stack)
	stacks := map[string]any{}
	for _, i := range g.waitForStacks() {
		m := i.(map[string]any)
		if strings.Contains(m["name"].(string), "bad") {
			if m["state"] != "failed" || m["error"] == nil {
				t.Errorf("bad: %v", m)
			}
			continue
		}
		if m["state"] != "saved" || !exists(m["stack"].(string)) || stacks[m["stack"].(string)] != nil {
			t.Errorf("stack: %v", m)
		}
		stacks[m["stack"].(string)] = m
	}
	if len(stacks) != 2 {
		t.Fatalf("stacks: %v", stacks)
	}
	// Again: what is saved already isn't stacked twice.
	g.ok("stack_projects", stack)
	for _, i := range g.waitForStacks() {
		if m := i.(map[string]any); m["state"] == "saved" && stacks[m["stack"].(string)] == nil {
			t.Errorf("stacked twice: %v", m)
		}
	}

	checked := g.ok("check_stacked_subs", map[string]any{"projectIds": ids})["projects"].([]any)
	gone := 0
	for _, c := range checked {
		m := c.(map[string]any)
		s := m["stacks"].([]any)[0].(map[string]any)
		if strings.Contains(m["name"].(string), "bad") {
			if s["refused"] == nil || m["deletableSubs"] != 0.0 {
				t.Errorf("bad: %v", m)
			}
			continue
		}
		// The fake's stack is half the size of a sub.
		if s["refused"] != nil || s["areaPercent"] != 50.0 || len(s["warnings"].([]any)) != 1 || m["deletableSubs"] != 4.0 {
			t.Errorf("check: %v", m)
		}
		out := g.ok("delete_stacked_subs", map[string]any{"projectId": m["projectId"], "dryRun": false, "expectedCount": 4})
		gone += int(out["deletedSubs"].(float64))
	}
	left := 0
	for _, s := range subs {
		if exists(s) {
			left++
		}
	}
	if gone != 8 || left != 5 || !exists(later) {
		t.Errorf("%d deleted, %d left", gone, left)
	}
	for s := range stacks {
		if !exists(s) {
			t.Errorf("%s is gone", s)
		}
	}
}

// Subs shot in EQ and in alt-az mode become a project each, and their stacks
// go to the target's own folder.
func TestMCPOldSubsMountModes(t *testing.T) {
	g := newAgent(t, mcpserver.AccessWrite)
	fakeStackerExe(t, g.app, 3)
	var subs []string
	for i := range 6 {
		p := g.file(fmt.Sprintf("M 48_sub/s%d.fit", i), store.Frame{FrameType: "light", Object: "M 48", Telescope: "S50_e4256f5d", Filter: "IRCUT", DateObs: "2025-01-01T23:00:00"})
		writeHeaderFITS(t, p, 100, 100, fmt.Sprintf("EQMODE  = %20d", i%2))
		subs = append(subs, p)
	}
	key := g.ok("find_old_subs", map[string]any{"to": "2025-01-31", "minSubs": 2})["targets"].([]any)[0].(map[string]any)["key"]
	create := map[string]any{"to": "2025-01-31", "targets": []any{map[string]any{"key": key, "expectedCount": 6}}}

	// One that can't be read: no project at all.
	whole, err := os.ReadFile(subs[5])
	must(t, err)
	must(t, os.WriteFile(subs[5], []byte("x"), 0o600))
	if e := fmt.Sprint(g.ok("create_old_subs_projects", create)); !strings.Contains(e, "s5.fit can't be read") {
		t.Errorf("unreadable: %s", e)
	}
	if ps, _ := g.app.ListProjects(); len(ps) != 0 {
		t.Errorf("projects left: %v", ps)
	}
	must(t, os.WriteFile(subs[5], whole, 0o600))

	var ids []any
	var got []string
	for _, p := range g.ok("create_old_subs_projects", create)["projects"].([]any) {
		m := p.(map[string]any)
		ids = append(ids, m["projectId"])
		got = append(got, fmt.Sprint(m["name"], "|", m["mount"], "|", m["subs"]))
	}
	slices.Sort(got)
	if want := []string{"Old subs M 48 S50 IRCUT EQ|EQ|3", "Old subs M 48 S50 IRCUT alt-az|alt-az|3"}; !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}

	stack := func(ids ...any) (out []string) {
		t.Helper()
		g.ok("stack_projects", map[string]any{"projectIds": ids})
		for _, i := range g.waitForStacks() {
			m := i.(map[string]any)
			s, _ := m["stack"].(string)
			if m["state"] != "saved" || !strings.HasPrefix(s, filepath.Join(g.root, "M 48 S50")+string(filepath.Separator)) || !exists(s) {
				t.Errorf("stack: %v", m)
			}
			out = append(out, s)
		}
		return out
	}
	first := stack(ids...)
	for _, s := range stack(ids...) { // the fake's stacks are identical: either copy will do
		if !slices.Contains(first, s) {
			t.Errorf("stacked again: %s", s)
		}
	}
	// Without one of its subs the stack is out of date.
	g.ok("remove_frames_from_project", map[string]any{"projectId": ids[0], "paths": subs[:1]})
	if again := stack(ids[0]); slices.Contains(first, again[0]) {
		t.Errorf("not stacked again after a sub left: %v", again)
	}
}

func TestOldSubsOptions(t *testing.T) {
	if f := oldSubsOptions(false).Framing; f != stacking.FramingMin {
		t.Errorf("framing %q", f)
	}
	if f := oldSubsOptions(true).Framing; f != stacking.FramingFull {
		t.Errorf("mosaic framing %q", f)
	}
}

// One panel of a grid, chosen by position.
func TestMCPOldSubsPanel(t *testing.T) {
	g := newAgent(t, mcpserver.AccessWrite)
	for i := range 6 {
		ra, dec := 80+float64(i/3)*2, -5.0
		p := g.file(fmt.Sprintf("grid/s%d.fit", i), store.Frame{FrameType: "light", Object: "Grid", Telescope: "S50_1", DateObs: "2025-01-01T23:00:00", RA: &ra, Dec: &dec})
		writeHeaderFITS(t, p, 100, 100)
	}
	key := g.ok("find_old_subs", map[string]any{"to": "2025-01-31", "minSubs": 2})["targets"].([]any)[0].(map[string]any)["key"]
	take := func(ra float64, count int) map[string]any {
		return map[string]any{"key": key, "expectedCount": count, "panel": map[string]any{"name": fmt.Sprintf("p%g", ra), "raDeg": ra, "decDeg": -5, "radiusDeg": 0.5}}
	}
	out := g.ok("create_old_subs_projects", map[string]any{"to": "2025-01-31", "targets": []any{take(80, 3), take(82, 4), take(82, 3), take(80, 3)}})["projects"].([]any)
	var got []string
	for _, p := range out {
		m := p.(map[string]any)
		got = append(got, fmt.Sprint(m["name"], m["error"]))
	}
	want := []string{"Old subs grid S50 p80<nil>", "<nil>it has 3 subs, not 4", "Old subs grid S50 p82<nil>", `<nil>the project "Old subs grid S50 p80" (1) uses some of its subs already`}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestMCPPrompt(t *testing.T) {
	g := newAgent(t, mcpserver.AccessRead)
	p, err := g.s.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "clear_old_subs"})
	if err != nil || len(p.Messages) != 1 {
		t.Fatalf("%v (%v)", p, err)
	}
	// Every tool it names exists.
	text := p.Messages[0].Content.(*mcp.TextContent).Text
	if g.ok("clear_old_subs_guide", nil)["guide"] != text {
		t.Error("the guide isn't the prompt")
	}
	for _, name := range []string{"get_overview", "find_old_subs", "create_old_subs_projects", "stack_projects", "get_stacking_status", "get_project", "set_rejected", "remove_frames_from_project", "check_stacked_subs", "view_picture", "delete_stacked_subs", "delete_project"} {
		if !strings.Contains(text, name) || !slices.Contains(g.app.mcpTools().Names(mcpserver.AccessDelete), name) {
			t.Errorf("%s isn't in the prompt, or isn't a tool", name)
		}
	}
}

// TestMCPClearOldSubsNativeReal runs the flow with the real eirin-stack on
// copies of real subs. Opt-in, like TestStartProjectStackNativeReal.
func TestMCPClearOldSubsNativeReal(t *testing.T) {
	exe, dir := os.Getenv("EIRIN_STACK_E2E_EXE"), os.Getenv("EIRIN_STACK_E2E_SUBS")
	if exe == "" || dir == "" {
		t.Skip("set EIRIN_STACK_E2E_EXE and EIRIN_STACK_E2E_SUBS to run")
	}
	g := newAgent(t, mcpserver.AccessDelete)
	must(t, g.app.SetNativeStackerPath(exe))
	var copies []string
	for _, s := range stacking.ListFITS(dir) {
		if len(copies) == 24 {
			break
		}
		b, err := os.ReadFile(s)
		must(t, err)
		p := g.light("M 31_sub/" + filepath.Base(s))
		must(t, os.WriteFile(p, b, 0o600))
		copies = append(copies, p)
	}
	target := g.ok("find_old_subs", map[string]any{"to": "2025-01-31"})["targets"].([]any)[0].(map[string]any)
	p := g.ok("create_old_subs_projects", map[string]any{"to": "2025-01-31", "targets": []any{
		map[string]any{"key": target["key"], "expectedCount": len(copies)}}})["projects"].([]any)[0].(map[string]any)
	g.ok("stack_projects", map[string]any{"projectIds": []any{p["projectId"]}, "saveTo": "Stacks"})
	done := g.waitForStacks()[0].(map[string]any)
	if done["state"] != "saved" {
		t.Fatalf("%v\n%s", done, strings.Join(g.app.GetStackingStatus().Log, "\n"))
	}
	start := time.Now()
	c := g.ok("check_stacked_subs", map[string]any{"projectIds": []any{p["projectId"]}})["projects"].([]any)[0].(map[string]any)
	t.Logf("%v in %s", c, time.Since(start))
	s := c["stacks"].([]any)[0].(map[string]any)
	if s["refused"] != nil || s["areaPercent"].(float64) < 50 || s["summary"] == nil {
		t.Fatalf("check: %v", s)
	}
	out := g.ok("delete_stacked_subs", map[string]any{"projectId": p["projectId"], "dryRun": false, "expectedCount": len(copies)})
	if int(out["deletedSubs"].(float64)) != len(copies) || exists(copies[0]) || !exists(done["stack"].(string)) {
		t.Errorf("delete: %v", out)
	}
}
