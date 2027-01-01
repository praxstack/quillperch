package managed

import (
	"syscall"
	"unsafe"
)

// macOS ACLs can grant writes even with mode 0644. Refuse extended security
// entries, including ones we cannot read. The helper is built without cgo.
func safeACL(path string) bool {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return false
	}
	// sys/attr.h: ATTR_BIT_MAP_COUNT, ATTR_CMN_EXTENDED_SECURITY.
	attrs := [6]uint32{5, 0x00400000}
	// A length and one attrreference_t (offset, byte count). No data
	// follows the reference when the file has no extended ACL.
	var result [3]uint32
	const noFollow = 1
	_, _, errno := syscall.Syscall6(syscall.SYS_GETATTRLIST, uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&result)), unsafe.Sizeof(result), noFollow, 0)
	return errno == 0 && result[0] == uint32(unsafe.Sizeof(result)) && result[2] == 0
}
