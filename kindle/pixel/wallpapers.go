package main

import (
	"errors"
	"slices"
	"strings"
	"time"
)

func wallpaperIDs(list []wallpaper) (ids []string) {
	for _, w := range list {
		ids = append(ids, w.ID)
	}
	return
}

func cmdWallpaperList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "wallpaper list"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, w := range append(append([]wallpaper{}, d.Wallpapers...), builtin.Wallpapers...) {
		mark := " "
		if w.ID == d.Wallpaper {
			mark = "*"
		}
		b.WriteString(mark + " " + w.ID + "  " + oneLine(w.Name) + "\n")
	}
	if b.Len() == 0 {
		b.WriteString("No wallpapers yet. Add one with: pixel wallpaper add <image file>")
	}
	return saved(d.Revision, b.String(), map[string]any{"wallpaper": d.Wallpaper,
		"mine": append([]wallpaper{}, d.Wallpapers...), "builtin": append([]wallpaper{}, builtin.Wallpapers...)}), nil
}

func cmdWallpaperSet(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "wallpaper set <id|none> [--show]"); err != nil {
		return nil, err
	}
	_, show := opt["show"]
	if show && pos[0] == "none" {
		return nil, usage("--show needs a wallpaper.")
	}
	id := ""
	rev, err := x.change(func(d *desk, _ time.Time) (ops []op, more bool, err error) {
		if pos[0] != "none" {
			if id, err = match(append(wallpaperIDs(d.Wallpapers), wallpaperIDs(builtin.Wallpapers)...), pos[0]); err != nil {
				return nil, false, err
			}
		}
		ops = []op{setting("wallpaper", id)}
		if show {
			ops = append(ops, setting("view", "wallpaper"))
		}
		return ops, false, nil
	})
	if err != nil {
		return nil, err
	}
	line := "Wallpaper: " + id
	if id == "" {
		line = "Wallpaper cleared."
	} else if !show {
		line += "\nIt appears in the wallpaper and photo views: pixel view wallpaper"
	}
	return saved(rev, line, map[string]any{"wallpaper": id}), nil
}

func cmdWallpaperAdd(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "wallpaper add <image file> [--name <name>] [--show]"); err != nil {
		return nil, err
	}
	name := opt["name"]
	if name == "" {
		name = fileTitle(pos[0])
	}
	name, err := text("name", name, 60, false)
	if err != nil {
		return nil, err
	}
	// Look before converting, so a closed app answers at once.
	if _, err = x.client.desk(); err != nil {
		return nil, err
	}
	picture, err := convertFile(pos[0])
	if err != nil {
		return nil, err
	}
	var reply struct{ ID string }
	if err = x.client.json("POST", "/asset", picture, 15*time.Second, &reply); err != nil {
		if errors.Is(err, errUnfit) {
			err = refused("The desk did not accept the converted picture.", "")
		}
		return nil, err
	}
	if len(reply.ID) != 64 {
		return nil, internal("Quillperch did not name the saved picture.")
	}
	_, show := opt["show"]
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		var ops []op
		if !slices.Contains(wallpaperIDs(d.Wallpapers), reply.ID) {
			if len(d.Wallpapers) >= 24 {
				return nil, false, refused("The desk already holds 24 of your wallpapers.", "Remove one with: pixel wallpaper remove <id>")
			}
			ops = append(ops, op{"kind": "AddWallpaper", "value": wallpaper{reply.ID, name}})
		}
		if show {
			ops = append(ops, setting("wallpaper", reply.ID), setting("view", "wallpaper"))
		}
		return ops, false, nil
	})
	if err != nil {
		return nil, err
	}
	line := "Added wallpaper " + reply.ID
	if !show {
		line += "\nShow it with: pixel wallpaper set " + reply.ID[:12] + " --show"
	}
	return saved(rev, line, map[string]any{"id": reply.ID, "bytes": len(picture)}), nil
}

func cmdWallpaperRemove(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "wallpaper remove <id>"); err != nil {
		return nil, err
	}
	id := ""
	rev, err := x.change(func(d *desk, _ time.Time) (ops []op, more bool, err error) {
		if id, err = match(wallpaperIDs(d.Wallpapers), pos[0]); err != nil {
			return nil, false, err
		}
		ops = []op{{"kind": "RemoveWallpaper", "name": id}}
		if d.Wallpaper == id {
			ops = append(ops, setting("wallpaper", ""))
			if d.View == "wallpaper" || d.View == "photo" {
				ops = append(ops, setting("view", "desk"))
			}
		}
		return ops, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Removed wallpaper "+id, map[string]any{"id": id}), nil
}
