package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/jpeg"
	"testing"
)

// buildJPEGSegment builds one marker segment with a big-endian length field.
func buildJPEGSegment(marker byte, payload []byte) []byte {
	seg := []byte{0xFF, marker}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	return append(seg, payload...)
}

// exifTIFF builds a little-endian TIFF whose IFD0 holds tag (normally
// Orientation) with value orient and a GPS IFD pointer; the GPS IFD points at
// "SECRET-GPS" and IFD1 at a fake "THUMBNAIL" payload, so tests can prove
// all of it is gone after stripping.
func exifTIFF(tag, orient uint16) []byte {
	le := binary.LittleEndian
	entry := func(b []byte, tag, typ uint16, count, value uint32) []byte {
		b = le.AppendUint16(b, tag)
		b = le.AppendUint16(b, typ)
		b = le.AppendUint32(b, count)
		return le.AppendUint32(b, value)
	}

	b := le.AppendUint32([]byte("II*\x00"), 8)
	b = le.AppendUint16(b, 2)               // IFD0 at 8
	b = entry(b, tag, 3, 1, uint32(orient)) // SHORT value sits in the low bytes
	b = entry(b, 0x8825, 4, 1, 38)          // GPS IFD pointer
	b = le.AppendUint32(b, 68)              // next IFD (IFD1)
	b = le.AppendUint16(b, 1)               // GPS IFD at 38
	b = entry(b, 0x0012, 2, 11, 56)         // GPSMapDatum -> string at 56
	b = le.AppendUint32(b, 0)
	b = append(b, "SECRET-GPS\x00\x00"...) // 56..67
	b = le.AppendUint16(b, 2)              // IFD1 at 68
	b = entry(b, 0x0201, 4, 1, 98)         // thumbnail offset
	b = entry(b, 0x0202, 4, 1, 9)          // thumbnail length
	b = le.AppendUint32(b, 0)
	return append(b, "THUMBNAIL"...) // 98
}

// taggedJPEG encodes a gradient JPEG and injects APP1 Exif (orientation via
// tag/orient), COM, APP13 IPTC, APP2 ICC_PROFILE and APP14 Adobe after SOI.
func taggedJPEG(tb testing.TB, tag, orient uint16) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradientImage(24, 16), &jpeg.Options{Quality: 90}); err != nil {
		tb.Fatalf("jpeg.Encode: %v", err)
	}

	inject := bytes.Join([][]byte{
		buildJPEGSegment(jpegAPP1, append([]byte(exifHeader), exifTIFF(tag, orient)...)),
		buildJPEGSegment(jpegCOM, []byte("SECRET-COMMENT")),
		buildJPEGSegment(0xED, []byte("Photoshop 3.0\x00SECRET-IPTC")),
		buildJPEGSegment(jpegAPP2, []byte("ICC_PROFILE\x00\x01\x01fake-icc")),
		buildJPEGSegment(jpegAPPE, []byte("Adobe\x00\x64\x00\x00\x00\x00\x01")),
	}, nil)

	src := buf.Bytes()
	return append(append(append([]byte{}, src[:2]...), inject...), src[2:]...)
}

// jpegHeaderMarkers lists the markers before SOS, using the segment lengths.
func jpegHeaderMarkers(tb testing.TB, data []byte) []byte {
	tb.Helper()
	var markers []byte
	for pos := 2; pos+4 <= len(data); {
		m := data[pos+1]
		markers = append(markers, m)
		if m == jpegSOS {
			return markers
		}
		pos += 2 + int(binary.BigEndian.Uint16(data[pos+2:]))
	}
	tb.Fatalf("no SOS found")
	return nil
}

func TestStripJPEGKeepsColourAndOrientationOnly(t *testing.T) {
	src := taggedJPEG(t, tagOrientation, 6)
	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}

	got := jpegHeaderMarkers(t, out)
	if got[0] != jpegAPP1 || got[1] != jpegAPP2 || got[2] != jpegAPPE {
		t.Fatalf("markers = % X, want APP1, APP2, APP14 first", got)
	}
	if bytes.Count(got, []byte{jpegAPP1}) != 1 || bytes.Contains(got, []byte{jpegCOM}) || bytes.Contains(got, []byte{0xED}) {
		t.Fatalf("unexpected markers % X", got)
	}

	app1Len := binary.BigEndian.Uint16(out[4:])
	if app1Len != 34 || readOrientation(out[6+len(exifHeader):4+int(app1Len)]) != 6 {
		t.Fatalf("APP1 length %d or orientation wrong", app1Len)
	}
	if !bytes.Contains(out, []byte("ICC_PROFILE\x00\x01\x01fake-icc")) || !bytes.Contains(out, []byte("Adobe\x00\x64")) {
		t.Fatalf("ICC or Adobe segment not kept byte for byte")
	}
	assertNoSecrets(t, out)
	assertSamePixels(t, decodePixels(t, src), decodePixels(t, out))

	again, err := StripMetadata(context.Background(), out)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("stripping twice changed the output (err=%v)", err)
	}
}

func TestStripJPEGNoOrientationSegment(t *testing.T) {
	cases := map[string][]byte{
		"orientation 1":          taggedJPEG(t, tagOrientation, 1),
		"orientation tag absent": taggedJPEG(t, 0x010F, 6),
	}
	for name, src := range cases {
		out, err := StripMetadata(context.Background(), src)
		if err != nil {
			t.Fatalf("%s: StripMetadata: %v", name, err)
		}
		if markers := jpegHeaderMarkers(t, out); bytes.Contains(markers, []byte{jpegAPP1}) {
			t.Fatalf("%s: unexpected APP1 in % X", name, markers)
		}
		assertNoSecrets(t, out)
	}
}

func TestStripJPEGRejectsTruncated(t *testing.T) {
	src := taggedJPEG(t, tagOrientation, 6)
	for _, n := range []int{3, 10, len(src) / 2, len(src) - 2} {
		if _, err := StripMetadata(context.Background(), src[:n]); !errors.Is(err, ErrInvalidImage) {
			t.Fatalf("len %d: err = %v, want ErrInvalidImage", n, err)
		}
	}
}

func TestReadOrientationRoundTrip(t *testing.T) {
	for v := uint16(1); v <= 8; v++ {
		if got := readOrientation(writeMinimalTIFF(v)); got != v {
			t.Fatalf("round trip %d -> %d", v, got)
		}
	}
	if got := readOrientation(exifTIFF(tagOrientation, 9)); got != 0 {
		t.Fatalf("out-of-range orientation read as %d", got)
	}
}

// TestStripJPEGSkipsJunkBetweenSegments puts non-0xFF bytes and a stuffed
// FF 00 between header segments, as some encoders do. libjpeg and Go's
// image/jpeg skip them with a warning, so stripping must too, and the
// output must equal stripping the clean file.
func TestStripJPEGSkipsJunkBetweenSegments(t *testing.T) {
	clean := taggedJPEG(t, tagOrientation, 6)
	cut := 2 + 2 + int(binary.BigEndian.Uint16(clean[4:])) // just past the Exif APP1
	junk := []byte{0x00, 0x12, 0x34, 0xFF, 0x00, 0xAB}
	src := append(append(append([]byte{}, clean[:cut]...), junk...), clean[cut:]...)

	want, err := StripMetadata(context.Background(), clean)
	if err != nil {
		t.Fatalf("strip clean: %v", err)
	}
	got, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("strip with junk: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("junk changed the stripped output")
	}
	if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
		t.Fatalf("stripped JPEG does not decode: %v", err)
	}
}
