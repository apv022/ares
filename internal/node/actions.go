package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// Action is one operator or listener action. The same table backs the private API (the UI),
// the CLI (over the private admin socket) and Sol actions (`sol do ares.*`), so all three can do
// the same things.
type Action struct {
	Spec sol.ActionSpec
	Fn   func(ctx context.Context, n *Node, c sol.Call) (any, error)
}

func str() *sol.Schema     { return &sol.Schema{Type: "string"} }
func boolean() *sol.Schema { return &sol.Schema{Type: "boolean"} }
func integer() *sol.Schema { return &sol.Schema{Type: "integer"} }
func strs() *sol.Schema    { return &sol.Schema{Type: "array", Items: str()} }
func obj(req []string, p map[string]*sol.Schema) *sol.Schema {
	if p == nil {
		p = map[string]*sol.Schema{}
	}
	return &sol.Schema{Type: "object", Required: req, Properties: p}
}

func act(name, desc, effect string, in *sol.Schema, fn func(context.Context, *Node, sol.Call) (any, error)) Action {
	s := sol.ActionSpec{Name: name, Description: desc, Effect: effect, Input: in}
	if effect == sol.EffectDestructive {
		s.Approval = sol.ApprovalAgents
	}
	return Action{Spec: s, Fn: fn}
}

func queueRefSchema() *sol.Schema {
	return obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str(), "draft": str()})
}

func syncRefSchema() *sol.Schema {
	return obj(nil, map[string]*sol.Schema{"hash": str(), "artist": str(), "track": str()})
}

func decode(c sol.Call, v any) error {
	if err := c.Decode(v); err != nil {
		return sol.Errorf("bad_request", err.Error())
	}
	return nil
}

