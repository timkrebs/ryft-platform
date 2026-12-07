package mealphoto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
)

const (
	maxJPEGBytes  = 3 << 20
	minEdge       = 256
	maxEdge       = 2048
	maxPixels     = 4_194_304
	modelLongEdge = 1568
	jpegQuality   = 85
)

// ErrUnsupported identifies an image that cannot be accepted for recognition.
var ErrUnsupported = errors.New("unsupported meal photo")

// Intake validates a standard base64 JPEG and returns a baseline JPEG without metadata.
func Intake(b64 string) ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(b64)) > maxJPEGBytes {
		return nil, fmt.Errorf("%w: byte limit", ErrUnsupported)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("%w: base64", ErrUnsupported)
	}
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return nil, fmt.Errorf("%w: JPEG signature", ErrUnsupported)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: JPEG header", ErrUnsupported)
	}
	width, height := cfg.Width, cfg.Height
	longEdge := max(width, height)
	if min(width, height) < minEdge || longEdge > maxEdge || width*height > maxPixels {
		return nil, fmt.Errorf("%w: dimensions", ErrUnsupported)
	}
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: JPEG pixels", ErrUnsupported)
	}
	if longEdge > modelLongEdge {
		rgba := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
		src = resizeArea(rgba, scaledEdge(width, longEdge), scaledEdge(height, longEdge))
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, src, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("%w: JPEG encoding", ErrUnsupported)
	}
	return out.Bytes(), nil
}

func scaledEdge(edge, longEdge int) int {
	return (edge*modelLongEdge + longEdge/2) / longEdge
}
