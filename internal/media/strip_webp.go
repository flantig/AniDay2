package media

import "encoding/binary"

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
// RIFF size for the shorter body. The VP8X chunk is copied before its flag
// byte is changed, so the caller's buffer is never modified.
func stripWebP(data []byte) ([]byte, error) {
	chunks, err := webpChunks(data)
	if err != nil {
		return nil, err
	}
	if webpAnimated(chunks) {
		return nil, ErrAnimatedWebP
	}

	out := make([]byte, 12, len(data))
	copy(out, data[:12])
	for _, c := range chunks {
		if !webpKeep[c.fourCC] {
			continue
		}

		start := len(out)
		out = append(out, c.raw...)
		if c.fourCC == "VP8X" && len(c.raw) > 8 {
			out[start+8] &^= webpFlagEXIF | webpFlagXMP
		}
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))

	return out, nil
}
