package server

import (
	"strings"

	"rsc.io/qr"
)

// pairQR は、登録の QR コードの升目。画面の pair.js が <canvas> に描く。
// 画像(data: や blob: の URL)にしないのは、Content Security Policy の img-src を広げないため。
type pairQR struct {
	// Size は、1 辺の升の数(周りの余白は含まない。描くときに 4 升ずつ足す)。
	Size int `json:"size"`
	// Rows は、上の行から順に、各行の升を左から "1"(黒)と "0"(白)で並べたもの。
	Rows []string `json:"rows"`
}

// pairQRLevel は、誤り訂正の水準(M: 約 15% まで直せる)。
const pairQRLevel = qr.M

// encodePairQR は、text を QR コードの升目にする。
func encodePairQR(text string) (*pairQR, error) {
	c, err := qr.Encode(text, pairQRLevel)
	if err != nil {
		return nil, err
	}
	rows := make([]string, c.Size)
	var sb strings.Builder
	for y := range c.Size {
		sb.Reset()
		for x := range c.Size {
			if c.Black(x, y) {
				sb.WriteByte('1')
			} else {
				sb.WriteByte('0')
			}
		}
		rows[y] = sb.String()
	}
	return &pairQR{Size: c.Size, Rows: rows}, nil
}
