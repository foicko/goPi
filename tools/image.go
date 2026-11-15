package tools

// 图片处理：read 读到的图片和用户贴进对话的图片，在放进历史之前先变成模型能收的样子。
// 对应 pi 的三个文件：
//
//	ProcessImage        ← utils/image-process.ts 的 processImage（规范 MIME 类型、缩放、生成给模型看的提示）
//	ResizeImage         ← utils/image-resize-core.ts 的 resizeImageInProcess（缩到 2000×2000 和 4.5MB 以内）
//	FormatDimensionNote ← utils/image-resize.ts 的 formatDimensionNote（告诉模型坐标要乘多少）
//
// 为什么要缩放：Anthropic 对单张图片有 5MB（base64 之后）和 8000 像素的限制，超了整个请求 400；
// 太大的图也白白占上下文。pi 用 Photon（Rust 编译成 WASM）的 Lanczos3 缩放；goPi 用标准库的
// image/png、image/jpeg、image/gif 解码，缩放是手写的"面积平均"（每个目标像素取它覆盖的源像素的平均值），
// 缩小时效果和 Lanczos 接近，代码短，适合阅读。
//
// 和 pi 的差别：标准库不能解码 WebP 和 BMP。WebP 在尺寸和大小都没超限时原样发出（各家都收 WebP），超了就省略；
// BMP 模型不收，pi 会先转成 PNG，goPi 直接省略并说明。pi 还按 EXIF 方向旋转照片，goPi 没有。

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
)

// ImageResizeOptions 是 pi 的 ImageResizeOptions，零值字段用默认值。
type ImageResizeOptions struct {
	MaxWidth    int // 默认 2000
	MaxHeight   int // 默认 2000
	MaxBytes    int // base64 之后的大小上限，默认 4.5MB（Anthropic 的 5MB 留点余量）
	JPEGQuality int // 默认 80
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

// ResizedImage 是 pi 的 ResizedImage。Data 是 base64。
type ResizedImage struct {
	Data           string
	MimeType       string
	OriginalWidth  int
	OriginalHeight int
	Width          int
	Height         int
	WasResized     bool
}

// ProcessedImage 是 ProcessImage 的结果（pi 的 ProcessImageResult）：OK 时是要放进历史的图片和提示，
// 否则 Message 说明为什么省略了图片。
type ProcessedImage struct {
	OK       bool
	Data     string // base64
	MimeType string
	Hints    []string
	Message  string
}

// normalizeImageMimeType 对应 pi 的 normalizeSupportedImageMimeType：模型能收的四种，别的返回空。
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

// ProcessImage 对应 pi 的 processImage（autoResizeImages 为 true 的那条路，pi 的默认）。
func ProcessImage(data []byte, mime string, opts ImageResizeOptions) ProcessedImage {
	normalized := normalizeImageMimeType(mime)
	if normalized == "" {
		// pi 在这里把 BMP 等格式转成 PNG；goPi 不能解码它们。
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

// FormatDimensionNote 对应 pi 的 formatDimensionNote：缩放过的图片，告诉模型原图多大、坐标乘几。
func FormatDimensionNote(r ResizedImage) string {
	if !r.WasResized {
		return ""
	}
	scale := float64(r.OriginalWidth) / float64(r.Width)
	return fmt.Sprintf("[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]",
		r.OriginalWidth, r.OriginalHeight, r.Width, r.Height, scale)
}

// base64Size 是 n 个字节编码成 base64 之后的长度。
func base64Size(n int) int { return (n + 2) / 3 * 4 }

// ResizeImage 对应 pi 的 resizeImageInProcess，策略相同：
//
//  1. 尺寸和大小都没超限：原样返回；
//  2. 先按比例缩到 MaxWidth × MaxHeight 以内；
//  3. 同一尺寸下 PNG 和 JPEG 都编码一次，取小的；还超就用更低的 JPEG 质量（85、70、55、40）；
//  4. 还超就把宽高各乘 0.75 再试，直到 1×1。
//
// 解码不了（WebP 超限、文件坏了）或者怎么缩都超限时返回 false。
func ResizeImage(data []byte, mime string, opts ImageResizeOptions) (ResizedImage, bool) {
	o := opts.withDefaults()
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(data))
	if cfgErr == nil && cfg.Width <= o.MaxWidth && cfg.Height <= o.MaxHeight && base64Size(len(data)) < o.MaxBytes {
		return ResizedImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime,
			OriginalWidth: cfg.Width, OriginalHeight: cfg.Height, Width: cfg.Width, Height: cfg.Height}, true
	}
	if mime == "image/webp" && cfgErr != nil && base64Size(len(data)) < o.MaxBytes {
		// 标准库读不了 WebP 的尺寸。大小没超限就照原样发出，尺寸交给服务端判断（pi 能解码，会检查尺寸）。
		return ResizedImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime}, true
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
		// 先试 PNG 和默认质量的 JPEG 里小的那个，再试另一个，最后试更低质量的 JPEG。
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
		return gif.Decode(r) // 动图只取第一帧（pi 的 Photon 也是）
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

// resizeArea 把 src 缩放到 w × h：每个目标像素是它在原图上覆盖的那块矩形里所有像素的平均值（按覆盖面积加权）。
// 放大时（目标比原图大）退化成最近邻。透明的部分先铺上白底：同一张结果要分别编码成 PNG 和 JPEG 比大小，
// 而 JPEG 没有透明度（不铺底的话透明处会变黑）。
func resizeArea(src image.Image, w, h int) *image.NRGBA {
	// 先转成 NRGBA 一次，后面直接读切片，比每个像素调用 At() 快得多。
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
				// 这一行源像素在目标像素里占的高度（首尾两行可能只覆盖一部分）。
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
			if area == 0 { // 放大时目标像素可能落在两个源像素之间：取最近的那个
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
