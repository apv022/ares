package node

import (
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// PlaylistTrack is a stable reference to a saved Library entry.
type PlaylistTrack struct {
	Artist string `json:"artist"`
	Track  string `json:"track"`
}

// Playlist is private host state and never part of a catalog.
type Playlist struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Tracks   []PlaylistTrack `json:"tracks"`
	Revision uint64          `json:"revision"`
	// Updated is when this playlist last changed on any device; the newest version wins.
	Updated time.Time `json:"updated,omitzero"`
}

// Playlists returns snapshots of this host's private playlists.
func (n *Node) Playlists() []Playlist {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]Playlist, len(n.playlists))
	for i, p := range n.playlists {
		p.Tracks = append([]PlaylistTrack(nil), p.Tracks...)
		out[i] = p
	}
	return out
}

// SavePlaylist creates a bounded playlist in queue order, preserving repetitions.
func (n *Node) SavePlaylist(name string, refs []PlaylistTrack, dry bool) (Playlist, error) {
	if err := record.ValidateText("playlist name", name, 1, 80, false); err != nil {
		return Playlist{}, sol.Errorf("bad_request", err.Error())
	}
	if len(refs) < 1 || len(refs) > 100 {
		return Playlist{}, sol.Errorf("bad_request", "a playlist must have 1 to 100 tracks")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.playlists) >= 50 {
		return Playlist{}, sol.Errorf("bad_request", "this host allows up to 50 playlists")
	}
	saved := n.savedRefsLocked()
	for _, ref := range refs {
		if !saved[ref] {
			return Playlist{}, sol.Errorf("bad_request", "save every queued track to Library before making a playlist")
		}
	}
	p := Playlist{Name: strings.TrimSpace(name), Tracks: append([]PlaylistTrack(nil), refs...)}
	if dry {
		return p, nil
	}
	p.ID, p.Revision, p.Updated = record.NewTrackID(), 1, n.now().UTC()
	n.playlists = append(n.playlists, p)
	if err := store.SaveJSON(n.path("playlists.json"), n.playlists); err != nil {
		n.playlists = n.playlists[:len(n.playlists)-1]
		return Playlist{}, err
	}
	n.sharePlaylistLocked(p, false)
	return p, nil
}

// EditPlaylist renames, removes or reorders existing entries atomically.
func (n *Node) EditPlaylist(id string, rev uint64, name string, refs []PlaylistTrack, dry bool) (Playlist, error) {
	if err := record.ValidateText("playlist name", name, 1, 80, false); err != nil {
		return Playlist{}, sol.Errorf("bad_request", err.Error())
	}
	if len(refs) > 100 {
		return Playlist{}, sol.Errorf("bad_request", "at most 100 tracks")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, old := range n.playlists {
		if old.ID != id {
			continue
		}
		if old.Revision != rev || rev >= 1<<53-1 {
			return Playlist{}, sol.Errorf("conflict", "playlist changed; reopen it before editing")
		}
		counts := make(map[PlaylistTrack]int, len(old.Tracks))
		for _, t := range old.Tracks {
			counts[t]++
		}
		for _, t := range refs {
			if counts[t] == 0 {
				return Playlist{}, sol.Errorf("bad_request", "editing cannot add or duplicate tracks")
			}
			counts[t]--
		}
		next := old
		next.Name = strings.TrimSpace(name)
		next.Tracks = append([]PlaylistTrack{}, refs...)
		next.Revision++
		next.Updated = n.now().UTC()
		if dry {
			return next, nil
		}
		n.playlists[i] = next
		if err := store.SaveJSON(n.path("playlists.json"), n.playlists); err != nil {
			n.playlists[i] = old
			return Playlist{}, err
		}
		n.sharePlaylistLocked(next, false)
		return next, nil
	}
	return Playlist{}, sol.Errorf("not_found", "no such playlist")
}

// AppendPlaylistTrack adds a saved Library entry to a specific private revision.
func (n *Node) AppendPlaylistTrack(id string, rev uint64, ref PlaylistTrack, dry bool) (Playlist, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, old := range n.playlists {
		if old.ID != id {
			continue
		}
		if old.Revision != rev || rev >= 1<<53-1 {
			return Playlist{}, sol.Errorf("conflict", "playlist changed; refresh it before adding")
		}
		if len(old.Tracks) >= 100 {
			return Playlist{}, sol.Errorf("bad_request", "playlist already has 100 entries")
		}
		if !n.savedRefsLocked()[ref] {
			return Playlist{}, sol.Errorf("not_found", "track is not saved in your Library")
		}
		next := old
		next.Tracks = append(append([]PlaylistTrack{}, old.Tracks...), ref)
		next.Revision++
		next.Updated = n.now().UTC()
		if dry {
			return next, nil
		}
		n.playlists[i] = next
		if err := store.SaveJSON(n.path("playlists.json"), n.playlists); err != nil {
			n.playlists[i] = old
			return Playlist{}, err
		}
		n.sharePlaylistLocked(next, false)
		return next, nil
	}
	return Playlist{}, sol.Errorf("not_found", "no such playlist")
}

// RemovePlaylist removes only the playlist, not any library entry or media.
func (n *Node) RemovePlaylist(id string, dry bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, p := range n.playlists {
		if p.ID != id {
			continue
		}
		if dry {
			return nil
		}
		next := append([]Playlist(nil), n.playlists[:i]...)
		next = append(next, n.playlists[i+1:]...)
		if err := store.SaveJSON(n.path("playlists.json"), next); err != nil {
			return err
		}
		n.playlists = next
		n.sharePlaylistLocked(Playlist{ID: p.ID, Name: p.Name}, true)
		return nil
	}
	return sol.Errorf("not_found", "no such playlist")
}

// savedRefsLocked is every Library reference a playlist may hold: saved tracks and imported
// files. Callers hold n.mu.
func (n *Node) savedRefsLocked() map[PlaylistTrack]bool {
	saved := make(map[PlaylistTrack]bool, len(n.library))
	for _, t := range n.library {
		saved[PlaylistTrack{t.Artist, t.Track}] = true
	}
	if n.lib != nil {
		n.lib.mu.Lock()
		for _, lt := range n.lib.local {
			saved[PlaylistTrack{n.key.ID(), lt.ID}] = true
		}
		n.lib.mu.Unlock()
	}
	return saved
}
