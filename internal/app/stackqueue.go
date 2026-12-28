package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/coverage"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stackqueue"
	"github.com/hawawa4/eirin/internal/store"
)

// The stack queue lists objects captured on several recent nights (per
// telescope and filter) and creates a project for each one the user picks.
// The logic is in internal/stackqueue; this is the Wails layer.

// StackQueueSettings are the queue's settings (see stackqueue.Settings).
type StackQueueSettings = stackqueue.Settings

// StackQueueNight is one night of a queue entry.
type StackQueueNight = stackqueue.Night

// StackQueueEntry is an object × telescope × filter with subs from enough
// recent nights. Object names shot at the same spot (see stackqueue.Build)
// are one entry: Object is the one with the most subs, Also the others.
type StackQueueEntry struct {
	Key string `json:"key"`
	// Keys are those of all its names (Key first), as done marks store them.
	Keys      []string          `json:"keys"`
	Object    string            `json:"object"`
	Also      []string          `json:"also"`
	Telescope string            `json:"telescope"`
	Filter    string            `json:"filter"`
	Nights    []StackQueueNight `json:"nights"` // oldest first
	Subs      int               `json:"subs"`
	Exposure  float64           `json:"exposure"` // seconds
	// SuggestedName is the default name of its project.
	SuggestedName string `json:"suggestedName"`
	// LastProject is the last project created from the entry, if it still exists.
	LastProject *Project `json:"lastProject"`
}

// StackQueueDone is an entry the user marked done, hidden until DoneUntil.
// Marking an entry with several names marks each (Keys, Also: the names
// besides Object); they are listed, and undone, together.
type StackQueueDone struct {
	Key       string   `json:"key"`
	Keys      []string `json:"keys"`
	Object    string   `json:"object"`
	Also      []string `json:"also"`
	Telescope string   `json:"telescope"`
	Filter    string   `json:"filter"`
	DoneAt    string   `json:"doneAt"`    // RFC 3339
	DoneUntil string   `json:"doneUntil"` // RFC 3339
}

// StackQueue is the queue: its settings, its entries (most recently
// captured first) and the entries currently hidden as done.
type StackQueue struct {
	Settings StackQueueSettings `json:"settings"`
	Entries  []StackQueueEntry  `json:"entries"`
	Done     []StackQueueDone   `json:"done"`
}

// StackQueueCreate asks for a project from the entry Key, named Name ("" =
// its suggested name).
type StackQueueCreate struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// StackQueueCreated is the outcome of one StackQueueCreate.
type StackQueueCreated struct {
	Key     string   `json:"key"`
	Project *Project `json:"project"` // nil if it couldn't be created
	Added   int      `json:"added"`   // subs added to it
	Error   string   `json:"error"`
}

// StackQueueRef names a stack queue entry.
type StackQueueRef struct {
	Key       string   `json:"key"`
	Object    string   `json:"object"`
	Also      []string `json:"also"`
	Telescope string   `json:"telescope"`
	Filter    string   `json:"filter"`
	// DoneDays is how long marking it done hides it.
	DoneDays int `json:"doneDays"`
}

// queueNow is the queue's clock (tests replace it).
var queueNow = time.Now

// stackQueueSettings returns the stored settings, or the defaults.
func (a *App) stackQueueSettings() StackQueueSettings {
	s := stackqueue.DefaultSettings()
	if v, ok := a.store().Get(store.KeyStackQueue); ok && v != "" {
		if err := json.Unmarshal([]byte(v), &s); err != nil {
			s = stackqueue.DefaultSettings()
		}
	}
	return s.Normalize()
}

// SetStackQueueSettings stores the queue's settings and returns them as
// stored (out-of-range values are clamped).
func (a *App) SetStackQueueSettings(s StackQueueSettings) (StackQueueSettings, error) {
	if err := a.requireWritable(); err != nil {
		return StackQueueSettings{}, err
	}
	s = s.Normalize()
	b, err := json.Marshal(s)
	if err != nil {
		return s, err
	}
	return s, a.store().Set(store.KeyStackQueue, string(b))
}

