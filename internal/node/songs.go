package node

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// One foreground user operation. No persisted query, public record or background sync.
// The embedded mutex serialises downloads. Searches take their own lock, so a song
// can be saved while the next search runs; om guards offered.
type songSession struct {
	sync.Mutex
	search     sync.Mutex
	om         sync.Mutex
	offered    map[string]offer
	jm         sync.Mutex
	slots      chan struct{}       // download places (see takeSlot)
	jobs       map[string]*songJob // downloads running now
	streams    map[string]*songJob // recent downloads a player may still be reading
	rm         sync.Mutex
	reports    map[string]*downloadReport // download details, by video id
	lastReport string
}

// offer is a result the host showed: until when it may be saved, and its labels, so a
// second upload of a song already in the library is not saved twice.
type offer struct {
	until         time.Time
	title, artist string
	album         string // the album YouTube Music listed, when it did
	durationMS    int64  // the length YouTube Music listed, when it did
	cover         string // the album cover, for a song offered from an album page
	upload        bool   // from the YouTube pill: saved under the upload's own name (uploads.go)
}

type song struct {
	Subtitle   string `json:"subtitle,omitempty"`
	Repaired   bool   `json:"repaired,omitempty"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist,omitempty"`
	ArtistID   string `json:"artist_id,omitempty"`
	Album      string `json:"album,omitempty"`
	AlbumID    string `json:"album_id,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Thumb      string `json:"thumb,omitempty"`
	VideoType  string `json:"video_type,omitempty"`
	// cover is the album's cover when the song came from an album page.
	cover string
}

func songOf(y YTSong) song {
	return song{ID: y.ID, Title: clip(y.Title, 200), Artist: clip(y.Artist, 120), ArtistID: y.ArtistID, Album: clip(y.Album, 200),
		AlbumID: y.AlbumID, DurationMS: y.DurationMS, Thumb: y.Thumb, VideoType: y.VideoType}
}

// offerSongs remembers results the host showed, so they can be saved later.
func (n *Node) offerSongs(list []song) {
	now := n.now()
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]offer)
	}
	for _, s := range list {
		n.songs.offered[s.ID] = offer{until: now.Add(24 * time.Hour), title: s.Title, artist: s.Artist, album: s.Album, durationMS: s.DurationMS, cover: s.cover}
	}
}

// ytmSongs turns YouTube Music API results into offered songs.
func (n *Node) ytmSongs(list []YTSong) []song {
	out := make([]song, 0, len(list))
	for _, y := range list {
		out = append(out, songOf(y))
	}
	n.offerSongs(out)
	return out
}

var songID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func (n *Node) songTool(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return n.songToolTrace(ctx, dir, nil, args...)
}

// songToolTrace runs the bundled yt-dlp. With trace set, yt-dlp runs verbose and the lines
// worth showing a person (versions, JavaScript runtime, player clients, formats, warnings,
// errors) go into it with links and tokens removed (see dltrace.go).
func (n *Node) songToolTrace(ctx context.Context, dir string, trace *dlTrace, args ...string) ([]byte, error) {
	if n.bundled == "" {
		return nil, sol.Errorf("not_configured", "Playing songs needs a Linux x86-64 host with the bundled audio helper.")
	}
	proxy, closeProxy, err := netx.OpenImportProxy(ctx, record.NewTrackID(), fixtureMediaURL != "")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host network unavailable.")
	}
	defer closeProxy()
	base := []string{
		// A private cache: YouTube's player script and its solved challenges, kept between
		// songs instead of fetched and solved again for each (starttime.go).
		"--ignore-config", "--no-plugin-dirs", "--cache-dir", n.ytCacheDir(),
		// Phones drop connections now and then: retry a few times before giving up.
		"--fixup", "never", "--proxy", proxy, "--retries", "3", "--extractor-retries", "2", "--fragment-retries", "3",
		"--retry-sleep", "1", "--socket-timeout", "15",
	}
	// YouTube's audio links sit behind JavaScript challenges. With QuickJS bundled (the
	// phone), yt-dlp solves them and can use its usual player clients; without a runtime it
	// is limited to one client whose links YouTube now often refuses.
	base = append(base, n.jsRuntimeArgs()...) // a faster runtime than QuickJS when the host has one (fastjs.go)
	if trace != nil {
		base = append(base, "--verbose")
	} else {
		base = append(base, "--no-warnings")
	}
	cmd := n.audioCommand(ctx, n.bundled, append(base, args...)...)
	buf := limitedWriter{max: 4 << 20}
	var errs io.Writer = &limitedWriter{max: 16 << 10}
	if trace != nil {
		errs = trace
	}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, n.importEnvironment(dir, proxy), &buf, errs, 2*time.Second
	// A cancelled lookup for a previous queue can leave a child holding
	// the log pipe open. Release the preparation slot promptly. WaitDelay
	// starts on cancellation or process exit, never during the lookup.
	if trace != nil && slices.Contains(args, "--skip-download") {
		cmd.WaitDelay = 350 * time.Millisecond
	}
	err = cmd.Start()
	if err == nil {
		if trace != nil && trace.note != nil {
			trace.note.mark(&trace.note.stages.Spawn)
		}
		err = cmd.Wait()
	}
	var stderr []byte
	if trace != nil {
		stderr = trace.errorLines()
	} else {
		stderr = errs.(*limitedWriter).Bytes()
	}
	if ctx.Err() != nil {
		return nil, sol.Errorf("source_failed", "YouTube timed out. Try again.")
	}
	if err != nil || buf.Len() >= buf.max {
		if why := plainNetError(stderr); why != "" {
			return nil, sol.Errorf("source_failed", why)
		}
		if why := ytError(stderr); why != "" {
			return nil, sol.Errorf("source_failed", "YouTube said: "+why)
		}
		return nil, sol.Errorf("source_failed", "This song isn’t available to download from YouTube. Try Open in YouTube.")
	}
	return buf.Bytes(), nil
}

func (n *Node) searchSongs(ctx context.Context, q string) ([]song, error) {
	q = strings.TrimSpace(q)
	if q == "" || record.ValidateText("query", q, 1, maxQueryLen, false) != nil {
		return nil, sol.Errorf("bad_request", "Enter a song or artist.")
	}
	// YouTube Music's own API first: it gives artist, album, length and cover with each
	// song. yt-dlp's search, which gives titles only, is the fallback.
	if list, err := n.YTMSearchSongs(ctx, q); err == nil && len(list) > 0 {
		if len(list) > 20 {
			list = list[:20]
		}
		return n.ytmSongs(list), nil
	}
	n.songs.search.Lock()
	defer n.songs.search.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".songs-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", "20", "--", "https://music.youtube.com/search?q="+url.QueryEscape(q)+"#songs")
	if err != nil {
		return nil, err
	}
	var page struct {
		Entries []ytEntry
	}
	if json.Unmarshal(data, &page) != nil || page.Entries == nil {
		return nil, sol.Errorf("source_failed", "No valid Songs response.")
	}
	now := n.now()
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	for id, o := range n.songs.offered {
		if !now.Before(o.until) {
			delete(n.songs.offered, id)
		}
	}
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]offer)
	}
	seen := map[string]bool{}
	out := []song{}
	for _, e := range page.Entries {
		title := clip(firstSet(e.Track, e.Title), 200)
		if !songID.MatchString(e.ID) || seen[e.ID] || title == "" {
			continue
		}
		seen[e.ID] = true
		artist := clip(e.artist(), 120)
		n.songs.offered[e.ID] = offer{until: now.Add(24 * time.Hour), title: title, artist: artist} // a queue built from results can play much later
		out = append(out, song{ID: e.ID, Title: title, Artist: artist})
		if len(out) == 20 {
			break
		}
	}
	return out, nil
}

// saveSong saves a recent result in the library and returns its track. A download of the
// same song already running (started to play it while it downloads) is joined, not
// repeated; the download goes on if the caller stops waiting.
func (n *Node) saveSong(ctx context.Context, id string) (map[string]string, error) {
	return n.saveSongAs(ctx, id, false)
}

// saveSongAs saves a song; ahead marks one fetched ahead for Up next, which a song someone
// picks puts off (see songJobFor).
func (n *Node) saveSongAs(ctx context.Context, id string, ahead bool) (map[string]string, error) {
	if !songID.MatchString(id) {
		return nil, sol.Errorf("bad_request", "Not a Songs result.")
	}
	if !ahead {
		n.tapPriority(id)
	}
	j := n.songJobFor(id, ahead)
	select {
	case <-j.done:
		return j.res, j.err
	case <-ctx.Done():
		return nil, sol.Errorf("source_failed", "YouTube timed out. Try again.")
	}
}

// downloadSong is one song's download and import, run by its job. watch, if set, is
// called with the folder yt-dlp writes into as each try starts, and its stop when it ends.
// ahead reports whether the song is only fetched ahead for Up next.
//
// Up to two songs download at once, so the song you tap starts while the one you left
// finishes; a song fetched ahead waits until nothing else is downloading. Checking the
// library and importing take the songs lock, briefly, one song at a time.
func (n *Node) downloadSong(ctx context.Context, id string, ahead func() bool, watch songWatch) (map[string]string, error) {
	release, err := n.takeSlot(ctx, ahead)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := n.waitSongs(ctx); err != nil {
		return nil, err
	}
	locked := true
	defer func() {
		if locked {
			n.songs.Unlock()
		}
	}()
	n.songs.om.Lock()
	offered := n.songs.offered[id]
	n.songs.om.Unlock()
	if !n.now().Before(offered.until) {
		return nil, sol.Errorf("forbidden", "Search again before saving a song.")
	}
	source := "youtube:" + id
	result := func(track string) map[string]string { return map[string]string{"artist": n.ArtistID(), "track": track} }
	for _, l := range n.Locals() {
		if l.Source != source {
			continue
		}
		f, _, err := n.openLocal(l.Hash)
		if err == nil {
			h := sha256.New()
			size, e := io.Copy(h, io.LimitReader(f, l.Size+1))
			f.Close()
			if e == nil && size == l.Size && record.HashBytes(h.Sum(nil)) == l.Hash {
				return result(l.ID), nil
			}
		}
		return nil, sol.Errorf("conflict", "Saved audio changed. Check the host library before importing again.")
	}
	// The same song from another upload (an official video, a Topic track) is one song:
	// play the copy already saved instead of keeping two.
	// A different length is a different version (a music video against the album track),
	// and stays a song of its own. The copy found remembers this YouTube song, so its heart
	// and the playing mark follow it (see LocalTrack.Aliases).
	baseTitle, _ := movementTitle(offered.title)
	n.dropWrongAliases(source, baseTitle, offered.album)
	if l, ok := n.localSong(baseTitle, offered.artist, offered.album, offered.durationMS); ok && !offered.upload {
		n.addAlias(l, source)
		return result(l), nil
	}
	// A phone on a slow connection needs a while for a long song, and a refused link is
	// tried again (see ytDownload).
	n.songs.Unlock()
	locked = false
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".song-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.ytDownload(ctx, dir, id, offered.upload, watch)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(data)) != id {
		return nil, sol.Errorf("source_failed", "Source identity changed. Nothing imported.")
	}
	if offered.upload {
		uploadLabels(dir, offered)
	} else {
		fillLabels(dir, offered.title, offered.artist)
	}
	if offered.cover != "" {
		n.useAlbumCover(ctx, dir, offered.cover)
	}
	lyrics := n.tagDownloaded(ctx, dir, source) // labels, cover and lyrics inside the file (filetags.go)
	if err := n.waitSongs(ctx); err != nil {
		return nil, err
	}
	locked = true
	track, err := n.importDownloaded(ctx, dir, source, lyrics)
	if err != nil {
		return nil, err
	}
	if offered.upload {
		n.markUpload(track)
	}
	return result(track), nil
}

// useAlbumCover replaces the picture yt-dlp saved (for a music video, a still from it)
// with the album's cover, for a song saved from an album page. If the cover can't be
// fetched, yt-dlp's picture stays.
func (n *Node) useAlbumCover(ctx context.Context, dir, cover string) {
	// The cover as YouTube Music has it, 1000 px: the saved file gets it whole and sharp (a
	// 400 px list copy looked soft in the full player).
	data, err := n.ytPicture(ctx, bigCover(cover))
	if err != nil {
		if data, err = n.YTThumb(ctx, cover); err != nil {
			n.logf("ares: album cover: %v", err)
			return
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".jpg", ".jpeg", ".png", ".webp":
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "cover.jpg"), data, 0o600)
}

// fillLabels gives a download whose info names no artist (a plain video rather than a
// music track) the title and artist YouTube Music showed for it. Some
// metadata parsers split the display title into artist and track. Only
// undo that split when the listing and album credit independently agree.
func fillLabels(dir, title, artist string) {
	if title == "" || artist == "" {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".info.json") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) > 8<<20 {
			return nil
		}
		var info sidecarInfo
		var all map[string]any
		if json.Unmarshal(raw, &info) != nil || json.Unmarshal(raw, &all) != nil {
			return nil
		}
		base, sub := movementTitle(title)
		track, a, _, _ := info.labels()
		if fullBase, fullSub := movementTitle(info.Title); sub == "" && fullBase == title {
			sub = fullSub
		}
		// The radio listing itself identifies the artist even when
		// the downloader supplied no album credit.
		if sub != "" && (a == "" || strings.EqualFold(a, artist) || splitMovement(base, sub, a, track)) {
			all["ares_subtitle"] = sub
			all["track"], all["artist"] = base, artist
		} else {
			if a != "" && (!strings.EqualFold(info.albumArtist(), artist) || info.Title != title || !splitPair(title, a, track)) {
				return nil
			}
			all["track"], all["artist"] = title, artist
		}
		if b, err := json.Marshal(all); err == nil {
			_ = os.WriteFile(p, b, 0o600)
		}
		return nil
	})
}

// fixtureMediaURL is set only in Android CI's build (with -ldflags -X): songs then download
// from a local test server as plain files, through the same yt-dlp, import and player.
var fixtureMediaURL string

// ytDownload saves one YouTube song's audio, cover and info into dir and returns what
// yt-dlp printed (the id). YouTube sometimes refuses an audio link (HTTP 403); yt-dlp's
// own retries reuse that link, so a refusal is tried again with a fresh lookup, then with
// another player client. With QuickJS bundled, yt-dlp uses its usual clients; the last
// try uses clients that ask for no proof-of-origin token in yt-dlp 2026.12.12.
func (n *Node) ytDownload(ctx context.Context, dir, id string, upload bool, watch songWatch) ([]byte, error) {
	// The last try uses other clients that need no proof-of-origin token: tv_downgraded
	// (with the JavaScript runtime) and ios_producer.
	last := "youtube:player_client=ios_producer"
	if n.jsRuntime != "" {
		last = "youtube:player_client=tv_downgraded,ios_producer"
	}
	attempts := [][]string{nil, nil, {"--extractor-args", last}}
	// A song looked up ahead (prepare.go) downloads from its details without a second
	// lookup; if YouTube refuses that address, the next try looks it up as usual.
	joining := time.Now()
	n.waitPrepared(ctx, id, prepareTapWait) // tapped while its lookup ran: that's further on
	joined := time.Since(joining).Milliseconds()
	info := n.usePrepared(id, dir)
	report := n.newDownloadReport(id)
	var err error
	for i, extra := range attempts {
		if i > 0 {
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
		args := append([]string{"--no-playlist", "--no-simulate", "--no-progress", "--print", "after_move:%(id)s"}, extra...)
		link := "https://music.youtube.com/watch?v=" + id
		if upload {
			link = "https://www.youtube.com/watch?v=" + id // any video, not only music
		}
		if fixtureMediaURL != "" {
			link = fixtureMediaURL + id + ".m4a"
		}
		out := audioOutputArgs(n.Config().KeepFormat, dir, link)
		if i == 0 && info != "" {
			out = append(out[:len(out)-2:len(out)-2], "--load-info-json", info)
		}
		args = append(args, out...)
		var data []byte
		trace := report.try(i+1, extra)
		var stop func(bool)
		if watch != nil {
			stages := downloadStages{Attempt: i + 1}
			if i == 0 {
				stages.Reused, stages.Join = info != "", joined
			}
			stop = watch(dir, trace, stages)
		}
		began := time.Now()
		data, err = n.songToolTrace(ctx, dir, trace, args...)
		if stop != nil {
			stop(err == nil && strings.TrimSpace(string(data)) == id)
		}
		report.result(trace, err)
		// Each try's steps, timed, for Settings > How fast songs start.
		n.songs.om.Lock()
		title := n.songs.offered[id].title
		n.songs.om.Unlock()
		note := LookupNote{At: n.now().UTC(), Video: id, Title: title, Kind: "tap", MS: time.Since(began).Milliseconds(), Steps: trace.lines}
		if i == 0 && info != "" {
			note.Kind = "tap, from the lookup ahead"
		}
		if err != nil {
			note.Error = err.Error()
		}
		n.noteLookup(note)
		if err == nil || ctx.Err() != nil || !refusedLink(err) {
			return data, err
		}
		n.logf("ares: YouTube refused %s (try %d): %v", id, i+1, err)
	}
	return nil, err
}

// refusedLink says whether yt-dlp failed because YouTube turned down the audio link or
// offered no usable format, which another lookup or client may get past.
func refusedLink(err error) bool {
	m := err.Error()
	return strings.Contains(m, "403") || strings.Contains(m, "Forbidden") || strings.Contains(m, "Requested format is not available") ||
		strings.Contains(m, "unable to download video data") || strings.Contains(m, "available to download from YouTube")
}

// importDownloaded imports the one song yt-dlp saved in dir and returns its track. Audio
// the library already holds plays as that song. Any other reason it was not imported is
// logged and said plainly.
func (n *Node) importDownloaded(ctx context.Context, dir, source, lyrics string) (string, error) {
	r, err := n.ImportFolder(ctx, dir, source)
	if err == nil && len(r.Imported) > 0 {
		n.shareSources() // before Sol Drive carries the file, so no device lists it twice
	}
	if err != nil {
		n.logf("ares: import of %s: %v", source, err)
		return "", sol.Errorf("source_failed", "The song downloaded but couldn’t be saved: "+clip(err.Error(), 160))
	}
	if len(r.Imported) == 1 {
		if lt := n.localByID(r.Imported[0].ID); lyrics != "" && lt != nil {
			n.keepLyrics(*lt, lyrics) // beside the song too (songlyrics.go)
		}
		// Timed lyrics from LRCLIB come with every download (APV, Dec 25: "you download the
		// whole baggage"), in the background so a slow answer never holds up the song.
		n.lyricsLater(r.Imported[0].ID)
		return r.Imported[0].ID, nil
	}
	if len(r.Imported) == 0 && len(r.Existing) == 1 {
		return r.Existing[0].ID, nil
	}
	n.logf("ares: import of %s: imported %d, skipped %q", source, len(r.Imported), r.Skipped)
	for _, why := range r.Skipped {
		if _, reason, ok := strings.Cut(why, ": "); ok {
			return "", sol.Errorf("source_failed", "The song downloaded but couldn’t be saved: "+clip(reason, 160))
		}
	}
	return "", sol.Errorf("source_failed", "The song downloaded but no audio file came with it. Try Open in YouTube.")
}

// songRadio lists songs YouTube Music plays after the given one (its "radio" mix),
// found through yt-dlp. With no video id, the song is first looked up by title and
// artist. The results can be saved like search results.
func (n *Node) songRadio(ctx context.Context, video, title, artist string) ([]song, error) {
	if video != "" && !songID.MatchString(video) {
		return nil, sol.Errorf("bad_request", "Not a YouTube song.")
	}
	if video == "" {
		q := strings.TrimSpace(artist + " " + title)
		if q == "" {
			return nil, sol.Errorf("bad_request", "Name a song.")
		}
		found, err := n.searchSongs(ctx, q)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return []song{}, nil
		}
		video = found[0].ID
	}
	// The seed is evidence for the playing row too. Repair before excluding
	// it from Up next and signal the player to reload its saved metadata.
	if list, err := n.ytmStation(ctx, video, true); err == nil {
		var seed song
		rest := list[:0]
		for _, y := range list {
			if y.ID == video {
				seed = songOf(y)
			} else {
				rest = append(rest, y)
			}
		}
		if len(rest) >= 3 {
			list = rest
			if len(list) > 25 {
				list = list[:25]
			}
			rows := n.ytmSongs(list)
			if seed.ID == "" {
				return n.radioLabels(rows), nil
			}
			rows = n.radioLabels(append(rows, seed))
			if rows[len(list)].Repaired {
				rows[0].Repaired = true
			}
			return rows[:len(list)], nil
		}
	}
	n.songs.search.Lock()
	defer n.songs.search.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".songs-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", "30", "--",
		"https://music.youtube.com/watch?v="+video+"&list=RDAMVM"+video)
	if err != nil {
		return nil, err
	}
	var page struct {
		Entries []ytEntry
	}
	if json.Unmarshal(data, &page) != nil || page.Entries == nil {
		return nil, sol.Errorf("source_failed", "No valid radio response.")
	}
	now := n.now()
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]offer)
	}
	seen := map[string]bool{video: true}
	out := []song{}
	for _, e := range page.Entries {
		title := clip(firstSet(e.Track, e.Title), 200)
		artist := clip(e.artist(), 120)
		if base, sub := movementTitle(e.Title); sub != "" && splitMovement(base, sub, artist, e.Track) {
			if channel, ok := strings.CutSuffix(firstSet(e.Channel, e.Uploader), " - Topic"); ok && channel != "" {
				title, artist = clip(e.Title, 200), clip(channel, 120)
			}
		}
		if !songID.MatchString(e.ID) || seen[e.ID] || title == "" {
			continue
		}
		seen[e.ID] = true
		ms := int64(e.Duration * 1000)
		n.songs.offered[e.ID] = offer{until: now.Add(24 * time.Hour), title: title, artist: artist, durationMS: ms}
		out = append(out, song{ID: e.ID, Title: title, Artist: artist, DurationMS: ms})
		if len(out) == 25 {
			break
		}
	}
	return n.radioLabels(out), nil
}

// localSong finds a saved, available song with this title and artist, ignoring case,
// accents, punctuation and notes in brackets such as "(Official Video)".
// A length, when given, must be within 4 seconds of the saved copy's.
//
// Versions are songs of their own (versions.go): the title's version notes must agree, and
// so must the album's when both are known ("Fearless" against "Fearless (Taylor's Version)").
func (n *Node) localSong(title, artist, album string, durationMS int64) (string, bool) {
	t, a := songTitleKey(cleanVideoTitle(title, artist)), leadArtistKey(artist)
	if t == "" || a == "" {
		return "", false
	}
	for _, l := range n.Locals() {
		if l.Upload {
			continue // saved under its own name: not matched to other songs
		}
		if songTitleKey(l.Title) == t && leadArtistKey(l.Artist) == a {
			if durationMS > 0 && l.DurationMS > 0 && absMS(durationMS-l.DurationMS) > 4000 {
				continue
			}
			if album != "" && l.Album != "" && songVersion(album) != songVersion(l.Album) {
				continue
			}
			if info, err := os.Stat(filepath.Join(n.LibraryDir(), l.Path)); err == nil && info.Size() == l.Size {
				return l.ID, true
			}
		}
	}
	return "", false
}

// featuring is a featured-artist credit outside brackets: "Song feat. Someone".
var featuring = regexp.MustCompile(`(?i)\s+(feat\.?|ft\.?|featuring)\s+.*$`)

// songTitleKey compares song titles: no case, accents, punctuation, notes in brackets such
// as "(Official Video)" or "(feat. Someone)", or a featured artist after the title.
// Notes that name a version ("2012 Version", "Taylor's Version", "Remastered 2009", "Live")
// stay part of the key: another version is another song (versions.go).
func songTitleKey(title string) string {
	base, version := splitVersion(title)
	k := searchKey(featuring.ReplaceAllString(base, ""))
	if k == "" {
		k = searchKey(base)
	}
	if version != "" {
		k += " \x00" + version
	}
	return k
}

// leadArtistKey compares artists by the first one credited: "A, B", "A & B", "A feat. B"
// and "A - Topic" are all A's songs.
func leadArtistKey(artist string) string {
	a := strings.TrimSuffix(strings.TrimSpace(artist), " - Topic")
	a = featuring.ReplaceAllString(a, "")
	for _, sep := range []string{", ", " & ", " x ", " X ", " + ", " / ", "; "} {
		if lead, _, ok := strings.Cut(a, sep); ok && strings.TrimSpace(lead) != "" {
			a = lead
		}
	}
	return searchKey(a)
}

// cleanVideoTitle drops a leading "Artist - " that music videos put in their titles.
func cleanVideoTitle(title, artist string) string {
	a := strings.TrimSuffix(strings.TrimSpace(artist), " - Topic")
	for _, sep := range []string{" - ", " – ", " — "} {
		if pre, rest, ok := strings.Cut(title, sep); ok && strings.EqualFold(strings.TrimSpace(pre), a) {
			return strings.TrimSpace(rest)
		}
	}
	return title
}

// takeSlot waits for one of the two download places. A song fetched ahead takes one only
// while nothing else downloads (checked again as it waits, since it may become a song
// someone is waiting for). The returned func gives the place back.
func (n *Node) takeSlot(ctx context.Context, ahead func() bool) (func(), error) {
	n.songs.jm.Lock()
	if n.songs.slots == nil {
		n.songs.slots = make(chan struct{}, 2)
	}
	slots := n.songs.slots
	n.songs.jm.Unlock()
	deadline := time.Now().Add(5 * time.Minute)
	for {
		if ahead == nil || !ahead() || len(slots) == 0 {
			select {
			case slots <- struct{}{}:
				return func() { <-slots }, nil
			default:
			}
		}
		if time.Now().After(deadline) {
			return nil, sol.Errorf("busy", "Another song is still downloading. Try again in a moment.")
		}
		select {
		case <-ctx.Done():
			return nil, sol.Errorf("busy", "Another song is still downloading. Try again in a moment.")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// waitSongs takes the download lock, waiting for a download already running (the next
// song being fetched ahead, say) instead of failing the tap.
func (n *Node) waitSongs(ctx context.Context) error {
	deadline := time.Now().Add(5 * time.Minute)
	for !n.songs.TryLock() {
		if time.Now().After(deadline) {
			return sol.Errorf("busy", "Another song is still downloading. Try again in a moment.")
		}
		select {
		case <-ctx.Done():
			return sol.Errorf("busy", "Another song is still downloading. Try again in a moment.")
		case <-time.After(150 * time.Millisecond):
		}
	}
	return nil
}

// ytError is yt-dlp's last ERROR line in plain words, short and without the video id
// prefix, so a failed song says why ("Video unavailable", "Sign in to confirm...").
// plainNetError turns the connection failures people can act on into one sentence, in
// place of Python's error text.
func plainNetError(stderr []byte) string {
	s := string(stderr)
	switch {
	case strings.Contains(s, "CERTIFICATE_VERIFY_FAILED") || strings.Contains(s, "certificate verify failed"):
		return "This device couldn’t verify YouTube’s security certificate, so Ares didn’t connect. Update Ares, and check that the date and time are right."
	case strings.Contains(s, "Temporary failure in name resolution") || strings.Contains(s, "No address associated with hostname") ||
		strings.Contains(s, "Network is unreachable") || strings.Contains(s, "nodename nor servname"):
		return "This device couldn’t reach YouTube. Check the internet connection and try again."
	}
	return ""
}

func ytError(stderr []byte) string {
	var last string
	for _, line := range strings.Split(string(stderr), "\n") {
		if i := strings.Index(line, "ERROR:"); i >= 0 {
			last = strings.TrimSpace(line[i+6:])
		}
	}
	if last == "" {
		return ""
	}
	// "[youtube] abcdefghijk: Video unavailable" -> "Video unavailable"
	if strings.HasPrefix(last, "[") {
		if _, rest, ok := strings.Cut(last, "]"); ok {
			last = strings.TrimSpace(rest)
		}
	}
	if id, rest, ok := strings.Cut(last, ": "); ok && songID.MatchString(id) {
		last = rest
	}
	if i := strings.Index(last, ". Use --cookies"); i > 0 {
		last = last[:i+1]
	}
	return clip(last, 160)
}

// ytEntry is one flat result from yt-dlp. YouTube Music fills different fields for
// songs, videos and uploads, so the artist comes from whichever is there.
type ytEntry struct {
	ID, Title, Track, Artist, Uploader, Channel, Creator string
	Artists                                              []string
	Creators                                             []string
	Duration                                             float64
}

func (e ytEntry) artist() string {
	a := firstSet(e.Artist, strings.Join(e.Artists, ", "), strings.Join(e.Creators, ", "), e.Creator, e.Channel, e.Uploader)
	return strings.TrimSpace(strings.TrimSuffix(a, " - Topic"))
}
