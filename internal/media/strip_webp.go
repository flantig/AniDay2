package media

import (
	"bytes"
	"encoding/binary"
)

const (
	webpFlagAnimation = 0x02
	webpFlagXMP       = 0x04
	webpFlagEXIF      = 0x08
)

// webpKeep lists the chunks a stripped WebP keeps: the VP8X header, colour
// profile, alpha and image data. EXIF, XMP and unknown chunks are dropped.
var webpKeep = map[string]bool{"VP8X": true, "ICCP": true, "ALPH": true, "VP8 ": true, "VP8L": true}

type riffChunk struct {
	fourCC string
	raw    []byte // header, payload and pad byte, as stored
}

func isWebP(data []byte) bool {
	return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

// webpChunks splits the RIFF body into chunks, honouring the declared RIFF
// size (trailing bytes are ignored) and the pad byte after odd-sized payloads.
func webpChunks(data []byte) ([]riffChunk, error) {
	end := 8 + uint64(binary.LittleEndian.Uint32(data[4:8]))
	if end > uint64(len(data)) {
		return nil, errTruncated
	}

	var chunks []riffChunk
	for pos := uint64(12); pos < end; {
		if pos+8 > end {
			return nil, errTruncated
		}

		size := uint64(binary.LittleEndian.Uint32(data[pos+4:]))
		next := pos + 8 + size + size&1
		if next > end {
			return nil, errTruncated
		}

		chunks = append(chunks, riffChunk{fourCC: string(data[pos : pos+4]), raw: data[pos:next]})
		pos = next
	}

	return chunks, nil
}

// isAnimatedWebP reports whether data is a WebP whose VP8X header sets the
// animation flag or that carries ANIM or ANMF chunks. Malformed RIFF data
// reports false and is left to the decoder to reject.
func isAnimatedWebP(data []byte) bool {
	if !isWebP(data) {
		return false
	}

	chunks, err := webpChunks(data)

	return err == nil && webpAnimated(chunks)
}

// webpAnimated checks the VP8X animation flag and the ANIM and ANMF chunks.
func webpAnimated(chunks []riffChunk) bool {
	for _, c := range chunks {
		switch c.fourCC {
		case "ANIM", "ANMF":
			return true
		case "VP8X":
			if len(c.raw) > 8 && c.raw[8]&webpFlagAnimation != 0 {
				return true
			}
		}
	}

	return false
}

// stripWebP rejects animated WebP, keeps only webpKeep chunks, clears the
// VP8X EXIF and XMP flag bits (ICC and alpha flags stay) and rewrites the
// RIFF size for the shorter body. Orientation 2..8 from the first EXIF chunk
// is re-emitted as a minimal EXIF chunk at the end with the EXIF flag set,
// but only when a VP8X header exists, since the simple format cannot carry
// EXIF. Kept chunks are copied before edits, so the input is never modified.
func stripWebP(data []byte) ([]byte, error) {
	chunks, err := webpChunks(data)
	if err != nil {
		return nil, err
	}
	if webpAnimated(chunks) {
		return nil, ErrAnimatedWebP
	}

	orient := webpOrientation(chunks)
	flagsAt := -1
	out := make([]byte, 12, len(data))
	copy(out, data[:12])
	for _, c := range chunks {
		if !webpKeep[c.fourCC] {
			continue
		}

		start := len(out)
		out = append(out, c.raw...)
		if c.fourCC == "VP8X" && len(c.raw) > 8 && flagsAt < 0 {
			flagsAt = start + 8
			out[flagsAt] &^= webpFlagEXIF | webpFlagXMP
		}
	}

	if orient > 1 && flagsAt >= 0 {
		out = appendRIFFChunk(out, "EXIF", writeMinimalTIFF(orient))
		out[flagsAt] |= webpFlagEXIF
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))

	return out, nil
}

// webpOrientation reads Orientation from the first EXIF chunk, tolerating
// writers that keep the JPEG "Exif\0\0" prefix in front of the TIFF data.
func webpOrientation(chunks []riffChunk) uint16 {
	for _, c := range chunks {
		if c.fourCC == "EXIF" {
			payload := c.raw[8 : 8+binary.LittleEndian.Uint32(c.raw[4:8])]
			return readOrientation(bytes.TrimPrefix(payload, []byte(exifHeader)))
		}
	}

	return 0
}

// appendRIFFChunk appends one RIFF chunk (FourCC, little-endian size,
// payload and a zero pad byte after odd-sized payloads) to out.
func appendRIFFChunk(out []byte, fourCC string, payload []byte) []byte {
	out = append(out, fourCC...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(payload)))
	out = append(out, payload...)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}

	return out
}
