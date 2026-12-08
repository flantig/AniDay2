package media

import "encoding/binary"

const (
	exifHeader     = "Exif\x00\x00"
	tagOrientation = 0x0112
	tiffTypeShort  = 3
)

// readOrientation returns the EXIF Orientation from a TIFF structure (the
// bytes after "Exif\0\0" in a JPEG APP1, or a PNG eXIf payload). Only IFD0 is
// read, every offset is bounds-checked, and 0 is returned when the tag is
// absent, malformed or outside 1..8, so callers never act on a bad value.
func readOrientation(tiff []byte) uint16 {
	if len(tiff) < 8 {
		return 0
	}

	var order binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 0
	}

	ifd := uint64(order.Uint32(tiff[4:8]))
	if ifd+2 > uint64(len(tiff)) {
		return 0
	}

	count := uint64(order.Uint16(tiff[ifd:]))
	for i := range count {
		off := ifd + 2 + 12*i
		if off+12 > uint64(len(tiff)) {
			return 0
		}

		entry := tiff[off : off+12]
		if order.Uint16(entry[0:2]) != tagOrientation {
			continue
		}
		if order.Uint16(entry[2:4]) != tiffTypeShort || order.Uint32(entry[4:8]) != 1 {
			return 0
		}

		if v := order.Uint16(entry[8:10]); v >= 1 && v <= 8 {
			return v
		}
		return 0
	}

	return 0
}

// writeMinimalTIFF builds a 26-byte big-endian TIFF holding only IFD0 with a
// single Orientation SHORT entry and a zero next-IFD offset. Prefixed with
// "Exif\0\0" it is the 34-byte payload of a minimal JPEG APP1 segment.
func writeMinimalTIFF(orient uint16) []byte {
	tiff := make([]byte, 26)
	copy(tiff, "MM\x00*")
	binary.BigEndian.PutUint32(tiff[4:], 8)
	binary.BigEndian.PutUint16(tiff[8:], 1)
	binary.BigEndian.PutUint16(tiff[10:], tagOrientation)
	binary.BigEndian.PutUint16(tiff[12:], tiffTypeShort)
	binary.BigEndian.PutUint32(tiff[14:], 1)
	binary.BigEndian.PutUint16(tiff[18:], orient)

	return tiff
}
