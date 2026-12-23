package node

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A whole album saves in one run: songs go one after another, a failed song is kept with its
// reason and tried again on request, and a second tap on the same album joins the run.
func TestSaveAllRun(t *testing.T) {
	n := openTestNode(t)
	var calls atomic.Int32
	failFirst := map[string]bool{"bbbbbbbbbbb": true}
	n.saveAll.save = func(ctx context.Context, it SaveAllItem) error {
		calls.Add(1)
		if failFirst[it.Video] {
			delete(failFirst, it.Video)
			return errors.New("sol: source_failed: YouTube refused this song.")
		}
		return nil
	}
	songs := []SaveAllItem{{Video: "aaaaaaaaaaa", Title: "One"}, {Video: "bbbbbbbbbbb", Title: "Two"}, {Video: "ccccccccccc", Title: "Three"},
		{Video: "aaaaaaaaaaa", Title: "One again"}, {Video: "../../etc/x", Title: "Bad"}}
	job, err := n.SaveAll("Fixture Album · Fixture Band", songs)
	if err != nil || job.Total != 3 {
		t.Fatal(job, err)
	}
	wait := func() SaveAllJob {
		for i := 0; i < 200; i++ {
			if j := n.SaveAllJobs(); len(j) == 1 && !j[0].Running {
				return j[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("run didn't finish")
		return SaveAllJob{}
	}
	done := wait()
	if done.Saved != 2 || len(done.Failed) != 1 || done.Failed[0].Title != "Two" || done.Failed[0].Reason != "YouTube refused this song." {
		t.Fatalf("%+v", done)
	}
	if _, err := n.RetrySaveAll(done.ID); err != nil {
		t.Fatal(err)
	}
	again := wait()
	if again.Saved != 1 || len(again.Failed) != 0 || calls.Load() != 4 {
		t.Fatalf("retry: %+v, %d saves", again, calls.Load())
	}
	if _, err := n.SaveAll("x", []SaveAllItem{{Video: "nope"}}); err == nil {
		t.Fatal("saved nothing")
	}
}
