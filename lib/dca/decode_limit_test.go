package dca

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestReadMetadataRejectsHugeLength(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("DCA1")
	binary.Write(&buf, binary.LittleEndian, int32(0x7FFFFFFF))
	buf.WriteString("{}")

	if _, err := NewDecoder(&buf).OpusFrame(); !errors.Is(err, ErrBadMetadataLen) {
		t.Fatalf("expected a huge metadata length to be rejected, got %v", err)
	}
}