// buildStackQueue computes the queue's entries and the stored entry states.
func (a *App) buildStackQueue(s StackQueueSettings, now time.Time) ([]stackqueue.Entry, []store.StackQueueRow, error) {
	rows, err := a.store().ListStackQueue()
	if err != nil {
		return nil, nil, err
	}
	root := a.store().Load().RootFolder
	if root == "" {
		return []stackqueue.Entry{}, rows, nil
	}
	marks := map[string]stackqueue.Mark{}
	for _, r := range rows {
		if r.DoneAt == "" {
			continue
		}
		doneAt, err1 := time.Parse(time.RFC3339, r.DoneAt)
		until, err2 := time.Parse(time.RFC3339, r.DoneUntil)
		if err1 != nil || err2 != nil {
			continue
		}
		marks[r.GroupKey] = stackqueue.Mark{DoneAt: doneAt, Until: until}
	}
	// DATE-OBS is UTC: start the query a couple of days early so no night
	// at the window's edge is lost, and let Build cut it precisely.
	since := now.AddDate(0, 0, -s.WindowDays-2).UTC().Format("2006-01-02")
	frames, err := a.store().GetRecentLights(root, since)
	if err != nil {
		return nil, nil, err
	}
	// Positions let names shot at the same spot share an entry: measured
	// centres, else where the name's other subs were measured, else its
	// catalog position; the field size sets how close counts as the same.
	var estimate func(string, *float64, *float64) bool
	var fields map[string]coverage.Field
	if !s.SeparateNames {
		estimate = objectEstimator(frames, nil)
		fields = a.scopeFields(frames, medianScales(frames))
	}
	subs := make([]stackqueue.Sub, len(frames))
	for i, f := range frames {
		sub := stackqueue.Sub{
			Path: f.NasPath, DateObs: f.DateObs, Object: f.Object,
			Telescope: f.Telescope, Filter: f.Filter, ExpTime: f.ExpTime,
		}
		if !s.SeparateNames {
			if hasPosition(f) {
				sub.RA, sub.Dec, sub.HasPos = *f.RA, *f.Dec, true
			} else {
				sub.HasPos = estimate(f.Object, &sub.RA, &sub.Dec)
			}
			sub.FieldDeg = fields[f.Telescope].ShortSideDeg()
		}
		subs[i] = sub
	}
	return stackqueue.Build(subs, marks, s, now, time.Local), rows, nil
}

// memberKeys are the keys of the entry's names.
func memberKeys(e stackqueue.Entry) []string {
	keys := make([]string, len(e.Members))
	for i, m := range e.Members {
		keys[i] = m.Key
	}
	return keys
}

// GetStackQueue returns the stack queue: objects with subs from at least
// MinNights nights in the last WindowDays days, per telescope and filter.
func (a *App) GetStackQueue() (StackQueue, error) {
	now := queueNow()
	s := a.stackQueueSettings()
	q := StackQueue{Settings: s, Entries: []StackQueueEntry{}, Done: []StackQueueDone{}}
	entries, rows, err := a.buildStackQueue(s, now)
	if err != nil {
		return q, err
	}

	projects := map[int64]Project{}
	if list, err := a.ListProjects(); err == nil {
		for _, p := range list {
			projects[p.ID] = p
		}
	}
	lastProject := map[string]int64{}
	for _, r := range rows {
		lastProject[r.GroupKey] = r.LastProjectID
	}
	q.Done = doneMarks(rows, now)

	for _, e := range entries {
		qe := StackQueueEntry{
			Key: e.Key, Keys: memberKeys(e), Object: e.Object, Also: e.Also(),
			Telescope: e.Telescope, Filter: e.Filter, Nights: e.Nights, Subs: e.Subs, Exposure: e.Exposure,
			SuggestedName: stackqueue.SuggestedName(e),
		}
		// The latest project made from any of its names.
		for _, k := range memberKeys(e) {
			if p, ok := projects[lastProject[k]]; ok && (qe.LastProject == nil || p.ID > qe.LastProject.ID) {
				qe.LastProject = &p
			}
		}
		q.Entries = append(q.Entries, qe)
	}
	return q, nil
}

