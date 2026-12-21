package main

// The -rich demo: five made-up artists with generated tones and covers, and a listener with
// follows, saves, likes, a playlist, history and a resumable session. Everything is original,
// generated at start-up and thrown away on exit.

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/node"
	"github.com/apv022/ares/internal/record"
)

type richTrack struct {
	title   string
	credits []record.Credit
	notes   []float64 // an arpeggio in Hz
	seconds int
	fixture string // use a committed fixture instead of a generated tone
	lyrics  string // embedded in the FLAC fixture
}

type richArtist struct {
	dir, name, bio string
	a, b           color.RGBA // cover colours
	tracks         []richTrack
	follow         bool
}

func c(name, role string) record.Credit { return record.Credit{Name: name, Role: role} }

var richArtists = []richArtist{
	{dir: "harbor", name: "Glass Harbor", bio: "Slow tide-pool pop from a made-up coastal town.",
		a: color.RGBA{18, 92, 140, 255}, b: color.RGBA{120, 220, 230, 255}, follow: true,
		tracks: []richTrack{
			{title: "First Light", fixture: "first-light.ogg", credits: []record.Credit{c("Mara Quill", "vocals"), c("Ivo Lent", "producer")}},
			{title: "Saltwater Static", notes: []float64{261.6, 329.6, 392, 523.3}, seconds: 26, credits: []record.Credit{c("Mara Quill", "vocals"), c("Ivo Lent", "producer")}},
			{title: "Lighthouse Hours", notes: []float64{220, 277.2, 329.6, 440}, seconds: 24, credits: []record.Credit{c("Mara Quill", "vocals")}},
			{title: "Undertow", notes: []float64{196, 246.9, 293.7, 392}, seconds: 22, credits: []record.Credit{c("Ivo Lent", "synths")}},
		}},
	{dir: "ember", name: "Ember Lines", bio: "Warm guitar loops recorded in a garage that does not exist.",
		a: color.RGBA{150, 40, 20, 255}, b: color.RGBA{250, 170, 60, 255}, follow: true,
		tracks: []richTrack{
			{title: "Low Tide", fixture: "low-tide.flac", credits: []record.Credit{c("Sana Oduya", "guitar"), c("Ivo Lent", "mixing")},
				lyrics: "[00:00.50]Low tide, the harbor sleeps\n[00:03.00]Ember lines across the deep\n[00:06.00]Hold the light until it's gone\n[00:09.00]Low tide, carry on"},
			{title: "Kindling", notes: []float64{293.7, 370, 440, 587.3}, seconds: 25, credits: []record.Credit{c("Sana Oduya", "guitar")}},
			{title: "Ash & Ochre", notes: []float64{246.9, 311.1, 370, 493.9}, seconds: 23, credits: []record.Credit{c("Sana Oduya", "guitar"), c("Teo Brandt", "drums")}},
		}},
	{dir: "north", name: "Northbound Choir", bio: "A choir of sine waves heading somewhere cold.",
		a: color.RGBA{40, 30, 110, 255}, b: color.RGBA{170, 150, 255, 255}, follow: true,
		tracks: []richTrack{
			{title: "Aurora Count", notes: []float64{329.6, 415.3, 493.9, 659.3}, seconds: 26, credits: []record.Credit{c("Sana Oduya", "arrangement")}},
			{title: "Polar Bloom", notes: []float64{349.2, 440, 523.3, 698.5}, seconds: 22, credits: []record.Credit{c("Lio Varga", "voices")}},
			{title: "Snowfield Psalm", notes: []float64{174.6, 220, 261.6, 349.2}, seconds: 24, credits: []record.Credit{c("Lio Varga", "voices")}},
		}},
	{dir: "velvet", name: "Velvet Static", bio: "Lo-fi tape hiss and soft pulses.",
		a: color.RGBA{110, 20, 80, 255}, b: color.RGBA{255, 120, 170, 255},
		tracks: []richTrack{
			{title: "Cassette Rain", notes: []float64{233.1, 293.7, 349.2, 466.2}, seconds: 24, credits: []record.Credit{c("Teo Brandt", "drums")}},
			{title: "Neon Laundromat", notes: []float64{207.7, 261.6, 311.1, 415.3}, seconds: 22, credits: []record.Credit{c("Nadia Pell", "keys")}},
		}},
	{dir: "copper", name: "Copper Moth", bio: "Night-garden ambient.",
		a: color.RGBA{30, 70, 40, 255}, b: color.RGBA{190, 230, 120, 255},
		tracks: []richTrack{
			{title: "Moth Lantern", notes: []float64{185, 233.1, 277.2, 370}, seconds: 25, credits: []record.Credit{c("Nadia Pell", "keys")}},
			{title: "Fern Signal", notes: []float64{155.6, 196, 233.1, 311.1}, seconds: 23},
		}},
}

