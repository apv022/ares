package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/sol/sdk/go/sol"
)

// Offload: freeing this device's space by keeping songs on the Anchor or another laptop.
//
// Sol does the work (sdk offload.go): it copies each file to the chosen device, which reads
// it back, compares its hash and promises to keep it; only then is the copy here freed. A
// file that can't be confirmed, or that changed meanwhile, stays, with a reason. An
// offloaded song stays in the library (cover, likes, playlists) and plays from the device
// that keeps it (serveFromDevices); "Download" brings it back.
//
// Nothing here deletes a file: Sol frees a copy only after the confirmation, and only for
// songs the person picked. A device whose Sol is too old has no offload (the call answers
// not_found), and Ares says so instead of offering it.

// offloadPaths maps songs to their paths in the synced folder ("Ares/Music/Artist/...").
func (n *Node) offloadPaths(ids []string) ([]string, map[string]string, error) {
	root := os.Getenv("SOL_FILES")
	lib := n.LibraryDir()
	rel, err := filepath.Rel(root, lib)
	if n.sol == nil || !filepath.IsAbs(root) || err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, nil, sol.Errorf("not_configured", "Offloading works for songs in Sol Drive. Share this library through Sol Drive first (Settings).")
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var paths []string
	titles := map[string]string{}
	for _, lt := range n.Locals() {
		if len(ids) > 0 && !want[lt.ID] {
			continue
		}
		p := filepath.ToSlash(filepath.Join(rel, lt.Path))
		paths = append(paths, p)
		titles[p] = lt.Title
	}
	if len(paths) == 0 {
		return nil, nil, sol.Errorf("not_found", "No saved songs to offload.")
	}
	return paths, titles, nil
}

// offloadErr turns Sol's answers into plain sentences.
func offloadErr(err error) error {
	var ap *sol.ApprovalNeeded
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ap):
		return sol.Errorf("approval", "Sol asks you to allow this in its Inbox first. Open Sol and approve it, then try again.")
	case errors.Is(err, sol.ErrNotFound):
		return sol.Errorf("old_sol", "Offloading needs a newer Sol on this device. Update Sol, then try again. Everything else keeps working.")
	}
	return err
}

// OffloadTargets lists the devices songs can go to, the Anchor first, each with whether it
// can take them now.
func (n *Node) OffloadTargets(ctx context.Context) (map[string]any, error) {
	if n.sol == nil {
		return map[string]any{"available": false, "reason": "Offloading needs Ares running in Sol."}, nil
	}
	devs, err := sol.OffloadDevices(ctx, n.sol)
	if err != nil {
		var e *sol.Error
		if errors.As(offloadErr(err), &e) && e.Code == "old_sol" {
			return map[string]any{"available": false, "reason": e.Message}, nil
		}
		return nil, offloadErr(err)
	}
	if devs == nil {
		devs = []sol.OffloadDevice{}
	}
	return map[string]any{"available": true, "devices": devs}, nil
}

// Offload starts sending songs (all saved songs when ids is empty) to a device ("" for the
// Anchor) and returns the job at once.
func (n *Node) Offload(ctx context.Context, device string, ids []string) (map[string]any, error) {
	paths, titles, err := n.offloadPaths(ids)
	if err != nil {
		return nil, err
	}
	job, err := sol.OffloadFiles(ctx, n.sol, device, paths...)
	if err != nil {
		return nil, offloadErr(err)
	}
	return n.jobView(job, titles), nil
}

// BringBack downloads offloaded songs to this device again.
func (n *Node) BringBack(ctx context.Context, ids []string) (map[string]any, error) {
	paths, titles, err := n.offloadPaths(ids)
	if err != nil {
		return nil, err
	}
	job, err := sol.BringBackFiles(ctx, n.sol, paths...)
	if err != nil {
		return nil, offloadErr(err)
	}
	return n.jobView(job, titles), nil
}

// OffloadJob follows a job; with after, it waits for the next change (Sol answers within
// about 25 seconds).
func (n *Node) OffloadJob(ctx context.Context, id string, after uint64) (map[string]any, error) {
	if n.sol == nil {
		return nil, sol.Errorf("not_configured", "Offloading needs Ares running in Sol.")
	}
	job, err := sol.OffloadStatus(ctx, n.sol, id, after)
	if err != nil {
		return nil, offloadErr(err)
	}
	_, titles, _ := n.offloadPaths(nil)
	return n.jobView(job, titles), nil
}

// CancelOffload stops what isn't finished; finished songs stay as they are.
func (n *Node) CancelOffload(ctx context.Context, ids []string) error {
	paths, _, err := n.offloadPaths(ids)
	if err != nil {
		return err
	}
	return offloadErr(sol.CancelOffload(ctx, n.sol, paths...))
}

// jobView is a job with each file named by its song.
func (n *Node) jobView(j sol.OffloadJob, titles map[string]string) map[string]any {
	type item struct {
		Title   string `json:"title"`
		State   string `json:"state"`
		Reason  string `json:"reason,omitempty"`
		Message string `json:"message,omitempty"`
		Size    int64  `json:"size"`
		Have    int64  `json:"have,omitempty"`
	}
	items := []item{}
	for _, it := range j.Items {
		t := titles[it.Path]
		if t == "" {
			t = strings.TrimSuffix(filepath.Base(it.Path), filepath.Ext(it.Path))
		}
		items = append(items, item{Title: t, State: it.State, Reason: it.Reason, Message: it.Message, Size: it.Size, Have: it.Have})
	}
	return map[string]any{"id": j.ID, "kind": j.Kind, "device": j.DeviceName, "state": j.State, "rev": j.Rev, "finished": j.Finished(),
		"files": j.Files, "done": j.Done, "kept": j.Kept, "bytes": j.Bytes, "done_bytes": j.DoneBytes, "freed": j.Freed,
		"items": items, "message": j.Message}
}

// onDevice reports whether a saved song's file is on this device (false once offloaded).
func (n *Node) onDevice(lt LocalTrack) bool {
	info, err := os.Lstat(filepath.Join(n.LibraryDir(), lt.Path))
	return err == nil && info.Mode().IsRegular() && info.Size() == lt.Size
}
