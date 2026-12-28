// Package speakers keeps the lab's listener identities and voice presets in sync.
package speakers

type Profile struct {
	ID, Neural, Fast, System string
}

var profiles = [...]Profile{
	{"atlas", "am_michael", "en-us", "Daniel"},
	{"lumen", "af_heart", "en-us+f4", "Samantha"},
	{"nova", "af_nova", "en+f3", "Karen"},
	{"orion", "bm_george", "en+m3", "Oliver"},
	{"sage", "af_kore", "en-us+f2", "Ava"},
	{"iris", "bf_emma", "en+f5", "Serena"},
	{"felix", "am_fenrir", "en-us+m4", "Alex"},
	{"lyra", "af_bella", "en-us+f1", "Allison"},
	{"theo", "bm_daniel", "en+m1", "Tom"},
	{"mae", "bf_isabella", "en+f2", "Moira"},
	{"finn", "am_puck", "en-us+m2", "Fred"},
	{"zara", "af_sarah", "en-us+f5", "Victoria"},
}

func IDs() [len(profiles)]string {
	var ids [len(profiles)]string
	for i, p := range profiles {
		ids[i] = p.ID
	}
	return ids
}

func Lookup(id string) (Profile, bool) {
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}