// tone renders a soft arpeggio as 16 kHz mono 16-bit WAV.
func tone(notes []float64, seconds int, seed int) []byte {
	const rate = 16000
	n := rate * seconds
	pcm := make([]byte, 0, n*2)
	step := rate / 4 // four notes a second
	for i := 0; i < n; i++ {
		note := notes[(i/step+seed)%len(notes)]
		t := float64(i%step) / rate
		env := math.Exp(-3.2*t) * math.Min(1, t*80)
		s := 0.32*math.Sin(2*math.Pi*note*float64(i)/rate) + 0.12*math.Sin(2*math.Pi*note/2*float64(i)/rate)
		pad := 0.06 * math.Sin(2*math.Pi*notes[0]/2*float64(i)/rate)
		fade := math.Min(1, math.Min(float64(i), float64(n-i))/(rate*0.5))
		v := int16((s*env + pad) * fade * 28000)
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(v))
	}
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + len(pcm)))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(uint32(rate))
	w(uint32(rate * 2))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}

// cover draws a square gradient with a few soft circles.
func cover(a, b color.RGBA, seed int) []byte {
	const size = 480
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	cx := []float64{0.3, 0.7, 0.55}
	cy := []float64{0.35, 0.6, 0.25}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)/size, float64(y)/size
			t := (fx + fy) / 2
			r := float64(a.R)*(1-t) + float64(b.R)*t
			g := float64(a.G)*(1-t) + float64(b.G)*t
			bl := float64(a.B)*(1-t) + float64(b.B)*t
			for k := range cx {
				dx, dy := fx-cx[(k+seed)%3], fy-cy[(k+seed)%3]
				d := math.Sqrt(dx*dx + dy*dy)
				glow := math.Max(0, 1-d/(0.18+0.06*float64(k)))
				r += glow * 60
				g += glow * 60
				bl += glow * 60
			}
			img.Set(x, y, color.RGBA{clamp(r), clamp(g), clamp(bl), 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func clamp(v float64) uint8 { return uint8(math.Max(0, math.Min(255, v))) }

type richSeed struct {
	artist string
	tracks []string // track IDs in catalog order
	name   string
}

// publishRich creates and publishes every artist, returning their keys and track IDs.
func publishRich(ctx context.Context, create func(dir, mode string) (*node.Node, error),
	serve func(*node.Node) string, call func(*node.Node, string, map[string]any) error, indexURL string) ([]richSeed, error) {
	var seeds []richSeed
	for ai, ra := range richArtists {
		artist, err := create(ra.dir, "creator")
		if err != nil {
			return nil, err
		}
		url := serve(artist)
		yes := true
		art, err := artist.UploadArtwork(ctx, bytes.NewReader(cover(ra.a, ra.b, ai)), "cover.png")
		if err != nil {
			return nil, err
		}
		name, bio := ra.name, ra.bio
		if _, err = artist.SetProfile(node.ProfileInput{Name: &name, Bio: &bio, Artwork: &art.Hash, Endpoints: []string{url}, Discoverable: &yes}); err != nil {
			return nil, err
		}
		seed := richSeed{artist: artist.ArtistID(), name: ra.name}
		for ti, rt := range ra.tracks {
			var data []byte
			file := fmt.Sprintf("%s-%d.wav", ra.dir, ti)
			if rt.fixture != "" {
				if data, err = os.ReadFile(filepath.Join("fixtures", "audio", rt.fixture)); err != nil {
					return nil, err
				}
				file = rt.fixture
				if rt.lyrics != "" {
					if data, err = media.WithFLACComments(data, "TITLE="+rt.title, "ARTIST="+ra.name, "LYRICS="+rt.lyrics); err != nil {
						return nil, err
					}
				}
			} else {
				data = tone(rt.notes, rt.seconds, ti)
			}
			track, err := artist.UploadAudio(ctx, bytes.NewReader(data), file)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", rt.title, err)
			}
			args := map[string]any{"id": track.ID, "title": rt.title, "rights": "Original Ares test fixture", "visibility": "published"}
			if len(rt.credits) > 0 {
				args["credits"] = rt.credits
			}
			if ti > 0 && ti%2 == 1 {
				ta, err := artist.UploadArtwork(ctx, bytes.NewReader(cover(ra.b, ra.a, ai+ti)), "track.png")
				if err != nil {
					return nil, err
				}
				args["artwork"] = ta.Hash
			}
			if err = call(artist, "ares.track_edit", args); err != nil {
				return nil, err
			}
			seed.tracks = append(seed.tracks, track.ID)
		}
		if _, err = artist.Publish(ctx, false); err != nil {
			return nil, err
		}
		if err = call(artist, "ares.submit", map[string]any{"url": indexURL}); err != nil {
			return nil, err
		}
		seeds = append(seeds, seed)
	}
	return seeds, nil
}

// seedListener gives the private player a lived-in library.
// demoClock, when set, is the demo nodes' clock (for back-dated listening).
var demoClock time.Time

func demoNow() time.Time {
	if !demoClock.IsZero() {
		return demoClock
	}
	return time.Now()
}

func seedListener(ctx context.Context, l *node.Node, seeds []richSeed, call func(*node.Node, string, map[string]any) error) error {
	ref := func(a, t int) map[string]any {
		return map[string]any{"artist": seeds[a].artist, "track": seeds[a].tracks[t]}
	}
	for i, ra := range richArtists {
		if ra.follow {
			if _, err := l.FollowLink(ctx, seeds[i].artist); err != nil {
				return err
			}
		} else if _, err := l.Artist(ctx, seeds[i].artist, true); err != nil {
			return err
		}
	}
	saves := [][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {1, 0}, {1, 1}, {2, 0}, {2, 2}, {3, 0}}
	for _, s := range saves {
		if err := call(l, "ares.save", ref(s[0], s[1])); err != nil {
			return err
		}
	}
	for i := 0; i < 4; i++ {
		args := ref(0, i)
		args["album"], args["track_number"] = "Tidewater", i+1
		if err := call(l, "ares.library_edit", args); err != nil {
			return err
		}
	}
	for _, s := range [][2]int{{0, 1}, {1, 0}, {2, 0}} {
		args := ref(s[0], s[1])
		args["liked"] = true
		if err := call(l, "ares.like", args); err != nil {
			return err
		}
	}
	if err := call(l, "ares.save", map[string]any{"artist": seeds[1].artist, "track": seeds[1].tracks[0], "offline": true}); err != nil {
		return err
	}
	if err := call(l, "ares.playlist_save", map[string]any{"name": "Late drive", "tracks": []any{ref(1, 1), ref(0, 2), ref(2, 2), ref(3, 0)}}); err != nil {
		return err
	}
	for _, s := range [][2]int{{3, 0}, {2, 2}, {0, 3}, {1, 1}, {0, 1}} {
		if err := call(l, "ares.history_add", ref(s[0], s[1])); err != nil {
			return err
		}
	}
	// A month of made-up listening for the Stats screen: mostly evenings, some mornings.
	rng := rand.New(rand.NewSource(7))
	favs := [][2]int{{0, 1}, {0, 1}, {0, 1}, {1, 0}, {1, 0}, {0, 2}, {2, 0}, {0, 3}, {3, 0}, {1, 1}, {2, 2}, {0, 0}}
	start := time.Now().Add(-29 * 24 * time.Hour)
	for day := 0; day < 30; day++ {
		if rng.Intn(5) == 0 {
			continue
		}
		for k := 0; k < 1+rng.Intn(4); k++ {
			hour := []int{7, 8, 18, 20, 21, 21, 22, 22, 23, 0}[rng.Intn(10)]
			d := start.Add(time.Duration(day) * 24 * time.Hour)
			demoClock = time.Date(d.Year(), d.Month(), d.Day(), hour, rng.Intn(60), 0, 0, time.Local)
			if demoClock.After(time.Now()) {
				continue
			}
			s := favs[rng.Intn(len(favs))]
			args := ref(s[0], s[1])
			args["seconds"] = 20 + rng.Intn(40)
			if err := call(l, "ares.play_log", args); err != nil {
				demoClock = time.Time{}
				return err
			}
		}
	}
	demoClock = time.Time{}
	return call(l, "ares.session_save", map[string]any{
		"current": ref(0, 1), "queue": []any{ref(1, 0), ref(2, 0), ref(0, 2)},
		"played": []any{ref(3, 0)}, "position_ms": 9000, "repeat": "off", "speed": 1,
	})
}
