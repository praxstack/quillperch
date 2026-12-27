package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

func (a *app) refreshPins(v noteFiles, folder string, names []string) error {
	var pins []pinnedNote
	var problem error
	for _, name := range names {
		file, err := v.read(name, pinLimit)
		if err != nil || !file.exists {
			problem = errors.New("Check that " + name + " is downloaded and no larger than 20 KB.")
			continue
		}
		pins = append(pins, pinnedNote{name, file.text})
	}
	err := a.updateNotes(func(s fields) error {
		if len(pins) == 0 {
			delete(s, "pins")
			return nil
		}
		s["pins"] = encoded(pins)
		cards := rowsOf(s["extra"])
		sources := map[string]int{}
		deskDecode(s["cardSources"], &sources)
		for _, pin := range pins {
			title := strings.TrimSuffix(filepath.Base(pin.Name), filepath.Ext(pin.Name))
			lines := strings.Split(pin.Text, "\n")
			var pairs [][3]string
			for i, line := range lines {
				if !strings.HasPrefix(line, "Q::") || i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "A::") {
					continue
				}
				q, answer := strings.TrimSpace(line[3:]), strings.TrimSpace(lines[i+1][3:])
				if q == "" || answer == "" || deskUTF16Len(q) > 180 || deskUTF16Len(answer) > 500 {
					problem = errors.New("Check the question and answer lengths in " + pin.Name + ".")
					continue
				}
				pairs = append(pairs, [3]string{shorten(title, 60), q, answer})
			}
			prefix := fingerprint(encoded([]string{folder, pin.Name}))[:16]
			cards = updatePairs(cards, sources, prefix, pairs)
		}
		if len(sources) > 0 {
			s["cardSources"] = encoded(sources)
			s["extra"] = encoded(cards)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return problem
}

// Match unchanged questions before assigning any new positions. Inserting
// or moving a pair must not give it the review history of its neighbour.
func updatePairs(cards []json.RawMessage, sources map[string]int, prefix string, pairs [][3]string) []json.RawMessage {
	var old []int
	for id, index := range sources {
		if strings.HasPrefix(id, prefix) {
			old = append(old, index)
		}
	}
	slices.Sort(old)
	byQuestion := map[string][]int{}
	byAnswer := map[string][]int{}
	for _, index := range old {
		var c [3]string
		deskDecode(cards[index], &c)
		byQuestion[c[1]] = append(byQuestion[c[1]], index)
		byAnswer[c[2]] = append(byAnswer[c[2]], index)
	}
	placed, used := map[int]int{}, map[int]bool{}
	for field, lookup := range []map[string][]int{byQuestion, byAnswer} {
		for i, p := range pairs {
			if _, ok := placed[i]; ok {
				continue
			}
			for _, index := range lookup[p[field+1]] {
				if !used[index] {
					placed[i], used[index] = index, true
					break
				}
			}
		}
	}
	remaining := slices.DeleteFunc(old, func(i int) bool { return used[i] })
	for i, p := range pairs {
		index, ok := placed[i]
		if !ok {
			if len(old) == len(pairs) {
				index, remaining = remaining[0], remaining[1:]
			} else {
				index = len(cards)
				cards = append(cards, nil)
				sources[prefix+secret()[:16]] = index
			}
		}
		cards[index] = encoded(p)
	}
	return cards
}
