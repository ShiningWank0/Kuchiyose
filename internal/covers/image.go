// Package covers は、表紙の画像を整える(仕様書 §9 の 5)ことと、情報源の表紙を取ってくること(§5.2)を受け持つ。
//
// 受け取った画像も取ってきた画像も、必ず読み直して、長辺 MaxSide 画素の JPEG に書き直す。
// 書き直すので、元の画像のメタデータ(撮った場所など)は残らない。ファイルに書くのは internal/books。
package covers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // 受け付ける形: JPEG と PNG(Web の canvas が出す形)。GIF・WebP は受け付けない
	"io"
)

// 書き直した表紙の形。
const (
	// MaxSide は、書き直した画像の長辺の画素数の上限(§9 の 5)。小さい画像は大きくしない。
	MaxSide = 800
	// TargetBytes は、書き直した JPEG の大きさの目安(§9 の 5: 1 枚 100KB 程度)。
	// 品質を qualities の順に下げ、これ以下になった最初の品質を使う。どれでも超えるなら最後の品質。
	TargetBytes = 100 << 10
)

// qualities は、試す JPEG の品質(高い順)。長辺 800px の表紙は、おおむね 75〜85 で 100KB 前後になる。
var qualities = []int{85, 75, 65, 55}

// 読む画像の上限。
const (
	// MaxPixels は、読む画像の画素の数(縦 × 横)の上限。読む前に image.DecodeConfig で確かめる。
	// 読むと、画素の数 × 最大 4 バイト(RGBA。PNG は 1 画素 8 バイトの形もあるが、それでも 2 倍まで)のメモリーを使う。
	// 12,000,000 画素(4000 × 3000、スマートフォンの写真の多く)で、読むためのメモリーは 48〜96MB まで。
	MaxPixels = 12_000_000
	// MaxDimension は、1 辺の画素の数の上限(細長い画像で、縮める計算の配列が大きくならないように)。
	MaxDimension = 10_000
	// MinSide は、短い辺の画素の数の下限。これより小さい画像は表紙として使わない
	// (情報源が「表紙なし」の代わりに返す 1 × 1 の画像などを除くため)。
	MinSide = 50
)

var (
	// ErrNotImage は、JPEG・PNG として読めないこと。
	ErrNotImage = errors.New("covers: not a JPEG or PNG image")
	// ErrTooManyPixels は、画素の数が MaxPixels か MaxDimension を超えること。
	ErrTooManyPixels = errors.New("covers: image has too many pixels")
	// ErrTooSmall は、短い辺が MinSide より小さいこと。
	ErrTooSmall = errors.New("covers: image is too small")
	// ErrTooLarge は、画像のファイルの大きさが上限を超えること。
	ErrTooLarge = errors.New("covers: image file is too large")
)

// IsBadImage は、err が画像そのものの誤り(送り直しても同じ結果になるもの)かを返す。
func IsBadImage(err error) bool {
	return errors.Is(err, ErrNotImage) || errors.Is(err, ErrTooManyPixels) || errors.Is(err, ErrTooSmall) ||
		errors.Is(err, ErrTooLarge)
}

// sem は、同時に読んで書き直す画像を 1 枚にする。読む・縮めるのに使うメモリーは、これで 1 枚分までになる。
var sem = make(chan struct{}, 1)

// Process は、r から最大 maxBytes バイトの画像を読み、書き直した JPEG を返す。
// 読むのも sem の中で行うので、待っている間は本文を読まない(待つ数だけメモリーが増えない)。
func Process(ctx context.Context, r io.Reader, maxBytes int64) ([]byte, error) {
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-sem }()

	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrTooLarge
	}
	return normalize(data)
}

// normalize は、画像を確かめて読み、縮めて JPEG に書き直す。
func normalize(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotImage, err)
	}
	if format != "jpeg" && format != "png" {
		return nil, ErrNotImage
	}
	w, h := cfg.Width, cfg.Height
	if w > MaxDimension || h > MaxDimension || w*h > MaxPixels {
		return nil, fmt.Errorf("%w: %d×%d", ErrTooManyPixels, w, h)
	}
	if min(w, h) < MinSide {
		return nil, fmt.Errorf("%w: %d×%d", ErrTooSmall, w, h)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotImage, err)
	}
	dw, dh := fit(w, h)
	out := shrink(img, dw, dh)

	var buf bytes.Buffer
	for _, q := range qualities {
		buf.Reset()
		if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if buf.Len() <= TargetBytes {
			break
		}
	}
	return bytes.Clone(buf.Bytes()), nil
}

// fit は、w × h を、縦横の比を保って長辺 MaxSide 以下にした大きさを返す(大きくはしない)。
func fit(w, h int) (int, int) {
	long := max(w, h)
	if long <= MaxSide {
		return w, h
	}
	// 四捨五入。短い辺も 1 画素は残す。
	return max(1, (w*MaxSide+long/2)/long), max(1, (h*MaxSide+long/2)/long)
}

// shrink は、src を dw × dh に縮めた画像を返す(dw・dh は src 以下)。
//
// 縮め方は、面積の平均(box filter): 元の画素を 1 つずつ、行き先の画素(x*dw/sw, y*dh/sh)に足し、
// 足した数で割る。縮めるときは、近い画素だけを拾うやり方よりぎざぎざが出にくい。
// 元の画素を 1 回ずつしか読まず、足し算の場所は行き先の 1 行分だけなので、使うメモリーは小さい。
//
// 透明な画素は白の上に重ねる(JPEG には透明が無いので、黒くならないように)。
func shrink(src image.Image, dw, dh int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	colOf := make([]int, sw)
	colCount := make([]uint64, dw)
	for x := range sw {
		colOf[x] = x * dw / sw
		colCount[colOf[x]]++
	}
	acc := make([]uint64, dw*4)
	var rows uint64
	flush := func(dy int) {
		for dx := range dw {
			n := colCount[dx] * rows
			if n == 0 {
				continue
			}
			r, g, bl, a := acc[dx*4]/n, acc[dx*4+1]/n, acc[dx*4+2]/n, acc[dx*4+3]/n
			// RGBA() の値は 16 ビットで、透明さを掛けたもの。白の上に重ねると c + (1 - a)。
			white := 0xffff - a
			i := dst.PixOffset(dx, dy)
			dst.Pix[i+0] = uint8((r + white) >> 8)
			dst.Pix[i+1] = uint8((g + white) >> 8)
			dst.Pix[i+2] = uint8((bl + white) >> 8)
			dst.Pix[i+3] = 0xff
		}
		clear(acc)
		rows = 0
	}
	cur := 0
	for y := range sh {
		if dy := y * dh / sh; dy != cur {
			flush(cur)
			cur = dy
		}
		for x := range sw {
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := colOf[x] * 4
			acc[i] += uint64(r)
			acc[i+1] += uint64(g)
			acc[i+2] += uint64(bl)
			acc[i+3] += uint64(a)
		}
		rows++
	}
	flush(cur)
	return dst
}
