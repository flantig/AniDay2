package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const (
	jpegSOI  = 0xD8
	jpegEOI  = 0xD9
	jpegSOS  = 0xDA
	jpegAPP0 = 0xE0
	jpegAPP1 = 0xE1
	jpegAPP2 = 0xE2
	jpegAPPE = 0xEE
	jpegAPPF = 0xEF
	jpegCOM  = 0xFE
)

// stripJPEG copies the structural segments (DQT, DHT, SOFn, DRI, SOS plus
// entropy data, EOI) and drops every APPn and COM except APP2 ICC_PROFILE and
// APP14 Adobe, which carry colour data. Orientation 2..8 from the first Exif
// APP1 is re-emitted as a minimal APP1 right after SOI. Bytes after EOI are
// dropped, and a stream that ends before EOI is rejected as truncated.
func stripJPEG(data []byte) ([]byte, error) {
	body := make([]byte, 0, len(data))
	var orient uint16

	for pos := 2; ; {
		seg, err := readJPEGSegment(data, pos)
		if err != nil {
			return nil, err
		}
		if seg.marker == jpegEOI {
			return assembleJPEG(append(body, 0xFF, jpegEOI), orient), nil
		}

		if seg.marker == jpegAPP1 && orient == 0 && bytes.HasPrefix(seg.payload, []byte(exifHeader)) {
			orient = readOrientation(seg.payload[len(exifHeader):])
		}
		if keepJPEGSegment(seg.marker, seg.payload) {
			body = append(body, 0xFF, seg.marker)
			body = append(body, data[seg.lengthAt:seg.end]...)
		}

		pos = seg.end
		if seg.marker == jpegSOS {
			if pos, err = jpegScanEnd(data, seg.end); err != nil {
				return nil, err
			}
			body = append(body, data[seg.end:pos]...)
		}
	}
}

type jpegSegment struct {
	marker   byte
	lengthAt int    // index of the length field (== end for standalone markers)
	end      int    // index just past the segment
	payload  []byte // bytes after the length field
}

// readJPEGSegment reads the next marker at or after pos the way libjpeg's
// next_marker does: extraneous non-0xFF bytes are skipped, then 0xFF fill
// bytes, and a stuffed FF 00 outside a scan is junk too, so junk never
// reaches the output. Standalone markers (RSTn, TEM, EOI) have no length or
// payload; a stray SOI is invalid, and running out of data while searching
// or a length past the data is truncation.
func readJPEGSegment(data []byte, pos int) (jpegSegment, error) {
	for {
		for pos < len(data) && data[pos] != 0xFF {
			pos++
		}
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			return jpegSegment{}, errTruncated
		}
		if data[pos] != 0x00 {
			break
		}
		pos++
	}

	seg := jpegSegment{marker: data[pos], lengthAt: pos + 1, end: pos + 1}
	switch m := seg.marker; {
	case m == jpegEOI, m >= 0xD0 && m <= 0xD7, m == 0x01:
		return seg, nil
	case m == jpegSOI:
		return jpegSegment{}, fmt.Errorf("%w: unexpected JPEG marker 0x%02X", ErrInvalidImage, m)
	}

	if seg.lengthAt+2 > len(data) {
		return jpegSegment{}, errTruncated
	}
	seg.end = seg.lengthAt + int(binary.BigEndian.Uint16(data[seg.lengthAt:]))
	if seg.end < seg.lengthAt+2 || seg.end > len(data) {
		return jpegSegment{}, errTruncated
	}
	seg.payload = data[seg.lengthAt+2 : seg.end]

	return seg, nil
}

// jpegScanEnd returns the index of the 0xFF that starts the first real marker
// after entropy-coded data, skipping byte stuffing (FF 00) and restart markers
// (FF D0..D7). Fill bytes (FF FF) count as the start of the next marker.
func jpegScanEnd(data []byte, pos int) (int, error) {
	for {
		i := bytes.IndexByte(data[pos:], 0xFF)
		if i < 0 || pos+i+1 >= len(data) {
			return 0, errTruncated
		}

		pos += i
		next := data[pos+1]
		if next != 0x00 && (next < 0xD0 || next > 0xD7) {
			return pos, nil
		}
		pos += 2
	}
}

// keepJPEGSegment drops APPn and COM, keeping APP2 ICC_PROFILE and APP14
// Adobe (decoding-critical colour transform for CMYK and YCCK images).
func keepJPEGSegment(marker byte, payload []byte) bool {
	switch {
	case marker == jpegAPP2:
		return bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00"))
	case marker == jpegAPPE:
		return bytes.HasPrefix(payload, []byte("Adobe"))
	case marker >= jpegAPP0 && marker <= jpegAPPF, marker == jpegCOM:
		return false
	default:
		return true
	}
}

// assembleJPEG prefixes body with SOI and, for orientation 2..8, a minimal
// APP1 (length field 34: "Exif\0\0" plus the 26-byte TIFF).
func assembleJPEG(body []byte, orient uint16) []byte {
	out := make([]byte, 0, len(body)+38)
	out = append(out, 0xFF, jpegSOI)

	if orient > 1 {
		payload := append([]byte(exifHeader), writeMinimalTIFF(orient)...)
		out = append(out, 0xFF, jpegAPP1)
		out = binary.BigEndian.AppendUint16(out, uint16(len(payload)+2))
		out = append(out, payload...)
	}

	return append(out, body...)
}
