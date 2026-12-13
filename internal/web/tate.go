package web

import "strings"

// TateRun は、縦組みの題名の一区切り。Up のものは縦中横(1 字分の幅に横に並べて立てる)にする。
type TateRun struct {
	Text string
	Up   bool
}

// Tate は、縦組みの布装の表紙の題名を、立てる所とそのままの所に分ける。
// 立てるのは、半角の 1〜2 桁の数字(前後が英数字・「.」「,」でないもの)と、半角の「!」「?」の 1〜2 個のつながり。
// 3 桁以上の数字や英字の中の数字(「10th」など)は、横に寝たままにする。
func Tate(s string) []TateRun {
	var out []TateRun
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, TateRun{Text: plain.String()})
			plain.Reset()
		}
	}
	up := func(t string) {
		flush()
		out = append(out, TateRun{Text: t, Up: true})
	}
	b := []byte(s)
	for i := 0; i < len(b); {
		switch c := b[i]; {
		case isDigit(c):
			j := i
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			if j-i <= 2 && !isWordByte(b, i-1) && !isWordByte(b, j) {
				up(s[i:j])
			} else {
				plain.WriteString(s[i:j])
			}
			i = j
		case c == '!' || c == '?':
			j := i
			for j < len(b) && (b[j] == '!' || b[j] == '?') {
				j++
			}
			for k := i; k < j; k += 2 {
				up(s[k:min(k+2, j)])
			}
			i = j
		default:
			plain.WriteByte(c)
			i++
		}
	}
	flush()
	return out
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isWordByte は、b[i] が数字につながる英数字や小数点・桁の区切りかを返す(範囲の外は false)。
func isWordByte(b []byte, i int) bool {
	if i < 0 || i >= len(b) {
		return false
	}
	c := b[i]
	return isDigit(c) || c == '.' || c == ',' || (c|0x20 >= 'a' && c|0x20 <= 'z')
}
