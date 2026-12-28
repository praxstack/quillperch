package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Computers without the Mac app run this same helper on its own, with
// -headless. It keeps the desk, syncs it with a Kindle and answers pixel on the
// control socket. "pixel open" asks it for a page and shows that in a browser.
func headlessTarget() bool { return runtime.GOOS != "darwin" && !readerTarget() }

// dataFolder is the one place for the desk, its pairing and its socket.
func dataFolder() string {
	if folder := os.Getenv("QUILLPERCH_DATA"); folder != "" {
		return folder
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LocalAppData"); filepath.IsAbs(local) {
			return filepath.Join(local, "Quillperch")
		}
		return filepath.Join(home, "AppData", "Local", "Quillperch")
	}
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "quillperch")
	}
	return filepath.Join(home, ".local", "share", "quillperch")
}

// inUserFolder is asked on Windows, where the user's own folders are what keeps
// other accounts away from the desk and its keys.
func inUserFolder(folder string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	folder = realFolder(folder)
	for _, own := range []string{home, os.Getenv("LocalAppData")} {
		if filepath.IsAbs(own) && strings.HasPrefix(strings.ToLower(folder), strings.ToLower(realFolder(own))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// realFolder follows links and writes out short names such as RUNNER~1, as far
// as the path exists.
func realFolder(folder string) string {
	folder = filepath.Clean(folder)
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		return real
	}
	if parent := filepath.Dir(folder); parent != folder {
		return filepath.Join(realFolder(parent), filepath.Base(folder))
	}
	return folder
}

// runHeadless prepares the folder and runs until it is told to stop.
func runHeadless(listen string) error {
	folder := dataFolder()
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		return errSave
	}
	if runtime.GOOS == "windows" && !inUserFolder(folder) {
		return errors.New("QUILLPERCH_DATA must be inside your own user folder")
	}
	if err := os.MkdirAll(filepath.Dir(folder), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := closeToOthers(folder); err != nil {
		return err
	}
	if lock, err := holdData(folder, true, 0); err == nil {
		if err = errors.Join(finishAdoption(folder), lock.Close()); err != nil {
			return err
		}
	}
	// Held until this process ends.
	lock, err := holdData(folder, false, 15*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	if _, err = os.Lstat(filepath.Join(folder, adoptNote)); err == nil {
		return errors.New("a restore was cut off, start the helper again")
	}
	desk := filepath.Join(folder, "desk")
	// Only a missing desk is created. A damaged one is left for a person.
	_, err = os.Lstat(desk)
	sync := filepath.Join(folder, "Sync")
	if _, err := os.Lstat(sync); err != nil {
		sync = ""
	}
	return run(desk, os.IsNotExist(err), false, false, false, false, "", "", sync, listen, filepath.Join(folder, "control.sock"))
}

// onStop returns a channel that closes when the system or the person asks the
// helper to stop.
func onStop() chan struct{} {
	stop, asked := make(chan struct{}), make(chan os.Signal, 1)
	signal.Notify(asked, os.Interrupt, syscall.SIGTERM)
	go func() { <-asked; close(stop) }()
	return stop
}

// notesHere is false where folders of notes cannot be linked safely yet.
const notesHere = runtime.GOOS != "windows"

// headlessRoutes stand in for what the Mac app does itself.
func (a *app) headlessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /close", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
		a.closeOnce.Do(func() { close(a.closing) })
	})
	// The address holds a key that works once, within five minutes. An open
	// page keeps working until the new one takes over.
	mux.HandleFunc("POST /page", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.grant, a.expires = secret(), time.Now().Add(5*time.Minute)
		address := "http://" + a.listenHost + "/#" + a.grant
		a.mu.Unlock()
		controlReply(w, map[string]string{"url": address})
	})
	if !notesHere {
		mux.HandleFunc("POST /notes", func(w http.ResponseWriter, r *http.Request) {
			controlFail(w, 422, "Notes folders cannot be linked on Windows yet.")
		})
	}
	for _, route := range []string{"GET /screenshot", "POST /calendar", "POST /reminders"} {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) { controlFail(w, 501, "mac only") })
	}
}

// here words a message for the computer that shows it.
func here(message string) string {
	if !headlessTarget() {
		return message
	}
	return strings.NewReplacer("This Mac", "This computer", "this Mac", "this computer").Replace(message)
}

func complain(err error) { fmt.Fprintln(os.Stderr, "Quillperch helper:", err) }
