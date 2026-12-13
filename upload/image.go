package upload

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
)

// ImageSize reads the width and height of an image of the given sniffed type from its header
// (never decoding the pixels), as PHP's getimagesize does: ok is false when the header cannot be
// read as that type. JPEG, PNG and GIF are read with the standard library's decoders; WebP, which
// has none, from its RIFF header: the VP8 key frame, the VP8L header or the VP8X canvas
// (ruling G4b-R6). Any other type is not ok.
func ImageSize(r io.ReaderAt, size int64, mime string) (w, h int, ok bool) {
	sr := io.NewSectionReader(r, 0, size)
	var decode func(io.Reader) (image.Config, error)
	switch mime {
	case "image/jpeg":
		decode = jpeg.DecodeConfig
	case "image/png":
		decode = png.DecodeConfig
	case "image/gif":
		decode = gif.DecodeConfig
	case "image/webp":
		return webpSize(sr)
	default:
		return 0, 0, false
	}
	c, err := decode(sr)
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return 0, 0, false
	}
	return c.Width, c.Height, true
}

// webpSize reads the size from a WebP file's first chunk.
func webpSize(r io.ReaderAt) (w, h int, ok bool) {
	var b [30]byte
	n, _ := r.ReadAt(b[:], 0)
	head := b[:n]
	if n < 20 || string(head[0:4]) != "RIFF" || string(head[8:12]) != "WEBP" {
		return 0, 0, false
	}
	le24 := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
	switch string(head[12:16]) {
	case "VP8 ":
		// A key frame (bit 0 of the frame tag clear), the start code, then 14-bit sizes.
		if n < 30 || head[20]&1 != 0 || !bytes.Equal(head[23:26], []byte{0x9d, 0x01, 0x2a}) {
			return 0, 0, false
		}
		w = int(binary.LittleEndian.Uint16(head[26:28]) & 0x3fff)
		h = int(binary.LittleEndian.Uint16(head[28:30]) & 0x3fff)
	case "VP8L":
		// The signature, then width-1 and height-1 in 14 bits each.
		if n < 25 || head[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(head[21:25])
		w = int(bits&0x3fff) + 1
		h = int(bits>>14&0x3fff) + 1
	case "VP8X":
		// Flags and reserved bytes, then the canvas width-1 and height-1 in 24 bits each.
		if n < 30 {
			return 0, 0, false
		}
		w = le24(head[24:27]) + 1
		h = le24(head[27:30]) + 1
	default:
		return 0, 0, false
	}
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}
