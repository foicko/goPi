package tools

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/bmp"
)

type ImageResizeOptions struct {
	MaxWidth    int
	MaxHeight   int
	MaxBytes    int
	JPEGQuality int
}

func (o ImageResizeOptions) withDefaults() ImageResizeOptions {
	if o.MaxWidth <= 0 {
		o.MaxWidth = 2000
	}
	if o.MaxHeight <= 0 {
		o.MaxHeight = 2000
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 4.5 * 1024 * 1024
	}
	if o.JPEGQuality <= 0 {
		o.JPEGQuality = 80
	}
	return o
}

type ResizedImage struct {
	Data           string
	MimeType       string
	OriginalWidth  int
	OriginalHeight int
	Width          int
	Height         int
	WasResized     bool
}

type ProcessedImage struct {
	OK       bool
	Data     string // base64
	MimeType string
	Hints    []string
	Message  string
}

func normalizeImageMimeType(mime string) string {
	base, _, _ := strings.Cut(mime, ";")
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "image/png":
		return "image/png"
	case "image/jpeg", "image/jpg":
		return "image/jpeg"
	case "image/gif":
		return "image/gif"
	case "image/webp":
		return "image/webp"
	}
	return ""
}

func validImageSize(cfg image.Config) bool {
	return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 32_000_000/cfg.Height
}

func ProcessImage(data []byte, mime string, opts ImageResizeOptions) ProcessedImage {
	if mime == "image/bmp" {
		cfg, err := bmp.DecodeConfig(bytes.NewReader(data))
		if err != nil || !validImageSize(cfg) {
			return ProcessedImage{Message: "[Image omitted: could not be converted to a supported inline image format.]"}
		}
		img, err := bmp.Decode(bytes.NewReader(data))
		if err != nil {
			return ProcessedImage{Message: "[Image omitted: invalid bitmap.]"}
		}
		var buf bytes.Buffer
		if err = png.Encode(&buf, img); err != nil {
			return ProcessedImage{Message: "[Image omitted: bitmap conversion failed.]"}
		}
		data, mime = buf.Bytes(), "image/png"
	}
	normalized := normalizeImageMimeType(mime)
	if normalized == "" {
		return ProcessedImage{Message: "[Image omitted: could not be converted to a supported inline image format.]"}
	}
	resized, ok := ResizeImage(data, normalized, opts)
	if !ok {
		return ProcessedImage{Message: "[Image omitted: could not be resized below the inline image size limit.]"}
	}
	var hints []string
	if note := FormatDimensionNote(resized); note != "" {
		hints = append(hints, note)
	}
	return ProcessedImage{OK: true, Data: resized.Data, MimeType: resized.MimeType, Hints: hints}
}

func FormatDimensionNote(r ResizedImage) string {
	if !r.WasResized {
		return ""
	}
	scale := float64(r.OriginalWidth) / float64(r.Width)
	return fmt.Sprintf("[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]",
		r.OriginalWidth, r.OriginalHeight, r.Width, r.Height, scale)
}

func base64Size(n int) int { return (n + 2) / 3 * 4 }

