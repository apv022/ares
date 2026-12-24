package node

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/apv022/ares/internal/store"
)

// Songs are named by the hash of their file, and a file rewritten in place (labels in
// 0.1.44, covers in 0.1.48, a rename) gets a new one. History, plays, the player, playlists
// and other devices' notes made before still name the old hash (APV, Dec 24: "Top track:
// Unknown track", no Listen again on the computers). Each device keeps what each old hash
// became, in hash-aliases.json, learnt from its own rewrites and from the others' ("alias"
// notes in the shared logs), and every lookup by hash follows it.

type hashAliases struct {
	once sync.Once
	mu   sync.Mutex
	m    map[string]string // old -> new
}

func (n *Node) aliasMap() *hashAliases {
	a := &n.aliases
	a.once.Do(func() {
		a.m = map[string]string{}
		_ = store.LoadJSON(n.path("hash-aliases.json"), &a.m)
	})
	return a
}

// currentHash is what a song's hash became after its file was rewritten, or hash itself.
func (n *Node) currentHash(hash string) string {
	if hash == "" {
		return ""
	}
	a := n.aliasMap()
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := 0; i < 16; i++ {
		next, ok := a.m[hash]
		if !ok || next == hash {
			break
		}
		hash = next
	}
	return hash
}

// addHashAlias records that old became new. It reports whether that was news.
func (n *Node) addHashAlias(old, new string) bool {
	if old == "" || new == "" || old == new {
		return false
	}
	a := n.aliasMap()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.m[old] == new {
		return false
	}
	if len(a.m) > 50000 {
		return false
	}
	a.m[old] = new
	_ = store.SaveJSON(n.path("hash-aliases.json"), a.m)
	return true
}

// aliasesInto adds every known old hash to byHash, pointing where its newest hash points.
func (n *Node) aliasesInto(byHash map[string]string) {
	a := n.aliasMap()
	a.mu.Lock()
	olds := make([]string, 0, len(a.m))
	for old := range a.m {
		olds = append(olds, old)
	}
	a.mu.Unlock()
	for _, old := range olds {
		if byHash[old] != "" {
			continue
		}
		if id := byHash[n.currentHash(old)]; id != "" {
			byHash[old] = id
		}
	}
}

// learnAliases takes the other devices' "alias" notes in dir.
func (n *Node) learnAliases(dir string) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	for _, p := range paths {
		for _, e := range readLog(p) {
			if e.Op == "alias" {
				n.addHashAlias(e.Old, e.Hash)
			}
		}
	}
}

// rewritesSharedFiles reports whether this device may rewrite saved songs' files in place
// (labels, covers) for a library that devices share. One device does it, the Anchor (or the
// only device, when there is none): each rewrite changes the song's hash on every device,
// and two devices rewriting the same file made Sol carry each change back and forth. A phone
// keeps private copies that it sends to Sol Drive, so it never rewrites them. A library that
// isn't shared is this device's own to rewrite.
func (n *Node) rewritesSharedFiles(ctx context.Context) bool {
	if n.sharedDir() == "" {
		return true
	}
	if n.sol == nil {
		return false // the phone (This device): private copies, sent on to Sol Drive
	}
	info := n.AnchorInfo(ctx)
	return info["this_is_anchor"] == true || info["none"] == true
}
