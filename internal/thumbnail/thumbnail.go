// Package thumbnail makes small previews of pictures.
package thumbnail

import (
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"

	_ "golang.org/x/image/webp"
)

const (
	maxBytes  = 32 << 20
	maxPixels = 40_000_000
	side      = 320
)

// Make writes a JPEG preview of a PNG, JPEG or WebP picture.
func Make(out io.Writer, picture io.ReadSeeker) error {
	cfg, format, err := image.DecodeConfig(io.LimitReader(picture, maxBytes))
	if err != nil {
		return err
	}
	if (format != "jpeg" && format != "png" && format != "webp") || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return errors.New("image dimensions or format unsupported")
	}
	if _, err = picture.Seek(0, io.SeekStart); err != nil {
		return err
	}
	img, _, err := image.Decode(io.LimitReader(picture, maxBytes))
	if err != nil {
		return err
	}
	width, height := cfg.Width, cfg.Height
	if width > side || height > side {
		if width >= height {
			width, height = side, max(1, height*side/width)
		} else {
			width, height = max(1, width*side/height), side
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	bounds := img.Bounds()
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dst.Set(x, y, img.At(bounds.Min.X+x*cfg.Width/width, bounds.Min.Y+y*cfg.Height/height))
		}
	}
	return jpeg.Encode(out, dst, &jpeg.Options{Quality: 80})
}
