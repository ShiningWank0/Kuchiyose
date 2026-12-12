package covers

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

// gradient は、w × h の色の変わる画像(JPEG にすると適度な大きさになる)。
func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 0xff})
		}
	}
	return img
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func process(t *testing.T, data []byte) (image.Image, []byte, error) {
	t.Helper()
	out, err := Process(ctx, bytes.NewReader(data), int64(len(data))+1)
	if err != nil {
		return nil, nil, err
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "jpeg" {
		t.Fatalf("output is not JPEG: %v %s", err, format)
	}
	return img, out, nil
}

func TestProcessShrinks(t *testing.T) {
	for _, tc := range []struct{ w, h, ww, wh int }{
		{1600, 1200, 800, 600},
		{1200, 1700, 565, 800},
		{2000, 50, 800, 20},  // 短い辺は MinSide 以上で読み、縮めた結果は小さくてよい
		{400, 300, 400, 300}, // 小さい画像は大きくしない
	} {
		img, out, err := process(t, encodeJPEG(t, gradient(tc.w, tc.h)))
		if err != nil {
			t.Fatalf("%dx%d: %v", tc.w, tc.h, err)
		}
		if b := img.Bounds(); b.Dx() != tc.ww || b.Dy() != tc.wh {
			t.Fatalf("%dx%d -> %v, want %dx%d", tc.w, tc.h, b, tc.ww, tc.wh)
		}
		if len(out) > TargetBytes*2 {
			t.Fatalf("%dx%d: %d bytes", tc.w, tc.h, len(out))
		}
	}
}

// 同じ色の画像は、縮めても同じ色のまま(足して割る計算の確かめ)。透明な画素は白になる。
func TestProcessColors(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 700))
	for y := range 700 {
		for x := range 1000 {
			c := color.NRGBA{200, 40, 90, 0xff}
			if x >= 500 {
				c = color.NRGBA{0, 0, 0, 0} // 透明
			}
			img.SetNRGBA(x, y, c)
		}
	}
	out, _, err := process(t, encodePNG(t, img))
	if err != nil {
		t.Fatal(err)
	}
	near := func(c color.Color, r, g, b uint8) bool {
		cr, cg, cb, _ := c.RGBA()
		d := func(a uint32, b uint8) bool { return int(a>>8)-int(b) < 8 && int(b)-int(a>>8) < 8 }
		return d(cr, r) && d(cg, g) && d(cb, b)
	}
	if c := out.At(100, 100); !near(c, 200, 40, 90) {
		t.Fatalf("opaque pixel = %v", c)
	}
	if c := out.At(700, 100); !near(c, 255, 255, 255) {
		t.Fatalf("transparent pixel = %v, want white", c)
	}
}

// 書き直すので、元の JPEG のメタデータ(Exif など)は残らない。
func TestProcessDropsMetadata(t *testing.T) {
	src := encodeJPEG(t, gradient(300, 300))
	exif := append([]byte{0xff, 0xe1, 0, 0}, []byte("Exif\x00\x00GPS-secret-place")...)
	binary.BigEndian.PutUint16(exif[2:], uint16(len(exif)-2))
	withExif := append(append(append([]byte{}, src[:2]...), exif...), src[2:]...)
	if _, err := jpeg.Decode(bytes.NewReader(withExif)); err != nil {
		t.Fatalf("test image broken: %v", err)
	}
	_, out, err := process(t, withExif)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("GPS-secret")) {
		t.Fatal("metadata kept")
	}
}

// pngWithSize は、IHDR の縦横だけを書き換えた PNG(画素は読まずに DecodeConfig で断られるはず)。
func pngWithSize(t *testing.T, w, h uint32) []byte {
	t.Helper()
	data := encodePNG(t, gradient(60, 60))
	// 8 バイトの印の後に IHDR: 長さ(4)・"IHDR"(4)・幅(4)・高さ(4)・…・CRC。
	binary.BigEndian.PutUint32(data[16:], w)
	binary.BigEndian.PutUint32(data[20:], h)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func TestProcessRejects(t *testing.T) {
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, gradient(100, 100), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"not image", []byte("hello"), ErrNotImage},
		{"gif", gifBuf.Bytes(), ErrNotImage},
		{"too many pixels", pngWithSize(t, 4001, 3000), ErrTooManyPixels},
		{"too long side", pngWithSize(t, MaxDimension+1, 100), ErrTooManyPixels},
		{"too small", encodePNG(t, gradient(MinSide-1, 200)), ErrTooSmall},
	} {
		if _, _, err := process(t, tc.data); !errors.Is(err, tc.want) || !IsBadImage(err) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	data := encodeJPEG(t, gradient(200, 200))
	if _, err := Process(ctx, bytes.NewReader(data), int64(len(data))-1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}

func TestPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34":   true,
		"2606:4700::1111": true,
		"127.0.0.1":       false,
		"10.1.2.3":        false,
		"172.16.0.1":      false,
		"192.168.1.1":     false,
		"169.254.169.254": false,
		"100.64.0.1":      false,
		"0.0.0.0":         false,
		"::1":             false,
		"fd00::1":         false,
		"fe80::1":         false,
		"::ffff:10.0.0.1": false,
		"224.0.0.1":       false,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddr(%s) = %v", addr, got)
		}
	}
}

