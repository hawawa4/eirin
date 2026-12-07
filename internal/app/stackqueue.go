package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
// recent nights.
type StackQueueEntry struct {
	Key       string            `json:"key"`
	Object    string            `json:"object"`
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
type StackQueueDone struct {
	Key       string `json:"key"`
	Object    string `json:"object"`
	Telescope string `json:"telescope"`
	Filter    string `json:"filter"`
	DoneAt    string `json:"doneAt"`    // RFC 3339
	DoneUntil string `json:"doneUntil"` // RFC 3339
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
	Key       string `json:"key"`
	Object    string `json:"object"`
	Telescope string `json:"telescope"`
	Filter    string `json:"filter"`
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
	subs := make([]stackqueue.Sub, len(frames))
	for i, f := range frames {
		subs[i] = stackqueue.Sub{
			Path: f.NasPath, DateObs: f.DateObs, Object: f.Object,
			Telescope: f.Telescope, Filter: f.Filter, ExpTime: f.ExpTime,
		}
	}
	return stackqueue.Build(subs, marks, s, now, time.Local), rows, nil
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
		if r.DoneUntil == "" {
			continue
		}
		if until, err := time.Parse(time.RFC3339, r.DoneUntil); err == nil && now.Before(until) {
			q.Done = append(q.Done, StackQueueDone{
				Key: r.GroupKey, Object: r.Object, Telescope: r.Telescope, Filter: r.Filter,
				DoneAt: r.DoneAt, DoneUntil: r.DoneUntil,
			})
		}
	}
	sort.Slice(q.Done, func(i, j int) bool { return q.Done[i].DoneUntil < q.Done[j].DoneUntil })

	for _, e := range entries {
		qe := StackQueueEntry{
			Key: e.Key, Object: e.Object, Telescope: e.Telescope, Filter: e.Filter,
			Nights: e.Nights, Subs: e.Subs, Exposure: e.Exposure,
			SuggestedName: stackqueue.SuggestedName(e),
		}
		if p, ok := projects[lastProject[e.Key]]; ok {
			qe.LastProject = &p
		}
		q.Entries = append(q.Entries, qe)
	}
	return q, nil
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
			if e.Key == r.GroupKey {
				return &StackQueueRef{
					Key: e.Key, Object: e.Object, Telescope: e.Telescope, Filter: e.Filter,
					DoneDays: s.DoneDays,
				}, nil
			}
		}
	}
	return nil, nil
}

// MarkStackQueueDone hides the entry for the configured number of days;
// afterwards only nights captured after now bring it back.
func (a *App) MarkStackQueueDone(key string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	g, ok := stackqueue.ParseKey(key)
	if !ok {
		return fmt.Errorf("unknown stack queue entry")
	}
	now := queueNow().UTC()
	until := now.AddDate(0, 0, a.stackQueueSettings().DoneDays)
	return a.store().SetStackQueueDone(key, g.Object, g.Telescope, g.Filter,
		now.Format(time.RFC3339), until.Format(time.RFC3339))
}

// UndoStackQueueDone removes the entry's done mark: it is back in the queue
// with all its nights.
func (a *App) UndoStackQueueDone(key string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	return a.store().ClearStackQueueDone(key)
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
		desc := fmt.Sprintf("From the stack queue: %s, %d nights (%s to %s), %d subs.",
			e.Label(), len(e.Nights), e.FirstNight(), e.LastNight(), e.Subs)
		p, err := a.CreateProject(name, desc, kind)
		if err != nil {
			res.Error = err.Error()
			out = append(out, res)
			continue
		}
		res.Project = &p
		if err := a.store().SetStackQueueProject(e.Key, e.Object, e.Telescope, e.Filter, p.ID); err != nil {
			res.Error = fmt.Sprintf("couldn't remember the project: %v", err)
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
