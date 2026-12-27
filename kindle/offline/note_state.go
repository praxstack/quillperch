package main

import "encoding/json"

type pinnedNote struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

const pinLimit = 20 << 10

func validNotes(s fields, cards int) bool {
	if raw := s["pins"]; raw != nil {
		var pins []pinnedNote
		if !deskDecode(raw, &pins) || len(pins) > 8 {
			return false
		}
		for _, p := range pins {
			if p.Name == "" || len(p.Name) > 1024 || len(p.Text) > pinLimit {
				return false
			}
		}
	}
	if raw := s["cardSources"]; raw != nil {
		var sources map[string]int
		if !deskDecode(raw, &sources) {
			return false
		}
		seen := map[int]bool{}
		for id, i := range sources {
			if !eventID.MatchString(id) || i < 0 || i >= cards || seen[i] {
				return false
			}
			seen[i] = true
		}
	}
	return true
}

// The Mac is authoritative for previews. Both sides may grade a sourced
// card, so use its permanent source ID instead of its editable words.
func cardKeys(s fields) map[int]string {
	var sources map[string]int
	deskDecode(s["cardSources"], &sources)
	keys := map[int]string{}
	for id, index := range sources {
		keys[index] = id
	}
	return keys
}
func cardKey(keys map[int]string, i int, card json.RawMessage) string {
	if id := keys[i]; id != "" {
		return id
	}
	return string(canonicalState(card))
}

// Older peers know the ordinary card triples but have no source IDs.
// Reattach each ID by the same occurrence of the triple, never by its
// former position. Another writer may have inserted personal cards.
func inheritCardSources(from, to fields) {
	if from["cardSources"] == nil || to["cardSources"] != nil {
		return
	}
	keys := cardKeys(from)
	byText := map[string][]string{}
	for i, card := range rowsOf(from["extra"]) {
		key := string(canonicalState(card))
		byText[key] = append(byText[key], keys[i])
	}
	sources := map[string]int{}
	for i, card := range rowsOf(to["extra"]) {
		key := string(canonicalState(card))
		if ids := byText[key]; len(ids) > 0 {
			if ids[0] != "" {
				sources[ids[0]] = i
			}
			byText[key] = ids[1:]
		}
	}
	if len(sources) > 0 {
		to["cardSources"] = encoded(sources)
	}
}
