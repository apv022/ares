package node

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStartTimingIsPrivateAndPerSave(t *testing.T) {
	n := openTestNode(t)
	const id = "fixtureAAAA"
	s := new(startNote)
	s.begin(time.Now(), true, downloadStages{Attempt: 1})
	n.songs.streams = map[string]*songJob{id: {note: s}}
	trace := &dlTrace{note: s}
	_, _ = trace.Write([]byte("[debug] Invoking http downloader on \"https://invalid.test/private?token=secret\"\n"))
	s.mark(&s.stages.Bytes)
	first := n.AddStartTime(StartTime{}, id)
	raw, err := json.Marshal(first)
	if err != nil || len(trace.lines) != 0 || strings.Contains(string(raw), "secret") ||
		first.Download == nil || first.Download.Transfer == 0 || first.YTDLP == 0 || !first.Warm {
		t.Fatalf("unexpected start time %s, %v", raw, err)
	}
	// A user playing the saved copy of this ID must not see the earlier
	// helper's elapsed time, even if a stale client supplies one.
	saved := n.AddStartTime(StartTime{Saved: true, YTDLP: 1234, Warm: true, Download: first.Download}, id)
	if saved.YTDLP != 0 || saved.Warm || saved.Download != nil {
		t.Fatal("saved start inherited an acquisition")
	}
	s.mark(&s.stages.Imported)
	n.songs.streams[id] = &songJob{note: new(startNote)}
	if first.Download.Imported != 0 || n.StartTimes()[1].Download.Imported == 0 {
		t.Fatal("timings must follow only their original save and return independent snapshots")
	}
}