// Actions is the action table.
var Actions = []Action{
	act("ares.status", "Show this node: mode, artist key, what is published, discovery and index settings.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Status(), nil }),

	// Creator.
	act("ares.profile", "Set the artist profile: name, bio, artwork (a hash from upload), endpoints (onion URLs of the media listener), mirrors and whether indexes may list the catalog (discoverable). Takes effect on the next publish.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"name": str(), "bio": str(), "artwork": str(), "endpoints": strs(), "mirrors": strs(), "discoverable": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in ProfileInput
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if err := n.needCreator(); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_set": in}, nil
			}
			return n.SetProfile(in)
		}),
	act("ares.tracks", "List my tracks (drafts and published).", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			cs := n.CreatorState()
			if cs.Tracks == nil {
				cs.Tracks = []*Track{}
			}
			return cs.Tracks, nil
		}),
	act("ares.track_add", "Add a draft track from audio already uploaded as a Sol blob (PUT /v1/blobs). The audio is checked; the file name sets the default title.", sol.EffectWrite,
		obj([]string{"blob"}, map[string]*sol.Schema{"blob": str(), "name": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Blob, Name string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if err := n.needCreator(); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_add": in.Blob}, nil
			}
			return n.AddTrackFromBlob(ctx, in.Blob, in.Name)
		}),
	act("ares.track_edit", "Edit a track: title, credits [{name, role}], rights, artwork hash, visibility (draft or published). Takes effect on the next publish.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str(), "title": str(), "rights": str(), "artwork": str(),
			"visibility": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"draft"`), json.RawMessage(`"published"`)}},
			"credits":    {Type: "array", Items: obj([]string{"name", "role"}, map[string]*sol.Schema{"name": str(), "role": str()})}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in TrackInput
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_edit": in}, nil
			}
			return n.UpdateTrack(in)
		}),
	act("ares.track_delete", "Delete a track from this device. If it is published it stays public until the next publish.", sol.EffectDestructive,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_delete": in.ID}, nil
			}
			return map[string]any{"deleted": in.ID}, n.DeleteTrack(ctx, in.ID)
		}),
	act("ares.publish", "Sign and publish a new catalog from the published tracks and the profile, and send it to the enabled indexes when it is discoverable.", sol.EffectWrite, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			if err := n.needCreator(); err != nil {
				return nil, err
			}
			return n.Publish(ctx, c.DryRun)
		}),
	act("ares.withdraw", "Sign a withdrawal. scope all (default) stops serving the catalog and tells followers and indexes; scope discovery only asks indexes to delist it.", sol.EffectDestructive,
		obj(nil, map[string]*sol.Schema{"scope": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"all"`), json.RawMessage(`"discovery"`)}}, "reason": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Scope, Reason string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_withdraw": in.Scope}, nil
			}
			return n.Withdraw(ctx, in.Scope, in.Reason)
		}),
	act("ares.links", "Show the public links of what is published (the artist page and each track).", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.ShareLinks(), nil }),
	act("ares.submit", "Send my published record to one index (url) or to every enabled index.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"url": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.Submit(ctx, in.URL)
		}),
	act("ares.onion", "Ask Sol to publish the media listener (or the index listener) as a public onion service. Sol asks you to approve it.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"listener": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"media"`), json.RawMessage(`"index"`)}}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Listener string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.RequestOnion(ctx, in.Listener, c.DryRun)
		}),

	act("ares.onion_status", "Look up this node’s approved Sol media onion address.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.PublicOnionStatus(ctx) }),

	// Listening.
	act("ares.open", "Open an Ares link (an artist page, a track link or an artist key) and show the newest signed catalog. No login and no Sol contact are needed.", sol.EffectRead,
		obj([]string{"link"}, map[string]*sol.Schema{"link": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Link string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			v, pl, err := n.Resolve(ctx, in.Link)
			if err != nil {
				return nil, err
			}
			return artistView(n, v, pl.Track), nil
		}),
	act("ares.follow", "Follow an artist from a link or an artist key. Follows use the artist's signing key, so they survive endpoint moves.", sol.EffectWrite,
		obj([]string{"link"}, map[string]*sol.Schema{"link": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Link string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_follow": in.Link}, nil
			}
			return n.FollowLink(ctx, in.Link)
		}),
	act("ares.unfollow", "Stop following an artist (by artist key).", sol.EffectWrite,
		obj([]string{"artist"}, map[string]*sol.Schema{"artist": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return map[string]any{"unfollowed": in.Artist}, n.Unfollow(in.Artist)
		}),
	act("ares.follows", "List the artists I follow.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			f := n.Follows()
			if f == nil {
				f = []FollowView{}
			}
			return f, nil
		}),
	act("ares.refresh", "Fetch the newest signed catalog for one artist (artist) or for every follow.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{"artist": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if in.Artist == "" {
				return n.RefreshFollows(ctx), nil
			}
			v, err := n.Refresh(ctx, in.Artist)
			if err != nil {
				return nil, err
			}
			return artistView(n, v, ""), nil
		}),
	act("ares.index_search", "Search the music index (MusicBrainz artists, albums and songs; metadata only) with typo tolerance. live also asks MusicBrainz and keeps the answers on this host.", sol.EffectRead,
		obj([]string{"query"}, map[string]*sol.Schema{"query": str(), "live": boolean()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Query string
				Live  bool
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SearchIndex(ctx, in.Query, in.Live && !c.DryRun)
		}),
	act("ares.index_home", "Artists and albums from the music index you opened or played from most recently.", sol.EffectRead,
		obj(nil, nil), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return n.IndexHome(), nil
		}),
	act("ares.index_artist", "An artist page from the music index: details, albums, EPs and singles, and known songs.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.IndexArtist(ctx, in.ID)
		}),
	act("ares.index_album", "An album page from the music index with its track list.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.IndexAlbum(ctx, in.ID)
		}),
	act("ares.index_radio", "Indexed songs to play after one (same artist, then library artists), skipping excluded song IDs. Never fetches audio.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str(), "exclude": {Type: "array", Items: str()}, "limit": integer()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID      string
				Exclude []string
				Limit   int
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if len(in.Exclude) > 500 {
				in.Exclude = in.Exclude[:500]
			}
			return n.IndexRadio(ctx, in.ID, in.Exclude, in.Limit)
		}),
	act("ares.index_play", "Play an index song: find the matching recording with yt-dlp (title, artist and length must agree), save it privately with the index labels, and return the library track. Saved songs play without fetching again.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can fetch audio.")
			}
			return n.PlayIndexSong(ctx, in.ID)
		}),
	act("ares.songs", "Send one explicit Songs query from your host to YouTube Music.", sol.EffectRead,
		obj([]string{"query"}, map[string]*sol.Schema{"query": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Query string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			return n.searchSongs(ctx, in.Query)
		}),
	act("ares.yt_search", "Search YouTube Music for songs, albums and artists.", sol.EffectRead,
		obj([]string{"query"}, map[string]*sol.Schema{"query": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Query string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			q := strings.TrimSpace(in.Query)
			if q == "" || len([]rune(q)) > maxQueryLen {
				return nil, sol.Errorf("bad_request", "Enter a song, album or artist.")
			}
			return n.YTSearch(ctx, q), nil
		}),
	act("ares.yt_uploads", "Search all of YouTube (any upload, not only music the index or YouTube Music knows), or open a pasted YouTube link. Songs played from it are saved under the upload's own title and channel.", sol.EffectRead,
		obj([]string{"query"}, map[string]*sol.Schema{"query": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Query string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			return n.YouTubeUploads(ctx, in.Query)
		}),
	act("ares.song_labels", "Check one saved song's labels. Supply the suggested artist and title together to use them in this library without rewriting the audio.", sol.EffectWrite,
		obj([]string{"track"}, map[string]*sol.Schema{"track": str(), "artist": str(), "title": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Track, Title, Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() {
				return nil, sol.Errorf("forbidden", "Only the listener can review song labels.")
			}
			if c.DryRun {
				in.Artist, in.Title = "", ""
			}
			return n.reviewLabels(in.Track, in.Artist, in.Title)
		}),
	act("ares.song_rename", "Change a saved song's title and artist, in the library and inside its file.", sol.EffectWrite,
		obj([]string{"track", "title"}, map[string]*sol.Schema{"track": str(), "title": str(), "artist": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Track, Title, Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return nil, nil
			}
			return n.RenameSong(ctx, in.Track, in.Title, in.Artist)
		}),
	act("ares.yt_discography", "List every album, EP and single of a YouTube Music artist, newest first (kept for a day).", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			return n.YTMDiscography(ctx, in.ID)
		}),
	act("ares.yt_follow", "Follow or unfollow a YouTube Music artist, on every device. New releases show on Home.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str(), "name": str(), "thumb": str(), "follow": boolean()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID, Name, Thumb string
				Follow          *bool
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return nil, nil
			}
			follow := in.Follow == nil || *in.Follow
			return n.FollowYT(ctx, YTArtist{ID: in.ID, Name: in.Name, Thumb: in.Thumb}, follow)
		}),
	act("ares.yt_follows", "List followed YouTube Music artists and their releases since they were followed.", sol.EffectRead,
		obj(nil, nil), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return map[string]any{"artists": n.YTFollows(), "fresh": n.NewReleases()}, nil
		}),
	act("ares.yt_album", "Open a YouTube Music album: its details and tracks.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			p, err := n.YTAlbumOffered(ctx, in.ID)
			if err != nil {
				return nil, sol.Errorf("unavailable", err.Error())
			}
			return p, nil
		}),
	act("ares.yt_artist", "Open a YouTube Music artist: top songs, albums and singles.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			p, err := n.YTArtistOffered(ctx, in.ID)
			if err != nil {
				return nil, sol.Errorf("unavailable", err.Error())
			}
			return p, nil
		}),
	act("ares.song_radio", "List songs YouTube Music plays after a song (its radio), to keep playing.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{"video": str(), "title": str(), "artist": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Video, Title, Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can request an external search.")
			}
			return n.songRadio(ctx, in.Video, in.Title, in.Artist)
		}),
	act("ares.song_save", "Save a recent Songs result, with its cover art and tags, in the private host library.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str(), "authorized": boolean(), "ahead": boolean(), "recording": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID         string
				Authorized bool   // accepted from older clients; no longer required
				Ahead      bool   // fetched ahead for Up next: a song someone picks goes first
				Recording  string // the index song this result was found for (index_find)
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can approve saving audio.")
			}
			out, err := n.saveSongAs(ctx, in.ID, in.Ahead)
			if err == nil && in.Recording != "" {
				n.linkSavedVideo(in.Recording, in.ID, out["track"])
			}
			return out, err
		}),
	act("ares.save_all", "Save every song of an album, EP, playlist or artist in the private host library, one after another on the host. Songs already saved count at once. Returns the run, which ares.save_runs follows.", sol.EffectWrite,
		obj([]string{"title", "songs"}, map[string]*sol.Schema{"title": str(), "songs": {Type: "array", Items: obj(nil, map[string]*sol.Schema{
			"video": str(), "recording": str(), "title": str(), "artist": str()})}}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Title string
				Songs []SaveAllItem
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can approve saving audio.")
			}
			return n.SaveAll(in.Title, in.Songs)
		}),
	act("ares.save_runs", "Show how far saving whole albums has got: saved, failed with reasons, and the song being saved now.", sol.EffectRead,
		obj(nil, nil), func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.SaveAllJobs(), nil }),
	act("ares.save_retry", "Try a saving run's failed songs again.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can approve saving audio.")
			}
			return n.RetrySaveAll(in.ID)
		}),
	act("ares.save_stop", "Stop a saving run. Songs it saved stay.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can stop saving.")
			}
			n.StopSaveAll(in.ID)
			return map[string]bool{"ok": true}, nil
		}),
	act("ares.index_find", "Find the YouTube upload for an index song with YouTube Music's API (title, artist and length must agree), so it can play while it downloads. Returns the saved track, the video, or nothing.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.FindIndexVideo(ctx, in.ID)
		}),
	act("ares.song_report", "Show what happened on a song's latest download: yt-dlp version, JavaScript runtime, player clients tried and each result. Links and tokens are left out.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SongReport(ctx, in.ID)
		}),
	act("ares.has_songs", "Say which of the given audio hashes this device's library holds, each checked against its file now (the Anchor answers this for your other devices).", sol.EffectRead,
		obj([]string{"hashes"}, map[string]*sol.Schema{"hashes": {Type: "array", Items: str()}}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Hashes []string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() {
				return nil, sol.Errorf("forbidden", "Only your own devices can ask.")
			}
			return n.HasSongs(ctx, in.Hashes)
		}),
	act("ares.yt_artist_find", "Find the YouTube Music artist with a name, for an artist page the music index can't fill.", sol.EffectRead,
		obj([]string{"name"}, map[string]*sol.Schema{"name": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Name string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.FindYTArtist(ctx, in.Name)
		}),
	act("ares.home_listening", "Home's artists and albums from your listening history, newest first, with artist pictures from YouTube Music.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return n.HomeListening(), nil
		}),
	act("ares.sync_status", "Say whether this device shares its library, likes, playlists, history and player with your other devices through Sol Drive, and when each device last changed something.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			// Looking at it is a good moment to pick up what the other devices changed.
			_, _ = n.SyncLibrary(ctx)
			out := n.SyncStatus(ctx)
			out["anchor"] = n.AnchorInfo(ctx)
			return out, nil
		}),
	act("ares.library_share", "Move this device's library into Sol Drive's Ares folder so your other devices share it. Every song is copied and checked first; nothing is deleted.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only you can move the library.")
			}
			return n.ShareLibrary(ctx)
		}),
	act("ares.anchor_open", "Play your Anchor's library on this computer: connect to the Anchor's Ares through Sol and get a page here that shows it.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"back": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Back string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only you can open your Anchor.")
			}
			return n.OpenAnchor(ctx, in.Back)
		}),
	act("ares.offload_targets", "List the devices your songs can be offloaded to (your Anchor first), each with whether it can take them now. Says so when this device's Sol is too old.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return n.OffloadTargets(ctx)
		}),
	act("ares.offload", "Free this device's space: send saved songs (ids, or all when none) to a device (empty for your Anchor). Each song leaves this device only after that device confirms it holds the exact file; songs that can't be confirmed stay, with a reason. Returns the job at once.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"device": str(), "ids": strs()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Device string
				IDs    []string
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only you can offload your songs.")
			}
			return n.Offload(ctx, in.Device, in.IDs)
		}),
	act("ares.bring_back", "Download offloaded songs (ids, or all when none) to this device again.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"ids": strs()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ IDs []string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only you can download your songs.")
			}
			return n.BringBack(ctx, in.IDs)
		}),
	act("ares.offload_job", "Follow an offload or download: with after (the last rev), wait for the next change.", sol.EffectRead,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str(), "after": integer()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID    string
				After uint64
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.OffloadJob(ctx, in.ID, in.After)
		}),
	act("ares.offload_cancel", "Stop offloading or downloading what isn't finished (ids, or all). Finished songs stay as they are.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"ids": strs()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ IDs []string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only you can stop this.")
			}
			return map[string]any{"cancelled": true}, n.CancelOffload(ctx, in.IDs)
		}),
	act("ares.anchor_check", "Ask your Anchor's Ares how many of this device's library songs it holds.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return n.AnchorCheck(ctx)
		}),
	act("ares.song_prepare", "Look up a few recent Songs results ahead, so a tap plays at once; returns the ones ready.", sol.EffectWrite,
		obj([]string{"ids"}, map[string]*sol.Schema{"ids": {Type: "array", Items: str()}, "wait_ms": {Type: "integer"}}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				IDs    []string
				WaitMS int `json:"wait_ms"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can look songs up.")
			}
			wait := time.Duration(min(max(in.WaitMS, 0), 20000)) * time.Millisecond
			return map[string]any{"ready": n.PrepareSongs(ctx, in.IDs, wait)}, nil
		}),
	act("ares.song_stream", "Start saving a recent Songs result and get an address that plays it while it downloads.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}), func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if !c.Caller.Self || c.Caller.IsAgent() || c.DryRun {
				return nil, sol.Errorf("forbidden", "Only the listener can approve saving audio.")
			}
			return n.StreamSong(ctx, in.ID)
		}),
	act("ares.search", "Search the private library and signed catalogs, including optional indexes.", sol.EffectRead,
		obj([]string{"query"}, map[string]*sol.Schema{"query": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Query string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.Search(ctx, in.Query)
		}),
	act("ares.library", "List saved tracks.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Library(), nil }),
	act("ares.playlists", "List this host's private playlists.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Playlists(), nil }),
	act("ares.playlist_save", "Save an ordered queue of Library tracks as a private playlist.", sol.EffectWrite,
		obj([]string{"name", "tracks"}, map[string]*sol.Schema{"name": str(), "tracks": {Type: "array",
			Items: obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str()})}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Name   string
				Tracks []PlaylistTrack
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SavePlaylist(in.Name, in.Tracks, c.DryRun)
		}),
	act("ares.playlist_edit", "Rename or reorder/remove existing entries in a private playlist.", sol.EffectWrite,
		obj([]string{"id", "revision", "name", "tracks"}, map[string]*sol.Schema{"id": str(), "revision": integer(), "name": str(),
			"tracks": {Type: "array", Items: obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str()})}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID, Name string
				Revision uint64
				Tracks   []PlaylistTrack
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.EditPlaylist(in.ID, in.Revision, in.Name, in.Tracks, c.DryRun)
		}),
	act("ares.playlist_append", "Append one saved track to a private playlist revision.", sol.EffectWrite,
		obj([]string{"id", "revision", "artist", "track"}, map[string]*sol.Schema{"id": str(), "revision": integer(), "artist": str(), "track": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				ID, Artist, Track string
				Revision          uint64
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.AppendPlaylistTrack(in.ID, in.Revision, PlaylistTrack{Artist: in.Artist, Track: in.Track}, c.DryRun)
		}),
	act("ares.playlist_remove", "Remove a private playlist without removing its tracks.", sol.EffectWrite,
		obj([]string{"id"}, map[string]*sol.Schema{"id": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return map[string]bool{"removed": !c.DryRun}, n.RemovePlaylist(in.ID, c.DryRun)
		}),
	act("ares.library_import_local", "Add an authorized Studio track to the private Library, without publishing.", sol.EffectWrite,
		obj([]string{"track"}, map[string]*sol.Schema{"track": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Track string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SaveLocalImport(in.Track, c.DryRun)
		}),
	act("ares.library_edit", "Edit private album label and track number of a saved track.", sol.EffectWrite,
		obj([]string{"artist", "track", "album", "track_number"}, map[string]*sol.Schema{
			"artist": str(), "track": str(), "album": str(), "track_number": integer(),
		}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Artist      string `json:"artist"`
				Track       string `json:"track"`
				Album       string `json:"album"`
				TrackNumber int    `json:"track_number"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.EditLibraryMetadata(in.Artist, in.Track, in.Album, in.TrackNumber, c.DryRun)
		}),
	act("ares.save", "Save a track to the library (artist key and track id); offline also downloads and checks it for offline play.", sol.EffectWrite,
		obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str(), "offline": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Artist, Track string
				Offline       bool
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			it, err := n.SaveTrack(in.Artist, in.Track)
			if err != nil || !in.Offline {
				return it, err
			}
			res, err := n.SaveOffline(ctx, in.Artist, in.Track)
			return map[string]any{"saved": it, "offline": res}, err
		}),
	act("ares.unsave", "Remove a track from the library.", sol.EffectWrite,
		obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Artist, Track string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return map[string]any{"removed": in.Track}, n.RemoveTrack(in.Artist, in.Track)
		}),

	// Listening: private to this host, never signed, published or sent to indexes.
	act("ares.like", "Like a track (saving it to the Library first) or remove the like; the saved track stays.", sol.EffectWrite,
		obj([]string{"artist", "track", "liked"}, map[string]*sol.Schema{"artist": str(), "track": str(), "liked": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Artist, Track string
				Liked         bool
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.Like(in.Artist, in.Track, in.Liked, c.DryRun)
		}),
	act("ares.listening", "Show the saved player session (current track, Up next, position, shuffle, repeat, speed) and whether listening history is on.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Listening(), nil }),
	act("ares.session_save", "Save the player session so it can resume on this host. It never starts playback by itself.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"current": queueRefSchema(), "queue": {Type: "array", Items: queueRefSchema()},
			"played": {Type: "array", Items: queueRefSchema()}, "queue_epoch": integer(), "radio": boolean(), "automatic": {Type: "array", Items: boolean()},
			"position_ms": integer(), "shuffle": boolean(),
			"repeat": str(), "speed": {Type: "number"}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in Session
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SaveSession(in, c.DryRun)
		}),
	act("ares.session_handoff", "Show the saved player session with songs named by their audio file's hash, for another of my devices to carry on from.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Handoff(), nil }),
	act("ares.session_take", "Carry on from another of my devices' player session (from ares.session_handoff) if it is newer than this host's. It never starts playback by itself.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"saved": str(), "dev": str(), "name": str(), "current": syncRefSchema(),
			"queue": {Type: "array", Items: syncRefSchema()}, "played": {Type: "array", Items: syncRefSchema()},
			"queue_epoch": integer(), "radio": boolean(), "automatic": {Type: "array", Items: boolean()},
			"position_ms": integer(), "shuffle": boolean(), "repeat": str(), "speed": {Type: "number"}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in sharedSession
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"taken": false}, nil
			}
			return n.TakeHandoff(in)
		}),
	act("ares.accent_set", "Set the accent colour of Ares on every device (#rrggbb, or empty for the default).", sol.EffectWrite,
		obj([]string{"accent"}, map[string]*sol.Schema{"accent": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Accent string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return appearance{Accent: in.Accent}, nil
			}
			return n.SetAccent(in.Accent)
		}),
	act("ares.start_time", "Keep how long a tapped song took to start, as the player measured it (milliseconds from the tap).", sol.EffectWrite,
		obj([]string{"title", "sound_ms"}, map[string]*sol.Schema{"title": str(), "video": str(), "find_ms": integer(), "ready_ms": integer(),
			"sound_ms": integer(), "saved": boolean(), "ahead": boolean(), "nudged": boolean(), "through": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				StartTime
				Video string `json:"video"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return in.StartTime, nil
			}
			return n.AddStartTime(in.StartTime, in.Video), nil
		}),
	act("ares.lookups", "List the last yt-dlp lookups of songs, ahead of a tap or after one, step by step.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Lookups(), nil }),
	act("ares.lyrics_offset", "Move a saved song's timed lyrics earlier (positive ms) or later (negative), from now on; kept with the song.", sol.EffectWrite,
		obj([]string{"track", "ms"}, map[string]*sol.Schema{"track": str(), "ms": {Type: "integer"}}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Track string `json:"track"`
				MS    int64  `json:"ms"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			ms, err := n.SetLyricsOffset(in.Track, in.MS)
			if err != nil {
				return nil, err
			}
			return map[string]any{"offset_ms": ms}, nil
		}),
	act("ares.lyrics_lrclib", "Say, or set with on, whether timed lyrics are looked up on LRCLIB (lrclib.net) for saved songs; it is sent each song's title, artist, album and length.", sol.EffectWrite, obj(nil, map[string]*sol.Schema{"on": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				On *bool `json:"on"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if in.On != nil {
				if err := n.SetLyricsFromLRCLIB(*in.On); err != nil {
					return nil, err
				}
			}
			return map[string]any{"on": n.lyricsFromLRCLIB()}, nil
		}),
	act("ares.catalog_status", "Say whether this Anchor has the music catalog of whole discographies, and how big it is.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.CatalogStatus(), nil }),
	act("ares.start_times", "List how long the last tapped songs took to start, newest first.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.StartTimes(), nil }),
	act("ares.history", "List recent plays on this host, newest first.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{"limit": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Limit int }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.History(in.Limit), nil
		}),
	act("ares.history_add", "Record a play in this host's listening history (ignored when history is off).", sol.EffectWrite,
		obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str(), "draft": str(), "delay_ms": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				QueueRef
				DelayMS int64 `json:"delay_ms"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if in.DelayMS < 0 || in.DelayMS > 24*60*60*1000 {
				return nil, sol.Errorf("bad_request", "invalid playback delay")
			}
			return n.addHistory(in.QueueRef, time.Duration(in.DelayMS)*time.Millisecond, c.DryRun)
		}),
	act("ares.history_set", "Turn listening history on or off (off erases it), or clear it.", sol.EffectWrite,
		obj([]string{"enabled"}, map[string]*sol.Schema{"enabled": boolean(), "clear": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Enabled, Clear bool }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SetHistory(in.Enabled, in.Clear, c.DryRun)
		}),
	act("ares.play_log", "Record how many seconds a track played (private to this host; feeds listening stats). Skipped while history is off or a private session is on.", sol.EffectWrite,
		obj([]string{"artist", "track", "seconds"}, map[string]*sol.Schema{"artist": str(), "track": str(), "draft": str(), "seconds": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Artist, Track, Draft string
				Seconds              int
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.LogPlay(QueueRef{in.Artist, in.Track, in.Draft}, in.Seconds, c.DryRun)
		}),
	act("ares.stats", "Listening stats for a period (week, month, year or all): minutes, top tracks and artists, the listening clock by hour, weekdays, streak, a fingerprint of listening traits, genres from FLAC tags, credited people and library counts. tz_offset_min is minutes east of UTC.", sol.EffectRead,
		obj(nil, map[string]*sol.Schema{"period": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"week"`), json.RawMessage(`"month"`), json.RawMessage(`"year"`), json.RawMessage(`"all"`)}}, "tz_offset_min": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Period      string
				TzOffsetMin int `json:"tz_offset_min"`
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.Stats(ctx, in.Period, in.TzOffsetMin)
		}),
	act("ares.private_session", "Start a private session (nothing is added to history or stats for six hours) or end it.", sol.EffectWrite,
		obj([]string{"on"}, map[string]*sol.Schema{"on": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ On bool }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.SetPrivate(in.On, c.DryRun)
		}),
	act("ares.playlist_make", "Make and save a private playlist from listening: kind on_repeat (most played, 30 days), forgotten (played often, not in 60 days), discover (unplayed tracks related to your listening) or mix (top tracks plus related ones). Picked tracks are saved to the Library. For a hand-picked playlist, use ares.search or ares.stats and then ares.playlist_save.", sol.EffectWrite,
		obj([]string{"kind"}, map[string]*sol.Schema{"kind": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"on_repeat"`), json.RawMessage(`"forgotten"`), json.RawMessage(`"discover"`), json.RawMessage(`"mix"`)}}, "name": str(), "limit": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Kind, Name string
				Limit      int
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.MakePlaylist(ctx, in.Kind, in.Name, in.Limit, c.DryRun)
		}),
	act("ares.radio", "Build a radio queue from a seed track using only signed catalogs this host already knows (shared credits, the same artist, follows and saves). Never fetches.", sol.EffectRead,
		obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str(), "limit": integer()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct {
				Artist, Track string
				Limit         int
			}
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.Radio(in.Artist, in.Track, in.Limit)
		}),
	act("ares.lyrics", "Show lyrics the artist embedded in the track's signed FLAC file, when this host holds a verified copy.", sol.EffectRead,
		queueRefSchema(),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in QueueRef
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			return n.Lyrics(ctx, in.Artist, in.Track, in.Draft)
		}),

	// Library folder: kept copies and imported files. Private host state.
	act("ares.library_folder", "Show the music library folder, the incoming folder, whether played tracks are kept and in which formats.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.LibraryFolderInfo(), nil }),
	act("ares.keep", "Keep a verified copy of a published track in the library folder (Artist/Album/NN Title).", sol.EffectWrite,
		obj([]string{"artist", "track"}, map[string]*sol.Schema{"artist": str(), "track": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Artist, Track string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.Keep(ctx, in.Artist, in.Track, true)
		}),
	act("ares.library_import", "Move audio files from the library's incoming folder into the library, organised by tags or folder names.", sol.EffectWrite, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.ImportIncoming(ctx)
		}),
	act("ares.download", "Run the downloader set up on this machine (yt-dlp command syntax) for one link, saving audio as a private Studio draft.", sol.EffectWrite,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.Download(in.URL)
		}),
	act("ares.download_preview", "Review one operator-provided link or up to 24 playlist entries without downloading audio.", sol.EffectRead,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL string }
			if e := decode(c, &in); e != nil {
				return nil, e
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			v, e := n.PreviewDownload(ctx, in.URL)
			return map[string]any{"results": v}, e
		}),
	act("ares.download_batch", "Queue explicitly selected links as private Studio drafts.", sol.EffectWrite,
		obj([]string{"urls"}, map[string]*sol.Schema{"urls": strs()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URLs []string }
			if e := decode(c, &in); e != nil {
				return nil, e
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.DownloadBatch(in.URLs)
		}),
	act("ares.download_control", "Cancel a private import job or retry a failed or cancelled job.", sol.EffectWrite,
		obj([]string{"id", "action"}, map[string]*sol.Schema{"id": str(), "action": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ ID, Action string }
			if e := decode(c, &in); e != nil {
				return nil, e
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.ControlDownload(in.ID, in.Action)
		}),
	act("ares.downloads", "List recent downloader runs and what they imported.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Jobs(), nil }),
	act("ares.torrent_add", "Hand magnet links (one per line in list) to the local Transmission daemon in a paused state.", sol.EffectWrite,
		obj([]string{"list"}, map[string]*sol.Schema{"list": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ List string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			ok, bad := ParseTorrentList(in.List)
			if c.DryRun {
				return map[string]any{"dry_run": true, "magnets": len(ok), "ignored": bad}, nil
			}
			out, err := n.AddTorrents(ctx, ok, nil)
			if out != nil && len(bad) > 0 {
				out["ignored"] = bad
			}
			return out, err
		}),
	act("ares.torrents", "Show torrents handed to Transmission, with progress, and import completed audio as private Studio drafts.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Torrents(ctx) }),

	act("ares.torrent_control", "Start, pause, explicitly seed, or forget an operator torrent; forget preserves files.", sol.EffectWrite,
		obj([]string{"hash", "action"}, map[string]*sol.Schema{"hash": str(), "action": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Hash, Action string }
			if e := decode(c, &in); e != nil {
				return nil, e
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.ControlTorrent(ctx, in.Hash, in.Action)
		}),

	// Settings.
	act("ares.config", "Show settings (no keys or secrets).", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.Config(), nil }),
	act("ares.set", "Change settings: mode (listener, creator, index, both), discovery, tor_socks, allow_local, allow_clearnet, cache_mb, max_upload_mb, media_addr, index_addr, keep_played, keep_format (any or lossless), torrent_rpc (loopback Transmission URL), torrent_user, torrent_pass, crossfade_s (0-12), gapless, normalize (volume leveling from ReplayGain tags), autoplay (similar tracks when Up next ends), covers (album covers for the music index from the Cover Art Archive).", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"mode": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"listener"`), json.RawMessage(`"creator"`), json.RawMessage(`"index"`), json.RawMessage(`"both"`)}},
			"discovery": boolean(), "tor_socks": str(), "allow_local": boolean(), "allow_clearnet": boolean(),
			"cache_mb": integer(), "max_upload_mb": integer(), "media_addr": str(), "index_addr": str(),
			"keep_played": boolean(), "keep_format": str(), "torrent_rpc": str(), "torrent_user": str(), "torrent_pass": str(),
			"crossfade_s": integer(), "gapless": boolean(), "normalize": boolean(), "autoplay": boolean(), "covers": boolean()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in SettingsInput
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "would_set": in}, nil
			}
			return n.SetSettings(in)
		}),
	act("ares.indexes", "List the indexes Discover searches.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			l := n.Config().Indexes
			if l == nil {
				l = []IndexRef{}
			}
			return l, nil
		}),
	act("ares.index_add", "Add an index for Discover by its link (an onion URL).", sol.EffectWrite,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str(), "name": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL, Name string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.AddIndex(in.URL, in.Name)
		}),
	act("ares.index_remove", "Remove an index from Discover (url, or all to remove every index, defaults included).", sol.EffectWrite,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.RemoveIndex(in.URL)
		}),
	act("ares.index_defaults", "Put back the official default indexes (they are suggestions, not authorities).", sol.EffectWrite, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			if c.DryRun {
				return map[string]any{"dry_run": true, "defaults": defaultIndexes}, nil
			}
			return n.RestoreDefaultIndexes()
		}),
	act("ares.config_export", "Export settings, follows and index list as JSON (no keys).", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.ExportConfig(), nil }),
	act("ares.key_export", "Export the artist signing key. Anyone holding it can publish as you: keep it offline.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) { return n.ExportKey(), nil }),

	// Index operator.
	act("ares.node_info", "Show this node's index: name, counts, rules and peers.", sol.EffectRead, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			return map[string]any{"info": n.index.Info(), "rules": n.index.Rules(), "running": n.Config().index()}, nil
		}),
	act("ares.node_rules", "Set index rules: name, policy (open or allowlist), allow/unallow and deny/undeny an artist key.", sol.EffectWrite,
		obj(nil, map[string]*sol.Schema{"name": str(), "policy": {Type: "string", Enum: []json.RawMessage{json.RawMessage(`"open"`), json.RawMessage(`"allowlist"`)}},
			"allow": str(), "unallow": str(), "deny": str(), "undeny": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in RulesInput
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.index.SetRules(in)
		}),
	act("ares.node_peer_add", "Sync from another index (its URL). Your listing rules still apply to what it sends.", sol.EffectWrite,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str(), "name": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL, Name string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.index.AddPeer(in.URL, in.Name)
		}),
	act("ares.node_peer_remove", "Stop syncing from an index.", sol.EffectWrite,
		obj([]string{"url"}, map[string]*sol.Schema{"url": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ URL string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return map[string]any{"removed": in.URL}, n.index.RemovePeer(in.URL)
		}),
	act("ares.node_sync", "Pull from every peer now.", sol.EffectWrite, obj(nil, nil),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return n.SyncPeers(ctx), nil
		}),
	act("ares.node_delist", "Remove an artist from this index (operator action).", sol.EffectDestructive,
		obj([]string{"artist"}, map[string]*sol.Schema{"artist": str()}),
		func(ctx context.Context, n *Node, c sol.Call) (any, error) {
			var in struct{ Artist string }
			if err := decode(c, &in); err != nil {
				return nil, err
			}
			if c.DryRun {
				return map[string]any{"dry_run": true}, nil
			}
			return map[string]any{"delisted": in.Artist}, n.index.Remove(in.Artist)
		}),
}

func init() {
	for i := range Actions {
		a := &Actions[i]
		if operatorAcquisition(a.Spec.Name) {
			next := a.Fn
			a.Fn = func(ctx context.Context, n *Node, c sol.Call) (any, error) {
				if !c.Caller.Self || c.Caller.IsAgent() {
					return nil, sol.Errorf("forbidden", "only your human node operator can acquire media")
				}
				if err := n.needCreator(); err != nil {
					return nil, err
				}
				return next(ctx, n, c)
			}
		}
		if Actions[i].Spec.Name == "ares.key_export" {
			Actions[i].Spec.OutputSecret = true
			Actions[i].Spec.Approval = sol.ApprovalAlways
		}
	}
}

func operatorAcquisition(name string) bool {
	switch name {
	case "ares.download", "ares.downloads", "ares.download_preview", "ares.download_batch", "ares.download_control", "ares.torrent_add", "ares.torrents", "ares.torrent_control":
		return true
	}
	return false
}

// ActionByName finds an action in the table.
func ActionByName(name string) (Action, bool) {
	for _, a := range Actions {
		if a.Spec.Name == name {
			return a, true
		}
	}
	return Action{}, false
}

// Call runs an action by name (the private API and the admin socket).
func (n *Node) Call(ctx context.Context, name string, args json.RawMessage, dryRun bool) (any, error) {
	a, ok := ActionByName(name)
	if !ok {
		return nil, sol.Errorf("not_found", "no such action "+name)
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if err := a.Spec.Input.Validate(args); err != nil {
		return nil, err
	}
	return a.Fn(ctx, n, sol.Call{Caller: sol.Caller{Self: true}, Args: args, DryRun: dryRun})
}

// Manifest builds the Sol app manifest from the action table.
func Manifest(version string) *sol.Manifest {
	m := &sol.Manifest{ID: "ares", Name: "Ares", Version: version,
		Updates:     &sol.UpdateSource{Method: "github-channel", Format: "sol-app", Repository: "apv022/ares", Publisher: "xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa"},
		Description: "Music you host yourself: publish signed catalogs, play and follow artists, and Discover through independent indexes.",
		Folders:     []sol.FolderAccess{{Path: "Ares", Mode: "write"}}, Exec: "ares", UI: "/", Icon: "icon.svg", Scopes: []string{"feeds", "blobs", "actions", "people", "dial"}, RunsOn: []string{"any"}}
	for _, a := range Actions {
		m.Actions = append(m.Actions, a.Spec)
	}
	for i := range m.Actions {
		if m.Actions[i].Name == "ares.key_export" {
			m.Actions[i].OutputSecret = true
			m.Actions[i].Approval = sol.ApprovalAlways
		}
	}
	return m
}

func (n *Node) needCreator() error {
	if !n.Config().creator() {
		return sol.Errorf("bad_request", "this node is not in creator mode (ares set --mode creator or both)")
	}
	return nil
}

// artistView is a catalog prepared for the UI and CLI.
func artistView(n *Node, v *record.Verified, track string) map[string]any {
	out := map[string]any{"artist": v.Artist, "seq": v.Seq, "type": v.Type, "track": track}
	n.mu.Lock()
	_, following := n.follows[v.Artist]
	n.mu.Unlock()
	out["following"] = following
	if v.Catalog != nil {
		out["catalog"] = v.Catalog
	} else {
		out["withdrawal"] = v.Withdrawal
	}
	return out
}

// SettingsInput changes settings.
type SettingsInput struct {
	Mode          *string `json:"mode,omitempty"`
	Discovery     *bool   `json:"discovery,omitempty"`
	TorSOCKS      *string `json:"tor_socks,omitempty"`
	AllowLocal    *bool   `json:"allow_local,omitempty"`
	AllowClearnet *bool   `json:"allow_clearnet,omitempty"`
	CacheMB       *int    `json:"cache_mb,omitempty"`
	MaxUploadMB   *int    `json:"max_upload_mb,omitempty"`
	MediaAddr     *string `json:"media_addr,omitempty"`
	IndexAddr     *string `json:"index_addr,omitempty"`
	KeepPlayed    *bool   `json:"keep_played,omitempty"`
	KeepFormat    *string `json:"keep_format,omitempty"`
	TorrentRPC    *string `json:"torrent_rpc,omitempty"`
	TorrentUser   *string `json:"torrent_user,omitempty"`
	TorrentPass   *string `json:"torrent_pass,omitempty"`
	CrossfadeS    *int    `json:"crossfade_s,omitempty"`
	Gapless       *bool   `json:"gapless,omitempty"`
	Normalize     *bool   `json:"normalize,omitempty"`
	Autoplay      *bool   `json:"autoplay,omitempty"`
	Covers        *bool   `json:"covers,omitempty"`
}

// SetSettings changes settings. Listener changes apply through the listener manager.
func (n *Node) SetSettings(in SettingsInput) (map[string]any, error) {
	n.mu.Lock()
	c := n.cfg
	if in.Mode != nil {
		if !validMode(*in.Mode) {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "mode is listener, creator, index or both")
		}
		c.Mode = *in.Mode
	}
	if in.Discovery != nil {
		c.Discovery = *in.Discovery
	}
	if in.TorSOCKS != nil {
		if *in.TorSOCKS != "" && !strings.HasPrefix(*in.TorSOCKS, "socks5h://") && !strings.HasPrefix(*in.TorSOCKS, "socks5://") {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "tor_socks is socks5h://host:port")
		}
		c.TorSOCKS = *in.TorSOCKS
	}
	if in.AllowLocal != nil {
		c.AllowLocal = *in.AllowLocal
	}
	if in.AllowClearnet != nil {
		c.AllowClearnet = *in.AllowClearnet
	}
	if in.CacheMB != nil {
		if *in.CacheMB < 16 || *in.CacheMB > 1<<20 {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "cache_mb is 16 to 1048576")
		}
		c.CacheMB = *in.CacheMB
	}
	if in.MaxUploadMB != nil {
		if *in.MaxUploadMB < 1 || int64(*in.MaxUploadMB)<<20 > record.MaxMediaBytes {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "max_upload_mb is 1 to 512")
		}
		c.MaxUploadMB = *in.MaxUploadMB
	}
	if in.CrossfadeS != nil {
		if *in.CrossfadeS < 0 || *in.CrossfadeS > 12 {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "crossfade_s is 0 to 12 seconds")
		}
		c.CrossfadeS = *in.CrossfadeS
	}
	if in.Gapless != nil {
		c.Gapless = *in.Gapless
	}
	if in.Normalize != nil {
		c.Normalize = *in.Normalize
	}
	if in.Autoplay != nil {
		c.Autoplay = *in.Autoplay
	}
	if in.Covers != nil {
		c.NoCovers = !*in.Covers
	}

	if in.KeepPlayed != nil {
		c.KeepPlayed = *in.KeepPlayed
	}
	if in.KeepFormat != nil {
		if *in.KeepFormat != KeepAny && *in.KeepFormat != KeepLossless {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "keep_format is any or lossless")
		}
		c.KeepFormat = *in.KeepFormat
	}
	if in.TorrentRPC != nil {
		u := strings.TrimSpace(*in.TorrentRPC)
		if u != "" {
			if err := checkTorrentRPC(u); err != nil {
				n.mu.Unlock()
				return nil, err
			}
		}
		c.TorrentRPC = u
	}
	if in.TorrentUser != nil {
		c.TorrentUser = *in.TorrentUser
	}
	if in.TorrentPass != nil {
		c.TorrentPass = *in.TorrentPass
	}
	for _, p := range []struct {
		in  *string
		out *string
	}{{in.MediaAddr, &c.MediaAddr}, {in.IndexAddr, &c.IndexAddr}} {
		if p.in == nil {
			continue
		}
		if err := checkLoopbackAddr(*p.in); err != nil {
			n.mu.Unlock()
			return nil, err
		}
		*p.out = *p.in
	}
	n.cfg = c
	err := n.saveConfig()
	n.mu.Unlock()
	if err != nil {
		return nil, err
	}
	n.index.mu.Lock()
	n.index.notifyPeersLocked()
	n.index.mu.Unlock()
	if n.onConfig != nil {
		n.onConfig()
	}
	return map[string]any{"config": n.Config()}, nil
}

// checkLoopbackAddr refuses a public listener address that is not loopback: Sol (or Tor)
// publishes it as an onion; Ares never listens on a public interface itself.
func checkLoopbackAddr(a string) error {
	host, port, ok := strings.Cut(a, ":")
	if !ok || port == "" || !record.IsLoopbackHost(host) {
		return sol.Errorf("bad_request", "listener addresses are loopback host:port (127.0.0.1:8791)")
	}
	return nil
}

// AddIndex adds an index for Discover.
func (n *Node) AddIndex(u, name string) ([]IndexRef, error) {
	nu, err := normalizeIndexURL(u)
	if err != nil {
		return nil, sol.Errorf("bad_request", err.Error())
	}
	if name != "" {
		if err := record.ValidateText("name", name, 1, 60, false); err != nil {
			return nil, sol.Errorf("bad_request", err.Error())
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ix := range n.cfg.Indexes {
		if ix.URL == nu {
			return append([]IndexRef(nil), n.cfg.Indexes...), nil
		}
	}
	if len(n.cfg.Indexes) >= 20 {
		return nil, sol.Errorf("bad_request", "at most 20 indexes")
	}
	n.cfg.Indexes = append(n.cfg.Indexes, IndexRef{URL: nu, Name: name})
	return append([]IndexRef(nil), n.cfg.Indexes...), n.saveConfig()
}

// RemoveIndex removes one index, or every index with "all".
func (n *Node) RemoveIndex(u string) ([]IndexRef, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if u == "all" {
		n.cfg.Indexes = []IndexRef{}
		return n.cfg.Indexes, n.saveConfig()
	}
	nu, _ := normalizeIndexURL(u)
	out := []IndexRef{}
	found := false
	for _, ix := range n.cfg.Indexes {
		if ix.URL == nu || ix.URL == u {
			found = true
			continue
		}
		out = append(out, ix)
	}
	if !found {
		return nil, sol.Errorf("not_found", "no such index")
	}
	n.cfg.Indexes = out
	return out, n.saveConfig()
}

// RestoreDefaultIndexes adds back the defaults that are missing.
func (n *Node) RestoreDefaultIndexes() ([]IndexRef, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, d := range defaultIndexes {
		have := false
		for _, ix := range n.cfg.Indexes {
			have = have || ix.URL == d.URL
		}
		if !have {
			n.cfg.Indexes = append(n.cfg.Indexes, d)
		}
	}
	return append([]IndexRef{}, n.cfg.Indexes...), n.saveConfig()
}

// Status summarises the node.
func (n *Node) Status() map[string]any {
	cfg := n.Config()
	v := n.Served()
	st := map[string]any{"mode": cfg.Mode, "artist": n.ArtistID(), "discovery": cfg.Discovery,
		"indexes": len(cfg.Indexes), "sol": n.sol != nil, "media_addr": cfg.MediaAddr, "index_addr": cfg.IndexAddr,
		"media_listener": cfg.creator(), "index_listener": cfg.index()}
	n.mu.Lock()
	st["follows"] = len(n.follows)
	st["library"] = len(n.library)
	st["tracks"] = len(n.creator.Tracks)
	st["name"] = n.creator.Name
	n.mu.Unlock()
	if v != nil {
		pub := map[string]any{"seq": v.Seq, "type": v.Type}
		if v.Catalog != nil {
			pub["tracks"] = len(v.Catalog.Tracks)
			pub["discoverable"] = v.Catalog.Discoverable
			pub["endpoints"] = v.Catalog.Endpoints
		}
		st["published"] = pub
	}
	if cfg.index() {
		st["index"] = n.index.Info()
	}
	return st
}

// ExportConfig returns settings, follows and indexes (no keys).
func (n *Node) ExportConfig() map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	var follows []string
	for a := range n.follows {
		follows = append(follows, a)
	}
	sort.Strings(follows)
	cfg := n.cfg
	cfg.TorrentPass, cfg.Downloader, cfg.SearchSource, cfg.SearchKey = "", "", "", ""
	return map[string]any{"type": "ares-config", "v": 1, "config": cfg, "follows": follows,
		"index_rules": n.index.Rules()}
}

// ExportKey returns the artist key file contents. Callers must treat the result as a secret.
func (n *Node) ExportKey() map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	b, _ := os.ReadFile(n.keyPath())
	var kf keyFile
	_ = json.Unmarshal(b, &kf)
	return map[string]any{"type": kf.Type, "v": kf.V, "artist": kf.Artist, "seed": kf.Seed}
}

// ExportKeyTo writes the artist key to a new file (0600), refusing to overwrite.
func (n *Node) ExportKeyTo(path string) (map[string]any, error) {
	if path == "" {
		return nil, sol.Errorf("bad_request", "give a file path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	k := n.key
	n.mu.Unlock()
	if err := n.writeKey(abs, k, true); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, sol.Errorf("conflict", "that file exists; Ares never overwrites a key file")
		}
		return nil, err
	}
	return map[string]any{"artist": k.ID(), "path": abs, "mode": "0600"}, nil
}

// ImportKey replaces the artist key from a key file. Refused once something is published
// unless force is set, because followers follow the old key.
func (n *Node) ImportKey(path string, force bool) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	k, err := parseKeyFile(b)
	if err != nil {
		return nil, sol.Errorf("bad_request", err.Error())
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.creator.Published) > 0 && k.ID() != n.key.ID() && !force {
		return nil, sol.Errorf("conflict", "you already published with another key; followers follow that key (pass --force to replace it)")
	}
	if err := n.writeKey(n.keyPath(), k, false); err != nil {
		return nil, err
	}
	if k.ID() != n.key.ID() {
		n.creator.Published, n.creator.Seq, n.creator.Listed = nil, 0, false
		n.hosted = nil
		_ = n.saveCreator()
	}
	n.key = k
	return map[string]any{"artist": k.ID()}, nil
}
