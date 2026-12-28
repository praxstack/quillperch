package main

import (
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	_ "time/tzdata" // Windows has no zone files, and calendar links name zones
	"unsafe"
)

// The other half of system_unix.go. Windows has no owner or mode on a file that
// Go can read. Everything the helper keeps is in the user's own AppData folder,
// which Windows closes to other accounts. That rule stands in for the checks
// that the other systems make here.
const (
	// Opens the link itself, which is then not a regular file or a folder.
	noFollow   = syscall.FILE_FLAG_OPEN_REPARSE_POINT
	noWait     = 0
	folderOnly = 0

	maxSocketPath = 107
)

var errBusy = errors.New("another process holds the lock")
var errNoSwap error = syscall.ENOTSUP

// Windows has no way to sync a folder. NTFS keeps a journal of names instead.
var syncFolder = func(*os.File) error { return nil }

func ownedBy(os.FileInfo, uint32) bool { return true }
func ownedByUser(os.FileInfo) bool     { return true }
func onlyMine(info os.FileInfo) bool   { return info.IsDir() || info.Mode().IsRegular() }
func closedToOthers(os.FileInfo) bool  { return true }

var security = syscall.NewLazyDLL("advapi32.dll")
var readDescriptor = security.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
var setFileSecurity = security.NewProc("SetFileSecurityW")

// closeToOthers gives the folder, what is in it and what is made in it later, to
// this user, Windows itself and its administrators. It is what mode 0700 is
// elsewhere. A folder that someone shared before does not stay shared.
func closeToOthers(folder string) error {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	id, err := user.User.Sid.String()
	if err != nil {
		return err
	}
	rules, err := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;" + id + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	var descriptor uintptr
	if ok, _, err := readDescriptor.Call(uintptr(unsafe.Pointer(rules)), 1, uintptr(unsafe.Pointer(&descriptor)), 0); ok == 0 {
		return err
	}
	defer syscall.LocalFree(syscall.Handle(descriptor))
	// The folder comes first, so nobody else can add to it meanwhile.
	return filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return nil // a link, whose target is not ours to change
		}
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		const accessList = 4
		if ok, _, err := setFileSecurity.Call(uintptr(unsafe.Pointer(name)), accessList, descriptor); ok == 0 && !os.IsNotExist(err) {
			return err
		}
		return nil
	})
}

// pageUser is not asked on Windows, where other accounts cannot read the
// arguments of the browser.
func pageUser(string, string) (uint32, bool) { return uint32(os.Getuid()), true }

// bindControl listens on this computer only. Windows cannot say which user is
// connected, so the file in the socket's place holds the address and a secret.
// Only this user can read it, and every request has to bring the secret.
func bindControl(path string) (net.Listener, error) {
	if old, err := os.Lstat(path); err == nil && !old.Mode().IsRegular() {
		return nil, errControl
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errControl
	}
	if replaceFile(path, []byte(ln.Addr().String()+" "+secret())) != nil {
		ln.Close()
		return nil, errControl
	}
	return ln, nil
}

func controlKey(path string, routes http.Handler) http.Handler {
	raw, err := os.ReadFile(path)
	_, key, ok := strings.Cut(string(raw), " ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err != nil || !ok || len(key) < 32 || !sameSecret(r.Header.Get("X-Pixel-Control"), key) {
			w.WriteHeader(403)
			return
		}
		routes.ServeHTTP(w, r)
	})
}

// The secret in bindControl stands in for this check.
func peerUser(net.Conn) (uint32, bool) { return uint32(os.Getuid()), true }

var kernel = syscall.NewLazyDLL("kernel32.dll")
var lockFileEx = kernel.NewProc("LockFileEx")
var diskFree = kernel.NewProc("GetDiskFreeSpaceExW")

// lockFile does not wait. A taken lock gives errBusy.
func lockFile(f *os.File, exclusive bool) error {
	flags := uintptr(1) // fail immediately
	if exclusive {
		flags |= 2
	}
	if ok, _, err := lockFileEx.Call(f.Fd(), flags, 0, 1, 0, uintptr(unsafe.Pointer(new(syscall.Overlapped)))); ok == 0 {
		if err == syscall.Errno(33) || err == syscall.Errno(997) { // held by someone else
			return errBusy
		}
		return err
	}
	return nil
}

// leaseFolder locks a file inside the folder, because Windows locks files only.
// Closing the result ends the lock.
func leaseFolder(dir *os.File, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir.Name(), ".lease"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockFile(f, exclusive); err != nil {
		f.Close()
		return nil, err
	}
	return f, dir.Close()
}

func volumeType(string) int64 { return 0 }

func freeBytes(dir string) (uint64, bool) {
	name, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var free uint64
	ok, _, _ := diskFree.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&free)), 0, 0)
	return free, ok != 0
}

// Linked note folders need a file's identity and an exclusive rename, which
// this helper does not have on Windows yet. notesHere turns them off.
func canWrite(string) bool                         { return false }
func fileNumber(os.FileInfo) (volume, file uint64) { return 0, 0 }

func notHere(err error) bool { return errors.Is(err, os.ErrNotExist) }

// Only a Kindle uses these.
func ownGroup(*exec.Cmd)                           {}
func closeOnExec(int)                              {}
func ignoreBrokenPipe()                            {}
func axisLimit(*os.File, uintptr) ([6]int32, bool) { return [6]int32{}, false }
