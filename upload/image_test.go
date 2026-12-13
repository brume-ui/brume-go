package upload

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// webp is a RIFF WebP file holding one chunk.
func webp(fourcc string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(4+8+len(payload)))
	b.WriteString("WEBP")
	b.WriteString(fourcc)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	return b.Bytes()
}

// webpVP8 is a lossy key frame header of w×h.
func webpVP8(w, h int) []byte {
	p := []byte{0x10, 0x02, 0x00, 0x9d, 0x01, 0x2a, byte(w), byte(w >> 8), byte(h), byte(h >> 8)}
	return webp("VP8 ", append(p, make([]byte, 8)...))
}

// webpVP8L is a lossless header of w×h.
func webpVP8L(w, h int) []byte {
	bits := uint32(w-1) | uint32(h-1)<<14
	p := []byte{0x2f, byte(bits), byte(bits >> 8), byte(bits >> 16), byte(bits >> 24)}
	return webp("VP8L", append(p, make([]byte, 8)...))
}

// webpVP8X is an extended header with a w×h canvas.
func webpVP8X(w, h int) []byte {
	p := []byte{0x10, 0, 0, 0, byte(w - 1), byte((w - 1) >> 8), byte((w - 1) >> 16), byte(h - 1), byte((h - 1) >> 8), byte((h - 1) >> 16)}
	return webp("VP8X", p)
}

func encoded(t *testing.T, enc func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := enc(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImageSize(t *testing.T) {
	pngBytes := encoded(t, func(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) })
	jpegBytes := encoded(t, func(b *bytes.Buffer, m image.Image) error { return jpeg.Encode(b, m, nil) })
	gifBytes := encoded(t, func(b *bytes.Buffer, m image.Image) error { return gif.Encode(b, m, nil) })
	for _, c := range []struct {
		name string
		data []byte
		mime string
	}{
		{"jpeg", jpegBytes, "image/jpeg"},
		{"png", pngBytes, "image/png"},
		{"gif", gifBytes, "image/gif"},
		{"webp vp8", webpVP8(3, 2), "image/webp"},
		{"webp vp8l", webpVP8L(3, 2), "image/webp"},
		{"webp vp8x", webpVP8X(3, 2), "image/webp"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if mime, _ := Sniff(bytes.NewReader(c.data), int64(len(c.data))); mime != c.mime {
				t.Fatalf("sniffed %q", mime)
			}
			w, h, ok := ImageSize(bytes.NewReader(c.data), int64(len(c.data)), c.mime)
			if !ok || w != 3 || h != 2 {
				t.Errorf("ImageSize = %d, %d, %v", w, h, ok)
			}
		})
	}

	badVP8 := webpVP8(3, 2)
	badVP8[23] = 0 // no start code
	badVP8L := webpVP8L(3, 2)
	badVP8L[20] = 0 // no signature
	for _, c := range []struct {
		name string
		data []byte
		mime string
	}{
		{"truncated png", pngBytes[:20], "image/png"},
		{"truncated jpeg", jpegBytes[:10], "image/jpeg"},
		{"truncated gif", gifBytes[:8], "image/gif"},
		{"truncated vp8", webpVP8(3, 2)[:24], "image/webp"},
		{"truncated vp8l", webpVP8L(3, 2)[:22], "image/webp"},
		{"truncated vp8x", webpVP8X(3, 2)[:27], "image/webp"},
		{"vp8 without start code", badVP8, "image/webp"},
		{"vp8l without signature", badVP8L, "image/webp"},
		{"unknown webp chunk", webp("ALPH", make([]byte, 16)), "image/webp"},
		{"png as gif", pngBytes, "image/gif"},
		{"png as jpeg", pngBytes, "image/jpeg"},
		{"gif as webp", gifBytes, "image/webp"},
		{"webp as png", webpVP8(3, 2), "image/png"},
		{"svg type", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), "image/svg+xml"},
		{"empty", nil, "image/png"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if w, h, ok := ImageSize(bytes.NewReader(c.data), int64(len(c.data)), c.mime); ok {
				t.Errorf("ImageSize = %d, %d, true", w, h)
			}
		})
	}
}
