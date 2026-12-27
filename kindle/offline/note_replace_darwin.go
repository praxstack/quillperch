//go:build darwin && cgo

package main

/*
#include <copyfile.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/attr.h>
#include <sys/acl.h>
#include <sys/stat.h>
#include <unistd.h>

// Older SDKs do not declare the flag. The kernel check is optional.
#ifndef AT_NODELETEBUSY
#define AT_NODELETEBUSY 0
#endif

// Keep the creation date explicitly. Copying stat would also restore the old mtime and flags.
static int copyMetadata(int src, int dst) {
	struct stat st;
	struct attrlist attrs = { .bitmapcount = ATTR_BIT_MAP_COUNT,
		.commonattr = ATTR_CMN_CRTIME };
	if (fstat(src, &st)) return -1;
	if (!S_ISREG(st.st_mode)) { errno = EINVAL; return -1; }
	if (fcopyfile(src, dst, NULL, COPYFILE_ACL | COPYFILE_XATTR)) return -1;
	return fsetattrlist(dst, &attrs, &st.st_birthtimespec, sizeof(st.st_birthtimespec), 0);
}

// An older helper also copied the Finder lock onto its temporary files.
// Never unlock the note itself, or change a file with another name.
static int prepareTemp(const char *path, int recover) {
	int fd = open(path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
	if (fd < 0) return -1;
	struct stat st;
	if (fstat(fd, &st) == 0 && S_ISREG(st.st_mode) && st.st_nlink == 1) {
		if (recover && (st.st_flags & UF_IMMUTABLE) &&
			fchflags(fd, st.st_flags & ~UF_IMMUTABLE)) {
			close(fd);
			return -1;
		}
		acl_t acl = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
		if (acl) {
			acl_free(acl);
			if (acl_set_fd_np(fd, (acl_t)_FILESEC_REMOVE_ACL, ACL_TYPE_EXTENDED)) {
				close(fd);
				return -1;
			}
		}
	}
	return close(fd);
}

static int supportsSwap(const char *path) {
	struct attrlist attrs = { .bitmapcount = ATTR_BIT_MAP_COUNT,
		.volattr = ATTR_VOL_INFO | ATTR_VOL_CAPABILITIES };
	struct { uint32_t size; vol_capabilities_attr_t caps; } result;
	if (getattrlist(path, &attrs, &result, sizeof(result), 0) < 0) return 0;
	return result.caps.capabilities[VOL_CAPABILITIES_INTERFACES] & VOL_CAP_INT_RENAME_SWAP;
}
*/
import "C"

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func canSwap(dir string) bool {
	path := C.CString(dir)
	defer C.free(unsafe.Pointer(path))
	return C.supportsSwap(path) != 0
}

// Older kernels reject the flag. Some volumes do not support it either.
func busyUnsupported(err error) bool {
	return err == syscall.EINVAL || err == syscall.ENOTSUP || err == syscall.EOPNOTSUPP
}

// AT_NODELETEBUSY tests the inode, including descriptors opened under
// the original name. Test on a second link so we can still read the file.
func probeNote(name, check string) error {
	if err := os.Link(name, check); err != nil {
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
			return errors.ErrUnsupported
		}
		return err
	}
	err := unlinkUnlessBusy(check)
	if err != nil {
		if cleanup := os.Remove(check); cleanup != nil {
			return cleanup
		}
		if busyUnsupported(err) {
			return errors.ErrUnsupported
		}
	}
	return err
}

func prepareLeftover(name string) error {
	path := C.CString(name)
	defer C.free(unsafe.Pointer(path))
	if rc, err := C.prepareTemp(path, 1); rc != 0 {
		return err
	}
	return nil
}

func removeNoteTemp(name string) error {
	path := C.CString(name)
	defer C.free(unsafe.Pointer(path))
	if rc, err := C.prepareTemp(path, 0); rc != 0 {
		return err
	}
	if err := unlinkUnlessBusy(name); !busyUnsupported(err) {
		return err
	}
	return os.Remove(name)
}

var unlinkUnlessBusy = func(name string) error {
	if C.AT_NODELETEBUSY == 0 {
		return syscall.EINVAL
	}
	path := C.CString(name)
	defer C.free(unsafe.Pointer(path))
	if rc, err := C.unlinkat(C.AT_FDCWD, path, C.AT_NODELETEBUSY); rc != 0 {
		return err
	}
	return nil
}

func swapNotes(a, b string) error { return renameNote(a, b, C.RENAME_SWAP) }

var moveNote = func(a, b string) error { return renameNote(a, b, C.RENAME_EXCL) }

func renameNote(a, b string, flags C.uint) error {
	src, dst := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(src))
	defer C.free(unsafe.Pointer(dst))
	if rc, err := C.renameatx_np(C.AT_FDCWD, src, C.AT_FDCWD, dst, flags); rc != 0 {
		return err
	}
	return nil
}

func copyNoteMetadata(path string, dst *os.File) error {
	// A deny-delete ACL would also prevent removing the probe link.
	if err := syscall.Access(path, C._DELETE_OK); err != nil {
		return err
	}
	src, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	rc, err := C.copyMetadata(C.int(src.Fd()), C.int(dst.Fd()))
	runtime.KeepAlive(dst)
	if rc != 0 {
		return err
	}
	return nil
}
