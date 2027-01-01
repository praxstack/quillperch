package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// backupInfo is what the helper reads from a backup after checking it.
type backupInfo struct {
	SavedMs                                    int64
	Digest, Day                                string
	Priorities, Entries, Cards, Events, Drafts int
	Minutes                                    int64
	Legacy                                     bool
	Pictures, MissingPictures, ArchivedYears   int
}

func (p backupInfo) text() string {
	part := func(n int, name string) string {
		if n != 1 {
			name += "s"
		}
		return fmt.Sprintf("%d %s", n, name)
	}
	parts := []string{"4 of 4 priorities", part(p.Entries, "note"), part(p.Cards, "card"), part(p.Events, "event"), fmt.Sprintf("%d focus minutes", p.Minutes), part(p.Pictures, "picture")}
	parts[0] = fmt.Sprintf("%d of 4 priorities", p.Priorities)
	if p.ArchivedYears > 0 {
		parts = append(parts, part(p.ArchivedYears, "old year"))
	}
	s := "Desk of " + p.Day + ": " + strings.Join(parts, ", ") + "."
	if p.MissingPictures > 0 {
		s += fmt.Sprintf("\nNot in the file: %s that the desk lists.", part(p.MissingPictures, "picture"))
	}
	return s
}

func cmdBackup(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 1, "backup [file.json]"); err != nil {
		return nil, err
	}
	name := "Quillperch " + x.now().Format("2006-01-02 15.04.05") + ".json"
	if len(pos) == 1 {
		name = pos[0]
	}
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, internal("Could not find this folder.")
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, refused(name+" is already there.", "A backup never replaces a file. Choose another name.")
	}
	var info backupInfo
	if err := x.client.json("POST", "/backup", encode(map[string]string{"file": path}), 45*time.Second, &info); err != nil {
		return nil, err
	}
	return &answer{map[string]any{"path": path, "code": info.Digest[:12], "day": info.Day, "missingPictures": info.MissingPictures}, "Saved " + path + "\n" + info.text() + "\nIt holds your notes without encryption. Keep it private."}, nil
}

func helperTransfer(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, macHelper(), append([]string{"-transfer"}, args...)...).Output()
}

// cmdRestore never writes over a desk. The backup becomes a new, checked folder
// first. On a Mac the app opens it when asked. Elsewhere it takes the place of
// the present desk, which stays beside it under another name.
func cmdRestore(x *tool, pos []string, opt map[string]string) (*answer, error) {
	const form = "restore <file.json> [--confirm <code>]"
	if err := count(pos, 1, 1, form); err != nil {
		return nil, err
	}
	if x.agent {
		return nil, usage("Ask the person to restore a backup themselves: pixel " + form)
	}
	file, err := filepath.Abs(pos[0])
	if err != nil {
		return nil, internal("Could not find this folder.")
	}
	if _, err = os.Stat(file); err != nil {
		return nil, usage("There is no file " + pos[0] + ".")
	}
	raw, err := helperTransfer("preview", "-file", file)
	var info backupInfo
	if err != nil || json.Unmarshal(raw, &info) != nil || len(info.Digest) < 12 {
		return nil, refused("That file is not a complete Quillperch backup.", "Nothing was changed. Choose another copy.")
	}
	code := info.Digest[:12]
	root := filepath.Dir(x.client.path)
	paired := ""
	if _, err := os.Stat(filepath.Join(root, "Sync", "peer.pem")); err == nil {
		paired = "\nA Kindle is paired. At the next sync its priorities and look win over the backup's, and notes from both are joined. To keep the backup as it is, unpair first: pixel pair remove"
	}
	data := map[string]any{"code": code, "day": info.Day, "restored": false, "missingPictures": info.MissingPictures, "kindlePaired": paired != ""}
	if opt["confirm"] == "" {
		return &answer{data, info.text() + paired + "\nNothing was changed. To restore it: pixel restore \"" + pos[0] + "\" --confirm " + code}, nil
	}
	if opt["confirm"] != code {
		return nil, refused("That code belongs to another file or an older copy of it.", "Look again with: pixel restore \""+pos[0]+"\"")
	}
	stamp := x.now().Format("2006-01-02 15.04.05")
	copied := filepath.Join(root, "Restored "+stamp)
	if _, err = helperTransfer("restore", "-store", copied, "-file", file, "-expected", info.Digest); err != nil {
		return nil, refused("The backup could not be restored.", "Nothing was changed. Check the free space.")
	}
	data["restored"] = true
	if mac {
		data["path"] = copied
		return &answer{data, "Restored as a separate desk: " + filepath.Base(copied) + "\nQuit Quillperch, hold Option while you open it, and choose that desk." + paired}, nil
	}
	running := x.macRuns()
	if running {
		if err = x.closeMac(); err != nil {
			return nil, errors.Join(err, os.RemoveAll(copied))
		}
	}
	desk, before := filepath.Join(root, "desk"), filepath.Join(root, "Desk before "+stamp)
	_, err = helperTransfer("adopt", "-store", root, "-file", copied, "-expected", filepath.Base(before))
	_, there := os.Lstat(desk)
	if running {
		if again := x.launch(); err == nil && again != nil {
			return nil, refused("The backup is restored, but the helper did not start.", "Start it with: pixel open")
		}
	}
	if _, left := os.Lstat(copied); err != nil && there == nil && os.IsNotExist(left) {
		// The desks changed places, and only the last step failed.
		data["before"], data["unconfirmed"] = before, true
		return &answer{data, "Restored. " + info.text() + paired + "\nThe disk did not confirm the change, so keep the backup file. The desk you had is in " + before}, nil
	}
	if err != nil && there != nil {
		return nil, refused("The restore was cut off.", "Nothing is lost. The helper finishes it when it starts: pixel open")
	}
	if err != nil {
		return nil, refused("The desk's folder could not be changed.", "Your desk is as it was. The backup is in "+copied+".")
	}
	data["before"] = before
	return &answer{data, "Restored. " + info.text() + paired + "\nThe desk you had is in " + before}, nil
}