func ResizeImage(data []byte, mime string, opts ImageResizeOptions) (ResizedImage, bool) {
	o := opts.withDefaults()
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(data))
	if cfgErr == nil && !validImageSize(cfg) {
		return ResizedImage{}, false
	}
	if cfgErr == nil && cfg.Width <= o.MaxWidth && cfg.Height <= o.MaxHeight && base64Size(len(data)) < o.MaxBytes {
		return ResizedImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime,
			OriginalWidth: cfg.Width, OriginalHeight: cfg.Height, Width: cfg.Width, Height: cfg.Height}, true
	}
	if mime == "image/webp" && cfgErr != nil && base64Size(len(data)) < o.MaxBytes {
		return ResizedImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime}, true
	}
	if cfgErr != nil {
		return ResizedImage{}, false
	}
	src, err := decodeImage(data, mime)
	if err != nil {
		return ResizedImage{}, false
	}
	b := src.Bounds()
	ow, oh := b.Dx(), b.Dy()
	w, h := ow, oh
	if w > o.MaxWidth {
		h = max(1, int(float64(h)*float64(o.MaxWidth)/float64(w)+0.5))
		w = o.MaxWidth
	}
	if h > o.MaxHeight {
		w = max(1, int(float64(w)*float64(o.MaxHeight)/float64(h)+0.5))
		h = o.MaxHeight
	}

	qualities := []int{o.JPEGQuality}
	for _, q := range []int{85, 70, 55, 40} {
		if q != o.JPEGQuality {
			qualities = append(qualities, q)
		}
	}
	for {
		img := resizeArea(src, w, h)
		png := encodeCandidate(img, "image/png", 0)
		jpg := encodeCandidate(img, "image/jpeg", qualities[0])
		candidates := []candidate{png, jpg}
		if jpg.size < png.size {
			candidates = []candidate{jpg, png}
		}
		for _, q := range qualities[1:] {
			candidates = append(candidates, encodeCandidate(img, "image/jpeg", q))
		}
		for _, c := range candidates {
			if c.data != "" && c.size < o.MaxBytes {
				return ResizedImage{Data: c.data, MimeType: c.mime, OriginalWidth: ow, OriginalHeight: oh, Width: w, Height: h, WasResized: true}, true
			}
		}
		if w == 1 && h == 1 {
			return ResizedImage{}, false
		}
		nw, nh := max(1, w*3/4), max(1, h*3/4)
		if nw == w && nh == h {
			return ResizedImage{}, false
		}
		w, h = nw, nh
	}
}

func decodeImage(data []byte, mime string) (image.Image, error) {
	r := bytes.NewReader(data)
	switch mime {
	case "image/png":
		return png.Decode(r)
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/gif":
		return gif.Decode(r)
	}
	return nil, fmt.Errorf("cannot decode %s", mime)
}

type candidate struct {
	data string
	size int
	mime string
}

func encodeCandidate(img image.Image, mime string, quality int) candidate {
	var buf bytes.Buffer
	var err error
	if mime == "image/png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		return candidate{mime: mime}
	}
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	return candidate{data: data, size: len(data), mime: mime}
}

func resizeArea(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	s := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(s, s.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(s, s.Bounds(), src, b.Min, draw.Over)
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if sw == w && sh == h {
		copy(dst.Pix, s.Pix)
		return dst
	}
	xScale := float64(sw) / float64(w)
	yScale := float64(sh) / float64(h)
	for y := 0; y < h; y++ {
		y0, y1 := float64(y)*yScale, float64(y+1)*yScale
		for x := 0; x < w; x++ {
			x0, x1 := float64(x)*xScale, float64(x+1)*xScale
			var sum [4]float64
			var area float64
			for sy := int(y0); sy < sh && float64(sy) < y1; sy++ {
				hy := min(float64(sy+1), y1) - max(float64(sy), y0)
				if hy <= 0 {
					continue
				}
				row := s.Pix[sy*s.Stride:]
				for sx := int(x0); sx < sw && float64(sx) < x1; sx++ {
					wx := min(float64(sx+1), x1) - max(float64(sx), x0)
					if wx <= 0 {
						continue
					}
					a := wx * hy
					p := row[sx*4 : sx*4+4]
					sum[0] += float64(p[0]) * a
					sum[1] += float64(p[1]) * a
					sum[2] += float64(p[2]) * a
					sum[3] += float64(p[3]) * a
					area += a
				}
			}
			if area == 0 {
				sx, sy := min(int(x0), sw-1), min(int(y0), sh-1)
				copy(dst.Pix[y*dst.Stride+x*4:], s.Pix[sy*s.Stride+sx*4:sy*s.Stride+sx*4+4])
				continue
			}
			d := dst.Pix[y*dst.Stride+x*4:]
			for i := range 4 {
				d[i] = uint8(sum[i]/area + 0.5)
			}
		}
	}
	return dst
}
