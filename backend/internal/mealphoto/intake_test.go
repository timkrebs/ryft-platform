package mealphoto

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"
)

func syntheticJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewRGBA(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestIntakeRejectsUnsupported(t *testing.T) {
	header := syntheticJPEG(t, 255, 256)
	// Keep the headers through SOS, before any compressed image data.
	i := bytes.Index(header, []byte{0xff, 0xda})
	if i < 0 {
		t.Fatal("synthetic JPEG is missing SOS")
	}
	header = header[:i+2+int(binary.BigEndian.Uint16(header[i+2:]))]
	if _, err := jpeg.DecodeConfig(bytes.NewReader(header)); err != nil {
		t.Fatalf("header config: %v", err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(header)); err == nil {
		t.Fatal("header without pixel data unexpectedly decoded")
	}
	const byteLimit = 3 * 1024 * 1024
	b64 := base64.StdEncoding.EncodeToString
	for _, tc := range []struct {
		name, input, reason string
	}{
		{"small width", b64(syntheticJPEG(t, 255, 256)), "dimensions"},
		{"small height", b64(syntheticJPEG(t, 256, 255)), "dimensions"},
		{"large edge", b64(syntheticJPEG(t, 2049, 256)), "dimensions"},
		{"too many pixels", b64(syntheticJPEG(t, 2048, 2049)), "dimensions"},
		{"PNG magic", b64([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}), "JPEG signature"},
		{"bad base64", "**!", "base64"},
		{"missing padding", "/9j/AA", "base64"},
		{"over 3 MiB", b64(make([]byte, byteLimit+1)), "byte limit"},
		{"bad JPEG header", b64([]byte{0xff, 0xd8, 0xff}), "JPEG header"},
		{"header-only outside size bounds", b64(header), "dimensions"},
		{"truncated scan within size bounds", b64(syntheticJPEG(t, 256, 256)[:600]), "JPEG pixels"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Intake(tc.input)
			if got != nil || !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("Intake returned %d bytes and %v, want unsupported %s", len(got), err, tc.reason)
			}
		})
	}
}

func TestIntakeReencodesJPEG(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		width, height, outW, outH int
		metadata                  bool
	}{
		{"downscale", 2000, 1500, 1568, 1176, false},
		{"keep size and strip metadata", 1000, 800, 1000, 800, true},
		{"portrait", 1000, 2000, 784, 1568, false},
		{"maximum pixels", 2048, 2048, 1568, 1568, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := syntheticJPEG(t, tc.width, tc.height)
			if tc.metadata {
				segments := []byte{0xff, 0xd8}
				for _, marker := range []byte{0xe1, 0xe2, 0xed, 0xfe} {
					segments = append(segments, 0xff, marker, 0, 8, 'E', 'x', 'i', 'f', 0, 0)
				}
				src = append(segments, src[2:]...)
			}
			got, err := Intake(base64.StdEncoding.EncodeToString(src))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(got, []byte{0xff, 0xd8, 0xff}) {
				t.Fatal("output has no JPEG signature")
			}
			im, err := jpeg.Decode(bytes.NewReader(got))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := im.Bounds().Size(), image.Pt(tc.outW, tc.outH); got != want {
				t.Errorf("dimensions = %v, want %v", got, want)
			}
			for pos := 2; pos+4 <= len(got); {
				if got[pos] != 0xff {
					t.Fatalf("bad marker at %d", pos)
				}
				marker := got[pos+1]
				if marker == 0xda {
					break // A baseline JPEG has one scan after its metadata.
				}
				if (marker >= 0xe0 && marker <= 0xef) || marker == 0xfe {
					t.Errorf("output includes metadata marker 0x%x", marker)
				}
				pos += 2 + int(binary.BigEndian.Uint16(got[pos+2:]))
			}
		})
	}
}

func TestResizeAreaWeightsAtEdges(t *testing.T) {
	src := image.NewRGBA(image.Rect(5, 6, 8, 9))
	for y := 6; y < 9; y++ {
		for x := 5; x < 8; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(90 * (x - 5)), G: uint8(90 * (y - 6)), A: 255})
		}
	}
	dst := resizeArea(src, 2, 2)
	want := []color.RGBA{{R: 30, G: 30, A: 255}, {R: 150, G: 30, A: 255}, {R: 30, G: 150, A: 255}, {R: 150, G: 150, A: 255}}
	for i, pixel := range want {
		if got := dst.RGBAAt(i%2, i/2); got != pixel {
			t.Errorf("pixel %d = %v, want %v", i, got, pixel)
		}
	}
}