func TestSourceOf(t *testing.T) {
	for u, want := range map[string]string{
		"https://cover.openbd.jp/9784000000001.jpg":                         "openbd",
		"https://covers.openlibrary.org/b/isbn/9784000000001-L.jpg":         "openlibrary",
		"https://example.com/a.jpg":                                         "web",
		"https://openbd.jp.example.com/a.jpg":                               "web",
		"://bad":                                                            "web",
		"https://covers.openlibrary.org/b/id/1-L.jpg?default=false#section": "openlibrary",
	} {
		if got := SourceOf(u); got != want {
			t.Errorf("SourceOf(%q) = %q, want %q", u, got, want)
		}
	}
}

// tlsFetcher は、httptest の TLS のサーバーと、それにつなげる Fetcher を作る。
func tlsFetcher(t *testing.T, h http.Handler) (*httptest.Server, *Fetcher) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, NewFetcher(FetcherOptions{AllowPrivate: true, RootCAs: pool, Interval: time.Millisecond})
}

func TestFetch(t *testing.T) {
	img := encodeJPEG(t, gradient(1000, 1400))
	var ua string
	mux := http.NewServeMux()
	mux.HandleFunc("/cover.jpg", func(w http.ResponseWriter, r *http.Request) {
		ua = r.UserAgent()
		w.Write(img)
	})
	mux.HandleFunc("/missing.jpg", http.NotFound)
	mux.HandleFunc("/error.jpg", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/big.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte{0}, MaxDownloadBytes+1))
	})
	mux.HandleFunc("/r/{n}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("n")
		if n == "0" {
			http.Redirect(w, r, "/cover.jpg", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/r/"+string(n[0]-1), http.StatusFound)
	})
	srv, f := tlsFetcher(t, mux)
	httpURL := strings.Replace(srv.URL, "https://", "http://", 1)
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpURL+"/cover.jpg", http.StatusFound)
	})

	out, err := f.Fetch(ctx, srv.URL+"/cover.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _ := jpeg.DecodeConfig(bytes.NewReader(out)); cfg.Height != MaxSide || ua != "kuchiyose" {
		t.Fatalf("fetched %dx%d, ua %q", cfg.Width, cfg.Height, ua)
	}
	// リダイレクトは 3 回までたどる(/r/2 → /r/1 → /r/0 → /cover.jpg)。
	if _, err := f.Fetch(ctx, srv.URL+"/r/2"); err != nil {
		t.Fatalf("3 redirects: %v", err)
	}
	if _, err := f.Fetch(ctx, srv.URL+"/r/3"); err == nil {
		t.Fatal("4 redirects followed")
	}
	for _, tc := range []struct {
		url  string
		want error
	}{
		{srv.URL + "/missing.jpg", ErrNotFound},
		{srv.URL + "/big.jpg", ErrTooLarge},
		{srv.URL + "/to-http", ErrBadURL},
		{httpURL + "/cover.jpg", ErrBadURL},
		{"https://alice@" + strings.TrimPrefix(srv.URL, "https://") + "/cover.jpg", ErrBadURL},
		{"file:///etc/passwd", ErrBadURL},
	} {
		if _, err := f.Fetch(ctx, tc.url); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.url, err, tc.want)
		}
	}
	var se interface{ Error() string }
	if _, err := f.Fetch(ctx, srv.URL+"/error.jpg"); !errors.As(err, &se) || !strings.Contains(err.Error(), "502") {
		t.Fatalf("502: %v", err)
	}

	// 内側のアドレス(ここでは httptest の 127.0.0.1)には、既定ではつながない。
	strict := NewFetcher(FetcherOptions{RootCAs: f.client.Transport.(*http.Transport).TLSClientConfig.RootCAs, Interval: time.Millisecond})
	if _, err := strict.Fetch(ctx, srv.URL+"/cover.jpg"); !errors.Is(err, ErrForbiddenAddress) {
		t.Fatalf("private address: %v", err)
	}
}

func TestFetchStopsOnContext(t *testing.T) {
	_, f := tlsFetcher(t, http.NotFoundHandler())
	f.interval = time.Hour
	f.next = time.Now().Add(time.Hour)
	c, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Fetch(c, "https://example.com/a.jpg"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
