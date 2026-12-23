package node

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// Saving a whole album, EP or an artist's songs is one tap (APV, Dec 23: grow the library in
// one go). The host saves the songs one after another, so it goes on while the app is closed,
// and says how far it got; songs that fail can be tried again. Songs already saved count as
// saved at once. A song someone plays meanwhile still takes the other download place.

// SaveAllItem is one song to save: a YouTube result the host showed (Video) or a music index
// song (Recording), or both.
type SaveAllItem struct {
	Video     string `json:"video,omitempty"`
	Recording string `json:"recording,omitempty"`
	Title     string `json:"title,omitempty"`
	Artist    string `json:"artist,omitempty"`
}

// SaveAllMiss is a song that didn't save, and why.
type SaveAllMiss struct {
	SaveAllItem
	Reason string `json:"reason"`
}

// SaveAllJob is one saving run, as the app shows it.
type SaveAllJob struct {
	ID      string        `json:"id"`
	Title   string        `json:"title"`
	Total   int           `json:"total"`
	Saved   int           `json:"saved"`
	Failed  []SaveAllMiss `json:"failed"`
	Current string        `json:"current,omitempty"`
	Running bool          `json:"running"`
	Started time.Time     `json:"started"`

	todo []SaveAllItem
	stop context.CancelFunc
}

type saveAllRuns struct {
	mu   sync.Mutex
	jobs map[string]*SaveAllJob
	// save does one song; tests replace it.
	save func(ctx context.Context, it SaveAllItem) error
}

const saveAllMax = 300

// SaveAll starts saving the songs; a run already going for the same title gets the new
// songs added instead of a second run.
func (n *Node) SaveAll(title string, items []SaveAllItem) (*SaveAllJob, error) {
	var clean []SaveAllItem
	seen := map[string]bool{}
	for _, it := range items {
		it.Title, it.Artist = clip(strings.TrimSpace(it.Title), 200), clip(strings.TrimSpace(it.Artist), 120)
		if it.Video != "" && !songID.MatchString(it.Video) {
			continue
		}
		if it.Recording != "" && !mbIDPattern.MatchString(it.Recording) {
			continue
		}
		key := it.Video + "|" + it.Recording
		if key == "|" || seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, it)
	}
	if len(clean) == 0 {
		return nil, sol.Errorf("bad_request", "Nothing here can be saved.")
	}
	if len(clean) > saveAllMax {
		clean = clean[:saveAllMax]
	}
	title = clip(strings.TrimSpace(title), 200)
	r := &n.saveAll
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs == nil {
		r.jobs = map[string]*SaveAllJob{}
	}
	for _, j := range r.jobs {
		if j.Running && j.Title == title {
			j.todo = append(j.todo, clean...)
			j.Total += len(clean)
			c := *j
			return &c, nil
		}
	}
	// A finished run of the same songs gives way to the new one; keep the few newest others.
	for id, j := range r.jobs {
		if !j.Running && (j.Title == title || len(r.jobs) > 20) {
			delete(r.jobs, id)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	j := &SaveAllJob{ID: record.NewTrackID(), Title: title, Total: len(clean), Failed: []SaveAllMiss{}, Running: true, Started: n.now().UTC(), todo: clean, stop: stop}
	r.jobs[j.ID] = j
	n.bg.Add(1)
	go func() { defer n.bg.Done(); n.runSaveAll(ctx, j) }()
	c := *j
	return &c, nil
}

func (n *Node) runSaveAll(ctx context.Context, j *SaveAllJob) {
	r := &n.saveAll
	defer j.stop()
	for {
		r.mu.Lock()
		if len(j.todo) == 0 || ctx.Err() != nil {
			j.Running, j.Current = false, ""
			r.mu.Unlock()
			n.logf("ares: saved %d of %d from %s", j.Saved, j.Total, j.Title)
			return
		}
		it := j.todo[0]
		j.todo = j.todo[1:]
		j.Current = it.Title
		save := r.save
		r.mu.Unlock()
		if save == nil {
			save = n.saveOne
		}
		err := save(ctx, it)
		r.mu.Lock()
		if err == nil {
			j.Saved++
		} else if ctx.Err() == nil {
			j.Failed = append(j.Failed, SaveAllMiss{SaveAllItem: it, Reason: plainReason(err)})
		}
		r.mu.Unlock()
	}
}

// saveOne saves one song the way tapping it would.
func (n *Node) saveOne(ctx context.Context, it SaveAllItem) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if it.Video != "" {
		out, err := n.saveSongAs(ctx, it.Video, false)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "search again") && it.Title != "" {
			// After a restart the host no longer remembers what it showed: look again.
			if _, e := n.searchSongs(ctx, strings.TrimSpace(it.Artist+" "+it.Title)); e == nil {
				out, err = n.saveSongAs(ctx, it.Video, false)
			}
		}
		if err == nil && it.Recording != "" {
			n.linkSavedVideo(it.Recording, it.Video, out["track"])
		}
		if err == nil || it.Recording == "" {
			return err
		}
	}
	_, err := n.PlayIndexSong(ctx, it.Recording)
	return err
}

func plainReason(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, ": "); strings.HasPrefix(msg, "sol: ") && i >= 0 {
		msg = msg[i+2:]
		if k := strings.Index(msg, ": "); k >= 0 && !strings.Contains(msg[:k], " ") {
			msg = msg[k+2:]
		}
	}
	return clip(msg, 200)
}

// SaveAllJobs lists the runs, newest first.
func (n *Node) SaveAllJobs() []SaveAllJob {
	r := &n.saveAll
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []SaveAllJob{}
	for _, j := range r.jobs {
		out = append(out, *j)
	}
	for i := 1; i < len(out); i++ {
		for k := i; k > 0 && out[k].Started.After(out[k-1].Started); k-- {
			out[k], out[k-1] = out[k-1], out[k]
		}
	}
	for i := range out {
		out[i].Failed = append([]SaveAllMiss{}, out[i].Failed...)
		out[i].todo, out[i].stop = nil, nil
	}
	return out
}

// RetrySaveAll tries a finished run's failed songs again.
func (n *Node) RetrySaveAll(id string) (*SaveAllJob, error) {
	r := &n.saveAll
	r.mu.Lock()
	j := r.jobs[id]
	if j == nil {
		r.mu.Unlock()
		return nil, sol.Errorf("not_found", "That saving run is gone. Tap Save all again.")
	}
	var again []SaveAllItem
	for _, f := range j.Failed {
		again = append(again, f.SaveAllItem)
	}
	if len(again) == 0 {
		r.mu.Unlock()
		return nil, sol.Errorf("bad_request", "Nothing failed.")
	}
	if j.Running {
		j.todo, j.Failed = append(j.todo, again...), []SaveAllMiss{}
		c := *j
		r.mu.Unlock()
		return &c, nil
	}
	title := j.Title
	r.mu.Unlock()
	return n.SaveAll(title, again)
}

// StopSaveAll stops a run; what it saved stays.
func (n *Node) StopSaveAll(id string) {
	r := &n.saveAll
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.jobs[id]; j != nil && j.stop != nil {
		j.stop()
	}
}
