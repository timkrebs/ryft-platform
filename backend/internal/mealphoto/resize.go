package mealphoto

import (
	"image"
	"image/color"
)

// resizeArea treats each destination pixel as a box in source coordinates. In
// each axis, a source pixel spans dstSize integer units and a destination
// pixel spans srcSize units, so all overlap areas are exact, even at the edges.
func resizeArea(src *image.RGBA, width, height int) *image.RGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	area := sw * sh
	for y := 0; y < height; y++ {
		top, bottom := y*sh, (y+1)*sh
		for x := 0; x < width; x++ {
			left, right := x*sw, (x+1)*sw
			var r, g, b, a int
			for sy := top / height; sy <= (bottom-1)/height; sy++ {
				dy := min(bottom, (sy+1)*height) - max(top, sy*height)
				for sx := left / width; sx <= (right-1)/width; sx++ {
					dx := min(right, (sx+1)*width) - max(left, sx*width)
					weight := dx * dy
					pixel := src.RGBAAt(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
					r += int(pixel.R) * weight
					g += int(pixel.G) * weight
					b += int(pixel.B) * weight
					a += int(pixel.A) * weight
				}
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8((r + area/2) / area),
				G: uint8((g + area/2) / area),
				B: uint8((b + area/2) / area),
				A: uint8((a + area/2) / area),
			})
		}
	}
	return dst
}
