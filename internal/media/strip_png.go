package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

const pngSignature = "\x89PNG\r\n\x1a\n"

// maxPNGChunks caps how many chunks pngChunks will slice, so a file packed
// with empty chunks cannot grow the chunk list without bound. A legitimate
// 8 MiB APNG with 300 frames split into 8 KiB data chunks stays far below.
const maxPNGChunks = 10_000

// pngKeep lists the chunks a stripped still PNG keeps: decoding data plus the
// colour chunks, HDR cICP, mDCv and cLLi included. Everything else (text,
// eXIf, tIME, pHYs, private chunks and stray APNG chunks) is dropped.
var pngKeep = map[string]bool{
	"IHDR": true, "PLTE": true, "tRNS": true, "IDAT": true, "IEND": true,
	"iCCP": true, "sRGB": true, "gAMA": true, "cHRM": true, "sBIT": true,
	"cICP": true, "mDCv": true, "cLLi": true,
}

type pngChunk struct {
	typ  string
	data []byte // payload only
	raw  []byte // length, type, payload and CRC, as stored
}

// pngChunks splits a PNG after its signature into chunks, slicing data without
// copying. It requires IHDR first and stops at IEND, so trailing bytes are
// ignored; a missing IEND or a chunk running past the end is truncation, and
// more than maxPNGChunks chunks is ErrInvalidImage.
// CRCs are not checked here; image/png verifies those it decodes.
func pngChunks(data []byte) ([]pngChunk, error) {
	var chunks []pngChunk

	for pos := len(pngSignature); ; {
		if pos+12 > len(data) {
			return nil, errTruncated
		}

		size := uint64(binary.BigEndian.Uint32(data[pos:]))
		end := uint64(pos) + 12 + size
		if end > uint64(len(data)) {
			return nil, errTruncated
		}

		c := pngChunk{
			typ:  string(data[pos+4 : pos+8]),
			data: data[pos+8 : end-4],
			raw:  data[pos:end],
		}
		if len(chunks) == maxPNGChunks {
			return nil, fmt.Errorf("%w: more than %d PNG chunks", ErrInvalidImage, maxPNGChunks)
		}
		if len(chunks) == 0 && c.typ != "IHDR" {
			return nil, fmt.Errorf("%w: PNG does not start with IHDR", ErrInvalidImage)
		}

		chunks = append(chunks, c)
		if c.typ == "IEND" {
			return chunks, nil
		}
		pos = int(end)
	}
}

// appendPNGChunk appends a complete chunk (length, type, payload, CRC over
// type and payload) to out.
func appendPNGChunk(out []byte, typ string, payload []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
	start := len(out)
	out = append(out, typ...)
	out = append(out, payload...)

	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
}

// stripPNG converts animated PNGs (2+ frames) to GIF and otherwise rewrites
// the PNG keeping only pngKeep chunks. Orientation 2..8 from the first eXIf
// becomes a minimal eXIf placed right after IHDR, ahead of IDAT.
func stripPNG(ctx context.Context, data []byte) ([]byte, error) {
	chunks, err := pngChunks(data)
	if err != nil {
		return nil, err
	}

	anim, err := parseAPNG(chunks)
	if err != nil {
		return nil, err
	}
	if anim != nil {
		return convertAPNG(ctx, anim)
	}

	orient := pngOrientation(chunks)
	out := make([]byte, 0, len(data))
	out = append(out, pngSignature...)

	for _, c := range chunks {
		if pngKeep[c.typ] {
			out = append(out, c.raw...)
		}
		if c.typ == "IHDR" && orient > 1 {
			out = appendPNGChunk(out, "eXIf", writeMinimalTIFF(orient))
		}
	}

	return out, nil
}

// pngOrientation reads Orientation from the first eXIf chunk, tolerating
// writers that wrongly keep the JPEG "Exif\0\0" prefix.
func pngOrientation(chunks []pngChunk) uint16 {
	for _, c := range chunks {
		if c.typ == "eXIf" {
			return readOrientation(bytes.TrimPrefix(c.data, []byte(exifHeader)))
		}
	}

	return 0
}
