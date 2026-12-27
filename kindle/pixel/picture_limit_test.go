package main

import (
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A small file can claim a huge size. It must be refused from its header,
// before any memory is set aside for the pixels.
func TestPictureTooManyPixels(t *testing.T) {
	head := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	head = binary.BigEndian.AppendUint32(head, 8193)
	head = binary.BigEndian.AppendUint32(head, 8192)
	head = append(head, 8, 0, 0, 0, 0)
	head = binary.BigEndian.AppendUint32(head, crc32.ChecksumIEEE(head[12:]))
	path := filepath.Join(t.TempDir(), "huge.png")
	os.WriteFile(path, head, 0600)
	if _, err := convertFile(path); err == nil || !strings.Contains(err.Error(), "64 megapixels") {
		t.Fatal(err)
	}
}
