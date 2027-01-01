package main

import "testing"

func TestThemeChoices(t *testing.T) {
	for _, theme := range []string{"shelf", "type", "blueprint", "botanical", "month"} {
		for _, mac := range []bool{true, false} {
			p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
			edit(t, p.mac, set("theme", "quiet"))
			p.meet()
			holder, older := p.mac, p.reader
			if !mac {
				holder, older = older, holder
			}
			p.legacyDesk("view.now")
			edit(t, holder, set("theme", theme), setTask(0, "Keep this", "2024-01-01"))
			edit(t, older, set("pet", "owl"))
			p.rounds(2)
			expect(t, stateOf(t, holder), map[string]string{"theme": string(encoded(theme)), "pet": `"owl"`})
			expect(t, stateOf(t, older), map[string]string{"theme": `"quiet"`, "tasks": `["Keep this","","",""]`})
			p.restartHub()
			p.restartTwin()
			expect(t, p.meet().State, map[string]string{"theme": string(encoded(theme))})
		}
	}
}

// Both devices show Bookshelf, then one is updated and picks a newer look.
func TestOlderDeviceKeepsTheLookItKnows(t *testing.T) {
	for _, mac := range []bool{true, false} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		for _, theme := range []string{"quiet", "shelf"} {
			edit(t, p.mac, set("theme", theme))
			p.rounds(2)
		}
		holder, older := p.mac, p.reader
		if !mac {
			holder, older = older, holder
		}
		expect(t, stateOf(t, older), map[string]string{"theme": `"shelf"`})
		p.legacyDesk("theme.shelf,theme.type")
		edit(t, holder, set("theme", "month"), setTask(0, "Keep this", "2024-01-01"))
		p.rounds(2)
		expect(t, stateOf(t, holder), map[string]string{"theme": `"month"`})
		expect(t, stateOf(t, older), map[string]string{"theme": `"shelf"`, "tasks": `["Keep this","","",""]`})
	}
}

func TestPetAdvertisement(t *testing.T) {
	for _, pet := range []string{"fox", "bear", "penguin", "frog"} {
		desk := deskWith(t, newDesk(mergeDay), set("pet", pet))
		for advertised, want := range map[string]string{"": "cat", "pet." + pet: pet} {
			var h withheld
			h.limit(advertised, nil)
			if m := parts(t, h.outgoing(desk)); !deskEnum(m["pet"], want) {
				t.Errorf("%s with %q sent %s", pet, advertised, m["pet"])
			}
		}
	}
}

func TestThemeAdvertisement(t *testing.T) {
	for _, theme := range []string{"shelf", "type", "blueprint", "botanical", "month"} {
		desk := deskWith(t, newDesk(mergeDay), set("theme", theme))
		for _, advertised := range []string{"", "theme.shelf", "theme.type", "theme.blueprint", "theme.botanical", "theme.month"} {
			var h withheld
			h.limit(advertised, nil)
			m := parts(t, h.outgoing(desk))
			local := edits{Ms: map[string]int64{"theme": 77}}
			wire := h.wireEdits(desk, local)
			want := "pixel"
			if advertised == "theme."+theme {
				want = theme
			}
			if _, sent := wire.Ms["theme"]; sent != (want == theme) || local.at("theme") != 77 {
				t.Errorf("wrong edit time for %s with %q", theme, advertised)
			}
			if !deskEnum(m["theme"], want) {
				t.Errorf("%s with %q sent %s", theme, advertised, m["theme"])
			}
		}
	}
}
