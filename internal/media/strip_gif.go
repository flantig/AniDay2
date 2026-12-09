package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const (
	gifExtension  = 0x21
	gifDescriptor = 0x2C
	gifTrailer    = 0x3B
	gifAppLabel   = 0xFF
	gifComment    = 0xFE
)

// gifLoopForever is a NETSCAPE2.0 application extension with loop count 0.
var gifLoopForever = []byte{
	gifExtension, gifAppLabel, 0x0B,
	'N', 'E', 'T', 'S', 'C', 'A', 'P', 'E', '2', '.', '0',
	0x03, 0x01, 0x00, 0x00, 0x00,
}

// stripGIF rewrites a GIF without decoding pixels: a GIF89a header, the
// original screen descriptor and global colour table, a NETSCAPE2.0 loop-
// forever block, then every block keepGIFExtension allows (dropping comments,
// XMP and any old loop block but keeping an ICC profile). Frames are counted
// from image descriptors to enforce the animation limits. A missing trailer
// at a block boundary is tolerated; anything after the trailer is dropped.
func stripGIF(data []byte) ([]byte, error) {
	if len(data) < 13 {
		return nil, errTruncated
	}

	pos := 13 + gifColorTableSize(data[10])
	if pos > len(data) {
		return nil, errTruncated
	}

	out := make([]byte, 0, len(data)+len(gifLoopForever))
	out = append(out, gif89Magic...)
	out = append(out, data[6:pos]...)
	out = append(out, gifLoopForever...)

	frames := 0
	for pos < len(data) && data[pos] != gifTrailer {
		end, keep, isFrame, err := gifBlockEnd(data, pos)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, data[pos:end]...)
		}
		if isFrame {
			frames++
		}
		pos = end
	}

	width := int(binary.LittleEndian.Uint16(data[6:]))
	height := int(binary.LittleEndian.Uint16(data[8:]))
	if err := checkAnimLimits(width, height, frames); err != nil {
		return nil, err
	}

	return append(out, gifTrailer), nil
}

// gifBlockEnd measures the extension or image block starting at pos and says
// whether to keep it (see keepGIFExtension) and whether it is a frame.
func gifBlockEnd(data []byte, pos int) (end int, keep, isFrame bool, err error) {
	switch data[pos] {
	case gifExtension:
		if pos+2 > len(data) {
			return 0, false, false, errTruncated
		}
		if end, err = skipGIFSubBlocks(data, pos+2); err != nil {
			return 0, false, false, err
		}
		return end, keepGIFExtension(data[pos+1 : end]), false, nil
	case gifDescriptor:
		if pos+11 > len(data) {
			return 0, false, false, errTruncated
		}
		// Descriptor (10 bytes), optional local colour table, LZW minimum code size.
		dataStart := pos + 10 + gifColorTableSize(data[pos+9]) + 1
		end, err = skipGIFSubBlocks(data, dataStart)
		return end, true, true, err
	default:
		return 0, false, false, fmt.Errorf("%w: unknown GIF block 0x%02X", ErrInvalidImage, data[pos])
	}
}

// keepGIFExtension gets an extension from its label byte on. Graphic control
// and plain text extensions are rendering data and stay; comments go; of the
// application extensions only the ICC colour profile (ICCRGBG1) stays, since
// colour data is kept for every format. XMP and old loop blocks go.
func keepGIFExtension(ext []byte) bool {
	switch ext[0] {
	case gifComment:
		return false
	case gifAppLabel:
		return bytes.HasPrefix(ext[1:], []byte("\x0BICCRGBG1"))
	}

	return true
}

// skipGIFSubBlocks walks length-prefixed sub-blocks from pos and returns the
// index just past the zero-length terminator.
func skipGIFSubBlocks(data []byte, pos int) (int, error) {
	for {
		if pos >= len(data) {
			return 0, errTruncated
		}

		size := int(data[pos])
		pos += 1 + size
		if size == 0 {
			return pos, nil
		}
	}
}

// gifColorTableSize returns the byte size of the colour table described by a
// packed field (screen or image descriptor): 3 * 2^(n+1) when bit 7 is set.
func gifColorTableSize(packed byte) int {
	if packed&0x80 == 0 {
		return 0
	}

	return 3 << (packed&0x07 + 1)
}