// doneMarks lists the rows still hidden at now. Names marked together (one
// entry's names: same mark time, telescope and filter) are one item.
func doneMarks(rows []store.StackQueueRow, now time.Time) []StackQueueDone {
	out := []StackQueueDone{}
	index := map[string]int{}
	for _, r := range rows {
		if r.DoneUntil == "" {
			continue
		}
		until, err := time.Parse(time.RFC3339, r.DoneUntil)
		if err != nil || !now.Before(until) {
			continue
		}
		together := strings.Join([]string{r.DoneAt, r.DoneUntil, r.Telescope, r.Filter}, "\x00")
		if i, ok := index[together]; ok {
			d := &out[i]
			d.Keys = append(d.Keys, r.GroupKey)
			d.Also = append(d.Also, r.Object)
			continue
		}
		index[together] = len(out)
		out = append(out, StackQueueDone{
			Key: r.GroupKey, Keys: []string{r.GroupKey}, Object: r.Object, Also: []string{},
			Telescope: r.Telescope, Filter: r.Filter, DoneAt: r.DoneAt, DoneUntil: r.DoneUntil,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DoneUntil != out[j].DoneUntil {
			return out[i].DoneUntil < out[j].DoneUntil
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// ProjectStackQueueEntry returns the stack queue entry the project was last
// created from, if the entry is still in the queue (so marking it done
// matters); nil otherwise. Deleting a project offers to mark it done.
func (a *App) ProjectStackQueueEntry(projectID int64) (*StackQueueRef, error) {
	s := a.stackQueueSettings()
	entries, rows, err := a.buildStackQueue(s, queueNow())
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.LastProjectID != projectID {
			continue
		}
		for _, e := range entries {
			for _, k := range memberKeys(e) {
				if k == r.GroupKey {
					return &StackQueueRef{
						Key: e.Key, Object: e.Object, Also: e.Also(), Telescope: e.Telescope, Filter: e.Filter,
						DoneDays: s.DoneDays,
					}, nil
				}
			}
		}
	}
	return nil, nil
}

// MarkStackQueueDone hides the entry for the configured number of days;
// afterwards only nights captured after now bring it back. Every name of
// the entry is marked, with the same time.
func (a *App) MarkStackQueueDone(key string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	if _, ok := stackqueue.ParseKey(key); !ok {
		return fmt.Errorf("unknown stack queue entry")
	}
	s := a.stackQueueSettings()
	now := queueNow()
	keys := []string{key}
	entries, _, err := a.buildStackQueue(s, now)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Key == key {
			keys = memberKeys(e)
			break
		}
	}
	doneAt := now.UTC()
	until := doneAt.AddDate(0, 0, s.DoneDays)
	for _, k := range keys {
		g, _ := stackqueue.ParseKey(k)
		if err := a.store().SetStackQueueDone(k, g.Object, g.Telescope, g.Filter,
			doneAt.Format(time.RFC3339), until.Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

// UndoStackQueueDone removes the done marks of keys (a StackQueueDone's
// Keys): they are back in the queue with all their nights.
func (a *App) UndoStackQueueDone(keys []string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	for _, k := range keys {
		if err := a.store().ClearStackQueueDone(k); err != nil {
			return err
		}
	}
	return nil
}

// CreateStackQueueProjects creates one project of kind ("" = the queue's
// setting) per item, with the entry's subs symlinked in. Each item
// succeeds or fails on its own; the error is for the request as a whole.
func (a *App) CreateStackQueueProjects(items []StackQueueCreate, kind string) ([]StackQueueCreated, error) {
	if err := a.requireWritable(); err != nil {
		return nil, err
	}
	s := a.stackQueueSettings()
	if kind == "" {
		kind = s.Kind
	}
	if !store.ValidProjectKind(kind) {
		return nil, fmt.Errorf("unknown project kind %q", kind)
	}
	pf := a.store().Load().ProjectsFolder
	if pf == "" {
		return nil, fmt.Errorf("projects folder not configured — set it in Settings first")
	}
	entries, _, err := a.buildStackQueue(s, queueNow())
	if err != nil {
		return nil, err
	}
	byKey := map[string]stackqueue.Entry{}
	for _, e := range entries {
		byKey[e.Key] = e
	}

	out := make([]StackQueueCreated, 0, len(items))
	for _, it := range items {
		res := StackQueueCreated{Key: it.Key}
		e, ok := byKey[it.Key]
		if !ok {
			res.Error = "no longer in the stack queue"
			out = append(out, res)
			continue
		}
		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = stackqueue.SuggestedName(e)
		}
		name, err := a.freeProjectName(pf, name)
		if err != nil {
			res.Error = err.Error()
			out = append(out, res)
			continue
		}
		label := e.Label()
		if also := e.Also(); len(also) > 0 {
			label += " (also tagged " + strings.Join(also, ", ") + ")"
		}
		desc := fmt.Sprintf("From the stack queue: %s, %d nights (%s to %s), %d subs.",
			label, len(e.Nights), e.FirstNight(), e.LastNight(), e.Subs)
		p, err := a.CreateProject(name, desc, kind)
		if err != nil {
			res.Error = err.Error()
			out = append(out, res)
			continue
		}
		res.Project = &p
		for _, m := range e.Members {
			if err := a.store().SetStackQueueProject(m.Key, m.Object, m.Telescope, m.Filter, p.ID); err != nil {
				res.Error = fmt.Sprintf("couldn't remember the project: %v", err)
			}
		}
		added, err := a.AddFramesToProjectDetailed(p.Folder, e.Paths, projectfs.ModeSymlink)
		res.Added = added.Added + added.AlreadyPresent
		if err != nil {
			res.Error = fmt.Sprintf("created, but adding its subs failed: %v", err)
		}
		out = append(out, res)
	}
	return out, nil
}

// freeProjectName returns name, or name with " 2", " 3"… appended, so its
// folder under the projects folder doesn't exist yet.
func (a *App) freeProjectName(projectsFolder, name string) (string, error) {
	for i := 1; i <= 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s %d", name, i)
		}
		folder := filepath.Join(projectsFolder, sanitizeFolderName(n))
		if _, err := os.Lstat(folder); os.IsNotExist(err) {
			if _, taken, err := a.store().GetProjectByFolder(folder); err == nil && !taken {
				return n, nil
			}
		}
	}
	return "", fmt.Errorf("no free folder name for %q", name)
}
